package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	var (
		resume        bool
		preferCurrent bool
		scanMode      bool
		quickLast     bool
		helpFlag      bool
		version       bool
	)

	flag.BoolVar(&resume, "r", false, "show session picker and resume a session")
	flag.BoolVar(&preferCurrent, "f", false, "prioritize sessions in the current directory")
	flag.BoolVar(&scanMode, "s", false, "scan mode: only show sessions with missing directories, fix in-place")
	flag.BoolVar(&quickLast, "c", false, "directly resume the most recent session")
	flag.BoolVar(&helpFlag, "h", false, "show help")
	flag.BoolVar(&helpFlag, "help", false, "show help")
	flag.BoolVar(&version, "v", false, "show version")
	flag.BoolVar(&version, "version", false, "show version")
	flag.Parse()

	switch {
	case helpFlag:
		printHelp()
		os.Exit(0)
	case version:
		fmt.Println("openc v0.2.1")
		os.Exit(0)
	case quickLast:
		cwd, _ := os.Getwd()
		quickResume(cwd)
	case resume:
		cwd, _ := os.Getwd()
		runPicker(cwd, preferCurrent, scanMode)
	default:
		printHelp()
	}
}

func printHelp() {
	fmt.Print(`openc — opencode session switcher

Usage:
  openc -r             show session picker and resume a session
  openc -r -f          prioritize sessions in the current directory
  openc -r -s          scan mode: only missing-directory sessions, fix in-place
  openc -c             directly resume the most recent session
  openc -h             show this help
  openc -v             show version
`)
}

// quickResume finds the most recent session with an existing directory and
// launches it directly — no TUI, no picker.
func quickResume(cwd string) {
	// Load sessions (try SQLite first).
	sessions, err := loadSessionsSync(cwd, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		waitForExit()
	}

	// Pick the most recent session whose directory exists.
	for _, s := range sessions {
		s.DirExists() // force check
		if s.dirExists {
			launchSession(s.ID)
			return
		}
	}

	fmt.Fprintln(os.Stderr, "✗ No sessions with existing directories found")
	waitForExit()
}

// loadSessionsSync is a synchronous wrapper that returns sessions directly.
func loadSessionsSync(currentDir string, preferCurrent bool) ([]Session, error) {
	dbPath, err := findOpendb()
	if err != nil {
		return nil, err
	}
	sessions, err := querySessions(dbPath)
	if err != nil {
		return nil, err
	}
	sortSessions(sessions, currentDir, preferCurrent)
	return sessions, nil
}

func runPicker(cwd string, preferCurrent, scanMode bool) {
	m := newModel(cwd, preferCurrent, scanMode)
	p := tea.NewProgram(m, tea.WithAltScreen())

	final, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ openc crashed: %v\n", err)
		waitForExit()
	}

	if result, ok := final.(model); ok {
		if id := result.SelectedID(); id != "" {
			launchSession(id)
			return
		}
	}

	killServe()
}

func launchSession(id string) {
	fmt.Print("  Launching session...")
	fmt.Print("\033[?25l")

	serveMu.Lock()
	port := servePort
	serveMu.Unlock()

	if port != "" {
		cmd := exec.Command("opencode", "attach",
			"-s", id,
			fmt.Sprintf("http://localhost:%s", port),
		)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Run()
		killServe()
		return
	}

	killServe()

	bin, err := exec.LookPath("opencode")
	if err != nil {
		fmt.Fprintln(os.Stderr, "✗ opencode not found in PATH")
		waitForExit()
	}

	cmd := exec.Command(bin, "-s", id)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "✗ opencode exited with error: %v\n", err)
		waitForExit()
	}
}

func waitForExit() {
	fmt.Fprint(os.Stderr, "\nPress Enter to exit...")
	bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(1)
}
