// gm is a morning-routine TUI. Run it, pick a routine, go.
package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"goodmorning/internal/tui"
)

func main() {
	p := tea.NewProgram(tui.New())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "gm:", err)
		os.Exit(1)
	}
}
