# Changelog

## [0.2.0](https://github.com/notnedm/bookarr/compare/v0.1.0...v0.2.0) (2026-12-26)


### Features

* initial release of Bookarr ([5e18ede](https://github.com/notnedm/bookarr/commit/5e18edee155798f4f2e8ec0bf01f1ca0a9032732))


### Bug Fixes

* **metadata:** compute match keys before concurrent enrichment ([af356b9](https://github.com/notnedm/bookarr/commit/af356b9ba517a3da6a784df25301f2be467e38cd))

## 0.1.0

Initial release.

### Library and requests

* One entry per book, with separate ebook and audiobook media
* Seerr-style discover, search, book and author pages
* Requests with approval or per-user auto-approval
* Sign in with Plex, local accounts or any OpenID Connect provider (Authentik, Authelia, Keycloak, Pocket ID...), with per-user permissions
* Onboarding page that creates the admin for local authentication
* OIDC configured by `BOOKARR__OIDC__*`, with group-based access and admin rules and optional auto-redirect
* Metadata from Open Library, Google Books, Hardcover and Audible, filtered by language (English by default)

### Search and downloads

* Prowlarr sync: connect once and its torrent and usenet indexers are imported as Torznab and Newznab indexers
* Torznab and Newznab indexers, automatic or interactive search, quality profiles
* Transmission, qBittorrent and SABnzbd (torrents and usenet), with every download labelled `bookarr`
* Any number of download clients provisioned by `BOOKARR__DOWNLOADCLIENTS__<ID>__*`
* Import by hardlink, copy or move; library scan and manual import
* Raw file downloads, zipped on the fly for multi-file audiobooks
* EPUB to Kindle conversion with calibre

### Packaging

* Sonarr/Radarr-style `BOOKARR__SECTION__KEY` environment configuration with `_FILE` secrets
* Multi-arch container images (`linux/amd64`, `linux/arm64`) with `PUID`, `PGID`, `UMASK` and `TZ`, and a `-calibre` variant
* Single static binary for Linux, macOS and Windows
