// gm is a morning-routine TUI. Run it, pick a routine, go.
package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"goodmorning/internal/music"
	"goodmorning/internal/tui"
)

func main() {
	p := tea.NewProgram(tui.New())
	_, err := p.Run()
	// However the TUI ends, the music ends with it.
	music.StopAny()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gm:", err)
		os.Exit(1)
	}
}
