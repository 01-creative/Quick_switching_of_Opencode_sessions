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
)

// ─── message types ───────────────────────────────────────────────────────────

type sessionsLoadedMsg []Session
type errMsg struct{ error }
type serveReadyMsg struct{ port string }
type serveFailedMsg struct{ error }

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

	// selectedID is set when the user presses Enter on a session.
	// The TUI exits cleanly and main.go launches opencode with the ID.
	selectedID string
}

func newModel() model {
	return model{}
}

// SelectedID returns the session ID the user picked, or "" if they quit.
func (m model) SelectedID() string { return m.selectedID }

// ─── Init ────────────────────────────────────────────────────────────────────

func (m model) Init() tea.Cmd {
	return tea.Batch(
		loadSessions,
		startServe(14099),
	)
}

// ─── Update ──────────────────────────────────────────────────────────────────

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
		m.filtered = msg
		m.loaded = true
		return m, nil

	case errMsg:
		m.err = msg.error
		m.loaded = true
		return m, nil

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
				m.selectedID = m.filtered[m.cursor].ID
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

// ─── helpers ────────────────────────────────────────────────────────────────

func (m *model) filter() {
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

	filterBar := renderFilter(m.query)
	listStr := m.renderList()
	statusBar := renderStatus(m.cursor, len(m.filtered), m.serveReady)

	return lipgloss.JoinVertical(lipgloss.Left, filterBar, "", listStr, statusBar)
}

// ─── rendering ──────────────────────────────────────────────────────────────

func renderFilter(query string) string {
	if query == "" {
		return styleDim.Render("  > ") + styleDim.Render("type to filter...")
	}
	return styleDim.Render("  > ") + styleFilter.Render(query) + styleDim.Render("│")
}

func renderStatus(cursor, total int, serveReady bool) string {
	if total == 0 {
		return styleDim.Render("  0 sessions — no matches")
	}
	extra := ""
	if serveReady {
		extra = "  ·  ⚡ server ready"
	}
	return styleDim.Render(fmt.Sprintf("  %d / %d  ·  enter select  ·  esc exit%s",
		cursor+1, total, extra))
}

func (m model) renderList() string {
	if len(m.filtered) == 0 {
		return styleDim.Render("\n  No matching sessions — try a different filter")
	}

	avail := m.height
	if avail < 12 {
		avail = 24
	}
	itemRows := 3
	overhead := 5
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

		var titleLine, timeLine string
		if selected {
			titleLine = styleSelected.Render("❯ " + truncate(s.Title, maxTitleWidth))
			timeLine = styleTimeSelected.Render("    " + formatCreated(s.Created))
		} else {
			titleLine = styleTitle.Render("    " + truncate(s.Title, maxTitleWidth))
			timeLine = styleTime.Render("    " + formatCreated(s.Created))
		}
		lines = append(lines, titleLine, timeLine, "")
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
