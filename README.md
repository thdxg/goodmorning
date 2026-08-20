# goodmorning (`gm`)

A morning-routine TUI. Run `gm`, pick a routine, go.

## Install

```sh
go install ./cmd/gm
```

Requires `mpv` and `yt-dlp` on PATH (`brew install mpv` + `uv tool install yt-dlp`).

## Routines

### Study music

Shuffles the full video list of [@safeplaceinhere](https://www.youtube.com/@safeplaceinhere/videos)
and streams audio-only via mpv — nothing is downloaded; yt-dlp only resolves
stream URLs and the channel's track list (cached 24h in `~/Library/Caches/gm/`).

**Native macOS controls work**: mpv registers with the MediaPlayer framework
(`--input-media-keys` is on by default), so keyboard media keys and the
Control Center / Now Playing menu-bar widget control play/pause, and
next/previous track map to the shuffled playlist.

In-TUI controls (vim-friendly): `space` play/pause · `l`/`n` next · `h`/`b` prev ·
`s` stop · `esc` back to menu (music keeps playing) · `d` detach (quit TUI,
music keeps playing) · `q` quit TUI and stop music.
Re-running the routine while music is playing reattaches to the running mpv.

## Gotcha: yt-dlp must be current

YouTube's PO-token enforcement breaks stale yt-dlp releases with
`HTTP 403 Forbidden` on stream URLs. Homebrew's yt-dlp can lag; the fix is a
current release via `uv tool install --force yt-dlp` (installs to
`~/.local/bin`, which shadows brew's copy on PATH). `gm` pins mpv to whatever
`yt-dlp` resolves on PATH via `--script-opts=ytdl_hook-ytdl_path=…`.
If streaming ever 403s again, upgrade yt-dlp first.

## Layout

- `cmd/gm` — entry point
- `internal/tui` — bubbletea UI (menu + player screens)
- `internal/music` — yt-dlp channel fetch/cache, mpv launcher, JSON IPC client
