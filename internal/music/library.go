// Package music fetches YouTube channels' track lists via yt-dlp and
// plays them with mpv, controlled over mpv's JSON IPC socket.
package music

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const cacheTTL = 24 * time.Hour

// Track is one playable video from a channel.
type Track struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// URL returns the watch URL mpv should play.
func (t Track) URL() string {
	return "https://www.youtube.com/watch?v=" + t.ID
}

type cacheEntry struct {
	FetchedAt time.Time `json:"fetched_at"`
	Tracks    []Track   `json:"tracks"`
}

// cacheMu guards read-modify-write cycles on the cache file, including from
// background refresh goroutines.
var cacheMu sync.Mutex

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

func loadCache() map[string]cacheEntry {
	path, err := cachePath()
	if err != nil {
		return map[string]cacheEntry{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]cacheEntry{}
	}
	var c map[string]cacheEntry
	if json.Unmarshal(data, &c) != nil || c == nil {
		return map[string]cacheEntry{}
	}
	return c
}

func storeCacheEntry(channel string, tracks []Track) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	c := loadCache()
	c[channel] = cacheEntry{FetchedAt: time.Now(), Tracks: tracks}
	path, err := cachePath()
	if err != nil {
		return
	}
	data, _ := json.Marshal(c)
	_ = os.WriteFile(path, data, 0o644)
}

// normalizeChannel turns a configured channel (full URL or bare @handle)
// into the /videos listing URL yt-dlp should fetch.
func normalizeChannel(c string) string {
	c = strings.TrimRight(strings.TrimSpace(c), "/")
	if strings.HasPrefix(c, "@") {
		c = "https://www.youtube.com/" + c
	}
	if !strings.HasSuffix(c, "/videos") {
		c += "/videos"
	}
	return c
}

// TracksFor returns the merged track list for the configured channels.
// Cached channels are served from cache (refreshing stale ones in the
// background); unknown channels are fetched now, in parallel. An error is
// returned only if no tracks could be obtained at all.
func TracksFor(channels []string) ([]Track, error) {
	cache := loadCache()

	var mu sync.Mutex
	byChannel := map[string][]Track{}
	var fetchErrs []error
	var wg sync.WaitGroup

	for _, raw := range channels {
		ch := normalizeChannel(raw)
		if entry, ok := cache[ch]; ok && len(entry.Tracks) > 0 {
			byChannel[ch] = entry.Tracks
			if time.Since(entry.FetchedAt) >= cacheTTL {
				go func() { _, _ = fetchChannel(ch) }() // refresh for next run
			}
			continue
		}
		wg.Go(func() {
			tracks, err := fetchChannel(ch)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fetchErrs = append(fetchErrs, err)
				return
			}
			byChannel[ch] = tracks
		})
	}
	wg.Wait()

	var merged []Track
	seen := map[string]bool{}
	for _, ch := range channels {
		for _, t := range byChannel[normalizeChannel(ch)] {
			if !seen[t.ID] {
				seen[t.ID] = true
				merged = append(merged, t)
			}
		}
	}
	if len(merged) == 0 {
		if len(fetchErrs) > 0 {
			return nil, fetchErrs[0]
		}
		return nil, fmt.Errorf("no tracks found for configured channels")
	}
	return merged, nil
}

// fetchChannel pulls one channel's video list with yt-dlp (metadata only,
// nothing is downloaded) and writes it to the cache.
func fetchChannel(channel string) ([]Track, error) {
	out, err := exec.Command("yt-dlp", "--flat-playlist", "-J", channel).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("yt-dlp %s: %s", channel, string(ee.Stderr))
		}
		return nil, fmt.Errorf("yt-dlp %s: %w", channel, err)
	}
	var payload struct {
		Entries []Track `json:"entries"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, fmt.Errorf("parse yt-dlp output for %s: %w", channel, err)
	}
	if len(payload.Entries) == 0 {
		return nil, fmt.Errorf("%s returned no videos", channel)
	}
	storeCacheEntry(channel, payload.Entries)
	return payload.Entries, nil
}

// Shuffle returns a shuffled copy of tracks.
func Shuffle(tracks []Track) []Track {
	out := make([]Track, len(tracks))
	copy(out, tracks)
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}
