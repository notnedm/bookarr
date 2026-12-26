# Bookarr

[![CI](https://github.com/notnedm/bookarr/actions/workflows/ci.yml/badge.svg)](https://github.com/notnedm/bookarr/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/notnedm/bookarr)](https://github.com/notnedm/bookarr/releases)
[![Container](https://img.shields.io/badge/ghcr.io-notnedm%2Fbookarr-blue)](https://github.com/notnedm/bookarr/pkgs/container/bookarr)
[![License](https://img.shields.io/github/license/notnedm/bookarr)](LICENSE)

Bookarr is a Sonarr/Radarr-style library manager for ebooks and audiobooks with a
Seerr-style request front end. It searches through Prowlarr, downloads with
Transmission, qBittorrent and SABnzbd, organises the library, and lets the people you invite
request books and download the files.

Website and install guide: <https://notnedm.github.io/bookarr/>

| Discover | Book | Requests |
|---|---|---|
| ![Discover page](site/assets/screenshots/discover.png) | ![Book page](site/assets/screenshots/book.png) | ![Requests page](site/assets/screenshots/requests.png) |

| Series | Bookarr Wrapped |
|---|---|
| ![Series page](site/assets/screenshots/series.png) | ![Bookarr Wrapped](site/assets/screenshots/wrapped.png) |

## Features

### Library and requests

- One entry per book; ebook and audiobook are monitored, requested, searched,
  downloaded and served independently
- Seerr-style discover, search and requests, with approval or auto-approval
- Series pages with **Request series**; omnibus and box-set editions are shown as
  their parts
- Sign in with Plex, local accounts or any OpenID Connect provider (Authentik,
  Authelia, Keycloak, Pocket ID...), with per-user permissions
- Language filters, English by default
- Raw file downloads (multi-file audiobooks as a zip); no built-in reader or player

### Search, download and import

- Prowlarr sync: connect once and its indexers are imported and kept up to date;
  Torznab and Newznab indexers can also be added by hand
- Torrents and usenet: Transmission, qBittorrent and SABnzbd, with every
  download labelled `bookarr` (the category in SABnzbd)
- Quality profiles, automatic and interactive search
- Multi-book packs, downloaded like season packs: one download for several books
  of a series
- Pack import review: split a trilogy download into its books, each named and
  filed correctly
- Import by hardlink, copy or move, with configurable naming

### For readers

- [Kindle conversion](#kindle-conversion) queue with position and progress, and
  automatic conversion for requests marked "Kindle compatible"
- In-app notifications (bell and live toasts) for available requests, finished
  conversions and watchlist books
- Watchlist (want to read, reading, finished) with ratings, and a yearly
  **Bookarr Wrapped**

### Running it

- Images and metadata are cached; images of library books are kept permanently
- One static binary with an embedded web UI and a SQLite database

## Quick start

### Docker Compose

Starts Bookarr, Prowlarr and Transmission with a shared `/data` mount. Read the
comments in [docker-compose.example.yml](docker-compose.example.yml). SABnzbd is
optional: it starts with `docker compose --profile usenet up -d`.

```sh
curl -fsSLo docker-compose.yml https://raw.githubusercontent.com/notnedm/bookarr/main/docker-compose.example.yml
mkdir -p data/stack/torrents data/stack/usenet data/stack/media/ebooks data/stack/media/audiobooks
printf 'PUID=%s\nPGID=%s\n' "$(id -u)" "$(id -g)" > .env
docker compose up -d
```

Open <http://localhost:8789>.

### docker run

```sh
docker run -d --name bookarr -p 8789:8789 \
  -e PUID="$(id -u)" -e PGID="$(id -g)" -e TZ=Etc/UTC \
  -v /path/to/config:/config -v /path/to/data:/data \
  ghcr.io/notnedm/bookarr:latest
```

### Binary

Download the archive for your system (Linux and macOS on amd64 and arm64,
Windows on amd64) from [Releases](https://github.com/notnedm/bookarr/releases),
check it against `checksums.txt`, unpack it and run:

```sh
BOOKARR__APP__CONFIGDIR=/var/lib/bookarr ./bookarr
```

### From source

Requires Go 1.24+ and Node.js 22.12+ with npm.

```sh
make build                                        # web UI + binary -> bin/bookarr
BOOKARR__APP__CONFIGDIR=./config ./bin/bookarr
```

## First run

The paths and host names match the Compose setup. Steps already provided by
environment variables show as read-only in the UI.

1. **Create the owner (admin) account**, before exposing Bookarr to others. How
   depends on the [authentication method](#authentication):
   - **Plex** (default): sign in with Plex. The first account to sign in becomes
     the owner.
   - **Local accounts** (`BOOKARR__AUTH__METHOD=local`): the onboarding page asks
     for a username and password and creates the admin.
   - **OpenID Connect** (`BOOKARR__AUTH__METHOD=oidc`): sign in with your
     provider. The first account to sign in becomes the owner.
2. **With Plex, choose your Plex server** in Settings. People with access to that
   server can then sign in; until then, no new Plex users can.
3. **Connect Prowlarr** in Settings: URL `http://prowlarr:9696` and its API key.
   This is needed once; its book indexers are then synced automatically.
4. **Add download clients.** Releases go to the enabled client of their protocol
   with the lowest priority number.
   - Torrents: Transmission, host `transmission`, port `9091`, download directory
     `/data/torrents`.
   - Usenet (optional): SABnzbd, host `sabnzbd`, port `8080`, and its API key
     from Config, General. In SABnzbd, set the download folders under
     `/data/usenet`.

   If a client reports paths that Bookarr sees elsewhere, set the remote and
   local path mapping.
5. **Add root folders:** `/data/media/ebooks` and `/data/media/audiobooks`.

## Configuration

Settings are edited in the web UI and can also be set by environment variables in
the Sonarr/Radarr style: `BOOKARR__<SECTION>__<KEY>`, with double underscores, in
upper case.

- Every `BOOKARR__*` variable can instead be given as `<NAME>_FILE`, pointing at
  a file that holds the value (Docker or Kubernetes secrets). Setting both is a
  startup error.
- An empty variable counts as unset.
- Booleans accept `true/false/1/0/yes/no`. Lists are comma separated.
- Unknown `BOOKARR__*` variables are logged as a warning at boot.

### Process

| Variable | Default | Meaning |
|---|---|---|
| `BOOKARR__SERVER__PORT` | `8789` | HTTP port |
| `BOOKARR__SERVER__BINDADDRESS` | `*` | Listen address (`*` = all) |
| `BOOKARR__SERVER__URLBASE` | empty | Reverse-proxy sub path, e.g. `/bookarr` |
| `BOOKARR__APP__CONFIGDIR` | `./config` (image: `/config`) | Database and caches |
| `BOOKARR__APP__DEV` | `false` | CORS for the Vite dev server |
| `BOOKARR__LOG__LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `BOOKARR__LOG__FORMAT` | `text` | `text` or `json` |
| `BOOKARR__CACHE__IMAGEMAXMB` | `512` | Size limit in MB of cached images not used by library books |
| `BOOKARR__CACHE__IMAGEHOSTS` | empty | Extra image hosts the image proxy may fetch from, comma separated |
| `BOOKARR__AUTH__APIKEY` | generated | Fixed API key, at least 32 characters; disables regeneration |
| `PUID` / `PGID` | `1000` / `1000` | Container user and group; ignored when the container starts as non-root |
| `UMASK` | `002` | Container umask |
| `TZ` | `UTC` | Time zone |

### Reverse proxy

Live updates use server-sent events on `<urlBase>/api/v1/events`. A reverse proxy
must not buffer that response. With nginx:

```nginx
location /api/v1/events {
    proxy_pass http://bookarr:8789;
    proxy_http_version 1.1;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

### Authentication

| Variable | Default | Meaning |
|---|---|---|
| `BOOKARR__AUTH__METHOD` | `plex` | Login flow shown first: `plex`, `local` or `oidc` |
| `BOOKARR__AUTH__METHODS` | `METHOD`, plus `oidc` when configured | Comma list of enabled methods; must contain `METHOD` |
| `BOOKARR__OIDC__ISSUER` | empty | Issuer URL; OIDC is configured when this and the client ID are set |
| `BOOKARR__OIDC__CLIENTID` | empty | Client ID of a confidential client |
| `BOOKARR__OIDC__CLIENTSECRET` | empty | Client secret; prefer `BOOKARR__OIDC__CLIENTSECRET_FILE` |
| `BOOKARR__OIDC__SCOPES` | `openid profile email` | Space or comma separated |
| `BOOKARR__OIDC__PROVIDERNAME` | `SSO` | Button label, as in "Sign in with Authentik" |
| `BOOKARR__OIDC__AUTOREDIRECT` | `false` | With `METHOD=oidc`, the login page goes straight to the provider |
| `BOOKARR__OIDC__REDIRECTURL` | derived | Override of the [redirect URI](#openid-connect-setup) |
| `BOOKARR__OIDC__AUTOCREATEUSERS` | `true` | Create unknown users with the default permissions |
| `BOOKARR__OIDC__LINKBYEMAIL` | `false` | Link a new OIDC identity to an existing user with the same verified email |
| `BOOKARR__OIDC__GROUPSCLAIM` | `groups` | Claim that holds group names |
| `BOOKARR__OIDC__ADMINGROUPS` | empty | Members are made admin at every sign-in |
| `BOOKARR__OIDC__ALLOWEDGROUPS` | empty | When set, only members may sign in |

Bookarr refuses to start when `METHOD=oidc` and OIDC is not configured, or when
`METHODS` does not contain `METHOD`. Local passwords have 8 to 256 characters;
users with the Manage users permission create local accounts and reset passwords.

#### OpenID Connect setup

1. In your provider, create a confidential client with this redirect URI:
   `https://<host><urlBase>/api/v1/auth/oidc/callback`, for example
   `https://books.example.com/api/v1/auth/oidc/callback`. `<urlBase>` is
   `BOOKARR__SERVER__URLBASE` and is empty by default.
2. Allow the scopes `openid profile email`. For group rules, the provider must put
   group names in the `groups` claim of the ID token; some providers need an extra
   scope (add it to `BOOKARR__OIDC__SCOPES`) or a claim mapping. Use
   `BOOKARR__OIDC__GROUPSCLAIM` if the claim has another name.
3. Configure Bookarr:

```sh
BOOKARR__AUTH__METHOD=oidc
BOOKARR__OIDC__ISSUER=https://auth.example.com
BOOKARR__OIDC__CLIENTID=bookarr
BOOKARR__OIDC__CLIENTSECRET_FILE=/run/secrets/oidc_client_secret
BOOKARR__OIDC__PROVIDERNAME=Authentik
BOOKARR__OIDC__ADMINGROUPS=bookarr-admins
BOOKARR__OIDC__ALLOWEDGROUPS=bookarr-users,bookarr-admins
```

The issuer is the URL under which `/.well-known/openid-configuration` is served.
The redirect URI is built from the application URL in the general settings
(`BOOKARR__GENERAL__APPLICATIONURL`) when set, otherwise from the request,
honouring `X-Forwarded-Proto` and `X-Forwarded-Host`. Set
`BOOKARR__OIDC__REDIRECTURL` if neither gives the public address.
`BOOKARR__OIDC__AUTOREDIRECT=true` skips the login page. To keep Plex or local
sign-in available too, list them: `BOOKARR__AUTH__METHODS=oidc,local`.

### Settings overrides

An override applies whenever the setting is read and is never written to the
database. The UI shows the field as read-only.

| Variable | Default | Meaning |
|---|---|---|
| `BOOKARR__GENERAL__APPTITLE` | `Bookarr` | Title shown in the UI |
| `BOOKARR__GENERAL__APPLICATIONURL` | empty | External URL of this instance |
| `BOOKARR__GENERAL__LANGUAGES` | `en` | ISO 639-1 codes, e.g. `en,de` |
| `BOOKARR__GENERAL__DEFAULTPERMISSIONS` | `80` | [Permissions](#permissions) of new users |
| `BOOKARR__GENERAL__NEWPLEXUSERACCESS` | `true` | Let users of the Plex server sign in |
| `BOOKARR__GENERAL__HIDEAVAILABLE` | `false` | Hide available books |
| `BOOKARR__PLEX__CLIENTID` | generated | Plex client identifier |
| `BOOKARR__PLEX__MACHINEID` | empty | Plex server whose users may sign in |
| `BOOKARR__PLEX__SERVERNAME` | empty | Name of that server |
| `BOOKARR__MEDIAMANAGEMENT__EBOOKFOLDER` | `{Author Name}/{Book Title} ({Release Year})` | Ebook folder naming |
| `BOOKARR__MEDIAMANAGEMENT__EBOOKFILE` | `{Book Title} - {Author Name}` | Ebook file naming |
| `BOOKARR__MEDIAMANAGEMENT__AUDIOBOOKFOLDER` | `{Author Name}/{Book Title} ({Release Year})` | Audiobook folder naming |
| `BOOKARR__MEDIAMANAGEMENT__AUDIOBOOKFILE` | `{Book Title} - {Author Name}{ - Part 00}` | Audiobook file naming |
| `BOOKARR__MEDIAMANAGEMENT__IMPORTMODE` | `hardlink` | `hardlink` (falls back to copy), `copy` or `move` |
| `BOOKARR__MEDIAMANAGEMENT__RENAMEFILES` | `true` | Rename on import |
| `BOOKARR__MEDIAMANAGEMENT__DELETEEMPTYFOLDERS` | `true` | Remove empty folders |
| `BOOKARR__MEDIAMANAGEMENT__FILECHMOD` | `0644` | File mode |
| `BOOKARR__MEDIAMANAGEMENT__FOLDERCHMOD` | `0755` | Folder mode |
| `BOOKARR__METADATA__ENABLEOPENLIBRARY` | `true` | Use Open Library |
| `BOOKARR__METADATA__ENABLEGOOGLEBOOKS` | `true` | Use Google Books |
| `BOOKARR__METADATA__ENABLEHARDCOVER` | `false` | Use Hardcover |
| `BOOKARR__METADATA__ENABLEAUDIBLE` | `true` | Use the Audible catalog |
| `BOOKARR__METADATA__GOOGLEBOOKSAPIKEY` | empty | Recommended; keyless requests are often rate limited |
| `BOOKARR__METADATA__HARDCOVERAPIKEY` | empty | Required for Hardcover |
| `BOOKARR__METADATA__AUDIBLEREGION` | `us` | `us, uk, ca, au, de, fr, it, es, in, jp` |
| `BOOKARR__ACQUISITION__SEARCHONAPPROVE` | `true` | Search when a request is approved |
| `BOOKARR__ACQUISITION__SEARCHONADD` | `true` | Search when a book is added |
| `BOOKARR__ACQUISITION__MISSINGSEARCHHOURS` | `12` | Interval of the missing-book search |
| `BOOKARR__ACQUISITION__QUEUEPOLLSECONDS` | `30` | Download queue poll interval |
| `BOOKARR__ACQUISITION__MINSEEDERS` | `1` | Minimum seeders |
| `BOOKARR__ACQUISITION__RETRYFAILED` | `true` | Search again after a failed download |
| `BOOKARR__CONVERSION__ENABLED` | `true` | Allow Kindle conversion |
| `BOOKARR__CONVERSION__EBOOKCONVERTPATH` | auto-detect | Path to `ebook-convert` |
| `BOOKARR__CONVERSION__KINDLEFORMAT` | `azw3` | `azw3` or `mobi` |
| `BOOKARR__CONVERSION__CONCURRENCY` | `1` | Conversions run at once, at most 4 |
| `BOOKARR__PROWLARR__URL` | empty | Prowlarr URL, e.g. `http://prowlarr:9696` |
| `BOOKARR__PROWLARR__APIKEY` | empty | Prowlarr API key |
| `BOOKARR__PROWLARR__SYNCENABLED` | `true` | Sync indexers periodically |
| `BOOKARR__PROWLARR__SYNCINTERVALMINUTES` | `60` | Sync interval |
| `BOOKARR__PROWLARR__TAGS` | empty | Only sync indexers with one of these Prowlarr tags |
| `BOOKARR__PROWLARR__INCLUDEUSENET` | `true` | Also sync usenet indexers |

### Provisioned root folders and download clients

These are reconciled at every start and shown read-only with an "Environment"
badge (a download client can still be enabled or disabled).

Each download client is a block of variables sharing an `<ID>` of upper-case
letters and digits, such as `TRANSMISSION` or `SABNZBD`. Define as many as needed:

```sh
BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__KIND=transmission
BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__HOST=transmission
BOOKARR__DOWNLOADCLIENTS__SABNZBD__KIND=sabnzbd
BOOKARR__DOWNLOADCLIENTS__SABNZBD__HOST=sabnzbd
BOOKARR__DOWNLOADCLIENTS__SABNZBD__APIKEY_FILE=/run/secrets/sabnzbd_apikey
```

| Variable | Default | Meaning |
|---|---|---|
| `BOOKARR__ROOTFOLDERS__EBOOK` | unset | Absolute path of an ebook root folder; created if missing |
| `BOOKARR__ROOTFOLDERS__AUDIOBOOK` | unset | Absolute path of an audiobook root folder; created if missing |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__KIND` | unset | `transmission`, `qbittorrent` or `sabnzbd`; enables the block |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__NAME` | client name | Display name |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__HOST` |  | Host name |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__PORT` | `9091` / `8080` / `8080` | Transmission / qBittorrent / SABnzbd port |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__USETLS` | `false` | Connect over HTTPS |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__URLBASE` | empty | Client URL path prefix |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__USERNAME` | empty | Login |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__PASSWORD` | empty | Password |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__APIKEY` | empty | API key (SABnzbd) |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__LABEL` | `bookarr` | Label, tag or category (SABnzbd category) |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__DOWNLOADDIR` | client default | Download directory |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__REMOTEPATH` | empty | Path prefix the client reports |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__LOCALPATH` | empty | Where Bookarr sees that prefix |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__PRIORITY` | `1` | Client priority; the lowest number wins |
| `BOOKARR__DOWNLOADCLIENTS__<ID>__REMOVEONIMPORT` | `false` | Remove the download after import (torrents: from the client, keeping data; SABnzbd: from history, SABnzbd keeps the files) |

An environment root folder becomes the default for its media type when there is no
default yet. Removing its variable never deletes the folder: it becomes
user-managed. Removing a download client's `<ID>` block deletes that
environment-managed client.

## Kubernetes

The image runs unprivileged when the pod sets `runAsUser`; `PUID` and `PGID` are
then ignored. SQLite needs a single replica.

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: bookarr
spec:
  replicas: 1
  strategy:
    type: Recreate
  selector:
    matchLabels: {app: bookarr}
  template:
    metadata:
      labels: {app: bookarr}
    spec:
      securityContext:
        runAsUser: 1000
        runAsGroup: 1000
        fsGroup: 1000
      containers:
        - name: bookarr
          image: ghcr.io/notnedm/bookarr:0.1.0
          ports:
            - containerPort: 8789
          env:
            - name: TZ
              value: Etc/UTC
            - name: BOOKARR__PROWLARR__URL
              value: http://prowlarr:9696
            - name: BOOKARR__PROWLARR__APIKEY
              valueFrom:
                secretKeyRef: {name: bookarr, key: prowlarr-api-key}
            - name: BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__KIND
              value: transmission
            - name: BOOKARR__DOWNLOADCLIENTS__TRANSMISSION__HOST
              value: transmission
            - name: BOOKARR__DOWNLOADCLIENTS__SABNZBD__KIND
              value: sabnzbd
            - name: BOOKARR__DOWNLOADCLIENTS__SABNZBD__HOST
              value: sabnzbd
            - name: BOOKARR__DOWNLOADCLIENTS__SABNZBD__APIKEY
              valueFrom:
                secretKeyRef: {name: bookarr, key: sabnzbd-api-key}
          readinessProbe:
            httpGet: {path: /api/v1/status, port: 8789}
          volumeMounts:
            - {name: config, mountPath: /config}
            - {name: data, mountPath: /data}
      volumes:
        - name: config
          persistentVolumeClaim: {claimName: bookarr-config}
        - name: data
          persistentVolumeClaim: {claimName: media}
```

## Image tags and versioning

Images are published to `ghcr.io/notnedm/bookarr` for `linux/amd64` and
`linux/arm64`. Releases follow [semantic versioning](https://semver.org).

| Tag | With calibre | Points to |
|---|---|---|
| `X.Y.Z` | `X.Y.Z-calibre` | One release |
| `X.Y` | `X.Y-calibre` | Latest patch release of `X.Y` |
| `X` | `X-calibre` | Latest release of major `X` |
| `latest` | `latest-calibre` | Latest release |
| `edge` | `edge-calibre` | Latest manual build |
| `sha-<7>` | `sha-<7>-calibre` | The commit of a manual build |

Pin `X.Y.Z` and let [Renovate](https://docs.renovatebot.com) propose updates; it
reads these as semantic versions and keeps the `-calibre` suffix. Floating tags
can be combined with digest pinning.

Pushes to `main` do not publish images. Maintainers build `edge` by hand with the
**Docker** workflow (Actions, Run workflow, version left empty).

### Calibre base image

The `-calibre` images are built on `ghcr.io/notnedm/bookarr-calibre-base`, a
Debian image with calibre and nothing from Bookarr ([docker/calibre-base](docker/calibre-base/Dockerfile)).
It has its own version, that of calibre:

| Tag | Points to |
|---|---|
| `8.5.0` | Latest build with that calibre version |
| `8.5.0-deb13u3` | Latest build with that Debian package revision |
| `latest` | Latest build |

It is rebuilt when `docker/calibre-base/` changes, monthly for security updates,
and on demand. Renovate then updates the digest pinned in the `Dockerfile`, which
leads to a patch release.

## Kindle conversion

Bookarr can convert an EPUB into a file a Kindle reads over USB, using calibre's
`ebook-convert`. **Convert** is offered when the book has an EPUB and no file in a
Kindle USB format (AZW3, AZW, MOBI, KFX, PRC, PDF or TXT). It needs the Download
permission.

Conversions are queued and run in order, showing their position and progress.
Ticking **Kindle compatible** on an ebook request converts the book automatically
once it is imported, if no Kindle format is already there.

- **Docker:** use a `-calibre` image tag. The default image does not contain calibre.
- **Binary:** install [calibre](https://calibre-ebook.com/download) on the host.

## Permissions

Bit flags, combined per user. Admin implies all of them. New users get Request and
Download (`80`) by default.

| Value | Flag | Allows |
|---|---|---|
| 1 | Admin | Everything |
| 2 | Manage settings | Change server settings |
| 4 | Manage users | Edit, remove and import users |
| 8 | Manage requests | See, approve and decline all requests |
| 16 | Request | Request books |
| 32 | Auto-approve | Own requests skip approval |
| 64 | Download | Download files from the library |
| 128 | Manage library | Add, edit and delete books; search, grab and import; see activity |

## API

Everything the UI does is available under `/api/v1`. Authenticate with the
`X-Api-Key` header; the key is shown in the general settings and acts as the owner.

```sh
curl -H "X-Api-Key: $KEY" http://localhost:8789/api/v1/library
```

Endpoints are listed in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) (section 6).

## Development

```sh
cd web && npm ci && cd ..

# terminal 1
BOOKARR__APP__DEV=true go run ./cmd/bookarr
# terminal 2
cd web && npm run dev        # http://localhost:5173, proxies /api to :8789
```

| Command | Does |
|---|---|
| `make web` | Build the web UI into `internal/webui/static/dist` |
| `make build` | `web`, then the static binary |
| `make build-go` | Binary only |
| `make test` | Go tests and the TypeScript type check |
| `make lint` | `gofmt` check and `go vet` |
| `make run` | `build-go`, then run with `./config` |
| `make dev` | Print the development commands |
| `make docker` | Build the Docker image (needs Docker buildx) |
| `make docker-calibre` | Build the Docker image with calibre on the published base |
| `make docker-calibre-base` | Build the calibre base locally (`bookarr-calibre-base:local`) |
| `make release-snapshot` | Build the release archives into `dist/` |
| `make clean` | Remove `bin/`, `dist/` and the built web UI |

## Contributing

Issues and pull requests are welcome. Use
[Conventional Commits](https://www.conventionalcommits.org/) titles (`feat:`,
`fix:`, `docs:`, `chore:`), as they decide the next version. Run `make lint` and
`make test` before opening a pull request. Report vulnerabilities as described in
[SECURITY.md](SECURITY.md).

## AI disclosure

AI was used to design and write Bookarr.

## License

[MIT](LICENSE). Metadata source ideas inspired by Shelfarr.
