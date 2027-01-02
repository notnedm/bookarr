# Bookarr demo instance

A throwaway Bookarr filled with public domain books, for screenshots. Fake Open
Library, Audible, Prowlarr, Transmission and SABnzbd run inside the demo
process. The only outbound request is Bookarr's update check against GitHub
(the About page shows "Up to date" when it succeeds).

```sh
make demo                             # builds the web UI first if there is none
go run ./tools/demo -port 9000        # another port
go run ./tools/demo -bin bin/bookarr  # an already built binary
```

Run it from the repository root. It builds `cmd/bookarr` (reporting version
0.3.0), seeds it, prints `Bookarr demo ready: http://127.0.0.1:8789` and runs
until Ctrl-C, which removes its temporary directory. Run `make web` first after
changing the frontend.

| User | Password | Role |
|---|---|---|
| `admin` | `demo-password-1` | owner; take the screenshots as this user |
| `reader` | `demo-password-1` | can request and download |

With calibre installed the Kindle copy of *The Wonderful Wizard of Oz* is a real
AZW3 conversion; without it that book gets a PDF instead.

## Screenshots

1. Use Chromium with a 1280×800 viewport at `deviceScaleFactor: 1.5` (1920×1200 images).
2. Wait about 3 s per page so covers load, and move the mouse off the cards.
3. Save each page as PNG, then convert: `cwebp -q 82 page.png -o site/assets/screenshots/<file>`.

**No screenshot shows Unbound** (banner, Watchlist card or page). Finished books
are seeded in the year before last, but the demo's requests and downloads are
current. So from 1 December to 15 January, answer `/api/v1/me/unbound` with no
years before the app loads (Puppeteer):

```js
await page.evaluateOnNewDocument(() => {
  const fetch0 = window.fetch.bind(window)
  window.fetch = (input, init) =>
    /\/api\/v1\/me\/unbound(\?|$)/.test(typeof input === 'string' ? input : input.url)
      ? Promise.resolve(new Response('{"years":[]}', { headers: { 'Content-Type': 'application/json' } }))
      : fetch0(input, init)
})
```

With ffmpeg installed, the Oz audiobook gets its 24 real chapter titles over
3 h 58 min of silence (for `listen.webp`); without it the player shows one chapter.

Paths below are relative to the printed URL.

| File | Page | What must be visible |
|---|---|---|
| `discover.webp` | `/` | Recently Added and Recent Requests rows with covers, format pills and status dots; badges in the sidebar |
| `book.webp` | `/book/ol:OL9000001W` | *The Wonderful Wizard of Oz*: ebook and audiobook panels both Available, narrator and duration, "Best for Kindle" chip on the file list |
| `series.webp` | `/series/audible%3Aseries%3AB0DEMOOZ00` | Oz series: availability counts, books 1–5 with covers, "Request series" |
| `requests.webp` | `/requests` | "Needs action": pending requests with Approve/Decline |
| `watchlist.webp` | `/watchlist` | "Want to read" tab with covers, tab counts, Import button |
| `listen.webp` | `/listen/<Oz audiobook media id>` (**Listen** on the *Wizard of Oz* book page) | the player with cover, controls and chapter list |
| `kobo.webp` | `/profile`, after setting **Application URL** to `https://bookarr.example.com` and adding a device named "Kobo Libra" | the Kobo sync card with its watchlist text, the one-time `api_endpoint` line and the device row |
| `upload.webp` | `/book/ol:OL9000001W` → **Upload files** on a media card | the upload modal with two files queued, not yet sent |
| `activity.webp` | `/activity/queue` | a torrent and a usenet download in progress, the Sherlock Holmes pack "Import blocked", the failed Time Machine |
| `import-review.webp` | `/activity/queue` → "Review import" | two files matched to their books, one "Choose a book…" |
| `settings-notifications.webp` | `/settings/notifications` | the Email card with its events (example.com values) |
| `about.webp` | `/settings/about` | version 0.3.0 and the system table |
| `preview.webp` | `/book/ol:OL9000001W` → eye button on the EPUB | the preview modal on chapter "The Cyclone" with the **Aa** settings popover open |

### Phone screenshots

Use a 390×844 viewport with `deviceScaleFactor: 3`, `isMobile: true` and
`hasTouch: true` (1170×2532 images).

| File | Page | What must be visible |
|---|---|---|
| `listen-mobile.webp` | `/listen/<Oz audiobook media id>` | the player a few minutes into "The Road Through the Forest", sleep timer "End of chapter" |
| `reader-mobile.webp` | `/book/ol:OL9000001W` → eye button on the EPUB | the EPUB reader on chapter "The Cyclone", `prefers-color-scheme: dark` (System theme). Chromium lays out the sandboxed iframe at width ÷ deviceScaleFactor, so take this one at deviceScaleFactor 1 and save with `clip: {x: 0, y: 0, width: 390, height: 844, scale: 3}` |
| `discover-mobile.webp` | `/` | Discover with rows of covers and the bottom tab bar |

The seeded notification agents point at `example.com` hosts. Do not press their
Test buttons while taking screenshots.

## Changing the data

The catalogue is in `catalog.go`, the seed steps in `seed.go`. Add a cover to
`covers/` (at most 60 KB, public domain) and record it in `covers/SOURCES.md`.
Book and series URLs follow catalogue order, so append new books at the end.
