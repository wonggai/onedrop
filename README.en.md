# OneDrop

[中文](README.md) · **English** · [Live Preview](https://wonggai.github.io/onedrop/)

**A native macOS edge AI action layer and desktop glass sticky-note companion — where every node and dispatch rule is plain files open to your AI.**

*Pure-Go + Metal (`< 20 MB`, zero WebView, zero database) macOS edge drop-zone, optical logic board, and desktop glass sticky-note companion where every workflow node and dispatch rule is authored and orchestrated by your own AI agents.*

---

## Key Features

- **Zero-Footprint Edge Companion**: Rests as a `66×66` native circular badge snapped to the screen edge (`CGO_ENABLED=0` single binary `< 20 MB`, `~0%` idle CPU). Hovering reveals clipboard drop and a single-sided Star Arc of quick actions; dropping files or links morphs it into a `38px` live run capsule; double-click or press `⌥D` to open the main board.
- **100% Plain-File Contract Open to AI**: No opaque database. Every node, registry entry, and dispatch rule lives as plain files under `~/.onedrop/`. With the bundled [`onedrop-workflow`](skills/onedrop-workflow/SKILL.md) skill, one sentence in Claude Code, Codex, Grok, or Antigravity turns a freshly solved task into a permanent desktop node with instant hot-reload.
- **Native Reuse of Your Local Agent CLIs + 0-Token Scripts**: Each node pins its own `engine` (`shell` / `claude` / `codex` / `grok` / `agy` / `workflow`) and `model`, inheriting your terminal's existing MCP servers and skills. Runs stay zero-trace by default with full logs kept strictly locally in `~/.onedrop/logs/`.
- **`< 1ms` Fast Routing + `DISPATCH.md` Orchestration + `Tab` Relay**:
  - Deterministic `match:` rules route inputs in `< 1ms` with parallel fan-out and `after:` / `DISPATCH.md` multi-stage chains.
  - Executions automatically see `~/.onedrop/registry.yaml` and may emit concrete next-step suggestions at the bottom of the result card; press `Tab + ↵` (or `⌘+↵` to launch in parallel) to relay context straight into the next node.
- **Structured Glass Sticky Notes & Two-Stage `$0` Sentinels**: Results render as structured blocks (metrics, tables, checklists, diffs, code snippets) pinned right on your desktop. Scheduled and folder-watching sentinels run a local `probe_script` at `$0` first and only wake an Agent when output changes or alerts.

---

## Quick Build & Run

Requirements: macOS (Apple Silicon / Intel), Go `1.27.4+`, and any local Agent CLI (`claude`, `codex`, `grok`, or `agy`).

```bash
# Run directly (seeds starter nodes into ~/.onedrop/drops/ on first launch)
CGO_ENABLED=0 go run .

# Package a native macOS OneDrop.app bundle (outputs to dist/)
CGO_ENABLED=0 go tool mygo build .

# Run formatting, static checks, race tests, and the < 20 MB size gate
./scripts/gate.sh
```

---

## Managing Nodes & Desktop Notifications with AI or the `onedrop` CLI

### 1. Install the `onedrop` CLI

Open **Settings → Directories & Tasks → Command-Line Tool → Install to PATH** (or run `/Applications/OneDrop.app/Contents/MacOS/OneDrop install-cli`).

### 2. Push Live Capsules & Sticky Notes from External Scripts or Hooks

No custom node required — any project, build script, or hook can drive OneDrop's `38px` live capsule and 12 glass card blocks (silently launches the desktop app if it isn't running yet):

```bash
# Push or update a sticky note in place by key (pass defaults to mini; warn/fail expand)
onedrop notify --key deploy-web --title "Web Build" --headline "Bundle ready" --metric "2.4s" --ttl 15s

# Wrap any command: morphs the edge badge into a 38px timer capsule and pops a card only on failure
onedrop wrap --key test --title "Unit Tests" --only-fail -- ./scripts/gate.sh

# Blocking desktop approval (--wait): waits for checklist toggles & button click, prints JSON to stdout
onedrop notify --wait --key release-gate --title "Release Check" --status warn \
  --headline "Canary is clean. Proceed to rollout?" \
  --check "[x] P99 latency healthy" --action "approve!:Roll Out" --action "abort~:Cancel"
```

### 3. On-Demand CLI vs. Optional Global Skill

- **Zero always-on context**: Ask any AI agent to run `onedrop skill` (prints the embedded spec on demand) followed by `onedrop create <id> ...` / `onedrop validate` without installing any global skill.
- **Optional global skill (for one-line capture)**: Run `onedrop skill install` (or install from **Settings → Directories & Tasks → Companion Skill**), then simply say "turn what we just did into a OneDrop node" in any AI session.

> For Antigravity (`agy`) headless permissions, quotas, connectivity, or macOS Gatekeeper quarantine tips, see [FAQ.md](FAQ.md) *(Chinese)*.

### 4. Learn from the current session

`onedrop skill install` includes [onedrop-learn](skills/onedrop-learn/SKILL.md). Invoke `/onedrop-learn` in clients supporting skill commands or ask the current agent to capture the procedure in OneDrop. It previews a complete DROP.md via `onedrop learn --draft` without sending the conversation to a second model.

For terminal use, pass a lesson or a sanitized excerpt to the configured decision agent. OneDrop does not scan external chat histories.

```bash
onedrop learn "For timeouts, check the call chain and rank spans by duration"
onedrop learn --stdin < summary.txt
onedrop learn --drop log-analysis "Check the time of the first failure"
onedrop learn --apply <proposal-id>
```

Bare `onedrop learn` prints the capture instructions. New nodes are read-only without fixed triggers. Updates preview a body diff and preserve the YAML header. Drafts and pre-update backups live in `~/.onedrop/learn/`. Only the reviewed version can be applied and hot-reloaded. If either file changes, preview again.

---

## `~/.onedrop/` Directory Layout

```text
~/.onedrop/
├── config.yaml            # Global default engine/model and cross-machine vars (referenced via "{{vars.xxx}}")
├── registry.yaml          # Auto-synced node registry (for AI dedup and next-step suggestions)
├── DISPATCH.md            # Optional: smart dispatch policy (manual_only / confirm_only / flows / natural rules)
├── drops/
│   └── <node-id>/
│       ├── DROP.md        # Node frontmatter (YAML) + intent & guardrails (## Process)
│       ├── scripts/       # Optional: 0-token scripts (run.sh / probe.sh / verify.sh) or Python workflow.py
│       └── references/    # Optional: on-demand reference docs (zero idle token cost)
└── logs/                  # Local-only execution logs
```

---

## Repository Structure

```text
.
├── main.go                        # Entrypoint and companion skill installer
├── internal/
│   ├── drop/                      # DROP.md / DISPATCH.md parsing, <1ms router, DAG & registry sync
│   ├── runner/                    # Headless multi-CLI adapters, Python workflow SDK & result evaluator
│   ├── sentinel/                  # Scheduled cron/at and file-watch two-stage sentinels
│   └── ui/                        # MyGo native Metal Liquid Glass edge badge, board & sticky notes
├── skills/onedrop-workflow/       # Agent skill spec and validate_drop.py linter
└── scripts/gate.sh                # Formatting, race tests, vet, and < 20 MB build gate
```

## License

This project is released under the **[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)** (`SPDX-License-Identifier: LicenseRef-MITNC-1.0`).

> This is a **source-available license (not OSI-approved open source)**. It grants MIT-style permissions to everyone except the Excluded Party (Anthropic, PBC and its affiliates, crawlers, and training pipelines). Independent third-party users remain free to use the Work with their own chosen tools for their own non-Anthropic purposes (see Section 2(c)).
