package main

// Discord bot for the management dashboard.
//
// Two jobs:
//   1. push audit lines to a private channel (REST, fire and forget);
//   2. run the login 2FA: post a prompt with Approve/Deny buttons and receive the
//      click over the gateway, because an interaction cannot be delivered to a
//      bot that only speaks REST.
//
// The gateway needs WebSocket. The repo is a single stdlib binary, so this file
// carries a minimal RFC 6455 client (dial, masked frames, ping/pong, resume)
// instead of pulling a dependency. Only text frames matter here.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const discordAPI = "https://discord.com/api/v10"

type discordBot struct {
	token   string
	logCh   string
	twoFACh string
	allowed map[string]bool // optional discord user ids allowed to approve

	onDecision func(loginID string, approved bool, who string)

	client  *http.Client
	apiBase string

	logs chan string

	mu        sync.Mutex
	appID     string
	username  string
	connected bool
	lastErr   string

	// gateway session, guarded by mu
	seq       int64
	sessionID string
	resumeURL string
}

func newDiscordBot(token, logCh, twoFACh, allowedUsers string) *discordBot {
	b := &discordBot{
		token:   token,
		logCh:   logCh,
		twoFACh: twoFACh,
		allowed: map[string]bool{},
		client:  &http.Client{Timeout: 15 * time.Second},
		apiBase: discordAPI,
		logs:    make(chan string, 64),
	}
	for _, id := range strings.FieldsFunc(allowedUsers, func(r rune) bool { return r == ',' || r == ' ' }) {
		b.allowed[id] = true
	}
	return b
}

func (b *discordBot) enabled() bool { return b != nil && b.token != "" }

func (b *discordBot) start() {
	if !b.enabled() {
		log.Printf("dash: discord bot disabled (no DISCORD_BOT_TOKEN)")
		return
	}
	go b.logSender()
	go func() {
		backoff := 2 * time.Second
		for {
			err := b.gatewayOnce()
			if err != nil {
				b.setErr(err)
				log.Printf("dash: discord gateway: %v (retry in %s)", err, backoff)
				time.Sleep(backoff)
				if backoff < 60*time.Second {
					backoff *= 2
				}
				continue
			}
			backoff = 2 * time.Second
		}
	}()
}

func (b *discordBot) setErr(err error) {
	b.mu.Lock()
	b.connected = false
	if err != nil {
		b.lastErr = err.Error()
	}
	b.mu.Unlock()
}

func (b *discordBot) applicationID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.appID
}

func (b *discordBot) status() (bool, string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connected, b.username, b.lastErr
}

// ---------------------------------------------------------------- REST

func (b *discordBot) api(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = strings.NewReader(string(buf))
	}
	base := b.apiBase
	if base == "" {
		base = discordAPI
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bot "+b.token)
	req.Header.Set("User-Agent", "switchboard-dash/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return out, fmt.Errorf("discord %s %s: status %d: %s", method, path, resp.StatusCode, truncate(string(out), 300))
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// logf queues an audit line for the log channel. Never blocks the caller.
func (b *discordBot) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !b.enabled() || b.logCh == "" {
		return
	}
	select {
	case b.logs <- msg:
	default:
	}
}

func (b *discordBot) logSender() {
	for msg := range b.logs {
		for _, chunk := range chunkRunes(msg, 1900) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, err := b.api(ctx, http.MethodPost, "/channels/"+b.logCh+"/messages", map[string]any{
				"content":          chunk,
				"allowed_mentions": map[string]any{"parse": []string{}},
			})
			cancel()
			if err != nil {
				log.Printf("dash: discord log: %v", err)
			}
		}
	}
}

func chunkRunes(s string, n int) []string {
	var out []string
	for len(s) > n {
		cut := n
		for cut > 0 && !isRuneStart(s[cut]) {
			cut--
		}
		if cut == 0 {
			cut = n
		}
		out = append(out, s[:cut])
		s = s[cut:]
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// sendLoginPrompt posts the 2FA message with Approve/Deny buttons.
func (b *discordBot) sendLoginPrompt(loginID, code, browser, ip, ua string) (string, error) {
	if !b.enabled() || b.twoFACh == "" {
		return "", errors.New("discord bot not configured")
	}
	body := map[string]any{
		"content": fmt.Sprintf("🔐 **switchboard dashboard login**\n**Browser:** %s\n**IP:** %s\n**Client:** %s\n**Code:** `%s`\n\nApprove only if you started this login.",
			truncate(browser, 80), ip, truncate(ua, 160), code),
		"allowed_mentions": map[string]any{"parse": []string{}},
		"components": []any{map[string]any{
			"type": 1,
			"components": []any{
				map[string]any{"type": 2, "style": 3, "label": "Approve", "custom_id": "dashlogin:approve:" + loginID},
				map[string]any{"type": 2, "style": 4, "label": "Deny", "custom_id": "dashlogin:deny:" + loginID},
			},
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, err := b.api(ctx, http.MethodPost, "/channels/"+b.twoFACh+"/messages", body)
	if err != nil {
		return "", err
	}
	var msg struct {
		ID string `json:"id"`
	}
	json.Unmarshal(raw, &msg)
	return msg.ID, nil
}

// ---------------------------------------------------------------- gateway

type gwFrame struct {
	Op int             `json:"op"`
	T  string          `json:"t"`
	S  *int64          `json:"s"`
	D  json.RawMessage `json:"d"`
}

func (b *discordBot) gatewayOnce() error {
	conn, br, err := wsDial(context.Background(), "wss://gateway.discord.gg/?v=10&encoding=json")
	if err != nil {
		return err
	}
	defer conn.Close()

	w := &wsConn{c: conn}

	// HELLO
	fr, err := wsReadJSON(w, br)
	if err != nil {
		return err
	}
	if fr.Op != 10 {
		return fmt.Errorf("gateway: expected hello, got op %d", fr.Op)
	}
	var hello struct {
		HeartbeatInterval float64 `json:"heartbeat_interval"`
	}
	json.Unmarshal(fr.D, &hello)
	if hello.HeartbeatInterval <= 0 {
		hello.HeartbeatInterval = 41250
	}

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(time.Duration(hello.HeartbeatInterval) * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				b.mu.Lock()
				seq := b.seq
				b.mu.Unlock()
				var d any
				if seq > 0 {
					d = seq
				}
				payload, _ := json.Marshal(map[string]any{"op": 1, "d": d})
				if err := w.writeText(payload); err != nil {
					return
				}
			}
		}
	}()

	b.mu.Lock()
	resume, sess, seq := b.sessionID, b.sessionID, b.seq
	b.mu.Unlock()
	_ = resume
	if sess != "" {
		payload, _ := json.Marshal(map[string]any{"op": 6, "d": map[string]any{
			"token": b.token, "session_id": sess, "seq": seq,
		}})
		if err := w.writeText(payload); err != nil {
			return err
		}
	} else {
		payload, _ := json.Marshal(map[string]any{"op": 2, "d": map[string]any{
			"token":   b.token,
			"intents": 513,
			"properties": map[string]string{
				"os": "linux", "browser": "switchboard", "device": "switchboard",
			},
		}})
		if err := w.writeText(payload); err != nil {
			return err
		}
	}

	for {
		// A socket that stops producing frames must not keep connected=true:
		// Discord sends heartbeats/heartbeat-ACKs well inside this window.
		conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		fr, err := wsReadJSON(w, br)
		if err != nil {
			return err
		}
		if fr.S != nil {
			b.mu.Lock()
			b.seq = *fr.S
			b.mu.Unlock()
		}
		switch fr.Op {
		case 0:
			switch fr.T {
			case "READY":
				var ready struct {
					SessionID        string `json:"session_id"`
					ResumeGatewayURL string `json:"resume_gateway_url"`
					User             struct {
						ID       string `json:"id"`
						Username string `json:"username"`
					} `json:"user"`
				}
				json.Unmarshal(fr.D, &ready)
				b.mu.Lock()
				b.sessionID = ready.SessionID
				b.resumeURL = ready.ResumeGatewayURL
				b.appID = ready.User.ID
				b.username = ready.User.Username
				b.connected = true
				b.lastErr = ""
				b.mu.Unlock()
				log.Printf("dash: discord bot %s connected (%s)", ready.User.Username, ready.User.ID)
			case "RESUMED":
				b.mu.Lock()
				b.connected = true
				b.mu.Unlock()
				log.Printf("dash: discord gateway resumed")
			case "INTERACTION_CREATE":
				go b.handleInteraction(fr.D)
			}
		case 1:
			payload, _ := json.Marshal(map[string]any{"op": 1, "d": nil})
			if err := w.writeText(payload); err != nil {
				return err
			}
		case 7:
			return errors.New("gateway: reconnect requested")
		case 9:
			b.mu.Lock()
			b.sessionID = ""
			b.connected = false
			b.mu.Unlock()
			return errors.New("gateway: invalid session")
		}
	}
}

func wsReadJSON(w *wsConn, br *bufio.Reader) (gwFrame, error) {
	var fr gwFrame
	op, data, err := w.readMessage(br)
	if err != nil {
		return fr, err
	}
	if op != 1 {
		return fr, fmt.Errorf("gateway: unexpected opcode %d", op)
	}
	return fr, json.Unmarshal(data, &fr)
}

func (b *discordBot) handleInteraction(d json.RawMessage) {
	var it struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		Type  int    `json:"type"`
		Data  struct {
			CustomID string `json:"custom_id"`
		} `json:"data"`
		Member struct {
			User struct {
				ID       string `json:"id"`
				Username string `json:"username"`
			} `json:"user"`
		} `json:"member"`
		User struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"user"`
	}
	if err := json.Unmarshal(d, &it); err != nil {
		log.Printf("dash: interaction decode: %v", err)
		return
	}
	if it.Type != 3 { // MESSAGE_COMPONENT
		return
	}
	who := it.Member.User.Username
	whoID := it.Member.User.ID
	if who == "" {
		who = it.User.Username
		whoID = it.User.ID
	}

	parts := strings.Split(it.Data.CustomID, ":")
	var reply string
	if len(parts) == 3 && parts[0] == "dashlogin" {
		loginID := parts[2]
		approved := parts[1] == "approve"
		if len(b.allowed) > 0 && !b.allowed[whoID] {
			reply = "⚠️ " + who + " is not allowed to approve dashboard logins"
			approved = false
			if b.onDecision != nil {
				// still tell auth? no: ignore the click entirely
			}
		} else if b.onDecision != nil {
			b.onDecision(loginID, approved, who)
			if approved {
				reply = "✅ Login approved by " + who
			} else {
				reply = "⛔ Login denied by " + who
			}
		} else {
			reply = "⚠️ dashboard not ready"
		}
	} else {
		reply = "⚠️ unknown action"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	body := map[string]any{"type": 7, "data": map[string]any{"content": reply, "components": []any{}}}
	if _, err := b.api(ctx, http.MethodPost, "/interactions/"+it.ID+"/"+it.Token+"/callback", body); err != nil {
		log.Printf("dash: interaction reply: %v", err)
	}
}

// ---------------------------------------------------------------- ws client

type wsConn struct {
	c  net.Conn
	mu sync.Mutex
}

func wsDial(ctx context.Context, rawURL string) (net.Conn, *bufio.Reader, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	if u.Scheme != "wss" {
		return nil, nil, fmt.Errorf("ws: only wss supported, got %q", u.Scheme)
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}
	d := &net.Dialer{Timeout: 15 * time.Second}
	conn, err := tls.DialWithDialer(d, "tcp", host, &tls.Config{
		ServerName: u.Hostname(), MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		return nil, nil, err
	}
	key := make([]byte, 16)
	rand.Read(key)
	path := u.RequestURI()
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\nUser-Agent: switchboard-dash/1.0\r\n\r\n",
		path, u.Host, base64.StdEncoding.EncodeToString(key))
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if !strings.Contains(line, "101") {
		conn.Close()
		return nil, nil, fmt.Errorf("ws: handshake denied: %s", strings.TrimSpace(line))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, nil, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	conn.SetDeadline(time.Time{})
	// Only watch a cancellable context: Background().Done() is nil, and waiting
	// on it would leak a goroutine per reconnect.
	if done := ctx.Done(); done != nil {
		go func() {
			<-done
			conn.Close()
		}()
	}
	return conn, br, nil
}

func wsReadFrame(br *bufio.Reader) (fin bool, op byte, payload []byte, err error) {
	h := make([]byte, 2)
	if _, err = io.ReadFull(br, h); err != nil {
		return
	}
	fin = h[0]&0x80 != 0
	op = h[0] & 0x0f
	masked := h[1]&0x80 != 0
	n := int64(h[1] & 0x7f)
	switch n {
	case 126:
		b := make([]byte, 2)
		if _, err = io.ReadFull(br, b); err != nil {
			return
		}
		n = int64(binary.BigEndian.Uint16(b))
	case 127:
		b := make([]byte, 8)
		if _, err = io.ReadFull(br, b); err != nil {
			return
		}
		n = int64(binary.BigEndian.Uint64(b))
	}
	if n > 8<<20 {
		err = fmt.Errorf("ws: frame too large (%d)", n)
		return
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(br, payload); err != nil {
		return
	}
	if masked {
		var m [4]byte
		if _, err = io.ReadFull(br, m[:]); err != nil {
			return
		}
		for i := range payload {
			payload[i] ^= m[i%4]
		}
	}
	return
}

func (w *wsConn) writeFrame(op byte, payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var hdr []byte
	first := byte(0x80 | op)
	switch {
	case len(payload) < 126:
		hdr = []byte{first, 0x80 | byte(len(payload))}
	case len(payload) <= 0xFFFF:
		hdr = []byte{first, 0x80 | 126, byte(len(payload) >> 8), byte(len(payload))}
	default:
		hdr = make([]byte, 10)
		hdr[0] = first
		hdr[1] = 0x80 | 127
		binary.BigEndian.PutUint64(hdr[2:], uint64(len(payload)))
	}
	var mask [4]byte
	rand.Read(mask[:])
	buf := make([]byte, 0, len(hdr)+4+len(payload))
	buf = append(buf, hdr...)
	buf = append(buf, mask[:]...)
	for i, b := range payload {
		buf = append(buf, b^mask[i%4])
	}
	w.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err := w.c.Write(buf)
	w.c.SetWriteDeadline(time.Time{})
	return err
}

func (w *wsConn) writeText(payload []byte) error { return w.writeFrame(1, payload) }

func (w *wsConn) readMessage(br *bufio.Reader) (op int, data []byte, err error) {
	var acc []byte
	for {
		fin, fop, payload, rerr := wsReadFrame(br)
		if rerr != nil {
			return 0, nil, rerr
		}
		switch fop {
		case 8: // close
			w.writeFrame(8, nil)
			return 0, nil, io.EOF
		case 9: // ping
			w.writeFrame(10, payload)
			continue
		case 10: // pong
			continue
		case 1, 2:
			acc = payload
			if fin {
				return int(fop), acc, nil
			}
		case 0: // continuation
			acc = append(acc, payload...)
			if fin {
				return 1, acc, nil
			}
		}
	}
}

func (w *wsConn) Close() error { return w.c.Close() }
