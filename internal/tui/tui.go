// Package tui is the gm terminal UI: a menu of morning routines and a
// player screen for the study-music routine.
package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"goodmorning/internal/config"
	"goodmorning/internal/music"
)

type screen int

const (
	screenMenu screen = iota
	screenLoading
	screenPlayer
)

type routine struct {
	name string
	desc string
}

// musicDesc summarizes the configured channels for the menu line.
func musicDesc() string {
	cfg, err := config.Load()
	if err != nil {
		return "Shuffle tracks from configured channels (streams via mpv)"
	}
	var handles []string
	for _, c := range cfg.Music.Channels {
		h := c
		if i := strings.Index(c, "@"); i >= 0 {
			h = c[i:]
			if j := strings.Index(h, "/"); j >= 0 {
				h = h[:j]
			}
		}
		handles = append(handles, h)
	}
	s := "Shuffle " + strings.Join(handles, ", ")
	if len(s) > 64 {
		s = s[:61] + "…"
	}
	return s + " (streams via mpv)"
}

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212")).MarginBottom(1)
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("212")).Bold(true)
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	trackStyle    = lipgloss.NewStyle().Bold(true)
	errStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	pausedStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	playingStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
)

// Model is the top-level bubbletea model.
type Model struct {
	screen   screen
	cursor   int
	status   string
	err      error
	loading  string
	routines []routine

	client   *music.Client
	title    string
	paused   bool
	coreIdle bool // true while mpv is loading/buffering rather than playing
	pos      int  // 0-based playlist position
	count    int
	timePos  float64
	duration float64
}

// New returns the initial model.
func New() Model {
	return Model{
		screen:   screenMenu,
		routines: []routine{{name: "Study music", desc: musicDesc()}},
	}
}

// Init implements tea.Model. If music is already playing (started by another
// gm instance), attach to it immediately so every instance shows the same
// state.
func (m Model) Init() tea.Cmd {
	return func() tea.Msg {
		if !music.Running() {
			return nil
		}
		client, err := music.Connect(2 * time.Second)
		if err != nil {
			return nil // fall back to the menu
		}
		return playerReadyMsg{client}
	}
}

// --- messages ---

type playerReadyMsg struct{ client *music.Client }
type playerErrMsg struct{ err error }
type mpvEventMsg music.IPCEvent
type mpvGoneMsg struct{}
type tickMsg time.Time
type timePosMsg struct{ pos, dur float64 }

// --- commands ---

func startRoutine() tea.Cmd {
	return func() tea.Msg {
		if music.Running() {
			client, err := music.Connect(2 * time.Second)
			if err != nil {
				return playerErrMsg{err}
			}
			return playerReadyMsg{client}
		}
		cfg, err := config.Load()
		if err != nil {
			return playerErrMsg{err}
		}
		tracks, err := music.TracksFor(cfg.Music.Channels)
		if err != nil {
			return playerErrMsg{err}
		}
		if err := music.StartPlayer(music.Shuffle(tracks)); err != nil {
			return playerErrMsg{err}
		}
		client, err := music.Connect(10 * time.Second)
		if err != nil {
			return playerErrMsg{err}
		}
		return playerReadyMsg{client}
	}
}

func waitForEvent(c *music.Client) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-c.Events
		if !ok {
			return mpvGoneMsg{}
		}
		return mpvEventMsg(ev)
	}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func fetchTimePos(c *music.Client) tea.Cmd {
	return func() tea.Msg {
		var pos, dur float64
		_ = c.GetProperty("time-pos", &pos)
		_ = c.GetProperty("duration", &dur)
		return timePosMsg{pos, dur}
	}
}

// --- update ---

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKey(msg)

	case playerReadyMsg:
		m.client = msg.client
		m.screen = screenPlayer
		m.err = nil
		for _, p := range []string{"media-title", "pause", "core-idle", "playlist-pos", "playlist-count"} {
			_ = m.client.ObserveProperty(p)
		}
		return m, tea.Batch(waitForEvent(m.client), tick(), fetchTimePos(m.client))

	case playerErrMsg:
		m.err = msg.err
		m.screen = screenMenu
		return m, nil

	case mpvEventMsg:
		m.applyEvent(music.IPCEvent(msg))
		return m, waitForEvent(m.client)

	case mpvGoneMsg:
		m.client = nil
		m.screen = screenMenu
		m.status = "Playback finished."
		return m, nil

	case tickMsg:
		if m.screen == screenPlayer && m.client != nil {
			return m, tea.Batch(tick(), fetchTimePos(m.client))
		}
		return m, nil

	case timePosMsg:
		m.timePos, m.duration = msg.pos, msg.dur
		return m, nil
	}
	return m, nil
}

func (m *Model) applyEvent(ev music.IPCEvent) {
	if ev.Event != "property-change" {
		return
	}
	switch ev.Name {
	case "media-title":
		var s string
		if unmarshal(ev.Data, &s) {
			m.title = s
		}
	case "pause":
		var b bool
		if unmarshal(ev.Data, &b) {
			m.paused = b
		}
	case "core-idle":
		var b bool
		if unmarshal(ev.Data, &b) {
			m.coreIdle = b
		}
	case "playlist-pos":
		var n int
		if unmarshal(ev.Data, &n) {
			m.pos = n
			// stale progress from the previous track shouldn't linger
			m.timePos, m.duration = 0, 0
		}
	case "playlist-count":
		var n int
		if unmarshal(ev.Data, &n) {
			m.count = n
		}
	}
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if m.screen == screenMenu {
		switch key {
		case "q", "ctrl+c":
			stopMusic(m.client)
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.routines)-1 {
				m.cursor++
			}
		case "enter", "l":
			m.screen = screenLoading
			m.loading = "Starting study music…"
			m.status = ""
			m.err = nil
			return m, startRoutine()
		}
		return m, nil
	}

	if m.screen == screenPlayer && m.client != nil {
		switch key {
		case "q", "ctrl+c":
			stopMusic(m.client)
			return m, tea.Quit
		case "esc":
			m.client.Close()
			m.client = nil
			m.screen = screenMenu
			m.status = "Music still playing — media keys / Now Playing keep working."
			return m, nil
		case " ":
			_ = m.client.TogglePause()
		case "n", "l", "right":
			_ = m.client.Next()
		case "b", "h", "left":
			_ = m.client.Prev()
		case "s":
			_ = m.client.Quit()
			m.client = nil
			m.screen = screenMenu
			m.status = "Stopped."
			return m, nil
		}
		return m, nil
	}

	if key == "ctrl+c" {
		stopMusic(m.client)
		return m, tea.Quit
	}
	return m, nil
}

// stopMusic shuts down the gm-started mpv, reconnecting if the TUI is not
// currently attached (e.g. the user went back to the menu earlier).
func stopMusic(client *music.Client) {
	if client != nil {
		_ = client.Quit()
		return
	}
	music.StopAny()
}

// --- view ---

// View implements tea.Model.
func (m Model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("☀ good morning") + "\n")

	switch m.screen {
	case screenMenu:
		for i, r := range m.routines {
			cursor := "  "
			line := fmt.Sprintf("%s  %s", r.name, dimStyle.Render(r.desc))
			if i == m.cursor {
				cursor = selectedStyle.Render("▸ ")
				line = selectedStyle.Render(r.name) + "  " + dimStyle.Render(r.desc)
			}
			b.WriteString(cursor + line + "\n")
		}
		if m.err != nil {
			b.WriteString("\n" + errStyle.Render("✗ "+m.err.Error()) + "\n")
		}
		if m.status != "" {
			b.WriteString("\n" + dimStyle.Render(m.status) + "\n")
		}
		b.WriteString("\n" + dimStyle.Render("j/k move · enter/l run · q quit"))

	case screenLoading:
		b.WriteString(m.loading + "\n")
		b.WriteString(dimStyle.Render("(first run fetches the channel's track list — can take a little while)"))

	case screenPlayer:
		state := playingStyle.Render("▶ playing")
		if m.paused {
			state = pausedStyle.Render("⏸ paused")
		} else if m.coreIdle {
			state = pausedStyle.Render("◌ loading…")
		}
		title := m.title
		if title == "" {
			title = dimStyle.Render("loading track…")
		} else {
			title = trackStyle.Render(title)
		}
		b.WriteString(state + "  " + dimStyle.Render(fmt.Sprintf("track %d/%d", m.pos+1, m.count)) + "\n\n")
		b.WriteString("  " + title + "\n")
		if m.duration > 0 {
			b.WriteString("  " + dimStyle.Render(fmt.Sprintf("%s / %s", fmtDur(m.timePos), fmtDur(m.duration))) + "\n")
		}
		b.WriteString("\n" + dimStyle.Render("space play/pause · l next · h prev · s stop · esc menu · q quit"))
	}
	return b.String() + "\n"
}

func fmtDur(seconds float64) string {
	d := time.Duration(seconds) * time.Second
	if d >= time.Hour {
		return fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func unmarshal(data []byte, out any) bool {
	return len(data) > 0 && json.Unmarshal(data, out) == nil
}
