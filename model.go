package main

import (
	"fmt"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ─── styles ──────────────────────────────────────────────────────────────────

var (
	styleTitle        = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	styleTime         = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleSelected     = lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Bold(true)
	styleTimeSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	styleFilter       = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	styleError        = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	styleDim          = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleSuccess      = lipgloss.NewStyle().Foreground(lipgloss.Color("76"))

	styleDialogBox      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2)
	styleDialogActive   = lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Bold(true)
	styleDialogInactive = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

// ─── message types ───────────────────────────────────────────────────────────

type sessionsLoadedMsg []Session
type errMsg struct{ error }
type serveReadyMsg struct{ port string }
type serveFailedMsg struct{ error }
type fixDoneMsg struct{}
type toastMsg struct{ text string }

// scan mode: after fixing one session, reload the whole list.
type reloadMsg struct{}

// ─── shared serve state ──────────────────────────────────────────────────────

var (
	servePort string
	serveCmd  *exec.Cmd
	serveMu   sync.Mutex
	serveDone = make(chan struct{})
)

// ─── model ───────────────────────────────────────────────────────────────────

type model struct {
	all      []Session
	filtered []Session

	cursor        int
	query         string
	viewportStart int
	width         int
	height        int
	err           error
	loaded        bool
	quitting      bool
	serveReady    bool

	selectedID    string
	showFixDialog bool
	fixChoice      bool   // true = Fix & Enter, false = Skip
	pendingID     string
	pendingDir    string
	toast         string // transient status message

	currentDir    string
	preferCurrent bool
	scanMode      bool // -s: only show missing-directory sessions, fix in-place
}

func newModel(currentDir string, preferCurrent, scanMode bool) model {
	return model{
		currentDir:    currentDir,
		preferCurrent: preferCurrent,
		scanMode:      scanMode,
	}
}

func (m model) SelectedID() string { return m.selectedID }

// ─── Init ────────────────────────────────────────────────────────────────────

func (m model) Init() tea.Cmd {
	return tea.Batch(
		loadSessions(m.currentDir, m.preferCurrent),
		startServe(14099),
	)
}

// ─── Update ──────────────────────────────────────────────────────────────────

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// --- toast timer ---------------------------------------------------------
	if m.toast != "" {
		switch msg.(type) {
		case sessionsLoadedMsg, errMsg, reloadMsg:
			// Let data updates through so the list refreshes behind the toast.
		case tea.KeyMsg:
			m.toast = ""
			return m, nil
		default:
			return m, nil
		}
	}

	// --- fix dialog mode -----------------------------------------------------
	if m.showFixDialog {
		return m.updateFixDialog(msg)
	}

	// --- error state ---------------------------------------------------------
	if m.err != nil && m.loaded {
		if _, ok := msg.(tea.KeyMsg); ok {
			if len(m.all) == 0 {
				m.quitting = true
				return m, tea.Quit
			}
			m.err = nil
			return m, nil
		}
		return m, nil
	}

	switch msg := msg.(type) {

	case sessionsLoadedMsg:
		m.all = msg
		m.filter()
		m.loaded = true
		return m, nil

	case reloadMsg:
		// Reload sessions from DB (after fixing one in scan mode).
		return m, loadSessions(m.currentDir, m.preferCurrent)

	case errMsg:
		m.err = msg.error
		m.loaded = true
		return m, nil

	case fixDoneMsg:
		// In scan mode: reload list so fixed session disappears.
		if m.scanMode {
			m.toast = "  ✓ Fixed — directory updated to " + shortenDir(m.currentDir)
			return m, loadSessions(m.currentDir, m.preferCurrent)
		}
		// Non-scan mode: quit so main.go launches.
		m.showFixDialog = false
		m.selectedID = m.pendingID
		m.quitting = true
		return m, tea.Quit

	case serveReadyMsg:
		serveMu.Lock()
		servePort = msg.port
		serveMu.Unlock()
		m.serveReady = true
		return m, nil

	case serveFailedMsg:
		m.serveReady = false
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC:
			m.quitting = true
			killServe()
			return m, tea.Quit

		case tea.KeyEsc:
			if m.query != "" {
				m.query = ""
				m.filter()
			} else {
				m.quitting = true
				killServe()
				return m, tea.Quit
			}

		case tea.KeyUp:
			if m.cursor > 0 {
				m.cursor--
			}

		case tea.KeyDown:
			if m.cursor < len(m.filtered)-1 {
				m.cursor++
			}

		case tea.KeyEnter:
			if len(m.filtered) > 0 {
				s := &m.filtered[m.cursor]

				if m.scanMode {
					// Scan mode: fix directly, stay in picker.
					return m, fixSessionOnly(s.ID, m.currentDir)
				}

				if !s.DirExists() {
					m.showFixDialog = true
					m.fixChoice = true
					m.pendingID = s.ID
					m.pendingDir = s.Directory
					return m, nil
				}
				m.selectedID = s.ID
				m.quitting = true
				return m, tea.Quit
			}

		case tea.KeyBackspace:
			if len(m.query) > 0 {
				m.query = m.query[:len(m.query)-1]
				m.filter()
			}

		case tea.KeyRunes:
			m.query += string(msg.Runes)
			m.filter()
		}
	}

	return m, nil
}

// ─── fix dialog ─────────────────────────────────────────────────────────────

func (m model) updateFixDialog(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case fixDoneMsg:
		m.showFixDialog = false
		m.selectedID = m.pendingID
		m.quitting = true
		return m, tea.Quit

	case errMsg:
		m.err = msg.error
		m.showFixDialog = false
		return m, nil

	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyEnter:
			if m.fixChoice {
				return m, fixAndQuit(m.pendingID, m.currentDir)
			}
			m.showFixDialog = false
			m.selectedID = m.pendingID
			m.quitting = true
			return m, tea.Quit

		case tea.KeyLeft, tea.KeyRight:
			m.fixChoice = !m.fixChoice

		case tea.KeyEsc:
			m.showFixDialog = false
			return m, nil

		case tea.KeyCtrlC:
			m.showFixDialog = false
			m.quitting = true
			killServe()
			return m, tea.Quit
		}
	}
	return m, nil
}

// fixAndQuit fixes the directory and quits (non-scan mode).
func fixAndQuit(id, newDir string) tea.Cmd {
	return func() tea.Msg {
		s := Session{ID: id}
		if err := s.FixDirectory(newDir); err != nil {
			return errMsg{fmt.Errorf("fix failed: %w", err)}
		}
		return fixDoneMsg{}
	}
}

// fixSessionOnly fixes the directory without quitting (scan mode).
func fixSessionOnly(id, newDir string) tea.Cmd {
	return func() tea.Msg {
		s := Session{ID: id}
		if err := s.FixDirectory(newDir); err != nil {
			return errMsg{fmt.Errorf("fix failed: %w", err)}
		}
		return fixDoneMsg{}
	}
}

// ─── helpers ────────────────────────────────────────────────────────────────

func (m *model) filter() {
	if m.scanMode {
		// Only missing-directory sessions.
		var missing []Session
		for _, s := range m.all {
			if !s.DirExists() {
				missing = append(missing, s)
			}
		}
		m.all = missing
	}

	// Search matches title OR directory path.
	m.filtered = filterSessions(m.all, m.query)
	m.cursor = 0
	m.viewportStart = 0
}

// ─── serve lifecycle ────────────────────────────────────────────────────────

func startServe(port int) tea.Cmd {
	return func() tea.Msg {
		cmd := exec.Command("opencode", "serve",
			"--port", fmt.Sprintf("%d", port),
			"--hostname", "127.0.0.1",
			"--pure",
		)
		cmd.Stdout = nil
		cmd.Stderr = nil
		cmd.Stdin = nil

		if err := cmd.Start(); err != nil {
			return serveFailedMsg{err}
		}

		serveMu.Lock()
		serveCmd = cmd
		serveMu.Unlock()

		go func() {
			cmd.Wait()
			close(serveDone)
		}()

		addr := fmt.Sprintf("127.0.0.1:%d", port)
		for i := 0; i < 60; i++ {
			select {
			case <-serveDone:
				return serveFailedMsg{fmt.Errorf("serve exited early")}
			default:
			}
			conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
			if err == nil {
				conn.Close()
				return serveReadyMsg{fmt.Sprintf("%d", port)}
			}
			time.Sleep(200 * time.Millisecond)
		}

		return serveFailedMsg{fmt.Errorf("serve did not become ready in time")}
	}
}

func killServe() {
	serveMu.Lock()
	cmd := serveCmd
	serveMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Kill()
	}
}

// ─── View ───────────────────────────────────────────────────────────────────

func (m model) View() string {
	if m.quitting {
		return ""
	}

	if m.showFixDialog {
		return m.renderFixDialog()
	}

	if m.err != nil {
		return lipgloss.JoinVertical(lipgloss.Left,
			styleError.Render("  ✗ Error"),
			"",
			"  "+m.err.Error(),
			"",
			styleDim.Render("  Press any key to continue..."),
		)
	}

	if !m.loaded {
		return "\n  Loading sessions..."
	}

	filterBar := renderFilter(m.query, m.scanMode)
	listStr := m.renderList()
	statusBar := renderStatus(m)
	toastLine := ""
	if m.toast != "" {
		toastLine = styleSuccess.Render(m.toast)
	}

	return lipgloss.JoinVertical(lipgloss.Left, filterBar, "", listStr, toastLine, statusBar)
}

// ─── fix dialog rendering ───────────────────────────────────────────────────

func (m model) renderFixDialog() string {
	lines := []string{
		styleError.Render("  Directory not found:"),
		"  " + styleDim.Render(m.pendingDir),
		"",
	}

	if m.fixChoice {
		lines = append(lines, "  "+styleDialogActive.Render("[ Fix & Enter ]")+"    "+styleDialogInactive.Render("Skip →"))
	} else {
		lines = append(lines, "  "+styleDialogInactive.Render("Fix & Enter")+"    "+styleDialogActive.Render("[ → Skip ]"))
	}

	lines = append(lines, "", styleDim.Render("  ← → toggle  ·  enter confirm  ·  esc back"))

	content := strings.Join(lines, "\n")
	box := styleDialogBox.Render(content)

	boxWidth := lipgloss.Width(box)
	boxHeight := lipgloss.Height(box)
	leftPad := (m.width - boxWidth) / 2
	if leftPad < 0 {
		leftPad = 0
	}
	topPad := (m.height - boxHeight) / 2
	if topPad < 0 {
		topPad = 0
	}

	var out strings.Builder
	for i := 0; i < topPad; i++ {
		out.WriteString("\n")
	}
	for _, line := range strings.Split(box, "\n") {
		out.WriteString(strings.Repeat(" ", leftPad))
		out.WriteString(line)
		out.WriteString("\n")
	}

	return out.String()
}

// ─── session list rendering ─────────────────────────────────────────────────

func renderFilter(query string, scanMode bool) string {
	hint := "type to filter..."
	if scanMode {
		hint = "filter by name or path..."
	}
	if query == "" {
		return styleDim.Render("  > ") + styleDim.Render(hint)
	}
	return styleDim.Render("  > ") + styleFilter.Render(query) + styleDim.Render("│")
}

func renderStatus(m model) string {
	cursor, total := m.cursor, len(m.filtered)
	if total == 0 {
		if m.scanMode {
			return styleDim.Render("  0 sessions — no missing directories found  ✓")
		}
		return styleDim.Render("  0 sessions — no matches")
	}

	parts := []string{
		fmt.Sprintf("  %d / %d", cursor+1, total),
	}

	// Show mode indicator so user can verify -f is active.
	if m.scanMode {
		parts = append(parts, "scan")
	} else if m.preferCurrent {
		parts = append(parts, "cwd first")
	}

	if m.serveReady {
		parts = append(parts, "⚡")
	}

	return styleDim.Render(strings.Join(parts, "  ·  "))
}

func (m model) renderList() string {
	if len(m.filtered) == 0 {
		if m.scanMode {
			return styleDim.Render("\n  All directories present — nothing to fix  ✓")
		}
		return styleDim.Render("\n  No matching sessions — try a different filter")
	}

	avail := m.height
	if avail < 12 {
		avail = 24
	}
	itemRows := 3
	overhead := 6
	visible := (avail - overhead) / itemRows
	if visible < 1 {
		visible = 1
	}
	if visible > len(m.filtered) {
		visible = len(m.filtered)
	}

	if m.cursor < m.viewportStart {
		m.viewportStart = m.cursor
	}
	if m.cursor >= m.viewportStart+visible {
		m.viewportStart = m.cursor - visible + 1
	}
	if m.viewportStart > len(m.filtered)-visible {
		m.viewportStart = len(m.filtered) - visible
	}
	if m.viewportStart < 0 {
		m.viewportStart = 0
	}

	maxTitleWidth := m.width - 6
	if maxTitleWidth < 20 {
		maxTitleWidth = 20
	}

	var lines []string
	for i := m.viewportStart; i < m.viewportStart+visible && i < len(m.filtered); i++ {
		s := m.filtered[i]
		selected := i == m.cursor

		meta := s.formatMeta()
		if m.scanMode && selected {
			// In scan mode, show full directory path for clarity.
			meta = s.Directory
		}

		var titleLine, metaLine string
		if selected {
			titleLine = styleSelected.Render("❯ " + truncate(s.Title, maxTitleWidth))
			metaLine = styleTimeSelected.Render("    " + meta)
		} else {
			titleLine = styleTitle.Render("    " + truncate(s.Title, maxTitleWidth))
			metaLine = styleTime.Render("    " + meta)
		}
		lines = append(lines, titleLine, metaLine, "")
	}

	return strings.Join(lines, "\n")
}

func truncate(s string, maxWidth int) string {
	if maxWidth < 4 {
		maxWidth = 4
	}
	runes := []rune(s)
	if len(runes) <= maxWidth {
		return s
	}
	return string(runes[:maxWidth-1]) + "…"
}
