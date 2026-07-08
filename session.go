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
	ID        string `json:"id"`
	Title     string `json:"title"`
	Updated   int64  // Unix milliseconds — last activity (time_updated from DB)
	Directory string // project path on disk
	TokensIn  int64  // db: tokens_input
	TokensOut int64  // db: tokens_output

	dirExists bool
	dirChecked bool
}

// DirExists returns true if the session's project directory still exists.
func (s *Session) DirExists() bool {
	if s.dirChecked {
		return s.dirExists
	}
	s.dirChecked = true
	if s.Directory == "" {
		return false
	}
	info, err := os.Stat(s.Directory)
	s.dirExists = err == nil && info.IsDir()
	return s.dirExists
}

// FixDirectory updates the session's directory/path in the opencode database
// to point to newDir, so resume works from the new location.
func (s *Session) FixDirectory(newDir string) error {
	dbPath, err := findOpendb()
	if err != nil {
		return err
	}

	db, err := sql.Open("sqlite", dbPath+"?mode=rw")
	if err != nil {
		return fmt.Errorf("cannot open db for write: %w", err)
	}
	defer db.Close()

	// Normalize path separators for the DB.
	newDir = filepath.ToSlash(newDir)
	absDir, _ := filepath.Abs(newDir)

	_, err = db.Exec(
		"UPDATE session SET path = ?, directory = ? WHERE id = ?",
		absDir, absDir, s.ID,
	)
	if err != nil {
		return fmt.Errorf("update failed: %w", err)
	}

	// Update in-memory state too so the UI reflects the fix immediately.
	s.Directory = absDir
	s.dirChecked = false // force re-check
	s.DirExists()
	return nil
}

// formatMeta builds the second line of a session entry:
//
//	"3 hours ago · project-dir · 1.2M tokens"
//	"3 hours ago · ✗ project-dir"             — directory missing
func (s Session) formatMeta() string {
	parts := []string{formatTime(s.Updated)}

	if s.Directory != "" {
		dirStr := shortenDir(s.Directory)
		if !s.DirExists() {
			dirStr = "✗ " + dirStr
		}
		parts = append(parts, dirStr)
	}

	total := s.TokensIn + s.TokensOut
	if total > 0 {
		parts = append(parts, formatTokens(total))
	}

	return strings.Join(parts, "  ·  ")
}

func shortenDir(dir string) string {
	dir = strings.TrimSuffix(dir, "/")
	dir = strings.TrimSuffix(dir, "\\")
	idx := strings.LastIndexAny(dir, "/\\")
	if idx >= 0 {
		return dir[idx+1:]
	}
	return dir
}

func formatTokens(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d tokens", n)
	case n < 1_000_000:
		v := float64(n) / 1000
		if v < 10 {
			return fmt.Sprintf("%.1fK tokens", v)
		}
		return fmt.Sprintf("%.0fK tokens", v)
	default:
		v := float64(n) / 1_000_000
		if v < 10 {
			return fmt.Sprintf("%.1fM tokens", v)
		}
		return fmt.Sprintf("%.0fM tokens", v)
	}
}

// ─── loading (SQLite fast path → CLI fallback) ─────────────────────────────

func loadSessions(currentDir string, preferCurrent bool) tea.Cmd {
	return func() tea.Msg {
		// ① Try direct SQLite read (fast, ~10ms).
		if dbPath, err := findOpendb(); err == nil {
			if sessions, err := querySessions(dbPath); err == nil {
				// Sort: existing dirs first; optionally current-dir first.
				sortSessions(sessions, currentDir, preferCurrent)
				return sessionsLoadedMsg(sessions)
			}
		}

		// ② Fall back to opencode CLI (slow, ~2s).
		return loadViaCLI()
	}
}

// ─── SQLite fast path ──────────────────────────────────────────────────────

func findOpendb() (string, error) {
	candidates := []string{}

	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "opencode", "opencode.db"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "share", "opencode", "opencode.db"),
		)
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "opencode", "opencode.db"))
	}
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

func querySessions(dbPath string) ([]Session, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("cannot open db: %w", err)
	}
	defer db.Close()

	rows, err := db.Query(`
		SELECT id, title,
		       COALESCE(time_updated, time_created),
		       COALESCE(directory, path, ''),
		       COALESCE(tokens_input, 0),
		       COALESCE(tokens_output, 0)
		FROM session
		ORDER BY time_updated DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("query failed: %w", err)
	}
	defer rows.Close()

	var sessions []Session
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.ID, &s.Title, &s.Updated, &s.Directory, &s.TokensIn, &s.TokensOut); err != nil {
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

// ─── sorting ───────────────────────────────────────────────────────────────

func sortSessions(sessions []Session, currentDir string, preferCurrent bool) {
	if !preferCurrent {
		// Normal mode: only push missing-directory sessions to the bottom.
		// Existing sessions keep their original time-based order.
		existing := make([]Session, 0, len(sessions))
		gone := make([]Session, 0)
		for _, s := range sessions {
			if s.DirExists() {
				existing = append(existing, s)
			} else {
				gone = append(gone, s)
			}
		}
		copy(sessions, append(existing, gone...))
		return
	}

	// -f mode: current dir → other existing → gone.
	absCurrent, _ := filepath.Abs(currentDir)
	absCurrent = filepath.ToSlash(absCurrent)

	current := make([]Session, 0)
	other := make([]Session, 0)
	gone := make([]Session, 0)
	for _, s := range sessions {
		if !s.DirExists() {
			gone = append(gone, s)
		} else if absCurrent != "" && dirsMatch(s.Directory, absCurrent) {
			current = append(current, s)
		} else {
			other = append(other, s)
		}
	}
	copy(sessions, append(append(current, other...), gone...))
	// sort.SliceStable not needed — we already preserved insertion order within groups.
}

func dirsMatch(a, b string) bool {
	na := filepath.ToSlash(filepath.Clean(a))
	nb := filepath.ToSlash(filepath.Clean(b))
	return strings.EqualFold(na, nb)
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

func formatTime(ms int64) string {
	t := time.UnixMilli(ms)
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
		if strings.Contains(strings.ToLower(s.Title), lower) ||
			strings.Contains(strings.ToLower(s.Directory), lower) {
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
