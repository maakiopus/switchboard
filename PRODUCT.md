# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

One operator (the owner of the deployment) managing a self-hosted LLM proxy on
a single Alpine host (optionally behind a separate TLS edge host). Daily, short sessions: check that upstreams and the
model index are healthy, hand out or revoke client tokens, fix an Artificial
Analysis alias, spot-check rankings, confirm which browsers are trusted. Rarely
longer configuration work after something breaks. Single user, remote over TLS,
usually from a laptop browser.

## Product Purpose

The dashboard is the control surface for `switchboard`, a single Go binary that
merges several local model gateways (tuxevil-rotator, zen-proxy, ofm) into one OpenAI-compatible endpoint. The dashboard makes the running
state legible and the day-to-day operations (tokens, provider visibility/order,
AA rankings and aliases, trusted devices) doable without SSH, curl, or editing
env files. Success: the operator can answer "is it healthy, what changed, who has
a key" in one screen and finish routine changes in a few clicks.

## Positioning

The proxy already owns the truth (catalog, upstream health, request counters,
rankings, trusted devices). The dashboard is not a generic admin template: it is
the only place where the merged model index, the per-token traffic and the
Artificial Analysis scores are visible together. Its mechanism is that the
catalog it displays and the catalog it secures are the same live snapshot.

## Operating Context

- Runs in a container (`switchboard`) behind nginx under `/llm/dash/` on your
  own TLS edge (any host/path prefix works; the page derives its mount)
  (everything the proxy serves sits under `/llm`; `/llm` opens the dashboard).
- Authentication: password → Discord approval (bot buttons in a private channel)
  → remembered browser via fingerprint. Remote, TLS, no VPN needed.
- State lives in `/app/data/state.json`; the same volume holds the AA dataset.
- The operator reaches dashboards on this host both publicly (this one) and over
  ZeroTier (provider dashboards); this one is the public surface.
- Frequently used alongside a terminal (SSH) and the Discord channel where the
  bot logs audit events.

## Capabilities and Constraints

Confirmed: overview of proxy/traffic/cache/bot state; heuristic routing view
(failover policy, candidate health/cooldowns, duplicate providers, recent
failovers); API token create, expire
(presets and per-token edit), revoke, delete, with requests/last-used/last-IP;
provider hide/show and reorder; AA alias add/remove with matched/unmatched
candidates; rankings boards per Artificial Analysis index; remembered device
revocation; audit event log mirrored to Discord; catalog and AA refresh.
Constraints: single binary embeds the page (no build step, no external assets,
strict CSP with inline style/script only); vanilla JS (ObsidianUI shell/status/
dialog patterns ported, not the React components); all endpoints are JSON
under `<mount>/api/` (`/llm/dash/api/` behind nginx, `/dash/api/` direct); the
login flow (password + Discord approval + fingerprint)
must not change; data is live production state, so the UI must never imply
changes it did not make.

## Brand Commitments

Name: `Switchboard` (binary/service name remains `switchboard` for deployment
continuity). Voice: terse, factual, no marketing. The dashboard is an
operator tool, not a product page. Login screen keeps the Discord-approval
concept and the Switchboard mark.

## Evidence on Hand

Live data from the deployment: 3 upstreams (ofm, tuxevil-rotator, zen-proxy),
merged index in the dozens of models (served count fluctuates with probe
auto-hides and upstream catalogues), AA-matched subset on the free tier,
trusted devices, audit events. No marketing assets, no customer
logos, no screenshots to preserve.

## Product Principles

- State first: the screen answers "healthy or not, and what changed" before it
  offers any action.
- The data is the design: real numbers, real timestamps, real risk states, no
  decorative filler where a value belongs.
- Ops are reversible and explicit: destructive actions name their consequence.
- Speed is a feature: instant paint, no spinners for local reads, no animation
  that delays reading.
- Quiet unix-tool confidence: precise, dense where it earns it, never loud.

## Accessibility & Inclusion

Keyboard reachable controls, visible focus, OS-level contrast, no motion that
cannot be disabled. Charts and states must read without colour alone.
