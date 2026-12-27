# AGENTS.md

Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) and `internal/model/model.go` before changing code. They are the contract.

## Layout

| Path | Holds |
|---|---|
| `cmd/bookarr/` | Wiring, startup, shutdown |
| `internal/model/` | Shared types and API DTOs |
| `internal/config/` | Environment variables |
| `internal/store/` | All SQL and settings sections |
| `internal/db/migrations/` | Numbered SQL migrations |
| `internal/api/` | Routes and handlers |
| `internal/` (other) | Metadata, indexers, download clients, acquisition, library, notifications |
| `web/` | React, Vite and Tailwind SPA; `web/src/api/types.ts` mirrors the model |
| `site/` | Website and docs, plain HTML (GitHub Pages) |
| `tools/demo/` | Fake services and demo data for screenshots |

## Checks

Run from the repository root:

```sh
go test ./...
go vet ./...
cd web && npm run typecheck && npm run build   # `tsc --noEmit -p .` alone checks nothing (tsconfig.json has files: [])
```

## Code rules

- Go: standard library first. A new module dependency needs approval.
- Only `internal/store` writes SQL.
- Stream large bodies and bound every cache.
- No stubs, TODOs or placeholder data.
- Follow existing patterns; do not add a second convention.

## Commits

Use [Conventional Commits](https://www.conventionalcommits.org/): `feat:`, `fix:`, `docs:`, `chore:`. release-please derives the version and `CHANGELOG.md` from them, so never edit `CHANGELOG.md` by hand.

## Marketing

- Every `feat:` updates the README feature list, the `site/index.html` feature tiles and the relevant `site/docs/` page in the same pull request.
- A UI change regenerates the affected screenshots with the demo (`tools/demo/README.md`).
- Mobile-first features (player, reader, installable app) get a phone screenshot as well.
- Screenshots and the hero never show seasonal or time-limited features (Unbound) or real user data.

## Docs maintenance checklist

Follow this for every change. Update in the same pull request.

### Configuration and API

- [ ] New or changed environment variable: `internal/config`, `site/docs/configuration.html`, ARCHITECTURE §10.
- [ ] New settings field: `internal/store`, `site/docs/settings.html`, and the override table in `configuration.html`.
- [ ] API change: ARCHITECTURE §6 or §18, plus `web/src/api/types.ts`.

### Features and UI

- [ ] New user-visible feature: follow [Marketing](#marketing) and use a `feat:` commit message, which creates the CHANGELOG entry.
- [ ] UI change: regenerate the affected screenshots with `make demo`, following `tools/demo/README.md`.

### Writing and privacy

- [ ] Docs start each section with the action or answer, number procedures and end each page with one next-step link.
- [ ] Never commit personal data, host names, local paths or secrets. Use `example.com` and `/data`.
