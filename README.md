# Quick switching of Opencode sessions

A fast, keyboard-driven session switcher for [OpenCode](https://opencode.ai), inspired by Claude Code's resume flow. Type `openc -r`, pick a session, hit Enter — no more copy-pasting session IDs.

## Features

- **Instant startup** — reads OpenCode's SQLite database directly (~2ms), no Node.js spin-up
- **Type to filter** — fuzzy search by session title
- **Relative timestamps** — "3 hours ago" / "2 days ago" / "2025-12-01 14:30"
- **⚡ Server pre-warming** — optionally launches `opencode serve` in background while you browse, then attaches via `opencode attach` for faster resume
- **Clean terminal handoff** — exits its own TUI before handing control to opencode (no garbage escape codes)
- **Single binary** — zero dependencies at runtime

## Requirements

- [OpenCode](https://opencode.ai) ≥ 1.17 installed and in `PATH`
- Windows / macOS / Linux terminal with ANSI support

## Install

### Pre-built binary

Download `openc.exe` (Windows) from [Releases](../../releases) and place it in your `PATH`.

### Build from source

```bash
git clone https://github.com/01-creative/Quick_switching_of_Opencode_sessions.git
cd Quick_switching_of_Opencode_sessions
go mod tidy
go build -ldflags="-s -w" -o openc .
```

Requirements: Go ≥ 1.24

## Usage

```
openc -r          Show session picker and resume a session
openc -h          Show help
openc -v          Show version
```

### Inside the picker

| Key | Action |
|-----|--------|
| `↑` / `↓` or `j` / `k` | Move cursor |
| Type anything | Filter sessions by title |
| `Enter` | Resume selected session |
| `Esc` | Clear filter, or exit (if filter empty) |
| `Ctrl+C` | Exit |

## How it works

```
openc -r
  ├─ Reads ~/.local/share/opencode/opencode.db (SQLite) — instant
  ├─ Spawns opencode serve in background — pre-warms while you browse
  └─ On Enter:
       ├─ If serve ready  → opencode attach -s <id> (fast)
       └─ If not          → opencode -s <id> (fallback)
```

The TUI is built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) (1.3+) and [lipgloss](https://github.com/charmbracelet/lipgloss) — the same stack OpenCode uses.

## License

MIT
