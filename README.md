# goodmorning (`gm`)

A morning-routine TUI. Run `gm`, pick a routine, go.

## Install

```sh
go install ./cmd/gm
```

Requires `mpv` and `yt-dlp` on PATH (`brew install mpv` + `uv tool install yt-dlp`).

## Routines

### Music

Shuffles the merged video lists of the channels configured in
`~/.config/goodmorning/config.yaml` (created with a default on first run):

```yaml
music:
  channels:
    - https://www.youtube.com/@safeplaceinhere
    - "@AnotherChannel"   # bare handles work too
```

Audio streams via mpv — nothing is downloaded; yt-dlp only resolves stream
URLs and each channel's track list (cached 24h per channel in
`~/Library/Caches/gm/`; new channels fetch in parallel, stale ones refresh in
the background).

Instances share state: every `gm` talks to the same mpv socket, so a second
`gm` in another tab attaches to the live player automatically and mirrors
play/pause/track changes instantly.

**Native macOS controls work**: mpv registers with the MediaPlayer framework
(`--input-media-keys` is on by default), so keyboard media keys and the
Control Center / Now Playing menu-bar widget control play/pause, and
next/previous track map to the shuffled playlist.

**Cover art**: the player shows the current video's thumbnail, flush to the
left edge, and `t` toggles it. On a terminal that speaks the [kitty graphics
protocol](https://sw.kovidgoyal.net/kitty/graphics-protocol/) (kitty, Ghostty,
WezTerm…) it is a real image; anywhere else it degrades to Unicode half-block
art, and to nothing at all on a terminal without color.

gm asks the terminal what it can do at startup rather than guessing from
`$TERM` — a graphics query plus a cell-size query, both terminated by a Device
Attributes request so a terminal that ignores them still answers. The reported
cell size is what keeps the 16:9 aspect honest; the 1:2 fallback is only a
guess. `GM_NO_GRAPHICS=1` forces the half-block path.

Thumbnails are cached in `~/Library/Caches/gm/thumbs/`. The image is handed to
the terminal by *path*, not pasted into the escape sequence, which keeps a
couple of hundred KB of base64 out of the input stream on every repaint (over
SSH, where the terminal can't see local files, it falls back to sending the
pixels inline).

In-TUI controls (vim-friendly): `space` play/pause · `l`/`n` next · `h`/`b` prev ·
`t` cover art · `s` stop · `esc` back to menu · `q` quit.
Quitting the TUI leaves the music playing: mpv stays behind as a detached
background process, still controllable via media keys / Now Playing. Re-running
`gm` reattaches to it automatically; `s` in the player stops it for real.

## Gotcha: yt-dlp must be current

YouTube's PO-token enforcement breaks stale yt-dlp releases with
`HTTP 403 Forbidden` on stream URLs. Homebrew's yt-dlp can lag; the fix is a
current release via `uv tool install --force yt-dlp` (installs to
`~/.local/bin`, which shadows brew's copy on PATH). `gm` pins mpv to whatever
`yt-dlp` resolves on PATH via `--script-opts=ytdl_hook-ytdl_path=…`.
If streaming ever 403s again, upgrade yt-dlp first.

## Layout

- `cmd/gm` — entry point
- `internal/tui` — bubbletea UI (menu + player screens), terminal capability
  probe, kitty-graphics and half-block cover rendering
- `internal/music` — yt-dlp channel fetch/cache, mpv launcher, JSON IPC client,
  thumbnail fetch/cache
