package music

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// SocketPath is where the mpv IPC socket lives.
func SocketPath() (string, error) {
	dir, err := CacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mpv.sock"), nil
}

// StartPlayer launches an mpv child process playing the given tracks as an
// audio-only playlist. mpv streams from YouTube via yt-dlp — nothing is
// downloaded. macOS media keys / Now Playing work out of the box
// (--input-media-keys defaults to yes). mpv shares gm's process group, so it
// stops when the TUI's terminal session goes away.
func StartPlayer(tracks []Track) error {
	sock, err := SocketPath()
	if err != nil {
		return err
	}
	dir, _ := CacheDir()
	playlist := filepath.Join(dir, "playlist.m3u")
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, t := range tracks {
		fmt.Fprintf(&b, "#EXTINF:-1,%s\n%s\n", t.Title, t.URL())
	}
	if err := os.WriteFile(playlist, []byte(b.String()), 0o644); err != nil {
		return err
	}
	_ = os.Remove(sock)

	args := []string{
		"--no-video",
		"--no-terminal",
		"--ytdl-format=bestaudio/best",
		"--input-ipc-server=" + sock,
		"--playlist=" + playlist,
	}
	// Pin the yt-dlp binary so mpv doesn't pick up a stale copy: YouTube
	// changes often require a current yt-dlp release to stream at all.
	if ytdlp, err := exec.LookPath("yt-dlp"); err == nil {
		args = append(args, "--script-opts=ytdl_hook-ytdl_path="+ytdlp)
	}
	cmd := exec.Command("mpv", args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap if it exits while we're alive
	return nil
}

// Client is a minimal mpv JSON IPC client.
type Client struct {
	conn   net.Conn
	mu     sync.Mutex
	nextID int
	// pending maps request_id -> reply channel
	pending map[int]chan ipcReply
	// Events receives property-change and other mpv events.
	Events chan IPCEvent
	closed chan struct{}
}

type ipcReply struct {
	Error string          `json:"error"`
	Data  json.RawMessage `json:"data"`
}

// IPCEvent is an asynchronous event from mpv.
type IPCEvent struct {
	Event string          `json:"event"`
	Name  string          `json:"name"`
	Data  json.RawMessage `json:"data"`
}

// Connect dials the mpv socket, retrying until timeout so callers can connect
// right after StartPlayer.
func Connect(timeout time.Duration) (*Client, error) {
	sock, err := SocketPath()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	var conn net.Conn
	for {
		conn, err = net.Dial("unix", sock)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("mpv socket: %w", err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	c := &Client{
		conn:    conn,
		nextID:  1,
		pending: map[int]chan ipcReply{},
		Events:  make(chan IPCEvent, 64),
		closed:  make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

// StopAny quits any reachable gm-started mpv instance.
func StopAny() {
	if !Running() {
		return
	}
	if c, err := Connect(time.Second); err == nil {
		_ = c.Quit()
	}
}

// Running reports whether an mpv instance is reachable on the socket.
func Running() bool {
	sock, err := SocketPath()
	if err != nil {
		return false
	}
	conn, err := net.DialTimeout("unix", sock, 300*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (c *Client) readLoop() {
	scanner := bufio.NewScanner(c.conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		var probe struct {
			Event     string `json:"event"`
			RequestID int    `json:"request_id"`
		}
		if json.Unmarshal(line, &probe) != nil {
			continue
		}
		if probe.Event != "" {
			var ev IPCEvent
			if json.Unmarshal(line, &ev) == nil {
				select {
				case c.Events <- ev:
				default: // drop if consumer is slow
				}
			}
			continue
		}
		var reply ipcReply
		_ = json.Unmarshal(line, &reply)
		c.mu.Lock()
		ch, ok := c.pending[probe.RequestID]
		delete(c.pending, probe.RequestID)
		c.mu.Unlock()
		if ok {
			ch <- reply
		}
	}
	close(c.closed)
	close(c.Events)
}

// Closed returns a channel that is closed when the connection drops
// (i.e. mpv exited).
func (c *Client) Closed() <-chan struct{} { return c.closed }

// Close terminates the IPC connection (mpv keeps playing).
func (c *Client) Close() { c.conn.Close() }

func (c *Client) command(args ...any) (json.RawMessage, error) {
	c.mu.Lock()
	id := c.nextID
	c.nextID++
	ch := make(chan ipcReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	msg, _ := json.Marshal(map[string]any{"command": args, "request_id": id})
	if _, err := c.conn.Write(append(msg, '\n')); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case reply := <-ch:
		if reply.Error != "success" {
			return nil, fmt.Errorf("mpv: %s", reply.Error)
		}
		return reply.Data, nil
	case <-c.closed:
		return nil, fmt.Errorf("mpv connection closed")
	case <-time.After(5 * time.Second):
		return nil, fmt.Errorf("mpv: command timed out")
	}
}

// RawCommand sends an arbitrary mpv command and discards the result.
func (c *Client) RawCommand(args ...any) error {
	_, err := c.command(args...)
	return err
}

// ObserveProperty subscribes to property-change events for name.
func (c *Client) ObserveProperty(name string) error {
	c.mu.Lock()
	id := c.nextID
	c.nextID++
	c.mu.Unlock()
	_, err := c.command("observe_property", id, name)
	return err
}

// GetProperty fetches a property value into out.
func (c *Client) GetProperty(name string, out any) error {
	data, err := c.command("get_property", name)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// TogglePause flips play/pause.
func (c *Client) TogglePause() error {
	_, err := c.command("cycle", "pause")
	return err
}

// Next skips to the next playlist entry.
func (c *Client) Next() error {
	_, err := c.command("playlist-next", "weak")
	return err
}

// Prev goes back to the previous playlist entry.
func (c *Client) Prev() error {
	_, err := c.command("playlist-prev", "weak")
	return err
}

// Quit stops playback and exits mpv.
func (c *Client) Quit() error {
	_, err := c.command("quit")
	return err
}
