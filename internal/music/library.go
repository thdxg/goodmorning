// Package music fetches a YouTube channel's track list via yt-dlp and
// plays it with mpv, controlled over mpv's JSON IPC socket.
package music

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// ChannelURL is the study-music channel the routine pulls tracks from.
const ChannelURL = "https://www.youtube.com/@safeplaceinhere/videos"

const cacheTTL = 24 * time.Hour

// Track is one playable video from the channel.
type Track struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// URL returns the watch URL mpv should play.
func (t Track) URL() string {
	return "https://www.youtube.com/watch?v=" + t.ID
}

type cacheFile struct {
	FetchedAt time.Time `json:"fetched_at"`
	Tracks    []Track   `json:"tracks"`
}

// CacheDir returns (and creates) the gm cache directory.
func CacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "gm")
	return dir, os.MkdirAll(dir, 0o755)
}

func cachePath() (string, error) {
	dir, err := CacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tracks.json"), nil
}

// LoadCached returns the cached track list and whether it is still fresh.
// A nil slice means there is no usable cache.
func LoadCached() (tracks []Track, fresh bool) {
	path, err := cachePath()
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var c cacheFile
	if json.Unmarshal(data, &c) != nil || len(c.Tracks) == 0 {
		return nil, false
	}
	return c.Tracks, time.Since(c.FetchedAt) < cacheTTL
}

// FetchTracks pulls the channel's video list with yt-dlp (metadata only,
// nothing is downloaded) and writes it to the cache.
func FetchTracks() ([]Track, error) {
	out, err := exec.Command("yt-dlp", "--flat-playlist", "-J", ChannelURL).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("yt-dlp: %s", string(ee.Stderr))
		}
		return nil, fmt.Errorf("yt-dlp: %w", err)
	}
	var payload struct {
		Entries []Track `json:"entries"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, fmt.Errorf("parse yt-dlp output: %w", err)
	}
	if len(payload.Entries) == 0 {
		return nil, fmt.Errorf("channel returned no videos")
	}
	saveCache(payload.Entries)
	return payload.Entries, nil
}

func saveCache(tracks []Track) {
	path, err := cachePath()
	if err != nil {
		return
	}
	data, _ := json.Marshal(cacheFile{FetchedAt: time.Now(), Tracks: tracks})
	_ = os.WriteFile(path, data, 0o644)
}

// Shuffle returns a shuffled copy of tracks.
func Shuffle(tracks []Track) []Track {
	out := make([]Track, len(tracks))
	copy(out, tracks)
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}
