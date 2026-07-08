package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	_ "modernc.org/sqlite"
)

// Session represents a single opencode session.
type Session struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Created int64  `json:"created"` // Unix milliseconds
}

// ─── loading (SQLite fast path → CLI fallback) ─────────────────────────────

func loadSessions() tea.Msg {
	// ① Try direct SQLite read (fast, ~10ms).
	if dbPath, err := findOpendb(); err == nil {
		if sessions, err := querySessions(dbPath); err == nil {
			return sessionsLoadedMsg(sessions)
		}
	}

	// ② Fall back to opencode CLI (slow, ~2s).
	return loadViaCLI()
}

// ─── SQLite fast path ──────────────────────────────────────────────────────

// findOpendb locates the opencode database file on disk.
// It tries XDG-compliant paths and Windows fallbacks.
func findOpendb() (string, error) {
	candidates := []string{}

	// XDG_DATA_HOME
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "opencode", "opencode.db"))
	}

	// ~/.local/share/opencode/  (XDG default, used by opencode on all platforms)
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "share", "opencode", "opencode.db"),
		)
	}

	// Windows %LOCALAPPDATA%
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "opencode", "opencode.db"))
	}

	// Windows %APPDATA%
	if dir := os.Getenv("APPDATA"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "opencode", "opencode.db"))
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}

	return "", fmt.Errorf("opencode database not found (checked: %s)", strings.Join(candidates, ", "))
}

// querySessions reads sessions directly from the opencode SQLite database.
func querySessions(dbPath string) ([]Session, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("cannot open db: %w", err)
	}
	defer db.Close()

	// opencode's session table — ordered newest first.
	rows, err := db.Query("SELECT id, title, time_created FROM session ORDER BY time_created DESC")
	if err != nil {
		return nil, fmt.Errorf("query failed: %w", err)
	}
	defer rows.Close()

	var sessions []Session
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.ID, &s.Title, &s.Created); err != nil {
			return nil, fmt.Errorf("row scan failed: %w", err)
		}
		sessions = append(sessions, s)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(sessions) == 0 {
		return nil, fmt.Errorf("no sessions in database")
	}

	return sessions, nil
}

// ─── CLI fallback ──────────────────────────────────────────────────────────

func loadViaCLI() tea.Msg {
	cmd := exec.Command("opencode", "session", "list", "--format", "json")
	output, err := cmd.Output()
	if err != nil {
		if isNotFound(err) {
			return errMsg{fmt.Errorf("opencode not found in PATH\n\ninstall: https://opencode.ai")}
		}
		return errMsg{fmt.Errorf("opencode failed:\n  %w\n\nraw output:\n%s", err, string(output))}
	}

	var sessions []Session
	if err := json.Unmarshal(output, &sessions); err != nil {
		return errMsg{fmt.Errorf("failed to parse session list JSON:\n  %w\n\nraw output:\n%s", err, string(output))}
	}

	if len(sessions) == 0 {
		return errMsg{fmt.Errorf("no sessions found")}
	}

	return sessionsLoadedMsg(sessions)
}

// ─── time formatting ───────────────────────────────────────────────────────

// formatCreated formats the created timestamp as a relative or absolute string.
//
// Rules:
//   - < 1 min       → "just now"
//   - < 1 hour      → "X minutes ago"
//   - < 1 day       → "X hours ago"
//   - < 6 months, same year → "X days/weeks/months ago"
//   - ≥ 6 months OR different year → "YYYY-MM-DD HH:MM"
func formatCreated(createdMillis int64) string {
	t := time.UnixMilli(createdMillis)
	now := time.Now()
	dur := now.Sub(t)

	if dur < 0 {
		dur = 0
	}

	switch {
	case dur < time.Minute:
		return "just now"
	case dur < time.Hour:
		m := int(dur.Minutes())
		if m == 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", m)
	case dur < 24*time.Hour:
		h := int(dur.Hours())
		if h == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", h)
	}

	sixMonths := 180 * 24 * time.Hour
	if dur >= sixMonths || t.Year() != now.Year() {
		return t.Format("2006-01-02 15:04")
	}

	days := int(dur.Hours() / 24)
	switch {
	case days < 7:
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	case days < 30:
		w := days / 7
		if w == 1 {
			return "1 week ago"
		}
		return fmt.Sprintf("%d weeks ago", w)
	default:
		m := days / 30
		if m == 1 {
			return "1 month ago"
		}
		return fmt.Sprintf("%d months ago", m)
	}
}

// ─── filtering ─────────────────────────────────────────────────────────────

func filterSessions(sessions []Session, query string) []Session {
	if query == "" {
		return sessions
	}
	lower := strings.ToLower(query)
	var result []Session
	for _, s := range sessions {
		if strings.Contains(strings.ToLower(s.Title), lower) {
			result = append(result, s)
		}
	}
	return result
}

// ─── helpers ───────────────────────────────────────────────────────────────

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "executable file not found") ||
		strings.Contains(err.Error(), "not found") ||
		err == exec.ErrNotFound
}
