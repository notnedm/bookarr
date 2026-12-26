# Contributing

Open an issue first for anything bigger than a small fix, so we can agree on the approach before you write code.

## Report a bug or ask for a feature

1. Search [existing issues](https://github.com/notnedm/bookarr/issues).
2. Open a new one with the **Bug report** or **Feature request** form.
3. Remove API keys, passwords, tokens and private addresses from logs you paste.

Security problems go to [private vulnerability reporting](https://github.com/notnedm/bookarr/security/advisories/new), never a public issue (see [SECURITY.md](SECURITY.md)).

## Send a pull request

1. Fork the repository and create a branch from `main`.
2. Make the change. Read [AGENTS.md](AGENTS.md) for the layout, checks and the docs checklist.
3. Run `make lint` and `make test`; for UI changes also `cd web && npm run build`.
4. Open a pull request with a [Conventional Commits](https://www.conventionalcommits.org/) title, e.g. `fix: handle empty ISBN`. The title becomes the squash commit and decides the next version (`feat` = minor, `fix` = patch).
5. Wait for review. CI runs after a maintainer approves the first run from a new contributor.

## What gets merged

- One change per pull request, with tests for behaviour that could break.
- User-visible changes update the docs in `site/docs/`.
- No personal data, hostnames, local paths or secrets in code, docs or screenshots.

## How `main` is protected

- Changes land through pull requests: 1 approving review from the code owner, all review threads resolved, squash merge only.
- Required checks: **Go**, **Web**, **Image check** and **PR title**. Docs-only pull requests skip the build checks automatically.
- `main` and release tags (`v*`) cannot be deleted or force-pushed.

AI was used to design and write Bookarr; AI-assisted contributions are welcome if you have reviewed and tested them.
