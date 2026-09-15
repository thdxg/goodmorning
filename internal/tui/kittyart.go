package tui

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

// kittyImageID is the graphics-protocol slot gm keeps the cover in. One fixed
// ID per process means each track's cover replaces the last rather than
// growing the terminal's image store, and it stays inside the 1..255 range the
// 256-color foreground encoding below can address.
const kittyImageID = 158

// kittyArt renders img as a cols×rows kitty graphics image. When file names a
// PNG copy of img that the terminal can read for itself, the image is sent by
// path instead of inline — see [transmission].
//
// It deliberately avoids drawing the image at the cursor, which would fight
// bubbletea's line-diffing renderer. Instead it transmits a *virtual*
// placement (U=1) and returns Unicode placeholder cells (U+10EEEE carrying
// row/column diacritics, foreground-colored with the image ID) that stand in
// for it. Those are ordinary text cells, so the renderer can diff, move and
// repaint them like any other line, and the terminal keeps the real pixels
// pinned to wherever they end up.
//
// The transmit sequence rides along at the front: it is an APC sequence, which
// both lipgloss and bubbletea's width accounting treat as zero-width, and it
// is idempotent, so a repaint simply re-uploads the same image to the same ID.
func kittyArt(img image.Image, file string, cols, rows int) string {
	if img == nil || cols < 1 || rows < 1 {
		return ""
	}
	opts := &kitty.Options{
		Action:           kitty.TransmitAndPut,
		Format:           kitty.PNG,
		ID:               kittyImageID,
		VirtualPlacement: true,
		Columns:          cols,
		Rows:             rows,
		Quite:            2, // no OK/error replies: bubbletea owns stdin
	}
	if byPath := file != "" && !remoteSession(); byPath {
		opts.Transmission, opts.File = kitty.File, file
	} else {
		opts.Transmission, opts.Chunk = kitty.Direct, true
	}
	var transmit bytes.Buffer
	if err := kitty.EncodeGraphics(&transmit, img, opts); err != nil {
		if opts.Transmission != kitty.File {
			return ""
		}
		// The file went missing; fall back to sending the pixels inline.
		opts.Transmission, opts.File, opts.Chunk = kitty.Direct, "", true
		transmit.Reset()
		if err := kitty.EncodeGraphics(&transmit, img, opts); err != nil {
			return ""
		}
	}

	var b strings.Builder
	b.Write(transmit.Bytes())
	fg := fmt.Sprintf("\x1b[38;5;%dm", kittyImageID)
	for r := range rows {
		b.WriteString(fg)
		for c := range cols {
			b.WriteRune(kitty.Placeholder)
			b.WriteRune(kitty.Diacritic(r))
			b.WriteRune(kitty.Diacritic(c))
		}
		b.WriteString("\x1b[39m")
		if r < rows-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// termCaps is what the terminal told us about itself at startup.
type termCaps struct {
	kittyGraphics bool
	// cellW/cellH are a character cell's size in pixels, 0 when the terminal
	// wouldn't say. They set how tall a 16:9 cover has to be in rows.
	cellW, cellH int
}

// remoteSession reports whether the terminal is on another machine, in which
// case it can't open a file by path and the pixels have to go over the wire.
func remoteSession() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != ""
}

// probeTerm asks the terminal what it can do, rather than guessing from $TERM:
// whether it speaks the kitty graphics protocol, and how big a character cell
// is. Both queries are followed by a Primary Device Attributes request — every
// terminal answers DA1, so DA1 arriving with no graphics reply ahead of it is a
// definitive no, which keeps the common case fast instead of waiting out a
// timeout. Call this before bubbletea starts: it needs stdin to itself.
func probeTerm() termCaps {
	var caps termCaps
	if os.Getenv("GM_NO_GRAPHICS") != "" {
		return caps
	}
	in, out := os.Stdin, os.Stdout
	if !term.IsTerminal(in.Fd()) || !term.IsTerminal(out.Fd()) {
		return caps
	}
	state, err := term.MakeRaw(in.Fd())
	if err != nil {
		return caps
	}
	defer term.Restore(in.Fd(), state) //nolint:errcheck

	const query = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\" + // kitty graphics?
		"\x1b[16t" + // cell size in pixels
		"\x1b[c" // DA1, the "everything before this has been answered" marker
	if _, err := io.WriteString(out, query); err != nil {
		return caps
	}

	// os.File deadlines don't work on a tty ("file type does not support
	// deadline"), so bound each read with poll(2) instead. Reading without a
	// bound would hang gm on a terminal that answers nothing.
	deadline := time.Now().Add(500 * time.Millisecond)
	var buf []byte
	chunk := make([]byte, 256)
	for {
		wait := time.Until(deadline)
		if wait <= 0 {
			break
		}
		fds := []unix.PollFd{{Fd: int32(in.Fd()), Events: unix.POLLIN}}
		ready, err := unix.Poll(fds, int(wait.Milliseconds()))
		if err == unix.EINTR {
			continue
		}
		if err != nil || ready == 0 {
			break
		}
		n, err := in.Read(chunk)
		buf = append(buf, chunk[:n]...)
		// The DA1 reply (CSI ? … c) means every query above has been answered.
		if i := bytes.Index(buf, []byte("\x1b[?")); i >= 0 &&
			bytes.ContainsRune(buf[i:], 'c') {
			break
		}
		if err != nil {
			break
		}
	}

	caps.kittyGraphics = bytes.Contains(buf, []byte("\x1b_G")) && bytes.Contains(buf, []byte("OK"))
	caps.cellH, caps.cellW = parseCellSize(buf)
	return caps
}

// parseCellSize pulls the cell height and width out of a CSI 16 t reply,
// which looks like "ESC [ 6 ; <height> ; <width> t".
func parseCellSize(buf []byte) (h, w int) {
	i := bytes.Index(buf, []byte("\x1b[6;"))
	if i < 0 {
		return 0, 0
	}
	rest := buf[i+4:]
	end := bytes.IndexByte(rest, 't')
	if end < 0 {
		return 0, 0
	}
	parts := bytes.Split(rest[:end], []byte(";"))
	if len(parts) != 2 {
		return 0, 0
	}
	h, err1 := strconv.Atoi(string(parts[0]))
	w, err2 := strconv.Atoi(string(parts[1]))
	if err1 != nil || err2 != nil || h <= 0 || w <= 0 {
		return 0, 0
	}
	return h, w
}
