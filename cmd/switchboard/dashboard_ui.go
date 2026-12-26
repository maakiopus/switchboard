package main

// dashPageHTML is the management dashboard single page. Served at /dash.
// The world is a printed instrument catalog: a binder spine carries navigation,
// the paper carries ruled entries, catalog numbers, spec columns and state
// marks. No external resources; inline CSS and JS only (strict CSP).
const dashPageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark">
<meta name="theme-color" content="#161616">
<title>Switchboard — dashboard</title>
<link rel="icon" type="image/svg+xml" href="favicon.svg">
<link rel="apple-touch-icon" href="apple-touch-icon.png">
<style>
:root{
  /* ObsidianUI dashboard-shell dark palette, ported to vanilla CSS variables. */
  --bg:#161616; --surface:#1e1e1e; --fill:#2a2a2a; --fill-hover:#333333;
  --border:#232323; --border-strong:#393939;
  --fg:#f9fbff; --text-2:#c9ced6; --muted:#9a9a9a; --subtle:#8b8b8b;
  --accent:#2563eb; --accent-hover:#3b82f6; --link:#7aa7ff;
  --green:#22c55e; --amber:#fbbf24; --red:#f97373; --red-solid:#dc2626; --red-solid-hover:#c81e1e;
  --ring:#9a9a9a; --sel:rgba(255,255,255,.055); --hover:rgba(255,255,255,.045);
  --sans:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif;
  --mono:ui-monospace,SFMono-Regular,Menlo,Consolas,"Liberation Mono",monospace;
  --row:34px; --gap:22px; --sbw:212px;
  --shadow-control:0 0 0 1px rgba(0,0,0,.4), inset 0 1px 0 rgba(255,255,255,.1), inset 0 0 0 1px rgba(255,255,255,.06);
  --shadow-pop:0 0 0 1px rgba(0,0,0,.5), inset 0 1px 0 rgba(255,255,255,.15), inset 0 0 0 1px rgba(255,255,255,.06), 0 16px 36px -8px rgba(0,0,0,.6);
}
*{box-sizing:border-box}
[hidden]{display:none!important}
html,body{margin:0;padding:0}
body{
  background:var(--bg); color:var(--fg); font-family:var(--sans);
  font-size:13px; line-height:1.45; -webkit-font-smoothing:antialiased;
  font-variant-numeric:tabular-nums;
}
::selection{background:rgba(37,99,235,.4)}
html{caret-color:var(--fg); scrollbar-color:var(--border-strong) transparent; scrollbar-width:thin}
::-webkit-scrollbar{width:10px; height:10px}
::-webkit-scrollbar-track{background:transparent}
::-webkit-scrollbar-thumb{background:var(--border-strong); border:2px solid var(--bg); border-radius:6px}
::-webkit-scrollbar-thumb:hover{background:var(--muted)}
:focus-visible{outline:2px solid var(--ring); outline-offset:2px; border-radius:4px}
a{color:var(--link); text-underline-offset:2px}
h1,h2,h3,p,ul,ol,dl{margin:0}
button{font:inherit; color:inherit}
input,select,textarea{font:inherit; color:inherit}
.mono{font-family:var(--mono); font-size:12px; letter-spacing:0}
.num{font-variant-numeric:tabular-nums}
.muted{color:var(--muted)}
.small{font-size:11.5px}
.sr-only{position:absolute!important;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0 0 0 0);white-space:nowrap;border:0}
.hide{display:none!important}

/* ————— login ————— */
.login{min-height:100vh; display:grid; place-items:center; padding:32px 20px; background:var(--bg)}
.login-card{width:100%; max-width:420px; background:var(--surface); border:1px solid var(--border-strong); border-radius:12px; box-shadow:var(--shadow-pop)}
.login-head{display:flex; align-items:center; justify-content:space-between; padding:14px 18px; border-bottom:1px solid var(--border)}
.brand{display:flex; align-items:center; gap:9px; font-weight:650; letter-spacing:-.01em}
.brand img{display:block; width:26px; height:26px; border-radius:5px}
.spine .brand img{width:30px; height:30px; border-radius:6px}
.login-head .tag{font-family:var(--mono); font-size:10.5px; color:var(--subtle); letter-spacing:.08em}
.login-body{padding:26px 24px 22px}
.login-body h1{font-size:19px; font-weight:650; letter-spacing:-.015em; margin-bottom:18px}
.field{display:flex; flex-direction:column; gap:6px; margin-bottom:14px}
.field label{font-size:11px; text-transform:uppercase; letter-spacing:.09em; color:var(--muted); font-weight:600}
.inp{width:100%; height:34px; padding:0 10px; background:var(--surface); border:1px solid var(--border-strong); border-radius:6px; box-shadow:var(--shadow-control)}
.inp:focus{outline:none; border-color:var(--ring); box-shadow:0 0 0 2px rgba(154,154,154,.3)}
select.inp{height:34px; padding-right:6px}
textarea.inp{height:auto; padding:8px 10px; font-family:var(--mono); font-size:12px}
.row-between{display:flex; align-items:center; justify-content:space-between; gap:10px}
.form-error{border:1px solid rgba(249,115,115,.45); color:#f3a1a1; background:rgba(220,38,38,.12); border-radius:8px; padding:8px 10px; font-size:12px; margin-bottom:12px}
.btn{display:inline-flex; align-items:center; justify-content:center; gap:7px; height:32px; padding:0 12px; border:1px solid var(--border-strong); background:var(--surface); color:var(--fg); cursor:pointer; font-size:12.5px; font-weight:500; border-radius:6px; box-shadow:var(--shadow-control); white-space:nowrap}
.btn:hover{background:var(--fill)}
.btn:active{transform:translateY(1px)}
.btn[disabled]{opacity:.45; cursor:not-allowed; transform:none}
.btn.primary{background:var(--accent); border-color:transparent; color:#f9fbff; box-shadow:0 2px 4px rgba(0,0,0,.24), 0 0 0 1px #1d4ed8, inset 0 1px 0 rgba(255,255,255,.2)}
.btn.primary:hover{background:var(--accent-hover)}
.btn.danger{border-color:rgba(249,115,115,.45); color:var(--red); background:transparent; box-shadow:none}
.btn.danger:hover{background:rgba(220,38,38,.12)}
.btn.danger-solid{background:var(--red-solid); border-color:transparent; color:#fff; box-shadow:0 1px 2px rgba(0,0,0,.16), inset 0 1px 0 rgba(255,255,255,.16), inset 0 0 0 1px rgba(0,0,0,.08)}
.btn.danger-solid:hover{background:var(--red-solid-hover)}
.btn.ghost{border-color:transparent; color:var(--text-2); background:transparent; box-shadow:none}
.btn.ghost:hover{background:var(--fill); color:var(--fg)}
.btn.sm{height:28px; padding:0 9px; font-size:12px}
.btn.block{width:100%}
.pw-row{display:flex; gap:8px}
.pw-row .inp{flex:1}
.pw-row .btn{height:34px}
.approve{border-top:1px solid var(--border); margin-top:4px; padding-top:14px}
.approve-line{display:flex; align-items:center; gap:10px; padding:9px 0; border-bottom:1px solid var(--border); font-size:12.5px}
.approve-line:last-of-type{border-bottom:0}
.approve-line dt{width:84px; flex:none; color:var(--muted); font-size:11px; text-transform:uppercase; letter-spacing:.08em}
.approve-line dd{margin:0; min-width:0; overflow-wrap:anywhere}
.countdown{font-family:var(--mono); font-size:12px; color:var(--muted)}
.waiting{display:flex; align-items:center; gap:9px; margin:14px 0 4px; font-size:12.5px; color:var(--text-2)}
.pulse{width:8px; height:8px; border-radius:50%; background:var(--accent-hover); animation:pulse 1.4s ease-in-out infinite}
@keyframes pulse{0%,100%{opacity:.25}50%{opacity:1}}
@media (prefers-reduced-motion: reduce){.pulse{animation:none; opacity:.8}}

/* ————— shell (Dashboard Shell port: sidebar + header + scrolling content) ————— */
.app{min-height:100vh; display:grid; grid-template-columns:var(--sbw) minmax(0,1fr)}
.spine{background:var(--bg); color:var(--fg); display:flex; flex-direction:column; border-right:1px solid var(--border);
  position:sticky; top:0; height:100vh; overflow:hidden}
.spine .nav{flex:1; min-height:0; overflow-y:auto; overscroll-behavior:contain}
.spine-top{padding:16px 16px 14px; border-bottom:1px solid var(--border)}
.spine .brand{font-size:14px}
.spine-meta{margin-top:6px; font-family:var(--mono); font-size:10px; letter-spacing:.06em; color:var(--subtle); text-transform:uppercase}
.sb-resize{position:absolute; top:0; right:-4px; width:8px; height:100%; cursor:col-resize; z-index:5; touch-action:none}
.sb-resize:after{content:""; position:absolute; top:0; bottom:0; right:3px; width:1px; background:transparent; transition:background .15s ease}
.sb-resize:hover:after,.sb-resize:focus-visible:after{background:var(--border-strong)}
.sb-resize:focus-visible{outline:none}
.sb-resize:focus-visible:after{background:var(--ring); width:2px}
.nav{padding:10px 8px; overflow-y:auto; flex:1}
.nav a{display:flex; align-items:center; gap:10px; height:32px; padding:0 10px; margin:1px 0; color:var(--muted); text-decoration:none; font-size:13px; border-radius:6px}
.nav a:hover{color:var(--fg); background:var(--hover)}
.nav a.on{color:var(--fg); background:var(--fill); font-weight:600}
.nav .ico{width:15px; height:15px; opacity:.85; flex:none}
.spine-foot{border-top:1px solid var(--border); padding:12px 14px 14px; display:flex; flex-direction:column; gap:10px}
.spine-foot .who{font-size:11px; color:var(--subtle); overflow:hidden; text-overflow:ellipsis; white-space:nowrap}
.spine-foot .btn{width:100%}
.main{min-width:0; display:flex; flex-direction:column}
.topbar{display:flex; align-items:flex-end; justify-content:space-between; gap:16px; padding:16px 30px 12px; border-bottom:1px solid var(--border)}
.topbar h1{font-size:20px; font-weight:650; letter-spacing:-.02em; line-height:1.15}
.topbar .sub{margin-top:3px; font-size:11.5px; color:var(--muted)}
.topbar-actions{display:flex; align-items:center; gap:8px}
.status-pill{display:inline-flex; align-items:center; gap:6px; height:26px; padding:0 9px; border:1px solid var(--border-strong); border-radius:6px; background:var(--fill); font-size:12px; color:var(--text-2); white-space:nowrap}
.status-pill .dot{width:8px; height:8px; border-radius:50%; background:var(--subtle); flex:none}
.status-pill.ok .dot{background:var(--green)}
.status-pill.warn .dot{background:var(--amber)}
.status-pill.bad .dot{background:var(--red)}
.live{display:flex; align-items:center; gap:7px; font-family:var(--mono); font-size:11px; color:var(--muted); margin-right:4px}
.content{padding:20px 30px 60px; max-width:1320px; min-width:0}
.view{display:flex; flex-direction:column; gap:var(--gap); min-width:0; animation:enter .18s cubic-bezier(.2,.7,.2,1) both}
@keyframes enter{from{opacity:0; transform:translateY(4px)}to{opacity:1; transform:none}}
@media (prefers-reduced-motion: reduce){.view{animation:none}}
section.panel{border-top:1px solid var(--border); padding-top:12px; min-width:0}
.panel-head{display:flex; align-items:baseline; justify-content:space-between; gap:14px; margin-bottom:8px}
.panel-head h2{font-size:13px; font-weight:650; letter-spacing:.02em}
.panel-head .tools{display:flex; align-items:center; gap:8px}
.note{display:flex; align-items:baseline; gap:9px; border:1px solid var(--border-strong); border-radius:8px; padding:7px 10px; font-size:12px; color:var(--text-2); background:var(--surface)}
.note .mark{flex:none; transform:translateY(1px)}
.note.info{background:rgba(37,99,235,.14)}
.note.warn{background:rgba(251,191,36,.1)}
.note.bad{background:rgba(220,38,38,.12); color:#f3a1a1; border-color:rgba(249,115,115,.45)}
.empty{padding:16px 0; color:var(--muted); font-size:12px}
.loading{padding:28px 0; display:flex; align-items:center; gap:9px; color:var(--muted); font-size:12px}

/* ————— tables: bordered surface containers, ruled rows ————— */
.tbl-wrap{overflow-x:auto; max-width:100%; border:1px solid var(--border); border-radius:10px; background:var(--surface)}
.ellip{display:block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; min-width:0}
table.tbl{width:100%; border-collapse:collapse; font-size:12.5px}
table.tbl caption{text-align:left; font-size:11px; text-transform:uppercase; letter-spacing:.09em; color:var(--muted); padding:0 0 6px}
.tbl th{text-align:left; font-size:10.5px; text-transform:uppercase; letter-spacing:.09em; color:var(--subtle); font-weight:650; padding:8px 12px 8px 12px; border-bottom:1px solid var(--border-strong); white-space:nowrap}
.tbl td{padding:8px 12px; border-bottom:1px solid var(--border); vertical-align:top}
.tbl tr:last-child td{border-bottom:0}
.tbl tbody tr:hover td{background:var(--hover)}
.tbl th.r,.tbl td.r{text-align:right}
.tbl td.entry{white-space:nowrap}
.catno{font-family:var(--mono); font-size:11.5px; color:var(--subtle)}
.cell-main{display:flex; flex-direction:column; gap:1px; min-width:0}
.cell-main .name{font-weight:600}
.cell-main .sub{color:var(--muted); font-size:11px; overflow-wrap:anywhere}
.actions-cell{white-space:nowrap}
.row-actions{display:flex; gap:6px; justify-content:flex-end}

/* state marks: dot + word, never colour alone */
.mark{display:inline-flex; align-items:center; gap:7px; font-size:11.5px; color:var(--text-2); white-space:nowrap}
.mark .box{width:8px; height:8px; flex:none; border-radius:50%; border:1px solid var(--subtle); background:transparent}
.mark.ok .box{background:var(--green); border-color:var(--green)}
.mark.warn .box{background:var(--amber); border-color:var(--amber)}
.mark.bad .box{background:var(--red); border-color:var(--red)}
.mark.idle .box{border-color:var(--subtle); background:transparent}
.mark.ok{color:var(--green)}
.mark.warn{color:var(--amber)}
.mark.bad{color:var(--red)}
.mark.idle{color:var(--muted)}

/* spec list: key/value pairs */
dl.spec{display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:0 28px; margin:0}
@media (max-width:1100px){dl.spec{grid-template-columns:repeat(2,minmax(0,1fr))}}
dl.spec div{display:flex; justify-content:space-between; gap:14px; padding:7px 0; border-bottom:1px solid var(--border); min-width:0}
dl.spec div:last-child{border-bottom:0}
dl.spec dt{color:var(--muted); font-size:11.5px; text-transform:uppercase; letter-spacing:.07em}
dl.spec dd{margin:0; font-weight:600; font-size:12.5px; text-align:right; overflow-wrap:anywhere}
dl.spec dd.mono{font-weight:400}

/* provider order buttons + switches */
.icon-btn{width:26px; height:26px; display:inline-flex; align-items:center; justify-content:center; border:1px solid var(--border-strong); border-radius:6px; background:var(--surface); cursor:pointer; padding:0; box-shadow:var(--shadow-control)}
.icon-btn:hover{border-color:var(--ring); background:var(--fill)}
.icon-btn:disabled{opacity:.35; cursor:not-allowed}
.switch{display:inline-flex; align-items:center; gap:8px; cursor:pointer; font-size:11.5px; color:var(--text-2)}
.switch input{position:absolute; opacity:0; width:0; height:0}
.switch .track{width:32px; height:18px; border-radius:999px; border:1px solid var(--border-strong); background:var(--fill); position:relative; transition:background .15s ease,border-color .15s ease; flex:none}
.switch .track:after{content:""; position:absolute; top:2px; left:2px; width:12px; height:12px; border-radius:50%; background:var(--muted); transition:transform .15s ease, background .15s ease}
.switch input:checked + .track{background:var(--accent); border-color:var(--accent)}
.switch input:checked + .track:after{transform:translateX(14px); background:#fff}
.switch input:focus-visible + .track{outline:2px solid var(--ring); outline-offset:2px}
.switch input:disabled + .track{opacity:.45}

/* toolbar */
.toolbar{display:flex; align-items:center; gap:14px; flex-wrap:wrap; margin-bottom:10px}
.toolbar-field{display:inline-flex; align-items:center; gap:7px; font-size:11px; text-transform:uppercase; letter-spacing:.08em; color:var(--muted)}
.toolbar-field select{height:28px; border:1px solid var(--border-strong); border-radius:6px; background:var(--surface)}
.badge-num{font-family:var(--mono); font-size:11px; color:var(--muted); white-space:nowrap}
.meta-strip{display:flex; gap:16px; flex-wrap:wrap; font-size:11.5px; color:var(--muted); padding-bottom:8px}

/* unmatched list */
.ledger{display:flex; flex-direction:column}
.ledger-row{display:grid; grid-template-columns:auto minmax(0,1fr) auto; align-items:center; gap:12px; padding:7px 0; border-bottom:1px solid var(--border); font-size:12.5px}
.ledger-row:last-child{border-bottom:0}
.ledger-row .id{font-family:var(--mono); font-size:12px}

/* events */
.events{display:flex; flex-direction:column}
.event{display:grid; grid-template-columns:86px 92px 1fr; gap:12px; align-items:baseline; padding:7px 0; border-bottom:1px solid var(--border); font-size:12.5px}
.event:last-child{border-bottom:0}
.event time{font-family:var(--mono); font-size:11px; color:var(--muted)}
.event .kind{font-size:10.5px; text-transform:uppercase; letter-spacing:.08em; color:var(--text-2)}
.event .kind.bad{color:var(--red)} .event .kind.warn{color:var(--amber)} .event .kind.ok{color:var(--green)}
.event .msg{overflow-wrap:anywhere}

/* modal: centred surface card, blurred scrim (confirm-dialog pattern) */
.modal-veil{position:fixed; inset:0; background:rgba(0,0,0,.5); backdrop-filter:blur(2px); display:flex; align-items:flex-start; justify-content:center; padding:9vh 16px; z-index:40}
.modal{width:100%; max-width:480px; background:var(--surface); border:1px solid var(--border-strong); border-radius:12px; box-shadow:var(--shadow-pop)}
.modal-head{display:flex; align-items:center; justify-content:space-between; padding:12px 16px; border-bottom:1px solid var(--border)}
.modal-head h2{font-size:13px; font-weight:650; letter-spacing:.02em}
.close{border:0; background:transparent; color:var(--muted); cursor:pointer; padding:2px; line-height:0}
.close:hover{color:var(--fg)}
.modal-body{padding:16px}
.modal-foot{display:flex; justify-content:flex-end; gap:8px; padding:12px 16px; border-top:1px solid var(--border)}
.stack{display:flex; flex-direction:column; gap:12px}
.secret{display:block; width:100%; padding:10px; border:1px solid var(--border-strong); border-radius:8px; background:var(--fill); font-family:var(--mono); font-size:12px; overflow-wrap:anywhere; user-select:all}

/* toasts */
.toasts{position:fixed; right:18px; bottom:18px; display:flex; flex-direction:column; gap:8px; z-index:60}
.toast{border:1px solid var(--border-strong); border-radius:8px; background:var(--surface); color:var(--fg); padding:8px 12px; font-size:12px; box-shadow:var(--shadow-pop); display:flex; gap:9px; align-items:center; max-width:min(420px,80vw)}
.toast.err{border-color:rgba(249,115,115,.5); color:#f3a1a1}

/* boot */
.boot{min-height:100vh; display:grid; place-items:center; color:var(--muted); font-size:12px; background:var(--bg)}
.boot .waiting{justify-content:center}

/* responsive: drawer sidebar under 900px (shell container behaviour) */
.menu-btn{display:none}
@media (max-width:900px){
  .app{grid-template-columns:1fr}
  .spine{position:fixed; inset:0 auto 0 0; width:230px; z-index:50; transform:translateX(-100%); transition:transform .18s cubic-bezier(.2,.7,.2,1)}
  .spine.open{transform:none}
  .sb-resize{display:none}
  .backdrop{position:fixed; inset:0; background:rgba(0,0,0,.55); z-index:45}
  .menu-btn{display:inline-flex}
  .topbar{padding:14px 18px 10px; flex-wrap:wrap}
  .content{padding:16px 18px 48px}
  .event{grid-template-columns:1fr; gap:2px}
  dl.spec{grid-template-columns:1fr}
}
@media (prefers-reduced-motion: reduce){*{transition:none!important; animation:none!important}}
@media (max-width:700px){.hide-sm{display:none}}

/* models: one ruled table per provider, fixed grid */
table.tbl.model-tbl{table-layout:fixed}
table.tbl.model-tbl th,table.tbl.model-tbl td{overflow:hidden}
table.tbl.model-tbl th:nth-child(1),table.tbl.model-tbl td:nth-child(1){width:46px}
table.tbl.model-tbl th:nth-child(2),table.tbl.model-tbl td:nth-child(2){width:26%}
table.tbl.model-tbl th:nth-child(3),table.tbl.model-tbl td:nth-child(3){width:21%}
table.tbl.model-tbl th:nth-child(4),table.tbl.model-tbl td:nth-child(4){width:19%}
table.tbl.model-tbl th:nth-child(5),table.tbl.model-tbl td:nth-child(5){width:11%}
table.tbl.model-tbl th:nth-child(6),table.tbl.model-tbl td:nth-child(6){width:58px}
table.tbl.model-tbl th:nth-child(7),table.tbl.model-tbl td:nth-child(7){width:148px}

.model-filter,.rt-filter{width:230px}
.model-id{overflow-wrap:anywhere}
.model-src{color:var(--muted); font-size:11px}
.model-addr{color:var(--muted); font-size:11px; font-family:var(--mono)}
.model-head{display:flex; align-items:baseline; gap:10px}
.model-head .catno{flex:none}
.model-head .model-id{flex:1; min-width:0; font-size:12px}
.model-head .mark{flex:none}
.model-actions{display:flex; align-items:center; justify-content:space-between; gap:10px; margin-top:7px}
table.tbl.route-tbl{table-layout:fixed; min-width:640px}
table.tbl.route-tbl th:nth-child(1){width:96px}
table.tbl.route-tbl th:nth-child(2){width:48px}
table.tbl.route-tbl th:nth-child(3){width:20%}
table.tbl.route-tbl th:nth-child(4){width:150px}
table.tbl.route-tbl th:nth-child(5){width:120px}
table.tbl.route-tbl th:nth-child(6){width:auto}
.route-detail td{overflow:visible; background:var(--bg); padding:10px 12px}
.route-models-btn{white-space:nowrap}
.route-models-btn .chev{display:inline-block; transition:transform .15s ease}
.route-models-btn[aria-expanded="true"] .chev{transform:rotate(180deg)}
.route-add-inline{display:inline-flex; gap:6px; align-items:center; flex-wrap:wrap}
.route-add-inline select{min-width:180px; max-width:230px}
.route-add-inline .route-score{width:76px}
/* shared fixed grids: routing candidates, AA boards, overview providers.
   min-width keeps the page free of sideways scroll on phones — the table
   scrolls inside its own bordered container instead. */
table.tbl.cand-tbl{table-layout:fixed; min-width:680px}
table.tbl.cand-tbl th:nth-child(1),table.tbl.cand-tbl td:nth-child(1){width:24%}
table.tbl.cand-tbl th:nth-child(2),table.tbl.cand-tbl td:nth-child(2){width:14%}
table.tbl.cand-tbl th:nth-child(3),table.tbl.cand-tbl td:nth-child(3){width:7%}
table.tbl.cand-tbl th:nth-child(4),table.tbl.cand-tbl td:nth-child(4){width:13%}
table.tbl.cand-tbl th:nth-child(5),table.tbl.cand-tbl td:nth-child(5){width:8%}
table.tbl.cand-tbl th:nth-child(6),table.tbl.cand-tbl td:nth-child(6){width:10%}
table.tbl.cand-tbl th:nth-child(7),table.tbl.cand-tbl td:nth-child(7){width:8%}
table.tbl.cand-tbl th:nth-child(8),table.tbl.cand-tbl td:nth-child(8){width:auto}
table.tbl.cand-tbl th,table.tbl.cand-tbl td{overflow:hidden}
table.tbl.board-tbl{table-layout:fixed; min-width:560px}
table.tbl.board-tbl th:nth-child(1),table.tbl.board-tbl td:nth-child(1){width:56px}
table.tbl.board-tbl th:nth-child(2),table.tbl.board-tbl td:nth-child(2){width:36%}
table.tbl.board-tbl th:nth-child(3),table.tbl.board-tbl td:nth-child(3){width:90px}
table.tbl.board-tbl th:nth-child(4),table.tbl.board-tbl td:nth-child(4){width:170px}
table.tbl.board-tbl th:nth-child(5),table.tbl.board-tbl td:nth-child(5){width:auto}
table.tbl.board-tbl th,table.tbl.board-tbl td{overflow:hidden}
table.tbl.ov-tbl{table-layout:fixed; min-width:480px}
table.tbl.ov-tbl th:nth-child(1),table.tbl.ov-tbl td:nth-child(1){width:48px}
table.tbl.ov-tbl th:nth-child(2),table.tbl.ov-tbl td:nth-child(2){width:auto}
table.tbl.ov-tbl th:nth-child(3),table.tbl.ov-tbl td:nth-child(3){width:150px}
table.tbl.ov-tbl th:nth-child(4),table.tbl.ov-tbl td:nth-child(4){width:90px}
table.tbl.ov-tbl th,table.tbl.ov-tbl td{overflow:hidden}
.cand-why{overflow-wrap:anywhere}
.cand-err{display:block; margin-top:2px}
table.tbl.route-tbl th,table.tbl.route-tbl td{overflow:hidden}
.route-tbl td{padding:6px 12px}
.route-score{width:104px; height:30px; padding:0 8px}
.route-target{display:block; max-width:100%; overflow:hidden; text-overflow:ellipsis; white-space:nowrap}
@media (max-width:700px){.route-score{width:96px}}
.health-cell{display:inline-flex; align-items:baseline; gap:6px; white-space:nowrap}
.health-cell[data-tip]{cursor:help}
.tip{position:fixed; z-index:80; max-width:330px; white-space:normal; text-align:left;
  background:var(--fill); color:var(--fg); font-size:11px; line-height:1.4; letter-spacing:0;
  padding:7px 9px; border:1px solid var(--border-strong); border-radius:8px; box-shadow:var(--shadow-pop);
  pointer-events:none}
.inp[readonly]{background:var(--fill); color:var(--text-2)}
@media (max-width:700px){
  .panel-head.tools-wrap{flex-wrap:wrap; gap:8px}
  .panel-head.tools-wrap .tools{flex-wrap:wrap; width:100%}
  .model-filter,.rt-filter{width:100%; flex:1 1 100%}
  .entry{border-bottom:1px solid var(--border); padding:9px 0}
  .entry:last-child{border-bottom:0}
  .entry-head{display:flex; align-items:center; gap:10px; flex-wrap:wrap}
  .entry-head .catno{flex:none}
  .entry-head .name{font-weight:600; font-size:13px}
  .entry-head .grow{flex:1}
  .entry-sub{font-family:var(--mono); font-size:11px; color:var(--muted); margin-top:2px; overflow-wrap:anywhere}
  .entry-facts{display:grid; grid-template-columns:1fr 1fr; gap:0 14px; margin:7px 0 0}
  .entry-facts div{display:flex; justify-content:space-between; gap:10px; padding:3px 0; border-bottom:1px solid var(--border); min-width:0}
  .entry-facts dt{color:var(--muted); font-size:10.5px; text-transform:uppercase; letter-spacing:.07em}
  .entry-facts dd{margin:0; font-size:12px; text-align:right; overflow-wrap:anywhere}
  .entry-actions{display:flex; gap:6px; margin-top:8px; flex-wrap:wrap}
  .panel-head{flex-wrap:wrap}
}
.spine a:focus-visible, .modal-head button:focus-visible{outline:2px solid var(--ring); outline-offset:2px}

/* live health feed */
.pf{position:fixed; top:74px; right:18px; width:326px; max-width:calc(100vw - 24px); z-index:55;
  background:var(--surface); border:1px solid var(--border-strong); border-radius:10px; box-shadow:var(--shadow-pop);
  display:flex; flex-direction:column; max-height:min(52vh,460px)}
.hf-head{display:flex; align-items:center; gap:8px; padding:7px 9px; border-bottom:1px solid var(--border);
  font-family:var(--mono); font-size:10px; letter-spacing:.1em; text-transform:uppercase; color:var(--muted)}
.hf-head b{color:var(--fg); font-weight:600; letter-spacing:.08em}
.hf-dot{width:6px; height:6px; border-radius:50%; background:var(--subtle); flex:none}
.hf-run .hf-dot{background:var(--green); animation:pfpulse 1.4s ease-in-out infinite}
@keyframes pfpulse{0%,100%{opacity:1}50%{opacity:.25}}
@media (prefers-reduced-motion:reduce){.hf-run .hf-dot{animation:none}}
.hf-count{margin-left:auto; color:var(--text-2)}
.hf-bar{height:3px; background:var(--fill); border-radius:2px; overflow:hidden}
.hf-bar i{display:block; height:100%; width:0; background:var(--accent); transition:width .25s linear}
.hf-list{list-style:none; margin:0; padding:0; overflow:auto; overscroll-behavior:contain}
.hf-row{display:grid; grid-template-columns:16px 1fr auto; gap:8px; align-items:baseline;
  padding:5px 9px; border-top:1px solid var(--border); font-size:11.5px; cursor:pointer}
.hf-row:first-child{border-top:0}
.hf-row:hover{background:var(--fill)}
.hf-row .m{font-family:var(--mono); font-size:11px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; color:var(--fg)}
.hf-row .t{font-family:var(--mono); font-size:10px; color:var(--muted); white-space:nowrap}
.hf-row .e{grid-column:2 / -1; color:#f3a1a1; font-size:10.5px; line-height:1.35; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; margin-top:-2px}
.hf-empty{padding:10px 9px; color:var(--muted); font-size:11px}
@media (max-width:520px){.pf{top:auto; bottom:12px; right:12px; left:12px; width:auto; max-height:44vh}}

/* auto routes: enabled table, paused strip, add composer */
.paused-head{margin:14px 0 6px; font-family:var(--mono); font-size:10px; letter-spacing:.12em; text-transform:uppercase; color:var(--muted)}
.paused-list{border-top:1px solid var(--border)}
.paused-row{display:flex; align-items:center; gap:10px; padding:6px 2px; border-bottom:1px solid var(--border)}
.paused-row .name{font-size:12px; color:var(--text-2)}
@media (max-width:520px){.route-add-inline select{min-width:0; width:140px}.route-add-inline .route-score{width:70px}}

/* status strips (Status Bars port): last live outcomes per candidate */
.st-strip{display:inline-flex; gap:2px; align-items:stretch; height:14px; max-width:150px; vertical-align:middle}
.st-bar{flex:0 0 3px; border-radius:1px}
.st-bar.ok{background:rgba(34,197,94,.8)}
.st-bar.bad{background:#ef4444}
.st-bar.none{background:rgba(255,255,255,.1)}

/* routing page */
.rt-policy{display:flex; gap:16px; align-items:flex-end; flex-wrap:wrap}
.rt-policy .field{margin-bottom:0; flex:1 1 150px; max-width:190px}
.rt-policy .inp{width:100%}
.rt-note{margin-top:10px}
@media (max-width:700px){.rt-policy .inp{width:100%}}
/* provider rows: one row per provider, secondary options behind the gear */
.prov-rows{display:flex; flex-direction:column; gap:10px}
.prov-row{border:1px solid var(--border-strong); border-radius:12px; background:var(--surface); box-shadow:var(--shadow-control); padding:10px 14px; display:flex; align-items:center; gap:14px; flex-wrap:wrap; min-width:0}
.prov-row.is-hidden{opacity:.62}
.prov-order{display:flex; flex-direction:column; gap:3px; flex:none}
.prov-order .icon-btn{width:26px; height:26px}
.prov-id{flex:0 1 250px; min-width:170px}
.prov-name{font-size:14px}
.prov-meta{display:flex; align-items:center; gap:7px; color:var(--muted); font-size:11.5px; flex:none; white-space:nowrap}
.prov-meta .dotsep{opacity:.5}
.prov-controls{margin-left:auto; display:flex; align-items:center; gap:14px; flex-wrap:wrap}
.prov-port{display:flex; align-items:center; gap:8px; flex-wrap:wrap}
.prov-label{width:190px; height:26px; padding:0 8px}
.prov-panel{flex-basis:100%; border-top:1px solid var(--border); padding-top:10px; display:flex; flex-direction:column; gap:8px}
.btn.prov-gear{height:30px; padding:0 8px}
.prov-gear.is-set{color:var(--accent-hover)}
@media (max-width:700px){.prov-id{flex-basis:100%}.prov-controls{margin-left:0}}

/* provider dashboard embed */
.dash-port{width:96px; height:26px; padding:0 8px; display:inline-block; vertical-align:middle}
.modal.wide{max-width:min(1120px,96vw)}
.provider-frame{width:100%; height:72vh; border:1px solid var(--border-strong); border-radius:10px; background:var(--surface)}
</style>
</head>
<body>

<div id="boot" class="boot"><div class="waiting"><span class="pulse"></span><span>Loading dashboard…</span></div></div>

<section id="login" class="login" hidden>
  <div class="login-card">
    <div class="login-head">
      <span class="brand">
        <img src="favicon.svg" alt="" aria-hidden="true">
        Switchboard
      </span>
      <span class="tag">DASHBOARD</span>
    </div>
    <div class="login-body">
      <div id="login-step-a">
        <h1>Sign in</h1>
        <form id="login-form" novalidate>
          <div class="field">
            <label for="login-password">Password</label>
            <div class="pw-row">
              <input id="login-password" class="inp" name="password" type="password" autocomplete="current-password" spellcheck="false" required>
              <button id="pw-toggle" type="button" class="btn ghost" aria-pressed="false">Show</button>
            </div>
          </div>
          <div id="login-error" class="form-error" role="alert" hidden></div>
          <button id="login-submit" type="submit" class="btn primary block">Sign in</button>
        </form>
      </div>
      <div id="login-step-b" hidden>
        <h1>Approve in Discord</h1>
        <div class="approve">
          <div class="waiting"><span class="pulse"></span><span id="login-status-text">Waiting for approval</span></div>
          <dl>
            <div class="approve-line"><dt>Channel</dt><dd id="login-channel" class="mono">—</dd></div>
            <div class="approve-line"><dt>Browser</dt><dd id="login-device">—</dd></div>
            <div class="approve-line"><dt>Expires</dt><dd id="login-countdown" class="countdown">—</dd></div>
          </dl>
        </div>
        <div id="login-error-b" class="form-error" role="alert" hidden></div>
        <button id="login-cancel" type="button" class="btn ghost block" style="margin-top:14px">Cancel</button>
      </div>
    </div>
  </div>
</section>

<div id="app" class="app" hidden>
  <div id="backdrop" class="backdrop" hidden></div>
  <aside class="spine" id="spine" aria-label="Catalog sections">
    <div class="spine-top">
      <span class="brand">
        <img src="favicon.svg" alt="" aria-hidden="true">
        Switchboard
      </span>
      <div class="spine-meta" id="spine-meta">—</div>
    </div>
    <div class="sb-resize" id="sb-resize" role="separator" aria-orientation="vertical" aria-label="Resize sidebar" tabindex="0" aria-valuemin="180" aria-valuemax="400" aria-valuenow="212"></div>
    <nav class="nav" id="nav" aria-label="Sections">
      <a href="#overview" data-route="overview"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><path d="M2 8h12M2 4h12M2 12h8"/></svg>Overview</a>
      <a href="#providers" data-route="providers"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><rect x="2" y="3" width="12" height="3"/><rect x="2" y="10" width="12" height="3"/></svg>Providers</a>
      <a href="#routing" data-route="routing"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><circle cx="3.5" cy="8" r="1.8"/><circle cx="12.5" cy="3.5" r="1.8"/><circle cx="12.5" cy="12.5" r="1.8"/><path d="M5.2 7.2l5.5-2.8M5.2 8.8l5.5 2.8"/></svg>Routing</a>
      <a href="#models" data-route="models"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><path d="M8 2l5 2.6-5 2.6-5-2.6L8 2z"/><path d="M3 8.2l5 2.6 5-2.6M3 11.2l5 2.6 5-2.6"/></svg>Models</a>
      <a href="#tokens" data-route="tokens"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><circle cx="5" cy="8" r="2.6"/><path d="M8 8h6M12 8v2"/></svg>Tokens</a>
      <a href="#aliases" data-route="aliases"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><path d="M2 4h5l2 3h5M2 12h5l2-3"/></svg>Aliases</a>
      <a href="#devices" data-route="devices"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><rect x="2" y="3" width="9" height="7"/><path d="M4 13h6M11 6h3v7h-3"/></svg>Devices</a>
      <a href="#events" data-route="events"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><path d="M3 3h10M3 8h10M3 13h6"/></svg>Events</a>
      <a href="#settings" data-route="settings"><svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><circle cx="8" cy="8" r="2.4"/><path d="M8 2v2M8 12v2M2 8h2M12 8h2"/></svg>Settings</a>
    </nav>
    <div class="spine-foot">
      <span class="who" id="who">—</span>
      <button type="button" class="btn" id="logout-btn">Log out</button>
    </div>
  </aside>

  <main class="main">
    <header class="topbar">
      <div>
        <button type="button" class="btn ghost menu-btn" id="menu-btn" aria-label="Open sections">Sections</button>
        <h1 id="page-title">Overview</h1>
        <div class="sub" id="page-sub">—</div>
      </div>
      <div class="topbar-actions">
        <span class="live"><span id="live-text">—</span></span>
        <span class="status-pill" id="page-status"><span class="dot" aria-hidden="true"></span><span id="page-status-text">—</span></span>
        <button type="button" class="btn ghost" id="refresh-btn">Refresh</button>
      </div>
    </header>
    <div class="content">
      <div id="view" class="view" aria-live="polite"></div>
    </div>
  </main>
  <section id="health-feed" class="pf" aria-label="Health sweep activity" aria-live="polite" hidden>
    <div class="hf-head">
      <span class="hf-dot" aria-hidden="true"></span>
      <b id="hf-title">Health sweep</b>
      <span class="hf-count" id="hf-count"></span>
      <button type="button" class="close" id="hf-close" aria-label="Close health activity"></button>
    </div>
    <div class="hf-bar" aria-hidden="true"><i id="hf-bar"></i></div>
    <ol class="hf-list" id="hf-rows"></ol>
    <div class="hf-empty" id="hf-empty">waiting for the next sweep…</div>
  </section>
</div>

<div id="toasts" class="toasts" aria-live="polite"></div>
<div id="tip" class="tip" role="tooltip" hidden></div>

<script>
"use strict";
/* ———————————————————————————————————————————————— helpers */
function $(sel){ return document.querySelector(sel); }
function el(tag, attrs){
  var node = document.createElement(tag);
  if (attrs) for (var k in attrs) {
    if (!Object.prototype.hasOwnProperty.call(attrs, k)) continue;
    var v = attrs[k];
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") node.className = v;
    else if (k === "text") node.textContent = String(v);
    else if (k === "onclick" || k === "onchange" || k === "oninput" || k === "onsubmit") node[k] = v;
    else if (k === "value") node.value = v;
    else if (k === "checked" || k === "disabled" || k === "hidden") node[k] = !!v;
    else if (k === "dataset") { for (var d in v) node.dataset[d] = v[d]; }
    else node.setAttribute(k, v === true ? "" : String(v));
  }
  var kids = Array.prototype.slice.call(arguments, 2);
  for (var i = 0; i < kids.length; i++) {
    var kid = kids[i];
    if (kid === null || kid === undefined || kid === false) continue;
    if (Array.isArray(kid)) {
      for (var j = 0; j < kid.length; j++) {
        var inner = kid[j];
        if (inner === null || inner === undefined || inner === false) continue;
        node.appendChild(inner instanceof Node ? inner : document.createTextNode(String(inner)));
      }
      continue;
    }
    node.appendChild(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return node;
}
function svgIcon(kind, size){
  var s = size || 13;
  var paths = {
    up: [["path", {d:"M8 13V3M4 7l4-4 4 4"}]],
    down: [["path", {d:"M8 3v10M4 9l4 4 4-4"}]],
    copy: [["rect", {x:"5",y:"5",width:"8",height:"8"}],["path",{d:"M3 11V3h8"}]],
    gear: [["circle",{cx:"8",cy:"8",r:"2.4"}],["path",{d:"M8 2v2M8 12v2M2 8h2M12 8h2M3.8 3.8l1.4 1.4M10.8 10.8l1.4 1.4M12.2 3.8l-1.4 1.4M5.2 10.8l-1.4 1.4"}]],
    close: [["path", {d:"M3 3l10 10M13 3L3 13"}]],
    refresh: [["path", {d:"M13 6a5.2 5.2 0 1 0 .6 4.6M13 2.5V6h-3.4"}]]
  };
  var ns = "http://www.w3.org/2000/svg";
  var sEl = document.createElementNS(ns, "svg");
  sEl.setAttribute("width", String(s)); sEl.setAttribute("height", String(s));
  sEl.setAttribute("viewBox", "0 0 16 16"); sEl.setAttribute("fill", "none");
  sEl.setAttribute("stroke", "currentColor"); sEl.setAttribute("stroke-width", "1.5");
  sEl.setAttribute("stroke-linecap", "round"); sEl.setAttribute("stroke-linejoin", "round");
  sEl.setAttribute("aria-hidden", "true");
  (paths[kind] || []).forEach(function (p) {
    var n = document.createElementNS(ns, p[0]);
    for (var a in p[1]) n.setAttribute(a, p[1][a]);
    sEl.appendChild(n);
  });
  return sEl;
}
function maskPrefix(p){
  var s = p === null || p === undefined ? "" : String(p);
  if (!s) return el("span", {class:"muted"}, "—");
  return el("span", {class:"mono"}, s + "…");
}
function fmtNum(v){
  var n = Number(v);
  if (!isFinite(n)) return "—";
  return n.toLocaleString("en-US");
}
function fmtDate(v){
  if (!v) return el("span", {class:"muted"}, "—");
  var d = new Date(v);
  if (isNaN(d.getTime())) return el("span", {class:"muted"}, "—");
  return el("span", {class:"num"}, d.toLocaleString("en-GB", {year:"numeric", month:"2-digit", day:"2-digit", hour:"2-digit", minute:"2-digit"}));
}
function fmtScore(v, unit){
  var n = Number(v);
  if (!isFinite(n)) return el("span", {class:"muted"}, "—");
  var digits = Math.abs(n) >= 100 ? 0 : 2;
  var u = (unit && unit !== "score" && unit !== "index") ? " " + unit : "";
  return el("span", {class:"num"}, n.toFixed(digits) + u);
}
function relTime(v){
  if (!v) return el("span", {class:"muted"}, "never");
  var d = new Date(v);
  if (isNaN(d.getTime())) return el("span", {class:"muted"}, "—");
  var s = Math.round((Date.now() - d.getTime()) / 1000);
  if (s < 60) return el("span", {}, "just now");
  var m = Math.round(s / 60);
  if (m < 60) return el("span", {}, m + "m ago");
  var h = Math.round(m / 60);
  if (h < 48) return el("span", {}, h + "h ago");
  return el("span", {}, Math.round(h / 24) + "d ago");
}
function relSeconds(v){
  var s = Number(v) || 0;
  if (s < 90) return Math.round(s) + "s";
  if (s < 5400) return Math.round(s / 60) + "m";
  return Math.round(s / 3600) + "h";
}
function fmtString(v){ return v === null || v === undefined ? "" : String(v); }
function boolMark(value, yes, no){
  return value ? el("span", {class:"mark ok"}, el("span", {class:"box"}), yes) : el("span", {class:"mark idle"}, el("span", {class:"box"}), no);
}
function statusMark(status, label){
  var cls = status === "up" || status === "ok" ? "ok" : (status === "degraded" || status === "warn" ? "warn" : (status === "down" || status === "bad" ? "bad" : "idle"));
  return el("span", {class:"mark " + cls}, el("span", {class:"box"}), label || status);
}
function panel(title, tools, body){
  return el("section", {class:"panel"},
    el("div", {class:"panel-head"}, el("h2", null, title), tools ? el("div", {class:"tools"}, tools) : null),
    body);
}
function dataTable(caption, headers, rows, opts){
  opts = opts || {};
  var right = opts.right || [], hideSm = opts.hideSm || [];
  var extra = opts.className ? " " + opts.className : "";
  function cls(i){
    var c = "";
    if (right.indexOf(i) >= 0) c += " r";
    if (hideSm.indexOf(i) >= 0) c += " hide-sm";
    return c.trim() || null;
  }
  var head = el("thead", null, el("tr", null, headers.map(function (h, i) { return el("th", {class: cls(i)}, h); })));
  var body = el("tbody", null, rows.map(function (cells) {
    return el("tr", null, cells.map(function (c, i) { return el("td", {class: cls(i)}, c); }));
  }));
  return el("div", {class:"tbl-wrap"}, el("table", {class:"tbl" + extra}, caption ? el("caption", null, caption) : null, head, body));
}
function emptyStateRow(cols, text){
  return Array.from({length: cols}, function (_, i) { return i === 0 ? el("span", {class:"muted"}, text) : ""; });
}
function spinner(){
  return el("div", {class:"loading"}, el("span", {class:"pulse"}), "Reading catalog…");
}

/* ———————————————————————————————————————————————— tooltip
   One fixed layer for every [data-tip] target. Delegated so re-rendered rows and
   in-place health updates do not need re-binding. */
var tipState = { node: null, at: null };
function initTips(){
  var tip = document.getElementById("tip");
  if (!tip) return;
  function show(target){
    var text = target.getAttribute("data-tip");
    if (!text) return;
    tipState.node = target;
    tip.textContent = text;
    tip.hidden = false;
    position(target);
  }
  function position(target){
    var r = target.getBoundingClientRect();
    var t = tip.getBoundingClientRect();
    var gap = 7, pad = 8;
    var top = r.top - t.height - gap;
    if (top < pad) top = r.bottom + gap;
    var left = r.left;
    if (left + t.width > window.innerWidth - pad) left = window.innerWidth - t.width - pad;
    if (left < pad) left = pad;
    tip.style.top = Math.round(top) + "px";
    tip.style.left = Math.round(left) + "px";
  }
  function hide(){
    tipState.node = null;
    tip.hidden = true;
  }
  document.addEventListener("mouseover", function (ev) {
    var target = ev.target && ev.target.closest ? ev.target.closest("[data-tip]") : null;
    if (target) show(target);
  });
  document.addEventListener("mouseout", function (ev) {
    var target = ev.target && ev.target.closest ? ev.target.closest("[data-tip]") : null;
    if (!target) return;
    var to = ev.relatedTarget;
    if (to && target.contains(to)) return;
    hide();
  });
  document.addEventListener("focusin", function (ev) {
    var target = ev.target && ev.target.closest ? ev.target.closest("[data-tip]") : null;
    if (target) show(target);
  });
  document.addEventListener("focusout", function (ev) {
    var target = ev.target && ev.target.closest ? ev.target.closest("[data-tip]") : null;
    if (target) hide();
  });
  // A fixed layer cannot follow the content: any scroll or resize retires it.
  window.addEventListener("scroll", function () { if (!tip.hidden) hide(); }, true);
  window.addEventListener("resize", function () { if (!tip.hidden) hide(); });
  document.addEventListener("keydown", function (ev) { if (ev.key === "Escape") hide(); });
}

/* ———————————————————————————————————————————————— fingerprint */
function fnvHex(str){
  var h = 0x811c9dc5;
  for (var i = 0; i < str.length; i++) { h ^= str.charCodeAt(i); h = Math.imul(h, 0x01000193) >>> 0; }
  var out = "";
  for (var j = 0; j < 8; j++) { out += ("0" + ((h >>> (j * 4)) & 15).toString(16)).slice(-2); h = (h * 31 + 7) >>> 0; }
  return out;
}
function fp(){
  if (state.fp) return Promise.resolve(state.fp);
  var cached = null;
  try { cached = localStorage.getItem("dash_fp"); } catch (err) { cached = null; }
  if (cached && cached.length >= 16) { state.fp = cached; return Promise.resolve(cached); }
  var data = [navigator.userAgent, navigator.language, navigator.platform,
    screen.width + "x" + screen.height, String(screen.colorDepth), String(devicePixelRatio),
    (new Date().getTimezoneOffset())].join("|");
  function done(v){ state.fp = v; try { localStorage.setItem("dash_fp", v); } catch (err) {} return v; }
  if (window.crypto && crypto.subtle && window.TextEncoder) {
    return crypto.subtle.digest("SHA-256", new TextEncoder().encode(data)).then(function (buf) {
      var bytes = new Uint8Array(buf), hex = "";
      for (var i = 0; i < bytes.length; i++) hex += ("0" + bytes[i].toString(16)).slice(-2);
      return done(hex);
    }).catch(function () { return done(fnvHex(data)); });
  }
  return Promise.resolve(done(fnvHex(data)));
}

/* ———————————————————————————————————————————————— state + api */
var state = {
  fp: "", session: null, route: "overview", seq: 0,
  tokens: [], providers: [], aliasesData: null, models: {filter: ""},
  rankings: {data: null, boardKey: "", limit: 25, auto: false, minScore: "", hideDisabled: false, open: false, scrollBoards: false},
  routing: {filter: ""},
  loggingIn: null, pollTimer: null
};
var lastMobile = window.matchMedia("(max-width:700px)").matches;
var ROUTES = ["overview", "providers", "routing", "models", "tokens", "aliases", "devices", "events", "settings"];
var TITLES = {
  overview: ["Overview", "system state, traffic and instruments"],
  providers: ["Providers", "merge order and catalog visibility"],
  routing: ["Routing", "failover health, auto routes and AA boards"],
  models: ["Models", "catalog entries, hidden models and AA slug overrides"],
  tokens: ["Tokens", "client credentials and their traffic"],
  aliases: ["Aliases", "proxy model id to Artificial Analysis slug"],
  devices: ["Devices", "browsers trusted by password + Discord approval"],
  events: ["Events", "audit trail, mirrored to Discord"],
  settings: ["Settings", "runtime configuration"]
};
// Old #rankings links land on the merged Routing page with boards open.
function routeFromHash(){
  var h = location.hash.slice(1);
  if (h === "rankings") { state.rankings.open = true; state.rankings.scrollBoards = true; return "routing"; }
  return ROUTES.indexOf(h) >= 0 ? h : "overview";
}
// From Overview: jump to Routing with the AA boards open.
function gotoBoards(){
  state.rankings.open = true;
  state.rankings.scrollBoards = true;
  if (state.route === "routing") { openBoardsNow(); return; }
  location.hash = "#routing";
}
// Force-open boards on the already-mounted Routing page. Must go through the
// stored force-open handler: simulating a toggle click after pre-setting
// state.rankings.open would flip it straight back closed.
function openBoardsNow(){
  state.rankings.open = true;
  if (state.rankings.forceOpenBoards) {
    state.rankings.forceOpenBoards(true);
  } else {
    var btn = document.querySelector("[data-boards-toggle]");
    if (btn && btn.getAttribute("aria-expanded") !== "true") {
      state.rankings.open = false; // the click handler flips it open
      btn.click();
    }
  }
  if (state.rankings.scrollBoards) {
    state.rankings.scrollBoards = false;
    setTimeout(function () {
      var sec = document.getElementById("boards-panel");
      if (sec) sec.scrollIntoView({block:"start"});
    }, 0);
  }
}

function ApiError(status, data){ this.status = status; this.data = data || {}; this.message = apiErrorMessage(this); }
ApiError.prototype = Object.create(Error.prototype);
function apiErrorMessage(err){
  if (err && err.data && typeof err.data.error === "string" && err.data.error) return err.data.error;
  if (err && typeof err.message === "string" && err.message) return err.message;
  return "Request failed.";
}
// MOUNT is where the dashboard is mounted: /dash when served directly, or a
// prefix such as /llm/dash behind nginx. Every API call and redirect uses it.
var MOUNT = (function () {
  var p = String(window.location.pathname || "").replace(/\/index\.html$/, "").replace(/\/+$/, "");
  if (!p) return "/dash";
  if (/\/dash$/.test(p)) return p;
  return "/dash";
})();
async function rawFetch(path, opts){
  opts = opts || {};
  var headers = Object.assign({}, opts.headers || {});
  if (!state.fp) state.fp = await fp();
  headers["X-Dash-FP"] = state.fp;
  var init = {method: opts.method || "GET", credentials: "same-origin", headers: headers};
  if (opts.body !== undefined) { headers["Content-Type"] = "application/json"; init.body = JSON.stringify(opts.body); }
  var res = await fetch(MOUNT + "/api" + path, init);
  var data = null;
  try { data = await res.json(); } catch (err) { data = null; }
  return {res: res, data: data};
}
async function api(path, opts){
  var out = await rawFetch(path, opts);
  if (out.res.status === 401 && state.session) { authLost("Session expired."); }
  if (!out.res.ok) throw new ApiError(out.res.status, out.data);
  return out.data;
}

/* ———————————————————————————————————————————————— toasts */
function toast(message, kind){
  var host = $("#toasts");
  if (!host) return;
  var node = el("div", {class:"toast" + (kind === "error" ? " err" : ""), role:"status"},
    statusMark(kind === "error" ? "down" : "up", null), el("span", null, message));
  host.appendChild(node);
  window.setTimeout(function () { if (node.parentNode) node.parentNode.removeChild(node); }, 4200);
}

/* ———————————————————————————————————————————————— live health feed */
var hfState = { es:null, retry:null, ok:0, bad:0, done:0, total:0, running:false, hideTimer:null, hovered:false, dismissed:false, shownAt:0 };
function hfHost(){ return $("#health-feed"); }
function hfShow(){
  var h = hfHost();
  if (h && h.hidden) hfState.shownAt = Date.now();
  if (h) h.hidden = false;
}
// Browsers fire mouseenter when an element appears under a stationary
// cursor; that is not the operator hovering, so entrances in the first
// 500ms after the panel appears do not pause the hide timer.
function hfHoverAllowed(){ return Date.now() - hfState.shownAt >= 500; }
function hfHide(){ var h = hfHost(); if (h) h.hidden = true; hfState.hovered = false; hfClearHide(); }
function hfClearHide(){ if (hfState.hideTimer) { clearTimeout(hfState.hideTimer); hfState.hideTimer = null; } }
// Hide 9s after the sweep settles. Re-polls instead of giving up while a
// sweep is (believed) running or the operator is hovering: a dropped
// sweep-end must never strand the panel. Hover is tracked from real pointer
// movement, not :hover — a panel that appears under a parked cursor has
// never been entered and must still hide on schedule.
function hfScheduleHide(delay){
  hfClearHide();
  hfState.hideTimer = setTimeout(function () {
    hfState.hideTimer = null;
    if (hfState.running) { hfScheduleHide(1500); return; }
    if (hfState.hovered) { hfScheduleHide(1000); return; }
    hfHide();
  }, typeof delay === "number" ? delay : 9000);
}
function hfProgress(done, total){
  var bar = $("#hf-bar");
  if (bar) bar.style.width = (total > 0 ? Math.min(100, Math.round(done * 100 / total)) : 0) + "%";
}
function hfCounts(){
  var c = $("#hf-count");
  var h = hfHost();
  if (h) h.classList.toggle("hf-run", !!hfState.running);
  if (!c) return;
  var tail = hfState.total > 0 ? " · " + hfState.done + "/" + hfState.total : "";
  c.textContent = (hfState.running ? "live" : "last") + " · " + hfState.ok + " ok · " + hfState.bad + " failed" + tail;
}
function hfClearRows(){
  var list = $("#hf-rows");
  if (list) list.replaceChildren();
  var empty = $("#hf-empty");
  if (empty) empty.hidden = false;
}
function hfPush(data){
  var list = $("#hf-rows");
  if (!list) return;
  var empty = $("#hf-empty");
  if (empty) empty.hidden = true;
  var ok = data.ok === true, model = String(data.model || "model"), err = String(data.error || "");
  var title = ok ? "ok in " + (data.ms || 0) + "ms" : (err || "failed");
  var row = el("li", {class:"hf-row" + (ok ? "" : " bad"), title:title + " — click to filter Models",
    onclick:function () { hfFocusModel(model); }},
    el("span", {class:"mark " + (ok ? "ok" : "bad"), "aria-hidden":"true"}, el("span", {class:"box"})),
    el("span", {class:"m"}, model),
    el("span", {class:"t"}, ok ? ((data.ms || 0) + "ms") : (data.status ? "HTTP " + data.status : "failed"))
  );
  if (!ok && err) row.appendChild(el("span", {class:"e"}, err));
  list.insertBefore(row, list.firstChild);
  while (list.children.length > 40) list.removeChild(list.lastChild);
}
function hfFocusModel(model){
  location.hash = "#models";
  var tries = 0;
  (function wait() {
    var input = document.querySelector(".model-filter");
    if (input) {
      input.value = model;
      input.dispatchEvent(new Event("input", {bubbles:true}));
      input.focus();
      return;
    }
    if (++tries < 25) setTimeout(wait, 100);
  })();
}
function hfOnEvent(kind, data){
  if (kind === "hello") {
    hfState.total = data.total || 0;
    hfState.done = data.done || 0;
    hfState.running = hfState.total > 0 && hfState.done < hfState.total;
    hfProgress(hfState.done, hfState.total); hfCounts();
    // A reconnect resumes counters only: rows from a sweep that began before
    // this page loaded are not replayed. Never pop an empty panel on load;
    // the first health event (or sweep-start) brings it back with content.
    var list = $("#hf-rows");
    if (!list || !list.children.length || hfState.dismissed) { hfHide(); return; }
    hfShow();
    if (!hfState.running) hfScheduleHide();
    return;
  }
  if (kind === "sweep-start") {
    hfState.ok = 0; hfState.bad = 0; hfState.done = 0; hfState.total = data.total || 0; hfState.running = true;
    hfState.dismissed = false;
    hfClearRows(); hfShow(); hfClearHide();
    var empty = $("#hf-empty"); if (empty) empty.textContent = "sweep running…";
    if (state.route === "models") pollHealth();
    var t = $("#hf-title"); if (t) t.textContent = "Health sweep";
    hfProgress(0, hfState.total); hfCounts();
    return;
  }
  if (kind === "health") {
    hfState.running = true;
    if (typeof data.done === "number") hfState.done = data.done;
    if (typeof data.total === "number") hfState.total = data.total;
    if (data.ok === true) hfState.ok++; else hfState.bad++;
    // Self-heal a dropped sweep-end: the last health itself settles the sweep.
    if (hfState.total > 0 && hfState.done >= hfState.total) hfState.running = false;
    if (!hfState.dismissed) hfShow();
    hfPush(data); hfProgress(hfState.done, hfState.total); hfCounts();
    if (!hfState.running) hfScheduleHide();
    return;
  }
  if (kind === "sweep-end") {
    hfState.running = false;
    if (typeof data.done === "number") hfState.done = data.done;
    if (typeof data.total === "number") hfState.total = data.total;
    var h = $("#hf-title"); if (h) h.textContent = "Sweep complete";
    var empty = $("#hf-empty"); if (empty) empty.textContent = "waiting for the next sweep…";
    hfProgress(hfState.done, hfState.total); hfCounts();
    if (hfState.dismissed) { hfHide(); return; }
    hfShow(); hfScheduleHide();
  }
}
function hfConnect(){
  hfDisconnect();
  if (!window.EventSource) return;
  var es;
  try { es = new EventSource(MOUNT + "/api/health/live"); } catch (err) { return; }
  hfState.es = es;
  ["hello","sweep-start","health","sweep-end"].forEach(function (name) {
    es.addEventListener(name, function (ev) {
      var data = {};
      try { data = JSON.parse(ev.data || "{}"); } catch (err) {}
      hfOnEvent(name, data);
    });
  });
  es.onerror = function () {
    hfDisconnect();
    hfState.retry = setTimeout(hfConnect, 20000);
  };
}
function hfDisconnect(){
  if (hfState.es) { try { hfState.es.close(); } catch (err) {} hfState.es = null; }
  if (hfState.retry) { clearTimeout(hfState.retry); hfState.retry = null; }
}
(function () { var x = $("#hf-close"); if (x && !x.firstChild) x.appendChild(svgIcon("close")); })();
document.addEventListener("click", function (ev) {
  var x = ev.target && ev.target.closest && ev.target.closest("#hf-close");
  if (x) { hfState.dismissed = true; hfHide(); }
});
document.addEventListener("mouseenter", function (ev) {
  if (ev.target && ev.target.id === "health-feed" && hfHoverAllowed()) { hfState.hovered = true; hfClearHide(); }
}, true);
document.addEventListener("pointermove", function (ev) {
  if (ev.target && ev.target.closest && ev.target.closest("#health-feed")) hfState.hovered = true;
}, {capture:true, passive:true});
document.addEventListener("mouseleave", function (ev) {
  if (ev.target && ev.target.id === "health-feed") {
    hfState.hovered = false;
    if (!hfState.running && !hfState.dismissed) hfScheduleHide();
  }
}, true);

/* ———————————————————————————————————————————————— modal */
var lastFocused = null;
function openModal(opts){
  closeModal();
  lastFocused = document.activeElement;
  var veil = el("div", {class:"modal-veil", role:"dialog", "aria-modal":"true", "aria-label": opts.title});
  var panel = el("div", {class:"modal" + (opts.wide ? " wide" : "")});
  var closeBtn = el("button", {type:"button", class:"close", "aria-label":"Close", onclick:function(){ closeModal(); }}, svgIcon("close", 12));
  panel.appendChild(el("div", {class:"modal-head"}, el("h2", null, opts.title), closeBtn));
  panel.appendChild(el("div", {class:"modal-body"}, opts.body));
  if (opts.actions) panel.appendChild(el("div", {class:"modal-foot"}, opts.actions));
  veil.appendChild(panel);
  veil.addEventListener("mousedown", function (ev) { if (ev.target === veil) closeModal(); });
  document.body.appendChild(veil);
  veil.addEventListener("keydown", function (ev) {
    if (ev.key !== "Tab") return;
    var items = panel.querySelectorAll("input,select,textarea,button,[href]");
    if (!items.length) return;
    var first = items[0], last = items[items.length - 1];
    if (ev.shiftKey && document.activeElement === first) { ev.preventDefault(); last.focus(); }
    else if (!ev.shiftKey && document.activeElement === last) { ev.preventDefault(); first.focus(); }
  });
  var target = panel.querySelector("input,select,textarea") || panel.querySelector(".modal-foot .btn.primary") || closeBtn;
  if (target) { try { target.focus(); } catch (err) {} }
  return veil;
}
function closeModal(){
  var v = document.querySelector(".modal-veil");
  if (v && v.parentNode) v.parentNode.removeChild(v);
  if (lastFocused && lastFocused.focus) { try { lastFocused.focus(); } catch (err) {} }
  lastFocused = null;
}
function confirmDialog(opts){
  return new Promise(function (resolve) {
    var done = el("button", {type:"button", class:"btn " + (opts.danger ? "danger-solid" : "primary"), onclick:function(){ closeModal(); resolve(true); }}, opts.confirmLabel || "Confirm");
    var cancel = el("button", {type:"button", class:"btn ghost", onclick:function(){ closeModal(); resolve(false); }}, "Cancel");
    openModal({title: opts.title || "Confirm", body: el("div", {class:"stack"}, el("p", null, opts.message)), actions:[cancel, done]});
  });
}
function promptDialog(opts){
  return new Promise(function (resolve) {
    var input = el("input", {class:"inp", type: opts.type || "text", value: opts.value || "", min: opts.min});
    var body = el("div", {class:"field"}, el("label", null, opts.label || "Value"), input);
    if (opts.help) body.appendChild(el("p", {class:"small muted"}, opts.help));
    function submit(){ closeModal(); resolve(input.value); }
    input.addEventListener("keydown", function (ev) { if (ev.key === "Enter") submit(); });
    var done = el("button", {type:"button", class:"btn primary", onclick: submit}, "Save");
    var cancel = el("button", {type:"button", class:"btn ghost", onclick:function(){ closeModal(); resolve(null); }}, "Cancel");
    openModal({title: opts.title || "Edit", body: body, actions:[cancel, done]});
  });
}

/* ———————————————————————————————————————————————— login */
function showLogin(message){
  $("#boot").hidden = true;
  $("#app").hidden = true;
  var login = $("#login"); login.hidden = false;
  $("#login-step-a").hidden = false;
  $("#login-step-b").hidden = true;
  var errA = $("#login-error"); errA.hidden = true; errA.textContent = "";
  var errB = $("#login-error-b"); errB.hidden = true; errB.textContent = "";
  if (message) { errA.textContent = message; errA.hidden = false; }
  var pw = $("#login-password"); if (pw) { pw.value = ""; pw.focus(); }
  stopPolling();
}
function stopPolling(){ if (state.pollTimer) { window.clearInterval(state.pollTimer); state.pollTimer = null; } }
async function onLoginSubmit(ev){
  if (ev) ev.preventDefault();
  var pw = $("#login-password").value;
  var errA = $("#login-error");
  if (!pw) { errA.textContent = "Enter the password."; errA.hidden = false; return; }
  var submit = $("#login-submit");
  submit.disabled = true; submit.textContent = "Checking…";
  try {
    var fingerprint = await fp();
    var data = await api("/login", {method:"POST", body:{password: pw, fingerprint: fingerprint, name: browserName()}});
    state.loggingIn = data;
    $("#login-step-a").hidden = true;
    $("#login-step-b").hidden = false;
    $("#login-channel").textContent = data.channel || "—";
    $("#login-device").textContent = browserName();
    var deadline = Date.now() + (Number(data.expires_in) || 300) * 1000;
    function tick(){
      var left = Math.max(0, Math.round((deadline - Date.now()) / 1000));
      $("#login-countdown").textContent = "in " + Math.floor(left / 60) + ":" + ("0" + (left % 60)).slice(-2);
      if (left <= 0) { stopPolling(); showLogin("Request expired. Sign in again."); }
    }
    tick();
    state.pollTimer = window.setInterval(async function () {
      tick();
      var id = state.loggingIn && state.loggingIn.login_id;
      if (!id) return;
      try {
        var out = await rawFetch("/login?id=" + encodeURIComponent(id));
        if (out.res.status === 404) { stopPolling(); showLogin("Request expired. Sign in again."); return; }
        if (!out.res.ok) return;
        var status = out.data && out.data.status;
        if (status === "denied") { stopPolling(); showLogin("Request denied."); }
        else if (status === "expired") { stopPolling(); showLogin("Request expired. Sign in again."); }
        else if (status === "approved") { stopPolling(); await bootstrap(); }
      } catch (err) { /* keep polling */ }
    }, 2000);
  } catch (err) {
    errA.textContent = apiErrorMessage(err); errA.hidden = false;
  } finally {
    submit.disabled = false; submit.textContent = "Sign in";
  }
}
function browserName(){
  var ua = navigator.userAgent;
  var browser = /Firefox\//.test(ua) ? "Firefox" : /Edg\//.test(ua) ? "Edge" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "Browser";
  var os = /Android/.test(ua) ? "Android" : /iPhone|iPad/.test(ua) ? "iOS" : /Mac OS X/.test(ua) ? "macOS" : /Windows/.test(ua) ? "Windows" : /Linux/.test(ua) ? "Linux" : "Unknown";
  return browser + " on " + os;
}
function togglePassword(){
  var input = $("#login-password"), btn = $("#pw-toggle");
  var show = input.type === "password";
  input.type = show ? "text" : "password";
  btn.textContent = show ? "Hide" : "Show";
  btn.setAttribute("aria-pressed", show ? "true" : "false");
}

/* ———————————————————————————————————————————————— session + shell */
function paintSession(session){
  state.session = session;
  if (!session) return;
  var dev = session.device || {};
  $("#who").textContent = (dev.name ? String(dev.name) : "trusted browser") + (dev.last_seen ? " · " + relTime(dev.last_seen).textContent : "");
  stampRead();
}
function enterApp(){
  hfConnect();
  api("/overview").then(function (d) {
    var ps = pageStatusFrom(d);
    setPageStatus(ps[0], ps[1]);
  }).catch(function () {});
  $("#boot").hidden = true;
  $("#login").hidden = true;
  $("#app").hidden = false;
  state.route = routeFromHash();
  if (location.hash.slice(1) !== state.route) {
    try { history.replaceState(null, "", "#" + state.route); } catch (err) {}
  }
  markNav();
  renderRoute();
}
function authLost(message){
  hfDisconnect();
  state.session = null;
  closeModal();
  showLogin(message || "");
  try { localStorage.removeItem("dash_seen"); } catch (err) {}
}
async function bootstrap(){
  initTips();
  try {
    var out = await rawFetch("/session");
    if (out.res.ok && out.data && out.data.authenticated) { paintSession(out.data); enterApp(); return; }
  } catch (err) {}
  showLogin("");
}
function stampRead(){
  var el = $("#live-text");
  if (!el) return;
  var d = new Date();
  var hh = ("0" + d.getHours()).slice(-2), mm = ("0" + d.getMinutes()).slice(-2), ss = ("0" + d.getSeconds()).slice(-2);
  el.textContent = "read " + hh + ":" + mm + ":" + ss;
}
function markNav(){
  var links = document.querySelectorAll("#nav a[data-route]");
  for (var i = 0; i < links.length; i++) {
    var on = links[i].getAttribute("data-route") === state.route;
    links[i].className = on ? "on" : "";
  }
  var t = TITLES[state.route] || ["Overview", ""];
  $("#page-title").textContent = t[0];
  $("#page-sub").textContent = t[1];
}
function onHashChange(){
  var next = routeFromHash();
  if (next === state.route) {
    // Already on Routing: a #rankings jump only opens the boards panel.
    if (next === "routing" && state.rankings.open) {
      openBoardsNow();
      try { history.replaceState(null, "", "#routing"); } catch (err) {}
    }
    return;
  }
  closeModal();
  state.route = next; markNav(); renderRoute();
}
// The drawer only exists under 900px. Crossing that breakpoint while it is open
// (maximising the window) used to leave the scrim over the desktop layout, which
// blocks every click — so every open/close goes through one guard.
var drawerQuery = window.matchMedia("(max-width:900px)");
function openSidebar(){
  if (!drawerQuery.matches) { closeSidebar(); return; }
  $("#spine").classList.add("open");
  $("#backdrop").hidden = false;
  var menu = $("#menu-btn"); if (menu) menu.setAttribute("aria-expanded", "true");
}
function closeSidebar(){
  $("#spine").classList.remove("open");
  $("#backdrop").hidden = true;
  var menu = $("#menu-btn"); if (menu) menu.setAttribute("aria-expanded", "false");
}
function syncDrawer(){ if (!drawerQuery.matches) closeSidebar(); }

/* Sidebar width (Dashboard Shell port): drag, double-click reset, keyboard,
   persisted. The grid column reads --sbw; the drawer breakpoint ignores it. */
var SB_MIN = 180, SB_MAX = 400, SB_DEFAULT = 212;
function clampSidebar(w){
  w = Math.round(Number(w) || 0);
  if (!w) return SB_DEFAULT;
  return Math.max(SB_MIN, Math.min(SB_MAX, w));
}
function applySidebarWidth(w, persist){
  w = clampSidebar(w);
  document.documentElement.style.setProperty("--sbw", w + "px");
  var handle = $("#sb-resize");
  if (handle) handle.setAttribute("aria-valuenow", String(w));
  if (persist) { try { localStorage.setItem("switchboard_sb_width", String(w)); } catch (err) {} }
  return w;
}
function sidebarWidth(){
  var saved = 0;
  try { saved = Number(localStorage.getItem("switchboard_sb_width")); } catch (err) {}
  return clampSidebar(saved);
}
function initSidebarResize(){
  var handle = $("#sb-resize");
  if (!handle) return;
  var w = applySidebarWidth(sidebarWidth(), false);
  handle.addEventListener("pointerdown", function (ev) {
    if (ev.button !== 0 || drawerQuery.matches) return;
    handle.setPointerCapture(ev.pointerId);
    var startX = ev.clientX, startW = w;
    function move(e2){ w = applySidebarWidth(startW + (e2.clientX - startX), false); }
    function up(){
      handle.removeEventListener("pointermove", move);
      handle.removeEventListener("pointerup", up);
      handle.removeEventListener("pointercancel", up);
      applySidebarWidth(w, true);
    }
    handle.addEventListener("pointermove", move);
    handle.addEventListener("pointerup", up);
    handle.addEventListener("pointercancel", up);
    ev.preventDefault();
  });
  handle.addEventListener("dblclick", function () { w = applySidebarWidth(SB_DEFAULT, true); });
  handle.addEventListener("keydown", function (ev) {
    var next = null;
    if (ev.key === "ArrowLeft") next = w - 10;
    else if (ev.key === "ArrowRight") next = w + 10;
    else if (ev.key === "Home") next = SB_MIN;
    else if (ev.key === "End") next = SB_MAX;
    if (next === null) return;
    ev.preventDefault();
    w = applySidebarWidth(next, true);
  });
}
function setPageStatus(text, tone){
  var pill = $("#page-status"), label = $("#page-status-text");
  if (!pill || !label) return;
  pill.className = "status-pill" + (tone ? " " + tone : "");
  label.textContent = text;
}
function pageStatusFrom(data){
  var ups = (data && data.proxy && Array.isArray(data.proxy.upstreams)) ? data.proxy.upstreams : [];
  var visible = ups.filter(function (u) { return !u.hidden; });
  var down = visible.filter(function (u) { return !u.up; });
  if (!visible.length) return ["No providers", "warn"];
  if (down.length === visible.length) return ["Outage", "bad"];
  if (down.length) return ["Degraded", "warn"];
  return ["Operational", "ok"];
}
async function doLogout(){
  try { await api("/logout", {method:"POST"}); } catch (err) {}
  authLost("");
}

/* ———————————————————————————————————————————————— views */
async function renderRoute(){
  if (!state.session) return;
  var route = state.route, seq = ++state.seq, view = $("#view"), refreshBtn = $("#refresh-btn");
  if (!view) return;
  view.setAttribute("aria-busy", "true");
  var hadContent = view.querySelector(".view") !== null;
  if (!hadContent) view.replaceChildren(spinner());
  if (refreshBtn) refreshBtn.disabled = true;
  try {
    var node = null;
    if (route === "overview") {
      node = mountOverview(await api("/overview"));
    } else if (route === "providers") {
      node = mountProviders((await api("/providers")).providers || []);
    } else if (route === "routing") {
      var rr = await Promise.all([api("/routing"), api("/autoroutes")]);
      node = mountRouting(rr[0], rr[1]);
    } else if (route === "models") {
      node = mountModels(await api("/models"));
    } else if (route === "tokens") {
      state.tokens = (await api("/tokens")).tokens || [];
      node = mountTokens(state.tokens);
    } else if (route === "aliases") {
      node = mountAliases(await api("/aliases"));
    } else if (route === "devices") {
      node = mountDevices(await api("/devices"));
    } else if (route === "events") {
      var ee = await Promise.all([api("/events?limit=50"), api("/routing/events")]);
      node = mountEvents(ee[0], ee[1]);
    } else if (route === "settings") {
      node = mountSettings(await api("/settings"));
    } else {
      node = el("div", {class:"empty"}, "Unknown section.");
    }
    if (seq !== state.seq) return;
    view.replaceChildren(node);
    stampRead();
  } catch (err) {
    if (seq !== state.seq) return;
    if (err && err.status === 401) return;
    view.replaceChildren(el("div", {class:"note bad"}, statusMark("down", "error"), el("span", null, "Could not load this section. " + apiErrorMessage(err))));
  } finally {
    if (seq === state.seq) {
      view.setAttribute("aria-busy", "false");
      if (refreshBtn) refreshBtn.disabled = false;
    }
  }
}

function mountOverview(data){
  data = data || {};
  var proxy = data.proxy || {}, rankings = data.rankings || {}, tokens = data.tokens || {}, discord = data.discord || {}, health = data.health || {};
  var upstreams = Array.isArray(proxy.upstreams) ? proxy.upstreams : [];
  var view = el("div", {class:"view"});

  var upRows = upstreams.map(function (u, i) {
    var up = u.up !== false;
    var stateName = u.hidden ? "hidden" : (!up ? "down" : (u.models > 0 ? "serving" : "empty"));
    var status = u.hidden ? "idle" : (!up ? "down" : (u.models > 0 ? "up" : "warn"));
    return [
      el("span", {class:"catno"}, "U" + ("0" + (i + 1)).slice(-2)),
      el("div", {class:"cell-main"}, el("span", {class:"name ellip", "data-tip":fmtString(u.name), tabindex:"0"}, fmtString(u.name)),
        el("span", {class:"sub"}, fmtString(u.addr) === fmtString(u.name) ? originWord(u) : fmtString(u.addr) + " · " + originWord(u))),
      statusMark(status, stateName),
      el("span", {class:"num"}, fmtNum(u.models))
    ];
  });
  var upN = upstreams.filter(function (u) { return !u.hidden && u.up !== false; }).length;
  var downN = upstreams.filter(function (u) { return !u.hidden && u.up === false; }).length;
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"},
      el("h2", null, "Providers"),
      el("div", {class:"tools"},
        el("span", {class:"badge-num"}, upN + " up · " + downN + " down · " + fmtNum(proxy.hidden_providers) + " hidden"),
        el("button", {type:"button", class:"btn ghost sm", onclick:function(){ refreshTarget("catalog"); }}, "Re-read catalog"))),
    dataTable(null, ["No.", "Provider", "State", "Models"],
      upRows.length ? upRows : [emptyStateRow(4, "No upstreams discovered.")], {right: [3], className: "ov-tbl"})
  ));

  var rt = data.routing || {};
  var rtDone = (Number(rt.successes) || 0) + (Number(rt.failures) || 0);
  var rtSuccess = rtDone ? Math.round(Number(rt.successes) * 100 / rtDone) + "%" : "—";
  var routes = data.autoroutes || {};
  var traffic = el("dl", {class:"spec"},
    el("div", null, el("dt", null, "Requests today"), el("dd", {class:"num"}, fmtNum(proxy.requests_24h))),
    el("div", null, el("dt", null, "Requests total"), el("dd", {class:"num"}, fmtNum(proxy.requests_total))),
    el("div", null, el("dt", null, "Models served"), el("dd", {class:"num"}, fmtNum(proxy.models) + " / " + fmtNum(proxy.models_total || proxy.models))),
    el("div", null, el("dt", null, "Hidden models"), el("dd", {class:"num"}, fmtNum(proxy.hidden_models))),
    el("div", null, el("dt", null, "Attempts"), el("dd", {class:"num"}, fmtNum(rt.attempts))),
    el("div", null, el("dt", null, "Served"), el("dd", {class:"num"}, fmtNum(rt.successes))),
    el("div", null, el("dt", null, "Failed"), el("dd", {class:"num"}, fmtNum(rt.failures))),
    el("div", null, el("dt", null, "Success"), el("dd", {class:"num"}, rtSuccess)),
    el("div", null, el("dt", null, "Failovers"), el("dd", {class:"num"}, fmtNum(rt.failovers))),
    el("div", null, el("dt", null, "Cooled now"), el("dd", {class:"num"}, fmtNum(rt.cooled_now))),
    el("div", null, el("dt", null, "Failover"), el("dd", {class:"num"}, rt.enabled ? "on" : "off")),
    el("div", null, el("dt", null, "Auto routes"), el("dd", {class:"num"},
      routes.total ? fmtNum(routes.enabled) + " on / " + fmtNum(routes.total) : "—")));
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"}, el("h2", null, "Traffic and routing"),
      el("div", {class:"tools"}, el("button", {type:"button", class:"btn ghost sm", onclick:function(){ location.hash = "#routing"; }}, "Open routing"))),
    traffic));

  var cacheAge = rankings.fetched_at ? relSeconds(rankings.age_seconds) + " old" : "not loaded";
  var matchedPct = rankings.catalog ? Math.round(Number(rankings.matched || 0) * 100 / Number(rankings.catalog)) + "%" : "—";
  var scoresItems = [
    el("div", null, el("dt", null, "AA dataset"), el("dd", null, rankings.fetched_at ? (fmtString(rankings.tier) + " · " + cacheAge) : "not loaded")),
    el("div", null, el("dt", null, "Models matched"), el("dd", {class:"num"}, fmtNum(rankings.matched) + " / " + fmtNum(rankings.catalog) + " · " + matchedPct)),
    el("div", null, el("dt", null, "AA budget left"), el("dd", {class:"num"}, fmtNum(rankings.budget_left))),
    el("div", null, el("dt", null, "Model checks"), el("dd", {class:"num"},
      fmtNum(health.ok) + " ok / " + fmtNum(health.failed) + " failed / " + fmtNum(health.never) + " never")),
    el("div", null, el("dt", null, "API tokens"), el("dd", {class:"num"}, fmtNum(tokens.active) + " active / " + fmtNum(tokens.total))),
    el("div", null, el("dt", null, "Bot"), el("dd", null, discord.enabled ? ((discord.connected ? "connected" : "offline") + " · " + fmtString(discord.channel)) : "disabled"))
  ];
  if (rankings.benchmarks_models) {
    scoresItems.splice(3, 0, el("div", null, el("dt", null, "Benchmarks"), el("dd", {class:"num"},
      fmtNum(rankings.benchmarks_models) + " models · " + relSeconds(rankings.benchmarks_age_seconds) + " old")));
  }
  var scoresTools = el("div", {class:"tools"},
    el("button", {type:"button", class:"btn ghost sm", onclick:function(){ gotoBoards(); }}, "View AA rankings"),
    el("button", {type:"button", class:"btn ghost sm", onclick:function(){ refreshTarget("aa"); }}, "Refresh scores"));
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"}, el("h2", null, "Scores, checks and access"), scoresTools),
    el("dl", {class:"spec"}, scoresItems)));

  $("#spine-meta").textContent = fmtNum(proxy.models) + " models · " + upstreams.length + " providers";
  var ps = pageStatusFrom(data);
  setPageStatus(ps[0], ps[1]);
  return view;
}

async function refreshTarget(target){
  try {
    var data = await api("/refresh", {method:"POST", body:{target: target}});
    toast(target === "aa" ? "Scores refreshed." : "Catalog re-read: " + fmtNum(data.models) + " models.", "success");
    renderRoute();
  } catch (err) { toast(apiErrorMessage(err), "error"); }
}

function originWord(p){
  if (p.zen || p.origin === "zen") return "zen free list";
  if (p.origin === "configured") return "configured";
  if (p.origin === "discovered") return "discovered";
  return fmtString(p.origin);
}
function mountProviders(providers){
  var draft = providers.map(function (p) { return Object.assign({}, p); });
  var orderDirty = false, hiddenDirty = false, healthDirty = false;
  var view = el("div", {class:"view"});
  var saveBtn = el("button", {type:"button", class:"btn primary sm", disabled:true, onclick:function(){ saveProviders(draft, saveBtn); }}, "Save providers");
  var body = el("div", {id:"providers-body"});

  function healthProviderBtn(p){
    return el("button", {type:"button", class:"btn ghost sm",
      "aria-label":"Check " + p.name + " now",
      title:"Check this provider now, even if scheduled checks are off",
      onclick:function(){ startHealthProvider(p.key, this); }}, "Health");
  }
  function dashBtn(p){
    return el("button", {type:"button", class:"btn ghost sm",
      "aria-label":"Open " + p.name + " dashboard",
      title:"Open provider dashboard",
      onclick:function(){ openProviderDash(p); }}, "Dashboard");
  }
  function dashPortInput(p, i, gearBtnRef){
    var inp = el("input", {class:"inp dash-port", type:"number", min:"0", max:"65535", step:"1",
      placeholder:"port " + fmtNum(p.dashboard_port_resolved),
      "aria-label":"Dashboard port for " + p.name + " (blank = API port)",
      title:"Dashboard port (blank = provider API port)",
      value: p.dashboard_port ? String(p.dashboard_port) : ""});
    inp.addEventListener("input", function () {
      var v = Number(inp.value);
      draft[i].dashboard_port = isFinite(v) ? Math.floor(v) : 0;
      hiddenDirty = true; saveBtn.disabled = false;
      if (gearBtnRef) gearBtnRef.classList.toggle("is-set", !!(draft[i].dashboard_port || draft[i].label));
    });
    return inp;
  }
  function labelInput(p, i, gearBtnRef){
    var inp = el("input", {class:"inp prov-label", type:"text", maxlength:"48",
      placeholder:"Display label (blank = default)",
      "aria-label":"Display label for " + p.name,
      title:"Display label shown for this provider across the dashboard",
      value: p.label || ""});
    inp.addEventListener("input", function () {
      draft[i].label = inp.value;
      hiddenDirty = true; saveBtn.disabled = false;
      if (gearBtnRef) gearBtnRef.classList.toggle("is-set", !!(draft[i].dashboard_port || draft[i].label));
    });
    return inp;
  }
  function gearBtn(p, panel){
    var btn = el("button", {type:"button", class:"btn ghost sm prov-gear" + ((p.dashboard_port || p.label) ? " is-set" : ""),
      "aria-label":"Settings for " + p.name, "aria-expanded":"false",
      title:"Label and dashboard port settings",
      onclick:function(){
        panel.hidden = !panel.hidden;
        btn.setAttribute("aria-expanded", panel.hidden ? "false" : "true");
      }}, svgIcon("gear", 18));
    return btn;
  }
  function visibility(i){
    var p = draft[i];
    var toggle = el("input", {type:"checkbox", checked: !p.hidden, "aria-label":"Show " + p.name + " in catalog"});
    var word = el("span", null, p.hidden ? "hidden" : "visible");
    toggle.addEventListener("change", function () {
      draft[i].hidden = !toggle.checked;
      word.textContent = draft[i].hidden ? "hidden" : "visible";
      hiddenDirty = true; saveBtn.disabled = false;
    });
    return el("label", {class:"switch"}, toggle, el("span", {class:"track"}), word);
  }
  function scheduledHealth(i){
    var p = draft[i];
    var toggle = el("input", {type:"checkbox", checked: !p.no_health, "aria-label":"Scheduled checks for " + p.name});
    var word = el("span", null, p.no_health ? "checks off" : "checks on");
    toggle.addEventListener("change", function () {
      draft[i].no_health = !toggle.checked;
      word.textContent = draft[i].no_health ? "checks off" : "checks on";
      healthDirty = true; saveBtn.disabled = false;
    });
    return el("label", {class:"switch"}, toggle, el("span", {class:"track"}), word);
  }
  function order(i){
    var p = draft[i];
    var up = el("button", {type:"button", class:"icon-btn", "aria-label":"Move " + p.name + " up", onclick:function(){ move(i, -1); }}, svgIcon("up", 12));
    var down = el("button", {type:"button", class:"icon-btn", "aria-label":"Move " + p.name + " down", onclick:function(){ move(i, 1); }}, svgIcon("down", 12));
    if (i === 0) up.disabled = true;
    if (i === draft.length - 1) down.disabled = true;
    return el("div", {class:"prov-order"}, up, down);
  }
  function paint(){
    // One row per provider: merge-order arrows, identity (label/name +
    // addr/origin), a compact meta line, state, then the everyday controls
    // (visibility/checks switches, Health, Dashboard) right-aligned. Label
    // and dashboard-port override live behind the gear, expanded as a
    // full-width panel under the row — present in one click, invisible
    // otherwise. Order is row position: arrows swap drafts and repaint;
    // Save persists order/visibility/checks/labels/ports together.
    if (!draft.length) {
      body.replaceChildren(el("div", {class:"empty"}, "No providers."));
      return;
    }
    var rows = el("div", {class:"prov-rows"});
    draft.forEach(function (p, i) {
      var state = p.hidden ? statusMark("idle", "hidden")
        : statusMark(p.up ? "up" : "down", p.up ? "serving" : "down");
      var sub = fmtString(p.addr) === fmtString(p.name)
        ? originWord(p) : fmtString(p.addr) + " · " + originWord(p);
      var portPanel = el("div", {class:"prov-panel", hidden:true});
      var gear = gearBtn(p, portPanel);
      portPanel.appendChild(el("div", {class:"prov-port"},
        el("span", {class:"small muted"}, "Label"),
        labelInput(p, i, gear),
        el("span", {class:"small muted"}, "shown across the dashboard")));
      portPanel.appendChild(el("div", {class:"prov-port"},
        el("span", {class:"small muted"}, "Dashboard port override"),
        dashPortInput(p, i, gear),
        el("span", {class:"small muted"}, "blank = API port " + fmtNum(p.dashboard_port_resolved))));
      var metaParts = [el("span", {class:"num"}, fmtNum(p.models) + " models")];
      if (p.dashboard_port) metaParts.push(el("span", {class:"dotsep"}, "·"), el("span", {class:"mono"}, "dash " + fmtNum(p.dashboard_port_resolved)));
      metaParts.push(el("span", {class:"dotsep"}, "·"), el("span", null, p.up ? "reachable" : "unreachable"));
      var card = el("article", {class:"prov-row" + (p.hidden ? " is-hidden" : "")},
        order(i),
        el("div", {class:"cell-main prov-id"},
          el("span", {class:"name prov-name"}, fmtString(p.name)),
          el("span", {class:"sub"}, sub)),
        el("div", {class:"prov-meta"}, metaParts),
        state,
        el("div", {class:"prov-controls"},
          visibility(i), scheduledHealth(i),
          el("div", {class:"row-actions"}, healthProviderBtn(p), dashBtn(p), gear)),
        portPanel);
      rows.appendChild(card);
    });
    body.replaceChildren(rows);
  }

  function move(i, delta){
    var j = i + delta;
    if (j < 0 || j >= draft.length) return;
    var tmp = draft[i]; draft[i] = draft[j]; draft[j] = tmp;
    orderDirty = true; saveBtn.disabled = false; paint();
  }
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head tools-wrap"},
      el("h2", null, "Providers"),
      el("div", {class:"tools"},
        el("span", {class:"small muted"}, "row order is merge order · first provider wins a duplicate model"),
        saveBtn)),
    body));
  paint();
  return view;
}
async function saveProviders(draft, btn){
  btn.disabled = true;
  try {
    var order = draft.map(function (p) { return p.key; });
    var hidden = draft.filter(function (p) { return p.hidden; }).map(function (p) { return p.key; });
    var noHealth = draft.filter(function (p) { return p.no_health; }).map(function (p) { return p.key; });
    var dashPorts = {};
    draft.forEach(function (p) { dashPorts[p.key] = Number(p.dashboard_port) || 0; });
    var labels = {};
    draft.forEach(function (p) { labels[p.key] = String(p.label || ""); });
    await api("/providers", {method:"PUT", body:{order: order, hidden: hidden, no_health: noHealth, dashboard_ports: dashPorts, labels: labels}});
    toast("Providers saved.", "success");
    renderRoute();
  } catch (err) { toast(apiErrorMessage(err), "error"); btn.disabled = false; }
}
function openProviderDash(p){
  var src = "provider-dash/" + encodeURIComponent(p.key) + "/";
  var frame = el("iframe", {class:"provider-frame", src: src,
    title: fmtString(p.name) + " dashboard", loading:"lazy"});
  var openTab = el("a", {class:"btn", href: src, target:"_blank", rel:"noopener"}, "Open in new tab");
  var close = el("button", {type:"button", class:"btn ghost", onclick: closeModal}, "Close");
  openModal({title: fmtString(p.name) + " dashboard", wide: true,
    body: el("div", {class:"stack"},
      el("p", {class:"small muted", style:"margin:0"},
        "Proxied through switchboard · dashboard port " + fmtNum(p.dashboard_port_resolved) + ". Sign in with the provider's own credentials if it asks."),
      frame),
    actions: [openTab, close]});
}

function tokenStatus(token){
  if (token.revoked) return statusMark("down", "revoked");
  if (token.expires_at && new Date(token.expires_at).getTime() < Date.now()) return statusMark("warn", "expired");
  return statusMark("up", "active");
}
function tokenExpiry(token){
  if (!token.expires_at) return el("span", {class:"muted"}, "never");
  return fmtDate(token.expires_at);
}
function mountTokensStacked(tokens){
  var list = el("div", {class:"ledger"});
  if (!tokens.length) list.appendChild(el("div", {class:"empty"}, "No tokens yet."));
  tokens.forEach(function (t, i) {
    var facts = el("dl", {class:"entry-facts"},
      el("div", null, el("dt", null, "Prefix"), el("dd", {class:"mono"}, maskPrefix(t.prefix).textContent)),
      el("div", null, el("dt", null, "Expires"), el("dd", null, tokenExpiry(t))),
      el("div", null, el("dt", null, "Last used"), el("dd", null, t.last_used ? relTime(t.last_used) : "never")),
      el("div", null, el("dt", null, "Requests"), el("dd", {class:"num"}, fmtNum(t.requests))),
      el("div", null, el("dt", null, "Last IP"), el("dd", {class:"mono"}, t.last_ip ? String(t.last_ip) : "—")),
      el("div", null, el("dt", null, "Created"), el("dd", null, fmtDate(t.created_at))));
    list.appendChild(el("div", {class:"entry"},
      el("div", {class:"entry-head"},
        el("span", {class:"catno"}, "T" + ("0" + (i + 1)).slice(-2)),
        el("span", {class:"name"}, fmtString(t.name)),
        el("span", {class:"grow"}),
        tokenStatus(t)),
      el("div", {class:"entry-sub"}, fmtString(t.id)),
      facts,
      el("div", {class:"entry-actions"},
        el("button", {type:"button", class:"btn ghost sm", disabled: !!t.revoked, onclick:function(){ revokeToken(t); }}, "Revoke"),
        el("button", {type:"button", class:"btn ghost sm", onclick:function(){ setTokenExpiry(t); }}, "Expiry"),
        el("button", {type:"button", class:"btn danger sm", onclick:function(){ deleteToken(t); }}, "Delete"))));
  });
  return el("div", {class:"view"},
    el("section", {class:"panel"},
      el("div", {class:"panel-head"},
        el("h2", null, "Client credentials"),
        el("div", {class:"tools"}, el("button", {type:"button", class:"btn primary sm", onclick: openNewTokenModal}, "New token"))),
      list));
}
function mountTokens(tokens){
  if (window.matchMedia("(max-width:700px)").matches) return mountTokensStacked(tokens);
  var rows = tokens.map(function (t, i) {
    return [
      el("span", {class:"catno"}, "T" + ("0" + (i + 1)).slice(-2)),
      el("div", {class:"cell-main"},
        el("span", {class:"name"}, fmtString(t.name)),
        el("span", {class:"sub mono"}, fmtString(t.id))),
      el("span", {class:"mono"}, maskPrefix(t.prefix).textContent),
      tokenExpiry(t),
      t.last_used ? relTime(t.last_used) : el("span", {class:"muted"}, "never"),
      el("span", {class:"num"}, fmtNum(t.requests)),
      el("span", {class:"mono small muted"}, t.last_ip ? String(t.last_ip) : "—"),
      tokenStatus(t),
      el("div", {class:"row-actions"},
        el("button", {type:"button", class:"btn ghost sm", disabled: !!t.revoked, onclick:function(){ revokeToken(t); }}, "Revoke"),
        el("button", {type:"button", class:"btn ghost sm", onclick:function(){ setTokenExpiry(t); }}, "Expiry"),
        el("button", {type:"button", class:"btn danger sm", onclick:function(){ deleteToken(t); }}, "Delete"))
    ];
  });
  return el("div", {class:"view"},
    el("section", {class:"panel"},
      el("div", {class:"panel-head"},
        el("h2", null, "Client credentials"),
        el("div", {class:"tools"}, el("button", {type:"button", class:"btn primary sm", onclick: openNewTokenModal}, "New token"))),
      dataTable(null, ["No.", "Name", "Prefix", "Expires", "Last used", "Requests", "Last IP", "State", "Actions"],
        rows.length ? rows : [emptyStateRow(9, "No tokens yet.")], {right: [5], hideSm: [6]})));
}
function openNewTokenModal(){
  var nameInput = el("input", {class:"inp", type:"text", placeholder:"laptop-cli", autocomplete:"off", spellcheck:"false"});
  var expiry = el("select", {class:"inp"});
  [["30", "30 days"], ["1", "1 day"], ["7", "7 days"], ["90", "90 days"], ["365", "1 year"], ["", "No expiry"]].forEach(function (pair) {
    expiry.appendChild(el("option", {value: pair[0]}, pair[1]));
  });
  var errorNode = el("div", {class:"form-error", role:"alert", hidden:true});
  var createBtn = el("button", {type:"button", class:"btn primary", onclick: submit}, "Create token");
  var cancel = el("button", {type:"button", class:"btn ghost", onclick: closeModal}, "Cancel");
  openModal({title:"New token", body: el("div", {class:"stack"},
    el("div", {class:"field"}, el("label", null, "Name"), nameInput),
    el("div", {class:"field"}, el("label", null, "Expiry"), expiry),
    errorNode), actions:[cancel, createBtn]});
  async function submit(){
    var name = nameInput.value.trim();
    if (!name) { errorNode.textContent = "Name the token."; errorNode.hidden = false; nameInput.focus(); return; }
    createBtn.disabled = true;
    try {
      var body = {name: name, expires_in_days: expiry.value === "" ? null : Number(expiry.value)};
      var data = await api("/tokens", {method:"POST", body: body});
      closeModal(); renderRoute(); showCreatedToken(data);
    } catch (err) { errorNode.textContent = apiErrorMessage(err); errorNode.hidden = false; }
    finally { createBtn.disabled = false; }
  }
}
function showCreatedToken(data){
  var token = data && data.token ? String(data.token) : "";
  var copyBtn = el("button", {type:"button", class:"btn", onclick:function(){ copyText(token); }}, svgIcon("copy", 12), "Copy token");
  openModal({title:"Token created", body: el("div", {class:"stack"},
    el("p", {class:"small muted"}, "Shown once."),
    el("code", {class:"secret"}, token),
    el("div", {class:"row-between"}, copyBtn)),
    actions:[el("button", {type:"button", class:"btn primary", onclick: closeModal}, "Done")]});
}
async function revokeToken(t){
  if (!(await confirmDialog({title:"Revoke token", message:"Revoke " + fmtString(t.name) + "? Requests using it will be rejected immediately.", confirmLabel:"Revoke", danger:true}))) return;
  try { await api("/tokens/" + encodeURIComponent(t.id) + "/revoke", {method:"POST"}); toast("Token revoked.", "success"); renderRoute(); }
  catch (err) { toast(apiErrorMessage(err), "error"); }
}
async function deleteToken(t){
  if (!(await confirmDialog({title:"Delete token", message:"Delete " + fmtString(t.name) + " permanently?", confirmLabel:"Delete", danger:true}))) return;
  try { await api("/tokens/" + encodeURIComponent(t.id), {method:"DELETE"}); toast("Token deleted.", "success"); renderRoute(); }
  catch (err) { toast(apiErrorMessage(err), "error"); }
}
async function setTokenExpiry(t){
  var value = await promptDialog({title:"Set expiry", label:"Days from now (0 = never)", value:"30", type:"number", min:"0"});
  if (value === null) return;
  var days = Number(value);
  if (!isFinite(days) || days < 0 || Math.floor(days) !== days) { toast("Enter whole days (0 = never).", "error"); return; }
  try { await api("/tokens/" + encodeURIComponent(t.id) + "/expire", {method:"POST", body:{days: Math.floor(days)}}); toast("Expiry saved.", "success"); renderRoute(); }
  catch (err) { toast(apiErrorMessage(err), "error"); }
}
async function copyText(text){
  try { await navigator.clipboard.writeText(text); toast("Copied.", "success"); }
  catch (err) { toast("Copy failed; select the token manually.", "error"); }
}

// modelStateCell and healthLabel are top-level (not nested in mountModels) so
// paintHealth can rebuild them live during a sweep. They carry dataset hooks
// (stateId / healthId) for the in-place updates.
function modelStateCell(m, providerHidden){
  var mark;
  if (providerHidden) mark = statusMark("idle", "provider hidden");
  else if (m.hidden) {
    mark = statusMark("idle", m.auto_hidden ? "hidden · auto" : "hidden");
    if (m.auto_hidden) mark.title = "hidden after a failed check; returns after two passing checks";
  }
  else if (m.served) mark = statusMark("up", "served");
  else if (m.owner) {
    mark = statusMark("idle", "duplicate");
    mark.title = "served by " + m.owner + " first";
  }
  else mark = statusMark("warn", "not indexed");
  mark.classList.add("state-cell");
  mark.dataset.stateId = m.model;
  return mark;
}
function healthLabel(m){
  var p = m.health;
  if (!p) return el("span", {class:"muted small"}, "never");
  var attrs = {class:"health-cell", dataset:{healthId: m.model}};
  var checks = Number(p.checks) || 0;
  var tip = p.ok ? (p.ms ? "passed in " + p.ms + "ms" : "passed") : (p.error || "failed");
  if (checks > 1) tip += " · " + fmtNum(checks) + " checks";
  attrs["data-tip"] = tip;
  attrs.tabindex = "0";
  attrs["aria-label"] = p.ok ? "passed" : "failed: " + fmtString(p.error);
  return el("span", attrs,
    statusMark(p.ok ? "up" : "down", p.ok ? "ok" : "failed"),
    el("span", {class:"small muted"}, relTime(p.at).textContent + (p.ok && p.ms ? " · " + p.ms + "ms" : "")));
}
function mountModels(data){
  data = data || {};
  var groups = Array.isArray(data.groups) ? data.groups : [];
  var total = Number(data.total) || 0, hiddenTotal = Number(data.hidden) || 0;
  var view = el("div", {class:"view"});

  var hits = el("span", {class:"badge-num", id:"models-hits"});
  var probing = data.probing || {};
  var healthAllBtn = el("button", {type:"button", class:"btn ghost sm", id:"health-all", "aria-label":"Check every served model",
    onclick:function(){ startHealth([], this); }}, "Health all");
  healthAllBtn.disabled = !!probing.running;
  var statusBadge = el("span", {class:"badge-num", id:"health-status"});
  var failedModels = Array.isArray(data.failed_models) ? data.failed_models : [];
  statusBadge.textContent = probing.running
    ? "checking " + fmtNum(probing.done) + " / " + fmtNum(probing.total)
    : "";
  var hideFailedBtn = failedModels.length
    ? el("button", {type:"button", class:"btn danger sm", id:"hide-failed-btn", "aria-label":"Hide " + failedModels.length + " failing models",
        onclick:function(){ hideFailed(failedModels); }}, "Hide failed (" + failedModels.length + ")")
    : null;
  var filterInput = el("input", {class:"inp model-filter", type:"search", placeholder:"filter model, slug or provider",
    "aria-label":"Filter models", autocomplete:"off", spellcheck:"false"});
  filterInput.value = state.models.filter || "";
  filterInput.addEventListener("input", function () {
    state.models.filter = filterInput.value;
    paint();
  });
  var body = el("div");
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head tools-wrap"},
      el("h2", null, "Catalog"),
      el("div", {class:"tools"}, statusBadge, hits, hideFailedBtn, healthAllBtn, filterInput)),
    body));

  function matches(m, q){
    var hay = (m.model + " " + fmtString(m.slug) + " " + fmtString(m.aa_name) + " " + fmtString(m.provider)).toLowerCase();
    return hay.indexOf(q) >= 0;
  }
  function sourceWord(m){
    return m.source === "override" ? "override" : (m.source === "env" ? "env" : "auto");
  }

  function slugCell(m){
    if (!m.slug) return el("span", {class:"muted"}, "no AA entry");
    return el("span", null,
      el("span", {class:"mono small"}, m.slug),
      el("span", {class:"model-src"}, " · " + sourceWord(m)));
  }
  function toggleFor(m){
    var toggle = el("input", {type:"checkbox", checked: !m.hidden,
      "aria-label": (m.hidden ? "Show " : "Hide ") + m.model});
    toggle.addEventListener("change", function () {
      setModelHidden([m.model], !toggle.checked, toggle);
    });
    return toggle;
  }
  // checksSwitch toggles scheduled probing for one provider straight from the
  // Models page; the Providers page owns the same preference.
  function checksSwitch(g){
    var toggle = el("input", {type:"checkbox", checked: !g.no_health,
      "aria-label":"Scheduled checks for " + g.provider});
    var word = el("span", null, g.no_health ? "checks off" : "checks on");
    toggle.addEventListener("change", function () {
      var enabled = toggle.checked;
      word.textContent = enabled ? "checks on" : "checks off";
      setProviderChecks(g, !enabled, toggle, word);
    });
    return el("label", {class:"switch", title:"Scheduled health for this provider"}, toggle, el("span", {class:"track"}), word);
  }

  async function setProviderChecks(g, noHealth, toggle, word){
    toggle.disabled = true;
    var order = groups.map(function (x) { return x.addr; });
    var hidden = groups.filter(function (x) { return x.hidden; }).map(function (x) { return x.addr; });
    var noHealthList = groups.filter(function (x) { return x.addr === g.addr ? noHealth : x.no_health; })
      .map(function (x) { return x.addr; });
    try {
      await api("/providers", {method:"PUT", body:{order: order, hidden: hidden, no_health: noHealthList}});
      g.no_health = noHealth;
      toast(noHealth ? "Scheduled checks off for " + g.provider + "." : "Scheduled checks on for " + g.provider + ".", "success");
    } catch (err) {
      toast(apiErrorMessage(err), "error");
      g.no_health = !noHealth;
      if (toggle) toggle.checked = !noHealth;
      if (word) word.textContent = g.no_health ? "checks off" : "checks on";
    } finally {
      if (toggle) toggle.disabled = false;
    }
  }


  function healthBtn(m){
    return el("button", {type:"button", class:"btn ghost sm", "aria-label":"Check " + m.model,
      onclick:function(){ startHealth([m.model], this); }}, "Health");
  }
  function slugBtn(m){
    return el("button", {type:"button", class:"btn ghost sm", "aria-label":"Override AA slug for " + m.model,
      onclick:function(){ openAliasModal(m.model, fmtString(m.slug)); }}, "AA slug");
  }
  function row(m, i){
    return [
      el("span", {class:"catno"}, "C" + ("0" + (i + 1)).slice(-2)),
      el("span", {class:"mono model-id"}, m.model),
      slugCell(m),
      healthLabel(m),
      modelStateCell(m, m.provider_hidden),
      el("label", {class:"switch"}, toggleFor(m), el("span", {class:"track"})),
      el("div", {class:"row-actions"}, healthBtn(m), slugBtn(m))
    ];
  }
  function stackedRow(m, i){
    var words = el("label", {class:"switch"}, toggleFor(m), el("span", {class:"track"}),
      el("span", {class:"state-word", dataset:{stateId: m.model}}, m.hidden ? (m.auto_hidden ? "hidden · auto" : "hidden") : "shown"));
    // The switch carries the served word on phones, so the state mark only
    // speaks when the provider itself is hidden (a state the switch cannot fix).
    return el("div", {class:"entry"},
      el("div", {class:"model-head"},
        el("span", {class:"catno"}, "C" + ("0" + (i + 1)).slice(-2)),
        el("span", {class:"mono model-id"}, m.model),
        m.provider_hidden ? statusMark("idle", "provider hidden") : null),
      el("div", {class:"entry-sub"}, m.slug ? (m.slug + " · " + sourceWord(m)) : "no AA entry"),
      el("div", {class:"entry-sub"}, healthLabel(m)),
      el("div", {class:"model-actions"}, words, el("div", {class:"row-actions"}, healthBtn(m), slugBtn(m))));
  }

  function paint(){
    var q = String(state.models.filter || "").trim().toLowerCase();
    var stacked = window.matchMedia("(max-width:700px)").matches;
    var shown = 0, panels = [], counter = 0;
    groups.forEach(function (g) {
      var list = (g.models || []).filter(function (m) { return matches(m, q); });
      if (!list.length) return;
      shown += list.length;
      list.forEach(function (m) { m.provider_hidden = !!g.hidden; });
      var tools = el("div", {class:"tools"},
        checksSwitch(g),
        el("button", {type:"button", class:"btn ghost sm", disabled: !!probing.running,
          "aria-label":"Check provider " + fmtString(g.provider) + " now",
          title:"Check this provider now, even if scheduled checks are off",
          onclick:function(){ startHealthProvider(g.addr, this); }}, "Health"),
        statusMark(g.hidden ? "idle" : (g.up ? "up" : "down"), g.hidden ? "provider hidden" : (g.up ? "serving" : "down")),
        el("span", {class:"badge-num"}, list.length + (list.length === 1 ? " model" : " models")));
      var head = el("div", {class:"panel-head"},
        el("h2", null, fmtString(g.provider), el("span", {class:"small muted"}, "  " + originWord(g))),
        tools);
      var inner;
      if (stacked) {
        inner = el("div", {class:"ledger"});
        list.forEach(function (m) { inner.appendChild(stackedRow(m, counter++)); });
      } else {
        inner = dataTable(null, ["No.", "Model", "AA slug", "Health", "State", "Shown", "Actions"],
          list.map(function (m) { return row(m, counter++); }), {hideSm: [2], right: [5], className: "model-tbl"});
      }
      panels.push(el("section", {class:"panel"}, head, inner));
    });
    hits.textContent = q ? (shown + " of " + total + " models") : (total + " models · " + hiddenTotal + " hidden");
    if (!panels.length) {
      body.replaceChildren(el("div", {class:"empty"}, q ? "No model matches this filter." : "No models in the catalog."));
      return;
    }
    body.replaceChildren.apply(body, panels);
  }
  paint();
  if (probing.running) pollHealth();
  return view;
}

var healthPoll = null;
async function startHealth(models, btn){
  if (btn) btn.disabled = true;
  try {
    await api("/health", {method:"POST", body:{models: models}});
    toast(models.length ? "Checking model…" : "Checking every served model…", "info");
    renderRoute();
    pollHealth();
  } catch (err) {
    toast(apiErrorMessage(err), "error");
    if (btn) btn.disabled = false;
  }
}
// startHealthProvider is the manual override: check one provider now even when
// its scheduled checks are off.
async function startHealthProvider(addr, btn){
  if (btn) btn.disabled = true;
  try {
    await api("/health", {method:"POST", body:{provider: addr}});
    toast("Checking provider models…", "info");
    renderRoute();
    pollHealth();
  } catch (err) {
    toast(apiErrorMessage(err), "error");
    if (btn) btn.disabled = false;
  }
}
// pollHealth refreshes health cells in place: no route re-render, so scroll,
// filter text and focus survive a sweep.
function pollHealth(){
  if (healthPoll) clearTimeout(healthPoll);
  healthPoll = setTimeout(async function(){
    if (state.route !== "models") { healthPoll = null; return; }
    try {
      var data = await api("/models");
      var p = data.probing || {};
      if (!p.running) {
        // Sweep finished: repaint the route so stats, served/hidden states,
        // and the Hide-failed button (fresh closure list) are all current.
        healthPoll = null;
        renderRoute();
        return;
      }
      paintHealth(data);
      pollHealth();
    } catch (err) {
      healthPoll = null;
      if (!(err && err.status === 401)) toast(apiErrorMessage(err), "error");
    }
  }, 2500);
}
function paintHealth(data){
  var groups = Array.isArray(data.groups) ? data.groups : [];
  var probing = data.probing || {};
  var running = !!probing.running;
  var status = document.getElementById("health-status");
  if (status) {
    status.textContent = running
      ? "checking " + fmtNum(probing.done) + " / " + fmtNum(probing.total)
      : "";
  }
  var allBtn = document.getElementById("health-all");
  if (allBtn) allBtn.disabled = running;
  // Per-row Health buttons (and the provider Health buttons in the group
  // headers) share the running state: a second sweep would 409 anyway.
  document.querySelectorAll("#view button").forEach(function (b) {
    if (b.textContent === "Health") b.disabled = running;
  });

  var hits = document.getElementById("models-hits");
  if (hits) {
    var q = String(state.models.filter || "").trim().toLowerCase();
    var shownCount = 0;
    if (q) groups.forEach(function (g) {
      (g.models || []).forEach(function (m) {
        var hay = (m.model + " " + fmtString(m.slug) + " " + fmtString(m.aa_name) + " " + fmtString(m.provider)).toLowerCase();
        if (hay.indexOf(q) >= 0) shownCount++;
      });
    });
    hits.textContent = q
      ? (shownCount + " of " + fmtNum(data.total || 0) + " models")
      : (fmtNum(data.total || 0) + " models · " + fmtNum(data.hidden || 0) + " hidden");
  }

  var cells = document.querySelectorAll("#view .health-cell");
  var stateCells = document.querySelectorAll("#view .state-cell");
  var wordCells = document.querySelectorAll("#view .state-word");
  groups.forEach(function (g) {
    (g.models || []).forEach(function (m) {
      var fresh = healthLabel(m);
      for (var i = 0; i < cells.length; i++) {
        if (cells[i].dataset && cells[i].dataset.healthId === m.model) {
          cells[i].replaceChildren.apply(cells[i], Array.prototype.slice.call(fresh.cloneNode(true).childNodes));
          if (fresh.getAttribute("data-tip")) {
            cells[i].setAttribute("data-tip", fresh.getAttribute("data-tip"));
            cells[i].setAttribute("tabindex", "0");
          } else {
            cells[i].removeAttribute("data-tip");
            cells[i].removeAttribute("tabindex");
          }
        }
      }
      for (var j = 0; j < stateCells.length; j++) {
        if (stateCells[j].dataset && stateCells[j].dataset.stateId === m.model) {
          var freshState = modelStateCell(m, g.hidden);
          stateCells[j].replaceChildren.apply(stateCells[j], Array.prototype.slice.call(freshState.childNodes));
          if (freshState.title) stateCells[j].title = freshState.title;
          else stateCells[j].removeAttribute("title");
        }
      }
      for (var k = 0; k < wordCells.length; k++) {
        if (wordCells[k].dataset && wordCells[k].dataset.stateId === m.model) {
          wordCells[k].textContent = m.hidden ? (m.auto_hidden ? "hidden · auto" : "hidden") : "shown";
        }
      }
    });
  });

  var failed = Array.isArray(data.failed_models) ? data.failed_models : [];
  var hideBtn = document.getElementById("hide-failed-btn");
  if (!hideBtn && failed.length && allBtn && allBtn.parentNode) {
    hideBtn = el("button", {type:"button", class:"btn danger sm", id:"hide-failed-btn",
      "aria-label":"Hide " + failed.length + " failing models",
      onclick:function(){ hideFailed(failed); }}, "Hide failed (" + failed.length + ")");
    allBtn.parentNode.insertBefore(hideBtn, allBtn);
  }
  if (hideBtn) {
    hideBtn.textContent = "Hide failed (" + failed.length + ")";
    hideBtn.disabled = !failed.length;
    hideBtn.setAttribute("aria-label", "Hide " + failed.length + " failing models");
    // Rebind with the fresh list: the mount-time closure goes stale as soon
    // as a sweep fails new models.
    hideBtn.onclick = function () { hideFailed(failed); };
  }
}

async function hideFailed(models){
  if (!models.length) return;
  var list = models.length === 1 ? models[0] : models.length + " models";
  if (!(await confirmDialog({title:"Hide failing models", message:"Hide " + list + "? They leave /v1/models and routing, and come back on their own after two passing checks.", confirmLabel:"Hide", danger:true}))) return;
  try {
    await api("/models", {method:"PUT", body:{models: models, hidden: true, auto: true}});
    state.rankings.data = null;
    toast("Hid " + fmtNum(models.length) + " failing model(s).", "success");
    renderRoute();
  } catch (err) { toast(apiErrorMessage(err), "error"); }
}

async function setModelHidden(models, hidden, toggle){
  if (toggle) toggle.disabled = true;
  try {
    await api("/models", {method:"PUT", body:{models: models, hidden: hidden}});
    // The catalog changed: drop the cached AA boards so the next Routing
    // mount refetches instead of repainting hidden models.
    state.rankings.data = null;
    toast(hidden ? "Model hidden." : "Model shown.", "success");
    renderRoute();
  } catch (err) {
    toast(apiErrorMessage(err), "error");
    if (toggle) { toggle.checked = !hidden; toggle.disabled = false; }
  }
}

function mountAliases(data){
  state.aliasesData = data;
  var matched = Array.isArray(data.matched) ? data.matched : [];
  var unmatched = Array.isArray(data.unmatched) ? data.unmatched : [];
  var source = data.source || {}, storeMap = source.store || {}, envMap = source.env || {};
  var view = el("div", {class:"view"});

  var rows = matched.map(function (item, i) {
    var inStore = Object.prototype.hasOwnProperty.call(storeMap, item.model);
    var inEnv = Object.prototype.hasOwnProperty.call(envMap, item.model);
    var origin = inStore ? "override" : (inEnv ? "env" : "auto");
    var actions = el("div", {class:"row-actions"},
      el("button", {type:"button", class:"btn ghost sm", "aria-label":"Override AA slug for " + item.model,
        onclick:function(){ openAliasModal(item.model, item.slug); }}, "Override"));
    if (inStore) actions.appendChild(el("button", {type:"button", class:"btn danger sm",
      "aria-label":"Remove override for " + item.model, onclick:function(){ removeAlias(item.model); }}, "Remove"));
    return [
      el("span", {class:"catno"}, "M" + ("0" + (i + 1)).slice(-2)),
      el("span", {class:"mono model-id"}, fmtString(item.model)),
      el("span", {class:"mono small"}, fmtString(item.slug)),
      el("span", null, fmtString(item.name)),
      el("span", {class:"small muted"}, origin),
      actions
    ];
  });
  var matchedBody;
  if (window.matchMedia("(max-width:700px)").matches) {
    // Phones get stacked entries: the model id owns the line and the slug sits
    // under it, so neither column is squeezed into three-letter wraps.
    var ledger = el("div", {class:"ledger"});
    if (!matched.length) ledger.appendChild(el("div", {class:"empty"}, "No models matched yet."));
    matched.forEach(function (item, i) {
      var inStore = Object.prototype.hasOwnProperty.call(storeMap, item.model);
      var inEnv = Object.prototype.hasOwnProperty.call(envMap, item.model);
      var origin = inStore ? "override" : (inEnv ? "env" : "auto");
      var actions = el("div", {class:"model-actions"},
        el("div", {class:"row-actions"},
          el("button", {type:"button", class:"btn ghost sm", onclick:function(){ openAliasModal(item.model, item.slug); }}, "Override"),
          inStore ? el("button", {type:"button", class:"btn danger sm", onclick:function(){ removeAlias(item.model); }}, "Remove") : null),
        null);
      ledger.appendChild(el("div", {class:"entry"},
        el("div", {class:"model-head"},
          el("span", {class:"catno"}, "M" + ("0" + (i + 1)).slice(-2)),
          el("span", {class:"mono model-id"}, fmtString(item.model))),
        el("div", {class:"entry-sub"}, fmtString(item.slug) + " · " + origin),
        el("div", {class:"entry-sub"}, fmtString(item.name)),
        actions));
    });
    matchedBody = ledger;
  } else {
    matchedBody = dataTable(null, ["No.", "Model", "AA slug", "AA name", "Source", "Actions"],
      rows.length ? rows : [emptyStateRow(6, "No models matched yet.")], {hideSm: [3, 4]});
  }
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"},
      el("h2", null, "Matched models"),
      el("div", {class:"tools"},
        el("span", {class:"badge-num"}, rows.length + " matched"),
        el("button", {type:"button", class:"btn ghost sm", onclick:function(){ openAliasModal("", ""); }}, "Add alias"))),
    matchedBody));

  var ledger = el("div", {class:"ledger"});
  if (!unmatched.length) ledger.appendChild(el("div", {class:"empty"}, "Every served model is matched."));
  else unmatched.forEach(function (model) {
    ledger.appendChild(el("div", {class:"ledger-row"},
      el("span", {class:"catno"}, "N" + ("0" + (ledger.childNodes.length + 1)).slice(-2)),
      el("span", {class:"id"}, String(model)),
      el("button", {type:"button", class:"btn ghost sm", onclick:function(){ openAliasModal(String(model), ""); }}, "Map to slug")));
  });
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"},
      el("h2", null, "Unmatched"),
      el("div", {class:"tools"}, statusMark(unmatched.length ? "warn" : "up", unmatched.length ? unmatched.length + " open" : "complete"))),
    ledger));
  return view;
}
function openAliasModal(prefillModel, prefillSlug){
  var candidates = Array.isArray(state.aliasesData && state.aliasesData.candidates) ? state.aliasesData.candidates : [];
  var storeMap = (state.aliasesData && state.aliasesData.source && state.aliasesData.source.store) || {};
  var editing = !!prefillModel;
  var hasOverride = editing && Object.prototype.hasOwnProperty.call(storeMap, prefillModel);
  var modelInput = el("input", {class:"inp", type:"text", value: prefillModel || "", placeholder:"proxy model id",
    autocomplete:"off", spellcheck:"false", readonly: editing});
  var slugInput = el("input", {class:"inp", type:"text", value: prefillSlug || "", placeholder:"aa-model-slug",
    autocomplete:"off", spellcheck:"false", list:"alias-slugs"});
  var list = el("datalist", {id:"alias-slugs"});
  candidates.forEach(function (c) { list.appendChild(el("option", {value: fmtString(c.slug)}, fmtString(c.name))); });
  var errorNode = el("div", {class:"form-error", role:"alert", hidden:true});
  var saveBtn = el("button", {type:"button", class:"btn primary", onclick: submit}, "Save override");
  var cancel = el("button", {type:"button", class:"btn ghost", onclick: closeModal}, "Cancel");
  var actions = [cancel];
  if (hasOverride) actions.push(el("button", {type:"button", class:"btn danger",
    onclick: function(){ closeModal(); removeAlias(prefillModel); }}, "Clear override"));
  actions.push(saveBtn);
  openModal({title: editing ? "Override AA slug" : "Map model to slug", body: el("div", {class:"stack"},
    el("p", {class:"small muted", style:"margin:0"}, editing
      ? "Stored overrides replace the automatic match for this model."
      : "Bind a proxy model id to an Artificial Analysis slug."),
    el("div", {class:"field"}, el("label", null, "Proxy model"), modelInput),
    el("div", {class:"field"}, el("label", null, "AA slug"), slugInput, list),
    errorNode), actions: actions});
  async function submit(){
    var model = modelInput.value.trim(), slug = slugInput.value.trim();
    if (!model || !slug) { errorNode.textContent = "Both fields are required."; errorNode.hidden = false; return; }
    saveBtn.disabled = true;
    try { await api("/aliases", {method:"POST", body:{model: model, slug: slug}}); closeModal(); toast("Alias saved.", "success"); renderRoute(); }
    catch (err) { errorNode.textContent = apiErrorMessage(err); errorNode.hidden = false; saveBtn.disabled = false; }
  }
}
async function removeAlias(model){
  if (!(await confirmDialog({title:"Remove alias", message:"Remove the stored mapping for " + fmtString(model) + "?", confirmLabel:"Remove", danger:true}))) return;
  try { await api("/aliases?model=" + encodeURIComponent(model), {method:"DELETE"}); toast("Alias removed.", "success"); renderRoute(); }
  catch (err) { toast(apiErrorMessage(err), "error"); }
}

function routeByCategory(cat, routes){
  for (var i = 0; i < routes.length; i++) if (routes[i].category === cat) return routes[i];
  return null;
}
function boardCategory(key){
  if (String(key).indexOf("auto-") !== 0) return "";
  return String(key).slice(5);
}
// Builds the Auto routes config panel and the (lazy) AA boards panel for the
// merged Routing page. Boards fetch only when first opened.
function mountRoutesBoards(routesData, routeOrders){
  routeOrders = routeOrders || {};
  var routes = Array.isArray(routesData && routesData.routes) ? routesData.routes : [];
  var available = Array.isArray(routesData && routesData.available) ? routesData.available : [];
  state.rankings.routes = routes;
  state.rankings.available = available;

  var warnHost = el("div", {class:"stack"});
  var metaHost = el("div");
  var boardsHost = el("div");
  var routesHost = el("div");
  var boardsPanel = el("section", {class:"panel", id:"boards-panel", hidden: !state.rankings.open},
    warnHost, metaHost, boardsHost);
  var boardsBtn = el("button", {type:"button", class:"btn ghost sm", "data-boards-toggle":"", "aria-expanded": String(!!state.rankings.open),
    onclick:function(){ toggleBoards(); }}, state.rankings.open ? "Hide AA rankings" : "View AA rankings");
  // Inline add composer lives in the panel head; paintRoutes() re-renders it
  // as routes are added/forgotten. composerHost is its mount point.
  var composerHost = el("span", {class:"route-add-inline"});
  var expandedModels = {};
  var addPickCat = "";
  var addMinVal = "0";
  var routesPanel = el("section", {class:"panel"},
    el("div", {class:"panel-head tools-wrap"},
      el("h2", null, "Auto routes"),
      el("div", {class:"tools"}, composerHost, boardsBtn)),
    routesHost);

  function paintMeta(data, extraBits){
    var source = (data && data.source) || {};
    warnHost.replaceChildren();
    if (Array.isArray(data && data.warnings)) data.warnings.forEach(function (w) {
      warnHost.appendChild(el("div", {class:"note warn"}, statusMark("warn", "warning"), el("span", null, String(w))));
    });
    var metaBits = [
      el("span", null, "tier " + fmtString(source.tier)),
      el("span", null, "index v" + fmtString(source.index_version)),
      el("span", null, "fetched " + fmtString(source.fetched_at ? fmtDate(source.fetched_at).textContent : "—")),
      el("span", null, fmtNum(data.matched_models) + " / " + fmtNum(data.catalog_models) + " matched"),
      el("span", null, "budget " + fmtNum(source.budget_left))
    ];
    if (source.benchmarks_models) {
      metaBits.splice(3, 0, el("span", null, "benchmarks " + fmtNum(source.benchmarks_models) + " models · " + relSeconds(source.benchmarks_age_seconds) + " old"));
    }
    if (extraBits) metaBits = metaBits.concat(extraBits);
    metaHost.replaceChildren(el("div", {class:"meta-strip"}, metaBits));
  }

  async function loadBoards(){
    var d = await api("/rankings?category=all&limit=" + encodeURIComponent(String(state.rankings.limit)) + "&include_auto=1");
    state.rankings.data = d;
    paintMeta(d);
    paintBoards();
  }

  // Re-read boards after a route or rows change. No-op until boards were
  // loaded once — the merged page does not fetch them up front.
  async function refreshBoards(){
    if (!state.rankings.data) return;
    try { await loadBoards(); } catch (err) { /* the route change already succeeded */ }
  }

  async function toggleBoards(forceOpen){
    var open = forceOpen === true ? true : !state.rankings.open;
    state.rankings.open = open;
    boardsPanel.hidden = !open;
    boardsBtn.setAttribute("aria-expanded", String(open));
    boardsBtn.textContent = open ? "Hide AA rankings" : "View AA rankings";
    if (!open) return;
    if (!state.rankings.data) {
      boardsHost.replaceChildren(spinner());
      try { await loadBoards(); }
      catch (err) {
        boardsHost.replaceChildren(el("div", {class:"note bad"}, statusMark("down", "error"),
          el("span", null, "Could not load AA boards. " + apiErrorMessage(err))));
      }
    } else {
      // Remounts build fresh hosts, so repaint meta/warnings from cache too.
      paintMeta(state.rankings.data);
      paintBoards();
      if (forceOpen === true) {
        // Arriving on the page (mount/alias): refresh like the old Rankings
        // page did per visit. Failure keeps the cached paint.
        try { await loadBoards(); } catch (err) {}
      }
    }
  }

  function routeForBoard(key){
    for (var i = 0; i < state.rankings.routes.length; i++) {
      var r = state.rankings.routes[i];
      if (r.board === key) return r;
    }
    return null;
  }

  function targetNodes(r){
    if (!r || !r.enabled) return [el("span", {class:"muted"}, "paused")];
    if (r.target) {
      return [
        el("span", {class:"mono"}, fmtString(r.target)),
        el("span", {class:"small muted"}, " · " + fmtNum(Number(r.target_score).toFixed(1)))
      ];
    }
    return [statusMark("warn", fmtString(r.reason || "no model clears the bar"))];
  }

  function scoreMax(r){
    var unit = r && r.unit ? String(r.unit) : "";
    return (unit === "index" || unit === "score" || unit === "%" || unit === "") ? 100 : 1000000;
  }

  function scoreInputFor(r, enabled){
    var input = el("input", {class:"inp route-score", type:"number", min:"0", max:String(scoreMax(r)), step:"1",
      placeholder:"0", "aria-label":"Minimum " + r.label + " score", value: r.min_score ? String(r.min_score) : ""});
    input.disabled = !enabled;
    if (!enabled) input.hidden = true;
    var timer = null;
    function commit(){
      var min = Math.max(0, Math.min(scoreMax(r), Number(input.value) || 0));
      clearTimeout(timer);
      saveRoute(r, true, min, {quiet:true});
    }
    input.addEventListener("input", function(){ clearTimeout(timer); timer = setTimeout(commit, 550); });
    input.addEventListener("change", commit);
    return input;
  }

  // Per-route expander: shows the route's candidate models and their
  // statuses inline (data from this mount's /routing payload). Toggles only
  // its own detail row — a full paintRoutes() would recreate the composer,
  // row score inputs and the focused button underneath the operator.
  function modelsBtnFor(r){
    var open = !!expandedModels[r.category];
    var btn = el("button", {type:"button", class:"btn ghost sm route-models-btn",
      "aria-expanded": String(open),
      "aria-label": (open ? "Hide" : "Show") + " models and statuses for " + r.label,
      title: "Models and statuses for this route",
      onclick:function(){
        var nowOpen = !expandedModels[r.category];
        expandedModels[r.category] = nowOpen;
        btn.setAttribute("aria-expanded", String(nowOpen));
        btn.setAttribute("aria-label", (nowOpen ? "Hide" : "Show") + " models and statuses for " + r.label);
        var row = btn.closest("[data-cat]");
        if (!row) return;
        if (row.tagName === "TR") {
          var nxt = row.nextElementSibling;
          if (nowOpen) {
            if (!nxt || !nxt.classList.contains("route-detail")) {
              row.parentNode.insertBefore(
                el("tr", {class:"route-detail"}, el("td", {colspan:"6"}, detailBodyFor(r))),
                row.nextSibling);
            }
          } else if (nxt && nxt.classList.contains("route-detail")) {
            nxt.remove();
          }
        } else {
          var det = row.querySelector(":scope > .stack");
          if (nowOpen) { if (!det) row.appendChild(detailBodyFor(r)); }
          else if (det) { det.remove(); }
        }
      }},
      "Models", el("span", {class:"chev", "aria-hidden":"true"}, " ▾"));
    return btn;
  }

  function detailBodyFor(r){
    var ro = routeOrders[r.category];
    var body = el("div", {class:"stack"});
    if (!ro || !(ro.candidates || []).length) {
      body.appendChild(el("div", {class:"empty"}, "No candidates recorded for this route yet."));
      return body;
    }
    body.appendChild(routingCandidateTable(ro.candidates));
    if (ro.candidates_total > ro.candidates.length) {
      body.appendChild(el("p", {class:"small muted"}, "+" + fmtNum(ro.candidates_total - ro.candidates.length) + " more candidates below the fold."));
    }
    return body;
  }

  function enabledRow(r, i){
    var toggle = el("input", {type:"checkbox", checked: true, "aria-label":"Auto route " + r.label});
    var score = scoreInputFor(r, true);
    var target = el("span", {class:"route-target"}, targetNodes(r));
    toggle.addEventListener("change", function(){ saveRoute(r, toggle.checked, Number(score.value) || 0); });
    if (window.matchMedia("(max-width:700px)").matches) {
      var parts = [
        el("div", {class:"model-head"},
          el("span", {class:"catno"}, "A" + ("0" + (i + 1)).slice(-2)),
          el("span", {class:"name"}, fmtString(r.label)),
          el("span", {class:"grow"}),
          el("span", null, "on")),
        el("div", {class:"entry-sub"}, target),
        el("div", {class:"model-actions"},
          el("div", {class:"row-actions"}, modelsBtnFor(r), score),
          el("label", {class:"switch"}, toggle, el("span", {class:"track"})))
      ];
      if (expandedModels[r.category]) parts.push(detailBodyFor(r));
      return el("div", {class:"entry", dataset:{cat:r.category}}, parts);
    }
    return el("tr", {dataset:{cat:r.category}},
      el("td", null, modelsBtnFor(r)),
      el("td", null, el("span", {class:"catno"}, "A" + ("0" + (i + 1)).slice(-2))),
      el("td", null, el("span", {class:"name"}, fmtString(r.label)),
        el("span", {class:"small muted"}, " · " + (r.unit ? fmtString(r.unit) : "score"))),
      el("td", null, el("label", {class:"switch"}, toggle, el("span", {class:"track"}), el("span", null, "on"))),
      el("td", null, score),
      el("td", {class:"route-target"}, target));
  }

  function pausedRow(r){
    var resume = el("button", {type:"button", class:"btn primary sm", onclick:function(){ saveRoute(r, true, Number(r.min_score) || 0); }}, "Resume");
    var forget = el("button", {type:"button", class:"btn ghost sm", title:"Remove this route",
      "aria-label":"Remove route " + r.label, onclick:function(){ forgetRoute(r); }}, "Forget");
    return el("div", {class:"paused-row", dataset:{cat:r.category}},
      el("span", {class:"name"}, fmtString(r.label)),
      el("span", {class:"small muted mono"}, "≥ " + fmtNum(r.min_score || 0) + (r.unit ? " " + fmtString(r.unit) : "")),
      el("span", {class:"grow"}),
      forget, resume);
  }

  async function forgetRoute(r){
    try {
      await api("/autoroutes/" + encodeURIComponent(r.category), {method:"DELETE"});
      delete expandedModels[r.category];
      state.rankings.routes = state.rankings.routes.filter(function(x){ return x.category !== r.category; });
      paintRoutes();
      await refreshBoards();
      toast("Route " + r.label + " removed.", "success");
    } catch (err) {
      toast(apiErrorMessage(err), "error");
    }
  }

  function paintRoutes(){
    var enabled = state.rankings.routes.filter(function(r){ return r.enabled; });
    var paused = state.rankings.routes.filter(function(r){ return !r.enabled; });
    var out = el("div");

    if (!enabled.length) {
      out.appendChild(el("div", {class:"empty"}, "No auto routes yet — add a category above."));
    } else if (window.matchMedia("(max-width:700px)").matches) {
      var ledger = el("div", {class:"ledger"});
      enabled.forEach(function(r, i){ ledger.appendChild(enabledRow(r, i)); });
      out.appendChild(ledger);
    } else {
      var head = el("thead", null, el("tr", null,
        ["Models", "No.", "Category", "Route", "Min score", "Target"].map(function(h){ return el("th", null, h); })));
      var rows = [];
      enabled.forEach(function(r, i){
        rows.push(enabledRow(r, i));
        if (expandedModels[r.category]) {
          rows.push(el("tr", {class:"route-detail"}, el("td", {colspan:"6"}, detailBodyFor(r))));
        }
      });
      var tbody = el("tbody", null, rows);
      out.appendChild(el("div", {class:"tbl-wrap"}, el("table", {class:"tbl route-tbl"}, head, tbody)));
    }

    if (paused.length) {
      out.appendChild(el("div", {class:"paused-head"}, "Paused"));
      var list = el("div", {class:"paused-list"});
      paused.forEach(function(r){ list.appendChild(pausedRow(r)); });
      out.appendChild(list);
    }

    paintComposer();
    routesHost.replaceChildren(out);
  }

  // Inline add-route composer in the panel head: every routable board that
  // has no route yet. Re-rendered by paintRoutes() as routes change.
  function paintComposer(){
    var configured = {};
    state.rankings.routes.forEach(function(r){ configured[r.category] = true; });
    var options = state.rankings.available.filter(function(a){ return !configured[a.category]; });
    composerHost.replaceChildren();
    if (!options.length) {
      composerHost.appendChild(el("span", {class:"small muted"}, "Every board already has a route."));
      return;
    }
    var pick = el("select", {class:"inp", "aria-label":"Category to route"});
    var groups = {computed:"Computed capability", index:"AA index", benchmark:"Benchmark", operational:"Operational"};
    var byGroup = {};
    options.forEach(function(a){
      var g = a.group && groups[a.group] ? a.group : "benchmark";
      if (!byGroup[g]) byGroup[g] = [];
      byGroup[g].push(a);
    });
    ["computed","index","benchmark","operational"].forEach(function(g){
      if (!byGroup[g]) return;
      var og = el("optgroup", {label: groups[g]});
      byGroup[g].forEach(function(a){
        og.appendChild(el("option", {value: a.category},
          fmtString(a.label) + (a.unit && a.unit !== "score" ? " · " + a.unit : "")));
      });
      pick.appendChild(og);
    });
    if (options.some(function(a){ return a.category === addPickCat; })) pick.value = addPickCat;
    var min = el("input", {class:"inp route-score", type:"number", min:"0", max:"100", step:"1", placeholder:"min", value:addMinVal, "aria-label":"Minimum score for the new route",
      oninput:function(){ addMinVal = min.value; }});
    function syncMax(){
      var chosen = null;
      options.forEach(function(a){ if (a.category === pick.value) chosen = a; });
      min.max = chosen && (chosen.unit === "index" || chosen.unit === "score" || chosen.unit === "%" || !chosen.unit) ? "100" : "1000000";
    }
    pick.addEventListener("change", function(){ addPickCat = pick.value; syncMax(); });
    syncMax();
    var add = el("button", {type:"button", class:"btn primary sm", onclick:function(){
      var chosen = null;
      options.forEach(function(a){ if (a.category === pick.value) chosen = a; });
      if (!chosen) return;
      var route = {category: chosen.category, label: chosen.label, unit: chosen.unit, enabled: true, min_score: Math.max(0, Number(min.value) || 0)};
      saveRoute(route, true, route.min_score, {creating:true});
      addMinVal = "0";
    }}, "Add route");
    composerHost.appendChild(el("label", {class:"toolbar-field"}, "Category", pick));
    composerHost.appendChild(min);
    composerHost.appendChild(add);
  }

  async function saveRoute(route, enabled, minScore, opts){
    opts = opts || {};
    try {
      var res = await api("/autoroutes", {method:"PUT", body:{category: route.category, enabled: enabled, min_score: minScore}});
      var updated = (res && res.route) || null;
      if (updated) {
        route.enabled = updated.enabled;
        route.min_score = updated.min_score;
        route.target = updated.target;
        route.target_score = updated.target_score;
        route.reason = updated.reason;
        route.label = updated.label || route.label;
        route.unit = updated.unit || route.unit;
      }
      if (!enabled) delete expandedModels[route.category];
      if (!opts.quiet) {
        toast(enabled ? "Auto route on for " + route.label + "." : "Auto route paused for " + route.label + ".", "success");
        if (enabled) {
          // A new/resumed route adds a row; a score edit only patches the target.
          var known = state.rankings.routes.some(function(r){ return r.category === route.category; });
          if (!known) state.rankings.routes.push(route);
          paintRoutes();
        } else {
          paintRoutes();
        }
      } else {
        var rows = document.querySelectorAll('.route-tbl tr[data-cat="' + route.category + '"] .route-target');
        for (var i = 0; i < rows.length; i++) rows[i].replaceChildren.apply(rows[i], targetNodes(route));
      }
      await refreshBoards();
    } catch (err) {
      toast(apiErrorMessage(err), "error");
      if (!opts.quiet) paintRoutes();
    }
  }

  function visibleBoards(){
    var boards = Array.isArray(state.rankings.data.boards) ? state.rankings.data.boards : [];
    return boards.filter(function (b) {
      if (!b.auto) return true;
      var r = routeByCategory(boardCategory(b.key), state.rankings.routes || []);
      return !!(r && r.enabled);
    });
  }

  function paintBoards(){
    var boards = visibleBoards();
    if (!boards.some(function (b) { return b.key === state.rankings.boardKey; })) {
      state.rankings.boardKey = boards.length ? String(boards[0].key) : "";
    }
    var board = null;
    for (var i = 0; i < boards.length; i++) if (boards[i].key === state.rankings.boardKey) board = boards[i];
    if (!board) board = boards[0];
    if (!board) {
      boardsHost.replaceChildren(el("div", {class:"empty"}, "No ranking boards yet."));
      return;
    }
    var route = routeForBoard(board.key);
    var minScore = route && route.enabled ? (Number(route.min_score) || 0) : 0;

    var boardSelect = el("select", {class:"inp", "aria-label":"Board", onchange:function(ev){
      state.rankings.boardKey = ev.target.value;
      paintBoards();
    }});
    // Grouped by source: AA indices, benchmarks, then computed boards.
    var availGroup = {};
    (state.rankings.available || []).forEach(function (a) { availGroup[a.category] = a.group; });
    var boardGroups = {index: [], benchmark: [], computed: []};
    boards.forEach(function (b) {
      var g = b.auto ? "computed" : (availGroup[b.key] === "index" ? "index" : "benchmark");
      boardGroups[g].push(b);
    });
    [["index", "AA index"], ["benchmark", "Benchmark"], ["computed", "Computed (auto)"]].forEach(function (gp) {
      if (!boardGroups[gp[0]].length) return;
      var og = el("optgroup", {label: gp[1]});
      boardGroups[gp[0]].forEach(function (b) {
        og.appendChild(el("option", {value: fmtString(b.key)}, fmtString(b.label)));
      });
      boardSelect.appendChild(og);
    });
    boardSelect.value = board.key;
    var limitSelect = el("select", {class:"inp", "aria-label":"Rows", onchange:function(ev){
      state.rankings.limit = Number(ev.target.value) || 25;
      refreshBoards();
    }});
    [10, 25, 50].forEach(function (n) { limitSelect.appendChild(el("option", {value: String(n)}, n + " rows")); });
    limitSelect.value = String(state.rankings.limit);

    var entries = Array.isArray(board.entries) ? board.entries : [];
    var shown = entries;
    if (minScore > 0) shown = entries.filter(function (e) { return Number(e.score) >= minScore; });
    function disabledEntry(e) { return e.state === "failed" || e.state === "cooldown"; }
    var disabledCount = shown.filter(disabledEntry).length;
    if (state.rankings.hideDisabled) shown = shown.filter(function (e) { return !disabledEntry(e); });
    function boardStateCell(e){
      if (!e.state) return el("span", {class:"muted"}, "—");
      var cell = el("span", {class:"health-cell"}, routingStateMark(e));
      if (e.latency_ms) cell.appendChild(el("span", {class:"small muted"}, fmtMs(e.latency_ms)));
      return cell;
    }
    var rows = shown.map(function (e) {
      return [
        el("span", {class:"catno num"}, String(e.rank)),
        el("span", {class:"mono ellip", "data-tip":fmtString(e.model), tabindex:"0"}, fmtString(e.model)),
        fmtScore(e.score, board.unit),
        boardStateCell(e),
        el("span", {class:"small muted ellip", "data-tip":fmtString(e.aa_name), tabindex:"0"}, fmtString(e.aa_name))
      ];
    });
    // Board facts ride the meta strip (one line) instead of a note paragraph.
    var boardBits = [
      el("span", null, fmtNum(board.count) + " scored"),
      el("span", null, fmtString(board.metric) + (board.auto ? " (computed by this proxy, not an official AA index)" : ""))
    ];
    if (minScore > 0) boardBits.push(el("span", null, "route cutoff ≥ " + fmtNum(minScore)));
    if (state.rankings.hideDisabled) boardBits.push(el("span", null, "disabled models hidden"));
    paintMeta(state.rankings.data, boardBits);

    var filterSelect = el("select", {class:"inp", "aria-label":"Filter disabled models", onchange:function(ev){
      state.rankings.hideDisabled = ev.target.value === "hide";
      paintBoards();
    }});
    filterSelect.appendChild(el("option", {value: "all"}, "All models"));
    filterSelect.appendChild(el("option", {value: "hide"}, "Hide disabled (" + disabledCount + ")"));
    filterSelect.value = state.rankings.hideDisabled ? "hide" : "all";

    var body = el("div");
    body.appendChild(el("div", {class:"panel-head tools-wrap"},
      el("h2", null, fmtString(board.label)),
      el("div", {class:"tools"},
        el("label", {class:"toolbar-field"}, "Board", boardSelect),
        el("label", {class:"toolbar-field"}, "Rows", limitSelect),
        el("label", {class:"toolbar-field"}, "Filter", filterSelect))));
    body.appendChild(dataTable(null, ["Rank", "Model", "Score", "State", "AA name"],
      rows.length ? rows : [emptyStateRow(5, "No model clears this board's cutoff.")], {right: [2], className: "board-tbl"}));
    boardsHost.replaceChildren(body);
  }

  paintRoutes();
  return {routesPanel: routesPanel, boardsPanel: boardsPanel, toggleBoards: toggleBoards};
}

/* ———————————————————————————————————————————————— routing */
function fmtMs(v){
  var n = Number(v) || 0;
  if (!n) return "—";
  if (n < 1000) return Math.round(n) + "ms";
  if (n < 60000) return (n / 1000).toFixed(1) + "s";
  return Math.round(n / 60000) + "m";
}
function fmtCooldownMs(ms){
  var s = Math.round((Number(ms) || 0) / 1000);
  if (s <= 0) return "—";
  if (s < 60) return s + "s";
  var m = Math.round(s / 60);
  if (m < 60) return m + "m";
  return Math.floor(m / 60) + "h" + (m % 60 ? " " + (m % 60) + "m" : "");
}
function routingStateMark(c){
  if (c.state === "cooldown") return statusMark("warn", "cooldown " + fmtCooldownMs(c.cooldown_ms));
  if (c.state === "healthy") return statusMark("up", "healthy");
  if (c.state === "failed") return statusMark("down", "failed");
  return statusMark("idle", "unknown");
}
function routingSuccessCell(c){
  var ok = Number(c.successes) || 0, bad = Number(c.failures) || 0, total = ok + bad;
  if (!total) return el("span", {class:"muted"}, "—");
  var pct = (c.success_rate !== null && c.success_rate !== undefined)
    ? Math.round(Number(c.success_rate) * 100) : Math.round(ok * 100 / total);
  return el("span", {class:"num"}, pct + "% · " + ok + "/" + total);
}
function statusStrip(history){
  if (!history || !history.length) return el("span", {class:"muted"}, "—");
  var bars = history.map(function (ok) {
    return el("span", {class:"st-bar " + (ok ? "ok" : "bad"), "aria-hidden":"true"});
  });
  return el("span", {class:"st-strip", "data-tip":"last " + history.length + " live outcomes, oldest first", "aria-label": history.length + " recent live outcomes"}, bars);
}
function routingHealthCell(c){
  var state = routingStateMark(c);
  var bars = statusStrip(c.history);
  return el("div", {class:"cell-main"}, state, bars);
}
function routingWeekCell(c){
  var ok = Number(c.week_ok) || 0, fail = Number(c.week_fail) || 0, total = Number(c.week_total) || (ok + fail);
  if (!total) return el("span", {class:"muted"}, "—");
  var pct = Math.round(ok * 100 / total);
  return el("span", {class:"num", "data-tip": ok + " ok · " + fail + " fail (7d)"}, pct + "% · " + ok + "/" + total);
}
// One candidate grid everywhere (route expanders, candidates panel):
// Model · Provider · Score · Health · Latency · 7d · Why.
// Score is "—" where unscored; last error rides under Why as a truncated tip.
function routingCandidateCells(c){
  var err = fmtString(c.last_error);
  var why = el("div", {class:"cell-main"},
    el("span", {class:"small muted cand-why"}, fmtString(c.reason)),
    err ? el("span", {class:"small muted cand-err ellip", "data-tip":err, tabindex:"0"}, err) : null);
  return [
    el("span", {class:"mono model-id ellip", "data-tip":fmtString(c.model), tabindex:"0"}, fmtString(c.model)),
    el("div", {class:"cell-main"}, el("span", {class:"name ellip", "data-tip":fmtString(c.provider), tabindex:"0"}, fmtString(c.provider)),
      fmtString(c.addr) && fmtString(c.addr) !== fmtString(c.provider) ? el("span", {class:"sub mono ellip", "data-tip":fmtString(c.addr), tabindex:"0"}, fmtString(c.addr)) : null),
    el("span", {class:"num"}, c.score ? fmtNum(Number(c.score).toFixed(1)) : "—"),
    routingHealthCell(c),
    el("span", {class:"num"}, fmtMs(c.ewma_ms)),
    routingWeekCell(c),
    why
  ];
}
function routingCandidateTable(cands){
  if (!cands.length) return el("div", {class:"empty"}, "No candidates.");
  var headers = ["Model", "Provider", "Score", "Health", "Latency", "7d", "Why this order"];
  var rows = cands.map(function (c) { return routingCandidateCells(c); });
  return dataTable(null, headers, rows, {right: [2, 4, 5], className: "cand-tbl"});
}
function mountRouting(data, routesData){
  data = data || {};
  var pol = data.policy || {}, summary = data.summary || {};
  var view = el("div", {class:"view"});

  // Policy
  var enabledToggle = el("input", {type:"checkbox", checked: !!pol.enabled, "aria-label":"Heuristic failover"});
  var enabledWord = el("span", null, pol.enabled ? "failover on" : "failover off");
  enabledToggle.addEventListener("change", function () {
    enabledWord.textContent = enabledToggle.checked ? "failover on" : "failover off";
  });
  var attemptsInput = el("input", {class:"inp", type:"number", min:"0", max:"100", step:"1",
    value: String(Number(pol.max_attempts) || 0), "aria-label":"Max attempts per request"});
  var timeoutInput = el("input", {class:"inp", type:"number", min:"0", max:"600", step:"1",
    value: String(Math.round((Number(pol.first_token_timeout_ms) || 0) / 1000)), "aria-label":"First-token timeout in seconds"});
  var policyBody = el("div", null,
    el("div", {class:"rt-policy"},
      el("div", {class:"field"}, el("label", null, "Failover"),
        el("label", {class:"switch"}, enabledToggle, el("span", {class:"track"}), enabledWord)),
      el("div", {class:"field"}, el("label", {for:"rt-attempts"}, "Max attempts (0 = all)"), attemptsInput),
      el("div", {class:"field"}, el("label", {for:"rt-timeout"}, "First-token timeout (s)"), timeoutInput),
      el("button", {type:"button", class:"btn primary sm", onclick:function(){ saveRoutingPolicy(enabledToggle.checked, attemptsInput, timeoutInput, this); }}, "Save policy")),
    el("p", {class:"small muted rt-note"},
      "Source: " + fmtString(pol.source || "flags") + ". A request fails only when every candidate has failed, the upstream returned a client-shaped error, or the caller went away. " +
      "Explicit models fail over only across providers serving the same model id; auto routes walk above the cutoff, then below it, then unscored models."));
  attemptsInput.id = "rt-attempts"; timeoutInput.id = "rt-timeout";
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"}, el("h2", null, "Failover policy")), policyBody));

  var rtDone = (Number(summary.successes) || 0) + (Number(summary.failures) || 0);
  var counters = el("dl", {class:"spec", style:"margin-top:14px"},
    el("div", null, el("dt", null, "Attempts"), el("dd", {class:"num"}, fmtNum(summary.attempts))),
    el("div", null, el("dt", null, "Served"), el("dd", {class:"num"}, fmtNum(summary.successes))),
    el("div", null, el("dt", null, "Failed"), el("dd", {class:"num"}, fmtNum(summary.failures))),
    el("div", null, el("dt", null, "Success"), el("dd", {class:"num"}, rtDone ? Math.round(Number(summary.successes) * 100 / rtDone) + "%" : "—")),
    el("div", null, el("dt", null, "Failovers"), el("dd", {class:"num"}, fmtNum(summary.failovers))),
    el("div", null, el("dt", null, "Cooled now"), el("dd", {class:"num"}, fmtNum(summary.cooled_now))));
  policyBody.appendChild(counters);

  // Auto routes config + lazy AA boards (merged Rankings page). Per-route
  // candidate order rides the config table's Models expanders.
  var routeOrders = {};
  (Array.isArray(data.routes) ? data.routes : []).forEach(function (rt) { routeOrders[rt.category] = rt; });
  var rb = mountRoutesBoards(routesData, routeOrders);
  state.rankings.forceOpenBoards = rb.toggleBoards;
  view.appendChild(rb.routesPanel);
  view.appendChild(rb.boardsPanel);

  // Candidates: one table for every learned-health view. View switches
  // between all candidates and multi-provider models; State and the text
  // filter narrow either. Per-route order lives in the S2 row expanders.
  var allCands = Array.isArray(data.candidates) ? data.candidates : [];
  var modelCounts = {};
  allCands.forEach(function (c) { modelCounts[c.model] = (modelCounts[c.model] || 0) + 1; });
  var viewSelect = el("select", {class:"inp", "aria-label":"Candidate view", onchange:function(ev){
    state.routing.view = ev.target.value;
    paintCandidates();
  }});
  viewSelect.appendChild(el("option", {value: "all"}, "All candidates"));
  viewSelect.appendChild(el("option", {value: "multi"}, "Multi-provider only"));
  viewSelect.value = state.routing.view || "all";
  var stateSelect = el("select", {class:"inp", "aria-label":"Candidate state", onchange:function(ev){
    state.routing.stateFilter = ev.target.value;
    paintCandidates();
  }});
  [["", "All states"], ["healthy", "Healthy"], ["failed", "Failed"], ["cooldown", "Cooldown"], ["unknown", "Unknown"]]
    .forEach(function (o) { stateSelect.appendChild(el("option", {value: o[0]}, o[1])); });
  stateSelect.value = state.routing.stateFilter || "";
  var filterInput = el("input", {class:"inp rt-filter", type:"search", placeholder:"filter model, provider or state",
    "aria-label":"Filter candidates", autocomplete:"off", spellcheck:"false"});
  filterInput.value = state.routing.filter || "";
  var candBody = el("div");
  var candBadge = el("span", {class:"badge-num"});
  filterInput.addEventListener("input", function () {
    state.routing.filter = filterInput.value;
    paintCandidates();
  });
  function stateMatches(c, st){
    if (!st) return true;
    if (st === "unknown") return c.state !== "healthy" && c.state !== "failed" && c.state !== "cooldown";
    return c.state === st;
  }
  function paintCandidates(){
    var q = String(state.routing.filter || "").trim().toLowerCase();
    var multi = state.routing.view === "multi";
    var st = state.routing.stateFilter || "";
    var rows = allCands.map(function (c, i) { return {c: c, i: i}; }).filter(function (r) {
      var c = r.c;
      if (multi && !(modelCounts[c.model] > 1)) return false;
      if (!stateMatches(c, st)) return false;
      if (!q) return true;
      return (fmtString(c.model) + " " + fmtString(c.provider) + " " + fmtString(c.addr) + " " + fmtString(c.state)).toLowerCase().indexOf(q) >= 0;
    });
    if (multi) rows.sort(function (a, b) {
      var m = String(a.c.model).localeCompare(String(b.c.model));
      return m !== 0 ? m : a.i - b.i;
    });
    var models = {};
    rows.forEach(function (r) { models[r.c.model] = true; });
    candBadge.textContent = rows.length + " candidates" + (multi ? " · " + Object.keys(models).length + " models" : "");
    candBody.replaceChildren(rows.length
      ? routingCandidateTable(rows.map(function (r) { return r.c; }))
      : el("div", {class:"empty"}, "No candidate matches this filter."));
  }
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head tools-wrap"},
      el("h2", null, "Candidates"),
      el("div", {class:"tools"},
        candBadge,
        el("label", {class:"toolbar-field"}, "View", viewSelect),
        el("label", {class:"toolbar-field"}, "State", stateSelect),
        filterInput)),
    candBody));
  paintCandidates();

  if (state.rankings.open) {
    var scrollBoards = state.rankings.scrollBoards;
    state.rankings.scrollBoards = false;
    rb.toggleBoards(true);
    if (scrollBoards) setTimeout(function () {
      var sec = document.getElementById("boards-panel");
      if (sec) sec.scrollIntoView({block:"start"});
    }, 0);
  }
  return view;
}
async function saveRoutingPolicy(enabled, attemptsInput, timeoutInput, btn){
  var attempts = Number(attemptsInput.value);
  var timeoutS = Number(timeoutInput.value);
  if (!isFinite(attempts) || Math.floor(attempts) !== attempts || attempts < 0 || attempts > 100) {
    toast("Max attempts must be a whole number from 0 to 100.", "error"); return;
  }
  if (!isFinite(timeoutS) || timeoutS < 0 || timeoutS > 600) {
    toast("First-token timeout must be from 0 to 600 seconds.", "error"); return;
  }
  btn.disabled = true;
  try {
    await api("/routing", {method:"PUT", body:{enabled: !!enabled, max_attempts: Math.floor(attempts), first_token_timeout_ms: Math.round(timeoutS * 1000)}});
    toast("Routing policy saved.", "success");
    renderRoute();
  } catch (err) {
    toast(apiErrorMessage(err), "error");
    btn.disabled = false;
  }
}

function mountDevices(data){
  var devices = Array.isArray(data.devices) ? data.devices : [];
  var rows = devices.map(function (d, i) {
    return [
      el("span", {class:"catno"}, "B" + ("0" + (i + 1)).slice(-2)),
      el("div", {class:"cell-main"},
        el("span", {class:"name"}, fmtString(d.name) + (d.current ? " · this browser" : "")),
        el("span", {class:"sub mono"}, fmtString(d.fingerprint ? String(d.fingerprint).slice(0, 16) + "…" : "")),
      ),
      statusMark(d.current ? "up" : "idle", d.current ? "current" : "trusted"),
      fmtDate(d.created_at),
      relTime(d.last_seen),
      el("span", {class:"mono small muted"}, d.last_ip ? String(d.last_ip) : "—"),
      el("button", {type:"button", class:"btn danger sm", onclick:function(){ revokeDevice(d); }}, "Revoke")
    ];
  });
  return el("div", {class:"view"},
    el("section", {class:"panel"},
      el("div", {class:"panel-head"}, el("h2", null, "Trusted browsers")),
      dataTable(null, ["No.", "Browser", "State", "Registered", "Last seen", "IP", ""],
        rows.length ? rows : [emptyStateRow(7, "No devices registered.")], {hideSm: [3, 5]})));
}
async function revokeDevice(d){
  if (!(await confirmDialog({title:"Revoke device", message:"Revoke " + fmtString(d.name) + "? It will have to sign in again.", confirmLabel:"Revoke", danger:true}))) return;
  try {
    await api("/devices/" + encodeURIComponent(d.id), {method:"DELETE"});
    toast("Device revoked.", "success");
    if (d.current) { authLost(""); return; }
    renderRoute();
  } catch (err) { toast(apiErrorMessage(err), "error"); }
}

function eventTone(kind){
  var k = String(kind || "").toLowerCase();
  if (/(error|fail|denied|revoke|invalid)/.test(k)) return "bad";
  if (/(warn|expire|stale|retry)/.test(k)) return "warn";
  if (/(ok|login|approve|success|create|refresh)/.test(k)) return "ok";
  return "";
}
function mountEvents(data, failData){
  var events = Array.isArray(data.events) ? data.events : [];
  var fails = Array.isArray(failData && failData.events) ? failData.events : [];
  var view = el("div", {class:"view"});

  // Recent failovers (moved from the Routing page): live router outcomes,
  // newest first, capped by the Show dropdown.
  var failList = el("div", {class:"events"});
  var showLimit = 10;
  var showSelect = el("select", {class:"inp", "aria-label":"Failover events shown", onchange:function(ev){
    showLimit = Number(ev.target.value) || 10;
    paintFails();
  }});
  [10, 25, 50].forEach(function (n) { showSelect.appendChild(el("option", {value: String(n)}, n + " events")); });
  showSelect.value = String(showLimit);
  function paintFails(){
    failList.replaceChildren();
    var shown = fails.slice(0, showLimit);
    if (!shown.length) failList.appendChild(el("div", {class:"empty"}, "No failed attempts this run. Live outcomes land here as they happen."));
    shown.forEach(function (e) {
      var kind = e.action === "exhausted" ? "bad" : "warn";
      var msg = fmtString(e.model) + " via " + fmtString(e.provider)
        + (e.status ? " · HTTP " + e.status : "") + (e.error ? " · " + e.error : "");
      failList.appendChild(el("div", {class:"event"},
        el("time", null, relTime(e.at).textContent),
        el("span", {class:"kind " + kind}, fmtString(e.action)),
        el("span", {class:"msg"}, msg)));
    });
  }
  paintFails();
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"},
      el("h2", null, "Recent failovers"),
      el("div", {class:"tools"}, el("label", {class:"toolbar-field"}, "Show", showSelect))),
    failList));

  var list = el("div", {class:"events"});
  if (!events.length) list.appendChild(el("div", {class:"empty"}, "No events recorded."));
  events.forEach(function (e) {
    list.appendChild(el("div", {class:"event"},
      el("time", null, relTime(e.ts).textContent),
      el("span", {class:"kind " + eventTone(e.kind)}, fmtString(e.kind)),
      el("span", {class:"msg"}, fmtString(e.message))));
  });
  view.appendChild(el("section", {class:"panel"},
    el("div", {class:"panel-head"}, el("h2", null, "Audit trail")), list));
  return view;
}

function mountSettings(data){
  data = data || {};
  var bot = data.bot || {}, aa = data.aa || {}, paths = data.paths || {}, auth = data.auth || {}, routing = data.routing || {};
  var pathRows = Object.keys(paths).sort().map(function (k) { return el("div", null, el("dt", null, k), el("dd", {class:"mono"}, fmtString(paths[k]))); });
  return el("div", {class:"view"},
    el("section", {class:"panel"},
      el("div", {class:"panel-head"}, el("h2", null, "Runtime")),
      el("dl", {class:"spec"},
        el("div", null, el("dt", null, "Version"), el("dd", {class:"mono"}, fmtString(data.version))),
        el("div", null, el("dt", null, "Password"), el("dd", null, fmtString(data.password_source))),
        el("div", null, el("dt", null, "Sessions"), el("dd", {class:"num"}, fmtNum(auth.sessions))),
        el("div", null, el("dt", null, "Devices"), el("dd", {class:"num"}, fmtNum(auth.devices))))),
    el("section", {class:"panel"},
      el("div", {class:"panel-head"}, el("h2", null, "Routing")),
      el("dl", {class:"spec"},
        el("div", null, el("dt", null, "Failover"), el("dd", {class:"num"}, routing.enabled ? "on" : "off")),
        el("div", null, el("dt", null, "Max attempts"), el("dd", {class:"num"}, fmtNum(routing.max_attempts) + (routing.max_attempts ? "" : " (all)"))),
        el("div", null, el("dt", null, "First-token timeout"), el("dd", {class:"num"}, fmtMs(routing.first_token_timeout_ms))),
        el("div", null, el("dt", null, "Source"), el("dd", {class:"mono"}, fmtString(routing.source) || "—")))),
    el("section", {class:"panel"},
      el("div", {class:"panel-head"}, el("h2", null, "Artificial Analysis")),
      el("dl", {class:"spec"},
        el("div", null, el("dt", null, "Key"), el("dd", null, aa.key_set ? "set" : "missing")),
        el("div", null, el("dt", null, "TTL"), el("dd", {class:"mono"}, fmtString(aa.ttl))),
        el("div", null, el("dt", null, "Budget"), el("dd", {class:"num"}, fmtNum(aa.budget))),
        el("div", null, el("dt", null, "Endpoint"), el("dd", {class:"mono small"}, fmtString(aa.endpoint))))),
    el("section", {class:"panel"},
      el("div", {class:"panel-head"}, el("h2", null, "Discord bot")),
      el("dl", {class:"spec"},
        el("div", null, el("dt", null, "User"), el("dd", null, fmtString(bot.user) || "—")),
        el("div", null, el("dt", null, "App ID"), el("dd", {class:"mono"}, fmtString(bot.app_id))),
        el("div", null, el("dt", null, "Log channel"), el("dd", {class:"mono"}, fmtString(bot.log_channel))),
        el("div", null, el("dt", null, "2FA channel"), el("dd", {class:"mono"}, fmtString(bot.twofa_channel))),
        el("div", null, el("dt", null, "Connection"), el("dd", null, boolMark(bot.connected, "connected", "offline"))))),
    el("section", {class:"panel"},
      el("div", {class:"panel-head"}, el("h2", null, "Paths")),
      el("dl", {class:"spec"}, pathRows)));
}

/* ———————————————————————————————————————————————— wiring */
function wireEvents(){
  initSidebarResize();
  var form = $("#login-form"); if (form) form.addEventListener("submit", onLoginSubmit);
  var pwToggle = $("#pw-toggle"); if (pwToggle) pwToggle.addEventListener("click", togglePassword);
  var cancel = $("#login-cancel"); if (cancel) cancel.addEventListener("click", function () { showLogin(""); });
  var refresh = $("#refresh-btn"); if (refresh) refresh.addEventListener("click", function () { renderRoute(); });
  var menu = $("#menu-btn"); if (menu) {
    menu.setAttribute("aria-expanded", "false");
    menu.addEventListener("click", openSidebar);
  }
  var backdrop = $("#backdrop"); if (backdrop) backdrop.addEventListener("click", closeSidebar);
  var logout = $("#logout-btn"); if (logout) logout.addEventListener("click", doLogout);
  var nav = $("#nav"); if (nav) nav.addEventListener("click", function (ev) {
    var link = ev.target.closest ? ev.target.closest("a[data-route]") : null;
    if (link) closeSidebar();
  });
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Escape") { closeModal(); closeSidebar(); }
  });
  window.addEventListener("hashchange", onHashChange);
  window.addEventListener("resize", function () {
    syncDrawer();
    var now = window.matchMedia("(max-width:700px)").matches;
    if (now !== lastMobile) { lastMobile = now; if (state.session) renderRoute(); }
  });
  if (drawerQuery.addEventListener) drawerQuery.addEventListener("change", syncDrawer);
  else if (drawerQuery.addListener) drawerQuery.addListener(syncDrawer);
}
async function init(){
  wireEvents();
  try { state.fp = await fp(); } catch (err) { state.fp = ""; }
  await bootstrap();
}
init();
</script>
</body>
</html>
`
