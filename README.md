# Bookarr

[![CI](https://github.com/notnedm/bookarr/actions/workflows/ci.yml/badge.svg)](https://github.com/notnedm/bookarr/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/notnedm/bookarr)](https://github.com/notnedm/bookarr/releases)
[![License](https://img.shields.io/github/license/notnedm/bookarr)](LICENSE)

Your users request ebooks and audiobooks; Bookarr finds, downloads and files them, ready to read or listen to. Like Sonarr and Seerr, for books.

**[Install](#quick-start)** · [Docs](https://notnedm.github.io/bookarr/docs/) · [Website](https://notnedm.github.io/bookarr/)

![Bookarr Discover page](site/assets/screenshots/discover.webp)

Installs on your phone as an app and plays saved audiobooks offline:

<img src="site/assets/screenshots/listen-mobile.webp" width="260" alt="Audiobook player on a phone with cover, chapter progress, speed, sleep timer and Save for offline">

## Features

- Requests with approval, for ebooks and audiobooks separately
- Prowlarr sync, quality profiles and language filters
- Transmission, qBittorrent, SABnzbd and NZBGet, plus manual downloads
- IRC sources: search channels with `@search` and receive files over DCC with a built-in client; give any indexer its own download client
- Series requests, multi-book packs and import review; duplicate series are merged and box sets kept out of them
- Kindle conversion and an in-browser ebook reader with text, font and theme settings
- Kobo sync over Wi-Fi: your watchlist appears on your e-reader as KEPUB, no calibre needed
- Audiobook player with chapters, sleep timer and offline listening (installable app)
- Discover rows for comics, graphic novels and long-running series
- Book data from Open Library, Google Books, Audible and Hardcover with tidy genres; Goodreads as an optional fallback
- Hide books from Discover; sensitive content is hidden there by default
- Admin uploads of your own files, and deletion of unwanted folders in Library Import
- Source links and one-step blocklisting from history
- Notifications: in-app, email, webhook, ntfy
- Watchlist with Goodreads and StoryGraph import, plus a year-in-books summary (Unbound) each December
- Sign-in with local accounts, Plex or OpenID Connect

## Quick start

<details>
<summary>Docker Compose (Bookarr, Prowlarr, Transmission)</summary>

```sh
curl -fsSLo docker-compose.yml https://raw.githubusercontent.com/notnedm/bookarr/main/docker-compose.example.yml
mkdir -p data/stack/torrents data/stack/media/ebooks data/stack/media/audiobooks
printf 'PUID=%s\nPGID=%s\n' "$(id -u)" "$(id -g)" > .env
docker compose up -d
```

</details>

1. Run the commands above.
2. Open <http://localhost:8789> and create the admin account.
3. Connect Prowlarr under **Settings → Prowlarr** ([full steps](https://notnedm.github.io/bookarr/docs/)).

## Documentation

- [Install](https://notnedm.github.io/bookarr/docs/install.html): Docker, Kubernetes, binary, reverse proxy
- [Configuration](https://notnedm.github.io/bookarr/docs/configuration.html): every environment variable
- [Upgrading](https://notnedm.github.io/bookarr/docs/upgrading.html): image tags and backups
- [API](docs/ARCHITECTURE.md): section 6 and 18

## Development

Needs Go 1.26.10+ and Node.js 22.12+. Run `make build`, then `BOOKARR__APP__CONFIGDIR=./config ./bin/bookarr`.

Issues and pull requests are welcome: start with [CONTRIBUTING.md](CONTRIBUTING.md). Checks and code layout are in [AGENTS.md](AGENTS.md). Report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## AI disclosure

AI was used to design and write Bookarr.

## License

Bookarr is licensed under [MIT](LICENSE).

The `-calibre` images also contain [calibre](https://calibre-ebook.com) (GPL-3.0) and other Debian packages, unmodified and under their own licenses. Bookarr runs calibre's `ebook-convert` as a separate program. Each package's license is in `/usr/share/doc/<package>/copyright` inside the image, and its source is on [sources.debian.org](https://sources.debian.org/src/calibre/).
