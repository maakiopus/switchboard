---
name: Switchboard dashboard
description: Dark operator dashboard for a self-hosted OpenAI-compatible model proxy, ported from ObsidianUI's Dashboard Shell patterns into vanilla CSS.
colors:
  bg: "#161616"
  surface: "#1e1e1e"
  fill: "#2a2a2a"
  fill-hover: "#333333"
  border: "#232323"
  border-strong: "#393939"
  fg: "#f9fbff"
  text-2: "#c9ced6"
  muted: "#9a9a9a"
  subtle: "#8b8b8b"
  accent: "#2563eb"
  accent-hover: "#3b82f6"
  link: "#7aa7ff"
  success: "#22c55e"
  warning: "#fbbf24"
  danger: "#f97373"
  danger-solid: "#dc2626"
  danger-solid-hover: "#c81e1e"
  ring: "#9a9a9a"
typography:
  page-title:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, Roboto, Helvetica Neue, Arial, sans-serif"
    fontSize: "20px"
    fontWeight: 650
    lineHeight: 1.15
    letterSpacing: "-0.02em"
  section-heading:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, Roboto, Helvetica Neue, Arial, sans-serif"
    fontSize: "13px"
    fontWeight: 650
    lineHeight: 1.3
    letterSpacing: "0.02em"
  body:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, Roboto, Helvetica Neue, Arial, sans-serif"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: 1.45
  label:
    fontFamily: "-apple-system, BlinkMacSystemFont, Segoe UI, Roboto, Helvetica Neue, Arial, sans-serif"
    fontSize: "10.5px"
    fontWeight: 650
    lineHeight: 1.2
    letterSpacing: "0.09em"
  data:
    fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, Liberation Mono, monospace"
    fontSize: "12px"
    fontWeight: 400
    lineHeight: 1.4
rounded:
  xs: "4px"
  sm: "6px"
  md: "8px"
  lg: "10px"
  xl: "12px"
  full: "999px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "22px"
  xl: "30px"
components:
  button-primary:
    backgroundColor: "{colors.accent}"
    textColor: "{colors.fg}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  button-primary-hover:
    backgroundColor: "{colors.accent-hover}"
    textColor: "{colors.fg}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  button-secondary:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.fg}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.text-2}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  button-danger:
    backgroundColor: "transparent"
    textColor: "{colors.danger}"
    rounded: "{rounded.sm}"
    padding: "0 12px"
    height: "32px"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.fg}"
    rounded: "{rounded.sm}"
    padding: "0 10px"
    height: "34px"
  spine-nav-item:
    backgroundColor: "transparent"
    textColor: "{colors.muted}"
    rounded: "{rounded.sm}"
    padding: "0 10px"
    height: "32px"
  spine-nav-item-active:
    backgroundColor: "{colors.fill}"
    textColor: "{colors.fg}"
    rounded: "{rounded.sm}"
    padding: "0 10px"
    height: "32px"
---

# Design System: Switchboard dashboard

## Overview

**Creative North Star: "One dark operating surface"**

The dashboard is a single-operator control surface for one running proxy: a
resizable sidebar, a header that states overall health in one pill, and
scrolling content where every upstream, token, model, route candidate, and
device is a row with an identifier, a spec line, and a state. It is built from
ObsidianUI's Dashboard Shell, Status Bars, and confirm-dialog patterns ported
to vanilla CSS/JS — the page still ships as one Go string with inline CSS/JS,
no build step, no external assets.

Voice is terse and factual. Colour is reserved for state and the one accent;
nothing animates except state feedback (route entry, approval pulse, probe
dot), and all of it dies under `prefers-reduced-motion`.

Key characteristics:

- One dark surface: `#161616` ground, `#1e1e1e` controls, hairline borders,
  no second theme.
- Premade-component discipline: shell, buttons, inputs, switches, menus,
  modals, toasts, and status strips share one vocabulary on every screen.
- State always pairs a coloured dot with its word; numbers are tabular.
- The Routing page explains candidate order ("why this order") from learned
  health, never from invented history.

## Colors

A neutral dark ramp tinted neither warm nor blue, plus one blue accent and
three state hues. The accent appears only on primary actions and active
selection; state hues appear only with their label.

### Primary
- **Shell Blue** (accent): primary buttons and the on-switch. Hover lightens one step.
- **Link Blue**: real links only; lightened from the accent so text clears contrast on the ground.

### Neutral
- **Ground**: the page and sidebar field.
- **Surface**: controls, table containers, modals, toasts, the probe feed.
- **Fill / Fill-hover**: muted fills — active nav item, switch track off-state, hover lifts.
- **Border / Border-strong**: hairlines and control edges; strong is for edges that must read as controls.
- **Foreground / Text-2 / Muted / Subtle**: the text ramp, darkest secondary text still clearing 4.5:1 on the ground.

### State
- **Success green**, **Warning amber**, **Danger coral** (text/outlined) with a solid red reserved for the destructive confirm button.

**The Dot-And-Word Rule.** State colour never appears alone: every mark is a
dot plus its word (`healthy`, `failed`, `cooldown 5m`), so tables read without
colour. The header status pill follows the same rule.

## Typography

One platform sans for everything; mono only for identifiers, tokens, model
ids, paths, and tabular figures (`font-variant-numeric: tabular-nums`).

- **Page title** (650, 20px, −0.02em): the current section.
- **Section heading** (650, 13px): panel heads such as "Candidate health".
- **Body** (400, 13px/1.45): entries and prose; tables run denser.
- **Label** (650, 10.5px uppercase, 0.09em tracking): table headers and field labels.
- **Data** (mono 12px): catnos, ids, token prefixes, timestamps, counts.

## Layout

- Two-column shell: a resizable sidebar (180–400px, default 212px, persisted
  in `localStorage`, drag + keyboard + double-click reset) and a fluid content
  column. Below 900px the sidebar becomes a drawer over a scrim; focus handling
  is unchanged from the previous shell.
- Header: section title + subtitle on the left; read stamp, status pill
  (Operational / Degraded / Outage / No providers), and Refresh on the right.
- Rhythm: 30px content gutters (18px on phones), 22px between panels, more
  space above a panel heading than below it. Sections separate with a 1px
  border, never a gap of cards.
- Tables live in bordered, rounded containers on the surface colour. Wide
  tables keep fixed column grids per group (Models, Auto routes, routing
  candidates, AA boards, overview providers) so columns never jump between
  groups; long cells ellipsise with the fixed tooltip layer. Under 700px, wide
  tables either stack into ruled entries (Auto routes, Models) or scroll
  inside their own container with a minimum table width — the page itself
  never scrolls sideways.
- The live probe feed stays a fixed panel (bottom sheet on narrow screens);
  its rows patch in place and never re-render the route.

## Elevation & Depth

Tonal layering does most of the work (ground → surface → fill). Two soft
shadows exist: a control shadow (inset highlight + 1px ring) on buttons and
inputs, and a popover shadow on modals, toasts, the probe feed, and tooltips —
always offset with blur, never a hard block shadow. The modal scrim is 50%
black with a 2px backdrop blur.

## Shapes

Gently rounded everywhere: 6px controls, 8px notes/toasts/tips, 10px table
containers, 12px modals and the login card, pill switches and status dots.
Borders are 1px (`border` for separators, `border-strong` for control edges).
There is no coloured side stripe anywhere; emphasis is fill, weight, or the
accent.

## Components

- **Shell sidebar** — brand, grouped nav with icons, trusted-browser line and
  Log out pinned at the base; active item is a filled rounded row. The resize
  handle is a `separator` with arrow-key support.
- **Brand mark** — a dark power strip with three outlets (the display
  master), cord and plug; the master-switch LED is a green blossom knot.
  The display master is the repo-root `assets/logo.svg` (+ rendered
  `logo.png`); the login card and sidebar brand
  render `favicon.svg` as an `<img>`. Palette: `#161616`/`#1e1e1e`/`#393939`,
  LED `#22c55e`. `assets/favicon.svg` is the small-size variant — bolder
  strokes, near-full-bleed strip, no tile border — mirrored into
  `cmd/switchboard/assets/` with its derived `favicon.ico`/
  `apple-touch-icon.png` and embedded by the binary, served at
  `/dash/favicon.svg` so the subject stays legible at 16px. That variant
  shows a single oversized outlet on a short strip instead of three —
  a wide rectangle in a square tile otherwise renders tiny. In the shell
  chrome the brand `<img>` renders at 26px (30px in the sidebar).
- **Header status pill** — dot + word summarising visible providers, derived
  from the overview payload on entry and refreshed whenever Overview renders.
- **Buttons** — 32px (28px small), 6px radius, sentence case. Primary is solid
  accent; default is the surface control; ghost is transparent; danger is an
  outlined coral for row actions, and solid red only inside a confirm dialog.
- **Inputs and selects** — 34px surface fields, strong border, focus swaps to
  the ring colour with a 2px halo. Number fields in Rows/Max-attempts use the
  same vocabulary.
- **Switch** — pill track, circular knob; accent when on. Labelled with its
  word (`visible`, `checks on`, `failover on`) wherever the word carries state.
- **Tables** — uppercase tracked headers over a strong rule, 1px row
  separators, hover fill, right-aligned numeric columns. Catno namespaces are
  unchanged: `U` upstreams, `P` providers, `C` catalog models, `T` tokens,
  `M` matched aliases, `N` unmatched, `B` devices, `A` auto routes.
- **Provider rows** — the Providers screen is one row per provider:
  merge-order arrows, identity (label/name + addr·origin), a compact meta
  line (models · optional dash port · link), state mark, then the everyday
  controls right-aligned (visibility/checks switches, Probe, Dashboard).
  Label and dashboard-port override sit behind a gear icon beside Dashboard
  (highlighted when either is set) and expand as a full-width panel under
  the row, so the row itself carries no secondary clutter. Row order *is*
  merge order; hidden providers dim. Save persists order, visibility,
  checks, labels, and ports together.
- **Board rows** — Rankings boards carry a State column (health dot + word +
  EWMA latency, same vocabulary as Routing candidates) and labelled
  dropdowns in the board header (`Board` grouped by AA index / Benchmark /
  Computed, `Rows`, `Filter` = All models / Hide disabled (n)) that filter
  `failed`/`cooldown` rows out of the current board. Board facts (scored
  count, metric, route cutoff) ride the one-line meta strip. Paused
  auto-routes are unaffected and always listed.
- **State mark** — 8px dot plus word (`ok`/`warn`/`bad`/`idle` hues). The probe
  cell keeps its fixed tooltip layer (hover + keyboard focus) because fixed
  grids clip positioned descendants.
- **Status strip** — the Status Bars port: one 3px bar per recent live outcome
  (last 30 per candidate, oldest first), green/red, with a tooltip naming the
  count. It shows only outcomes the router actually observed this run; no
  fabricated uptime history.
- **Routing page** (merged with the former Rankings page) — four sections:
  Failover policy (controls + counters incl. success % in one panel); Auto
  routes with an inline add composer in the panel head (`Category`/`Min`/
  Add route) and a **View AA rankings** toggle that lazily opens the AA
  boards panel directly below it — each route row carries a labelled
  `Models ▾` expander showing that route's candidate models and statuses
  inline; AA boards; and one unified Candidates panel (`View` = All /
  Multi-provider only, `State` filter, text filter) instead of separate
  resolution/duplicates/health tables. Recent failovers live on the Events
  page (top panel, `Show` dropdown, fed by `/dash/api/routing/events`).
  All candidate tables share one fixed grid (model, provider, score, state,
  latency, success, recent strip, "why this order"; last error rides under
  *Why*). Cooldowns read as `cooldown 5m`, never as a bare colour. Every
  dropdown on the page carries a visible text label.
- **Overview** — three grouped panels: Providers (fixed-grid ledger +
  up/down/hidden counts), Traffic and routing (requests, attempts/served/
  failed, success %, failovers, cooled, auto-route count), and Scores, checks
  and access (AA tier/matched/budget, probe checks, tokens, bot), each with
  its own action buttons into Routing.
- **Modal** — centred surface card, blurred scrim, focus trapped and restored,
  Escape closes. Danger confirms use the solid red button; the close icon is
  drawn SVG.
- **Live probe feed** — unchanged behaviour, restyled: surface panel, accent
  progress bar, green/red row marks, click a row to filter Models.
- **Login** — surface card on the ground, password + Discord approval flow
  untouched; the approval panel keeps channel/browser/countdown as ruled lines.

## Do's and Don'ts

### Do:
- **Do** pair every state colour with its word (dot + label, pill + text).
- **Do** keep tables as tables: bordered container, ruled rows, tabular
  numerals, right-aligned counts, fixed grids where groups repeat.
- **Do** port new ObsidianUI patterns as vanilla CSS/JS components in the one
  page string — no framework, no external assets, CSP stays inline-only.
- **Do** show routing reasons from learned evidence (health, latency, success
  rate, cooldown, score) in the "why this order" column.
- **Do** keep motion to state feedback (180ms entry, pulses) and disable it
  all under reduced motion.

### Don't:
- **Don't** add a light theme, second accent, gradient text, or glass panels;
  frosted blur belongs only to the modal scrim.
- **Don't** use a thick coloured side stripe on callouts, nav, or cards.
- **Don't** put a kicker or eyebrow above a heading; the heading carries itself.
- **Don't** invent history: status strips and counters show observed outcomes
  this run only, and the UI must never imply a change it did not make.
- **Don't** turn the dashboard into a terminal costume or a marketing page;
  no fake prompts, no hero metrics, no decorative illustration.
