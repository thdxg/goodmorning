package music

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// thumbSizes are the cover variants to try, best first. Both are true 16:9
// (hqdefault and friends are 4:3 with black bars). maxresdefault is only
// present for videos uploaded with one, so mqdefault is the guaranteed floor.
var thumbSizes = []string{"maxresdefault", "hq720", "mqdefault"}

const thumbURL = "https://i.ytimg.com/vi/%s/%s.jpg"

// VideoID extracts the video ID from an mpv `path` — the watch URL gm wrote
// into the playlist. It returns "" for anything that isn't a YouTube URL, and
// for IDs that wouldn't be safe as a cache filename.
func VideoID(path string) string {
	u, err := url.Parse(strings.TrimSpace(path))
	if err != nil {
		return ""
	}
	var id string
	switch host := strings.TrimPrefix(u.Host, "www."); {
	case host == "youtu.be":
		id = strings.Trim(u.Path, "/")
	case host == "youtube.com" || host == "m.youtube.com":
		id = u.Query().Get("v")
	}
	if id == "" || !validID(id) {
		return ""
	}
	return id
}

// validID guards the cache path: YouTube IDs are base64url-ish, so anything
// with a separator in it isn't one.
func validID(id string) bool {
	if len(id) > 32 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func thumbPath(id string) (string, error) {
	base, err := CacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "thumbs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, id+".jpg"), nil
}

// Thumbnail returns the cover image for a video, downloading it once and
// keeping the JPEG in the gm cache dir for later runs.
func Thumbnail(id string) (image.Image, error) {
	if !validID(id) || id == "" {
		return nil, fmt.Errorf("not a youtube video id: %q", id)
	}
	path, err := thumbPath(id)
	if err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(path); err == nil {
		if img, err := jpeg.Decode(bytes.NewReader(data)); err == nil {
			return img, nil
		}
		// truncated or corrupt cache file — fall through and refetch
	}
	var firstErr error
	for _, size := range thumbSizes {
		data, err := fetchThumbBytes(fmt.Sprintf(thumbURL, id, size))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("decode %s for %s: %w", size, id, err)
			}
			continue
		}
		_ = os.WriteFile(path, data, 0o644)
		return img, nil
	}
	return nil, firstErr
}

// ThumbnailPNG returns the path to a PNG copy of a cover, encoding it from the
// cached JPEG on first use. The kitty graphics protocol can load an image
// straight off disk, which keeps a couple of hundred KB of base64 out of the
// terminal's input stream on every repaint.
func ThumbnailPNG(id string, img image.Image) (string, error) {
	if !validID(id) || id == "" {
		return "", fmt.Errorf("not a youtube video id: %q", id)
	}
	path, err := thumbPath(id)
	if err != nil {
		return "", err
	}
	path = strings.TrimSuffix(path, ".jpg") + ".png"
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		return path, nil
	}
	// A cover only ever renders a couple of hundred pixels wide, and a
	// full-resolution photo re-encoded as PNG is megabytes. Scale it to what
	// the terminal can actually show before it goes in the cache.
	if b := img.Bounds(); b.Dx() > pngMaxWidth {
		img = scaleImage(img, pngMaxWidth, b.Dy()*pngMaxWidth/b.Dx())
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", fmt.Errorf("encode png for %s: %w", id, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func fetchThumbBytes(u string) ([]byte, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(u)
	if err != nil {
		return nil, fmt.Errorf("fetch thumbnail: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch thumbnail: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// pngMaxWidth bounds the cached PNG. The cover is capped at 48 cells wide, and
// even a HiDPI cell is about 16 pixels across, so this covers the widest it can
// actually be drawn.
const pngMaxWidth = 768

// scaleImage box-filters img down to w×h. Averaging whole source boxes rather
// than sampling one pixel per target keeps a downscaled photo from shimmering.
func scaleImage(img image.Image, w, h int) *image.RGBA {
	bounds := img.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if sw < 1 || sh < 1 || w < 1 || h < 1 {
		return out
	}
	type acc struct{ r, g, b, n uint64 }
	sums := make([]acc, w*h)
	for y := range sh {
		ty := y * h / sh
		for x := range sw {
			tx := x * w / sw
			r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			a := &sums[ty*w+tx]
			a.r, a.g, a.b, a.n = a.r+uint64(r>>8), a.g+uint64(g>>8), a.b+uint64(b>>8), a.n+1
		}
	}
	for y := range h {
		for x := range w {
			a := sums[y*w+x]
			if a.n == 0 {
				continue
			}
			out.Set(x, y, color.RGBA{uint8(a.r / a.n), uint8(a.g / a.n), uint8(a.b / a.n), 0xff})
		}
	}
	return out
}
