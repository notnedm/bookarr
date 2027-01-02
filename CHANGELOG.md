# Changelog

## [0.8.2](https://github.com/notnedm/bookarr/compare/v0.8.1...v0.8.2) (2027-01-02)


### Bug Fixes

* wait after joining an IRC channel before searching ([#20](https://github.com/notnedm/bookarr/issues/20)) ([afffee4](https://github.com/notnedm/bookarr/commit/afffee42590a7915906d288ae0b7c7c3c50f1570))

## [0.8.1](https://github.com/notnedm/bookarr/compare/v0.8.0...v0.8.1) (2027-01-01)


### Bug Fixes

* connect to IRC networks with self-signed certificates ([#18](https://github.com/notnedm/bookarr/issues/18)) ([e6ba72d](https://github.com/notnedm/bookarr/commit/e6ba72d1e682cc826ee60dee8e57bdffa4af9100))

## [0.8.0](https://github.com/notnedm/bookarr/compare/v0.7.0...v0.8.0) (2027-01-01)


### Features

* IRC sources with a built-in DCC client and per-indexer download clients ([#16](https://github.com/notnedm/bookarr/issues/16)) ([b415103](https://github.com/notnedm/bookarr/commit/b415103d80052438913fd6deb9720509aa0fb57e))

## [0.7.0](https://github.com/notnedm/bookarr/compare/v0.6.0...v0.7.0) (2026-12-29)


### Features

* sync ebooks to Kobo e-readers over Wi-Fi ([#13](https://github.com/notnedm/bookarr/issues/13)) ([d80cdab](https://github.com/notnedm/bookarr/commit/d80cdabc4684a20ac8ffbae3b06c732dbf2460fe))

## [0.6.0](https://github.com/notnedm/bookarr/compare/v0.5.0...v0.6.0) (2026-12-27)


### Features

* Goodreads fallback provider and cleaner genres ([#11](https://github.com/notnedm/bookarr/issues/11)) ([75984c2](https://github.com/notnedm/bookarr/commit/75984c28e30441cdba9e717c901da71e859ef500))

## [0.5.0](https://github.com/notnedm/bookarr/compare/v0.4.0...v0.5.0) (2026-12-27)


### Features

* uploads, hidden books, grab source links and library clean-up ([#9](https://github.com/notnedm/bookarr/issues/9)) ([cbb5fa5](https://github.com/notnedm/bookarr/commit/cbb5fa53b33906a9e03a88aff5b79c00e8e360a6))

## [0.4.0](https://github.com/notnedm/bookarr/compare/v0.3.0...v0.4.0) (2026-12-26)


### Features

* audiobook player with offline PWA, reader settings, comics and series discovery ([#7](https://github.com/notnedm/bookarr/issues/7)) ([0299135](https://github.com/notnedm/bookarr/commit/02991352a3902c43db707fe94fb26c974ac6706d))

## [0.3.0](https://github.com/notnedm/bookarr/compare/v0.2.1...v0.3.0) (2026-12-26)


### ⚠ BREAKING CHANGES

* the default sign-in method is now local accounts. Set BOOKARR__AUTH__METHOD=plex to keep Plex sign-in.

### Features

* notifications, NZBGet, manual downloads, ebook preview, series exclusions, Unbound and docs site ([7f044ca](https://github.com/notnedm/bookarr/commit/7f044cae542354c5cf4769a8979596dbf42efb79))

## [0.2.1](https://github.com/notnedm/bookarr/compare/v0.2.0...v0.2.1) (2026-12-26)


### Bug Fixes

* **deps:** build both images in one bake run on the prebuilt calibre base ([c1c21fc](https://github.com/notnedm/bookarr/commit/c1c21fc91586c59d6b11d44b71150ee3855a4420))

## [0.2.0](https://github.com/notnedm/bookarr/compare/v0.1.1...v0.2.0) (2026-12-26)


### Features

* series, multi-book packs, caching, conversion queue, notifications and watchlist ([4e9b195](https://github.com/notnedm/bookarr/commit/4e9b195332626aadff9f154f830cf33983490236))

## [0.1.1](https://github.com/notnedm/bookarr/compare/v0.1.0...v0.1.1) (2026-12-26)


### Bug Fixes

* **auth:** accept the API key before the first user signs in ([ded937c](https://github.com/notnedm/bookarr/commit/ded937c3d75305ba8e9b389c201a36061ad71121))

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
