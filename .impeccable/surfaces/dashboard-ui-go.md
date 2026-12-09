---
version: 1
slug: "dashboard-ui-go"
primary_target: "dashboard_ui.go"
related_targets: []
---

# Dashboard (switchboard) — surface brief

Mode: Operate. Single operator, daily. Route: /llm/dash (nginx; the page also
works at /dash when the binary is hit directly).

## Direction contract

THESIS: One dark operating surface for a single running proxy: the sidebar,
header status, tables, and a new Routing view explain what is healthy, which
candidate would answer next, and why. It refuses marketing chrome and decorative
motion; every component earns its place by carrying state a task needs.

OWN-WORLD: ObsidianUI Dashboard Shell dark palette ported to vanilla CSS — #161616
ground, #1e1e1e controls, #2a2a2a muted fills, #232323 borders, #2563eb accent,
green/amber/red state dots always paired with their word; 6–12px radii, soft
control shadows, system sans for language, mono only for ids and numbers.

STORY: The operator opens the dashboard, reads the header status and upstream
ledger in one pass, follows the Routing page when a model misbehaves, and acts
without SSH. Login flow, catalog numbers, probe feed, and in-place patching
behaviour are unchanged.

FIRST VIEWPORT: Resizable sidebar (180–400px, persisted) with brand, grouped
nav, trusted-browser line and logout pinned at the base; content header with
title, live status pill, read stamp and Refresh; then the upstream ledger and
counters on the dark surface. Primary action stays Refresh beside the masthead.

FORM: Pinned direction, no roll. Seed: none (pinned) — "Full Obsidian dark
reskin" with "Port patterns to vanilla (Recommended)" from "move to using
premade components like https://www.obsidianui.dev/llm.txt". Signature
interactions: sidebar resize (drag + keyboard), status strips of real recent
check outcomes, and Routing candidate rows that name their reason.

FINISH: unreviewed and undocumented is unfinished; this build ends with the
finish review, the verdict, DESIGN.md, and every shipping raster carrying its
provenance.
