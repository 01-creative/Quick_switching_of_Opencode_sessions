# Quick switching of Opencode sessions

A fast, keyboard-driven session switcher for [OpenCode](https://opencode.ai), inspired by Claude Code's resume flow. Type `openc -r`, pick a session, hit Enter — no more copy-pasting session IDs.

## Features

- **Instant startup** — reads OpenCode's SQLite database directly (~2ms), no Node.js spin-up
- **Type to filter** — fuzzy search by title and directory path
- **Relative timestamps** — "3 hours ago" / "2 days ago" / "2025-12-01 14:30"
- **Session size** — shows total token usage per session
- **Missing directory fix** — detects renamed/moved project directories, one-key fix to current path
- **Scan mode** (`openc -r -s`) — batch-fix all sessions with missing directories
- **Quick resume** (`openc -c`) — one key to continue the most recent session
- **⚡ Server pre-warming** — launches `opencode serve` in background while you browse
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
openc -r             Show session picker and resume a session
openc -r -f          Prioritize sessions in the current directory
openc -r -s          Scan mode: only missing-directory sessions, fix in-place
openc -c             Directly resume the most recent session
openc -h             Show help
openc -v             Show version
```

### Inside the picker

| Key | Action |
|-----|--------|
| `↑` / `↓` or `j` / `k` | Move cursor |
| Type anything | Filter by title or directory path |
| `Enter` | Resume selected session (or fix dialog if directory missing) |
| `Esc` | Clear filter, or exit (if filter empty) |
| `Ctrl+C` | Exit |

### Fix dialog

When selecting a session whose project directory no longer exists:

| Key | Action |
|-----|--------|
| `Enter` | Fix & Enter — update directory to current path, then launch |
| `←` / `→` | Toggle between Fix & Enter / Skip |
| `Esc` | Cancel, go back to list |

### Scan mode (`-s`)

Only shows sessions with missing directories. Press Enter to fix one — it stays in the picker so you can fix the next one. Search matches both session name and directory path.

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
