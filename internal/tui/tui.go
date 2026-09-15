// Package tui is the gm terminal UI: a menu of morning routines and a
// player screen for the study-music routine.
package tui

import (
	"encoding/json"
	"fmt"
	"image"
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
	quitting bool
	width    int
	height   int

	client   *music.Client
	title    string
	paused   bool
	coreIdle bool // true while mpv is loading/buffering rather than playing
	pos      int  // 0-based playlist position
	count    int
	timePos  float64
	duration float64

	caps     termCaps    // what the terminal can draw, probed once at startup
	thumbOn  bool        // cover art enabled (toggled with "t")
	thumbID  string      // video ID of the playing track
	thumbImg image.Image // cover for thumbID, once fetched
	thumbPNG string      // on-disk PNG of thumbImg, when one could be written
	thumbArt string      // rendered art, cached until track/size/toggle change
}

// New returns the initial model.
func New() Model {
	return Model{
		screen:   screenMenu,
		routines: []routine{{name: "Music"}},
		thumbOn:  true,
		caps:     probeTerm(),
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
type thumbMsg struct {
	id   string
	img  image.Image
	file string // PNG copy on disk, for terminals that can load it themselves
}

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

// fetchThumb downloads (or reads from cache) a track's cover art. A failure
// just means no art — not worth surfacing as an error in the player.
func fetchThumb(id string) tea.Cmd {
	return func() tea.Msg {
		img, err := music.Thumbnail(id)
		if err != nil {
			return thumbMsg{id: id}
		}
		file, err := music.ThumbnailPNG(id, img)
		if err != nil {
			file = "" // no disk copy; the pixels can still go inline
		}
		return thumbMsg{id: id, img: img, file: file}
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
		for _, p := range []string{"media-title", "pause", "core-idle", "playlist-pos", "playlist-count", "path"} {
			_ = m.client.ObserveProperty(p)
		}
		return m, tea.Batch(waitForEvent(m.client), tick(), fetchTimePos(m.client))

	case playerErrMsg:
		m.err = msg.err
		m.screen = screenMenu
		return m, nil

	case mpvEventMsg:
		cmd := m.applyEvent(music.IPCEvent(msg))
		return m, tea.Batch(cmd, waitForEvent(m.client))

	case mpvGoneMsg:
		if m.quitting { // we closed the connection ourselves on quit
			return m, nil
		}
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

	case thumbMsg:
		if msg.id == m.thumbID && msg.img != nil {
			m.thumbImg, m.thumbPNG = msg.img, msg.file
			m.renderThumb()
		}
		return m, nil

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.renderThumb()
		return m, nil
	}
	return m, nil
}

func (m *Model) applyEvent(ev music.IPCEvent) tea.Cmd {
	if ev.Event != "property-change" {
		return nil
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
	case "path":
		var s string
		if unmarshal(ev.Data, &s) {
			if id := music.VideoID(s); id != m.thumbID {
				m.thumbID = id
				m.thumbImg, m.thumbPNG, m.thumbArt = nil, "", ""
				if id != "" && m.thumbOn {
					return fetchThumb(id)
				}
			}
		}
	}
	return nil
}

// cellAspect returns the pixel size of a character cell, falling back to the
// usual "twice as tall as it is wide" when the terminal wouldn't say. It is
// also what the half-block fallback assumes, since stacking two pixels per cell
// makes each of them square.
func (m Model) cellAspect() (w, h int) {
	if m.caps.cellW > 0 && m.caps.cellH > 0 {
		return m.caps.cellW, m.caps.cellH
	}
	return 1, 2
}

// maxThumbCols caps how wide the cover gets. Left to fill the window it would
// swallow a large terminal whole, so it stays a thumbnail — flush to the left
// edge, with no gutter, and the rest of the row simply left empty.
const maxThumbCols = 48

// thumbSize picks the cover art's size in cells for a 16:9 image, or 0,0 when
// the window can't spare the room.
func (m Model) thumbSize() (cols, rows int) {
	w, h := m.width, m.height
	if w == 0 || h == 0 {
		w, h = 80, 24 // no WindowSizeMsg yet
	}
	cw, ch := m.cellAspect()
	cols = min(maxThumbCols, w)
	rows = max(1, cols*9*cw/(16*ch))
	if maxRows := h - 10; rows > maxRows { // leave room for the rest of the screen
		rows = maxRows
		cols = max(1, rows*16*ch/(9*cw))
	}
	if cols < 16 || rows < 4 {
		return 0, 0
	}
	return cols, rows
}

// renderThumb recomputes the cached art. It is cached on the model because the
// art only changes on a new track, a resize or a toggle — not on every
// one-second progress tick.
func (m *Model) renderThumb() {
	m.thumbArt = ""
	if !m.thumbOn || m.thumbImg == nil {
		return
	}
	cols, rows := m.thumbSize()
	if m.caps.kittyGraphics {
		m.thumbArt = kittyArt(m.thumbImg, m.thumbPNG, cols, rows)
		return
	}
	m.thumbArt = halfBlockArt(m.thumbImg, cols, rows)
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if m.screen == screenMenu {
		switch key {
		case "q", "ctrl+c":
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
			m.loading = "Starting music…"
			m.status = ""
			m.err = nil
			return m, startRoutine()
		}
		return m, nil
	}

	if m.screen == screenPlayer && m.client != nil {
		switch key {
		case "q", "ctrl+c":
			m.quitting = true
			m.client.Close()
			return m, tea.Quit // music keeps playing; rerun gm to reattach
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
		case "t":
			m.thumbOn = !m.thumbOn
			m.renderThumb()
			if m.thumbOn && m.thumbImg == nil && m.thumbID != "" {
				return m, fetchThumb(m.thumbID)
			}
			return m, nil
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
		return m, tea.Quit
	}
	return m, nil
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
			line := r.name
			if i == m.cursor {
				cursor = selectedStyle.Render("▸ ")
				line = selectedStyle.Render(r.name)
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
		if m.thumbArt != "" {
			// Full-bleed: no indent, so the cover meets both edges.
			b.WriteString(m.thumbArt + "\n\n")
		}
		b.WriteString("  " + title + "\n")
		if m.duration > 0 {
			b.WriteString("  " + dimStyle.Render(fmt.Sprintf("%s / %s", fmtDur(m.timePos), fmtDur(m.duration))) + "\n")
		}
		b.WriteString("\n" + dimStyle.Render("space play/pause · l next · h prev · t art · s stop · esc menu · q quit"))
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
