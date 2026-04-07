# Ani Stream API

> A local anime stream resolver built in Go. Search anime, resolve episodes, and proxy video streams — no accounts, no ads, no API keys.

![Go](https://img.shields.io/badge/Go-1.21+-00ADD8?style=flat&logo=go)
![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20Mac%20%7C%20Linux-brightgreen)
![Source](https://img.shields.io/badge/source-AllAnime-blueviolet)
![License](https://img.shields.io/badge/license-MIT-blue)

---

## What It Does

- 🔍 **Search** anime via AllAnime's GraphQL API
- 🎬 **Resolve** direct `.m3u8` and `.mp4` stream URLs for any episode
- 🔁 **Proxy** video streams with correct headers (bypasses CORS/Referer blocks)
- 📋 **Rewrite** `.m3u8` playlists so all segments route through the local proxy
- 🔀 **Fallback** sources: MP4Upload, HLS embeds, Anitaku, HiAnime (via optional Node.js service)
- ⚡ **Cache** repeated lookups for instant responses

---

## Table of Contents

- [Requirements](#requirements)
- [Quick Start](#quick-start)
- [API Endpoints](#api-endpoints)
- [Example Usage](#example-usage)
- [Optional: HiAnime Fallback](#optional-hianime-fallback)
- [Project Structure](#project-structure)
- [Troubleshooting](#troubleshooting)

---

## Requirements

- **Go 1.21+** — [go.dev/dl](https://go.dev/dl/)

That's it. No Python, no Node, no Docker.

---

## Quick Start

### Windows

Double-click `start.bat` — it builds and runs automatically.

Or from PowerShell / CMD:

```bat
cd path\to\this\folder
go build -o stream-api.exe main.go
stream-api.exe
```

### Mac / Linux

```bash
cd path/to/this/folder
go build -o stream-api main.go
./stream-api
```

The API starts at **http://localhost:8080**

---

## API Endpoints

### `GET /search`
Search for anime by name.
```
/search?q=naruto
```

### `GET /episodes/{animeID}`
Get available episodes (sub/dub) for a given anime ID.
```
/episodes/ANIME_ID_HERE
```

### `GET /play`
Resolve the stream URL for a specific episode.
```
/play?id={animeID}&ep=1&lang=sub
```

| Param  | Required | Default | Description             |
|--------|----------|---------|-------------------------|
| `id`   | ✅       | —       | Anime ID from `/search` |
| `ep`   | ❌       | `1`     | Episode number          |
| `lang` | ❌       | `sub`   | `sub` or `dub`          |

### `GET /proxy`
Proxy any stream URL with correct headers. Rewrites `.m3u8` playlists automatically.
```
/proxy?url={streamURL}
```

### `GET /anitaku`
Fallback: search Anitaku (GoGoAnime) and return an embed URL.
```
/anitaku?q=naruto&ep=1
```

### `GET /miruro`
Fallback: resolve a stream from HiAnime (requires `miruro-service.js` + Node.js).
```
/miruro?q=naruto&ep=1&lang=sub
```

### Other

| Endpoint           | Description                        |
|--------------------|------------------------------------|
| `GET /`            | API status and version             |
| `GET /watch`       | Serves `index.html` if present     |
| `GET /cache/stats` | Number of cached entries           |
| `GET /cache/clear` | Clears all cached data             |

---

## Example Usage

**1. Search for an anime:**
```bash
curl "http://localhost:8080/search?q=solo+leveling"
```

**2. Resolve a stream using the ID from step 1:**
```bash
curl "http://localhost:8080/play?id=ANIME_ID_HERE&ep=1&lang=sub"
```

**3. Play the stream in a media player:**
```bash
# mpv
mpv "http://localhost:8080/proxy?url=STREAM_URL_HERE"

# VLC
vlc "http://localhost:8080/proxy?url=STREAM_URL_HERE"
```

**4. Use in a web player with HLS.js:**
```javascript
const hls = new Hls();
hls.loadSource('http://localhost:8080/proxy?url=' + encodeURIComponent(streamURL));
hls.attachMedia(document.querySelector('video'));
```

---

## Optional: HiAnime Fallback

If you want the `/miruro` endpoint, you need Node.js installed. Then run:

```bash
node miruro-service.js
```

This runs on port `8081` and the Go API auto-connects to it. Completely optional — the main API works fine without it.

---

## Project Structure

```
├── main.go              # Entire API — single file, zero dependencies
├── go.mod               # Go module file
├── start.bat            # Windows launcher
├── miruro-service.js    # Optional: HiAnime fallback (needs Node.js)
└── README.md
```

---

## Troubleshooting

| Problem | Fix |
|--------|-----|
| `go: command not found` | Install Go from [go.dev/dl](https://go.dev/dl/) and restart your terminal |
| Build errors | Make sure you're on Go 1.21+: `go version` |
| No search results | AllAnime may be temporarily down — try again in a few minutes |
| Stream won't play | Try a different episode or use `/anitaku` as fallback |
| Port 8080 in use | Change the port constant at the top of `main.go` |

---

## Notes

- Stream URLs are temporary — always resolve fresh via `/play`
- The proxy handles CORS so it works from any web frontend
- All responses include `Access-Control-Allow-Origin: *`
- Cache is in-memory only and clears on restart
