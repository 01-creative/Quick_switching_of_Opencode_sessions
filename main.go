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
		resume   bool
		helpFlag bool
		version  bool
	)

	flag.BoolVar(&resume, "r", false, "show session picker and resume a session")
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
		fmt.Println("openc v0.1.0")
		os.Exit(0)
	case resume:
		runPicker()
	default:
		printHelp()
	}
}

func printHelp() {
	fmt.Print(`openc — opencode session switcher

Usage:
  openc -r          show session picker and resume a session
  openc -h          show this help
  openc -v          show version

The -r flag launches an interactive TUI that lists all opencode sessions
(from newest to oldest).  Type to filter by title, arrow keys to navigate,
enter to select, esc to exit.
`)
}

func runPicker() {
	m := newModel()
	p := tea.NewProgram(m, tea.WithAltScreen())

	final, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ openc crashed: %v\n", err)
		waitForExit()
	}

	// Bubble Tea has fully restored the terminal by this point.
	// No mouse escape codes, no alt screen — clean terminal.

	if result, ok := final.(model); ok {
		if id := result.SelectedID(); id != "" {
			launchSession(id)
			return
		}
		// User pressed Esc / Ctrl+C — model.quitting is true, selectedID empty.
	}

	killServe()
}

// launchSession starts opencode with the given session ID.
// Called *after* Bubble Tea has fully shut down, so the terminal is clean.
func launchSession(id string) {
	fmt.Print("  Launching session...")
	fmt.Print("\033[?25l") // hide cursor while waiting

	serveMu.Lock()
	port := servePort
	serveMu.Unlock()

	if port != "" {
		// Fast path: attach to running serve.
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

	// Slow path: launch opencode directly.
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
