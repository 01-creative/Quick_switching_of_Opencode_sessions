package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	var (
		resume        bool
		preferCurrent bool
		scanMode      bool
		quickLast     bool
		newSession    bool
		useMemory     bool
		setMemory     bool
		helpFlag      bool
		version       bool
	)

	flag.BoolVar(&resume, "r", false, "show session picker and resume a session")
	flag.BoolVar(&preferCurrent, "f", false, "prioritize sessions in the working directory")
	flag.BoolVar(&scanMode, "s", false, "scan mode: only show sessions with missing directories, fix in-place")
	flag.BoolVar(&quickLast, "c", false, "directly resume the most recent session")
	flag.BoolVar(&newSession, "n", false, "create a new session")
	flag.BoolVar(&useMemory, "m", false, "use remembered directory instead of current")
	flag.BoolVar(&setMemory, "settingmemory", false, "remember current directory as default working dir")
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
		fmt.Println("openc v0.2.2")
		os.Exit(0)
	case setMemory:
		handleSetMemory()
	case newSession:
		handleNewSession(useMemory)
	case quickLast:
		handleQuickLast(useMemory)
	case resume:
		handleResume(useMemory, preferCurrent, scanMode)
	default:
		printHelp()
	}
}

func printHelp() {
	fmt.Print(`openc — opencode session switcher

Usage:
  openc -r                  show session picker and resume a session
  openc -r -f               prioritize sessions in the working directory
  openc -r -s               scan mode: only missing-directory sessions
  openc -c                  directly resume the most recent session
  openc -n                  create a new session
  openc -settingmemory      remember current directory as default

Flags:
  -m    use the remembered directory (from -settingmemory)
  -f    with -r: sort working-directory sessions first
  -s    with -r: scan / fix missing directories only
`)
}

// ─── memory ─────────────────────────────────────────────────────────────────

const memoryFile = ".openc_memory"

func memoryPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, memoryFile)
}

func readMemory() (string, error) {
	data, err := os.ReadFile(memoryPath())
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(string(data))
	if dir == "" {
		return "", fmt.Errorf("empty memory")
	}
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("remembered directory no longer exists: %s", dir)
	}
	return dir, nil
}

func writeMemory(dir string) error {
	abs, _ := filepath.Abs(dir)
	return os.WriteFile(memoryPath(), []byte(abs), 0644)
}

// effectiveDir returns cwd, or the remembered directory if -m is set.
// Exits if -m is used but no memory has been saved.
func effectiveDir(useMemory bool) string {
	if useMemory {
		if dir, err := readMemory(); err == nil {
			return dir
		}
		fmt.Fprintln(os.Stderr, "✗ no remembered directory — run openc -settingmemory first")
		os.Exit(1)
	}
	cwd, _ := os.Getwd()
	return cwd
}

func handleSetMemory() {
	cwd, _ := os.Getwd()
	if err := writeMemory(cwd); err != nil {
		fmt.Fprintf(os.Stderr, "✗ failed to save memory: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("  ✓ remembered directory: %s\n", cwd)
}

// ─── new session ────────────────────────────────────────────────────────────

func handleNewSession(useMemory bool) {
	dir := effectiveDir(useMemory)
	fmt.Printf("  Creating new session in %s...\n", dir)

	bin, err := exec.LookPath("opencode")
	if err != nil {
		fmt.Fprintln(os.Stderr, "✗ opencode not found in PATH")
		waitForExit()
	}

	cmd := exec.Command(bin)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "✗ opencode exited with error: %v\n", err)
		waitForExit()
	}
}

// ─── quick resume ───────────────────────────────────────────────────────────

func handleQuickLast(useMemory bool) {
	// -c is always global — ignore -m.
	_ = useMemory
	dir, _ := os.Getwd()
	sessions, err := loadSessionsSync(dir, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		waitForExit()
	}

	for _, s := range sessions {
		s.DirExists()
		if s.dirExists {
			launchSession(s.ID)
			return
		}
	}

	fmt.Fprintln(os.Stderr, "✗ No sessions with existing directories found")
	waitForExit()
}

// ─── picker ─────────────────────────────────────────────────────────────────

func handleResume(useMemory bool, preferCurrent, scanMode bool) {
	dir := effectiveDir(useMemory)
	runPicker(dir, preferCurrent, scanMode)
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

// ─── launch ─────────────────────────────────────────────────────────────────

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

// ─── helpers ────────────────────────────────────────────────────────────────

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

func waitForExit() {
	fmt.Fprint(os.Stderr, "\nPress Enter to exit...")
	bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(1)
}
