# Implementation plan: publish the server as an npm package

## Summary

A small Node launcher selects one of six optional platform packages, each of
which contains the GoReleaser binary for its OS and CPU. A Node script builds
the packages from the release archives, and a job at the end of the release
workflow publishes them with npm trusted publishing.

## Technical context

- **Node 18+** for the launcher only; no runtime dependencies. The standalone
  Node tests use `node:test` and the `tar`, `zip` and `unzip` already present on
  GitHub runners.
- **Platform names** follow Node (`darwin`, `linux`, `win32`; `x64`, `arm64`)
  so the same values work in `process.platform`, `process.arch` and each
  package's `os` and `cpu` fields. The build script maps them to Go's
  `GOOS`/`GOARCH` for archive names.
- **npm publish** needs npm CLI 11.5.1+ and Node 22.14+. The job sets up Node
  24, installs npm@latest, and grants `id-token: write`; npm generates
  provenance automatically.
- **No install scripts**: optional dependencies download nothing at install time
  beyond the package itself, and npm skips the ones whose `os`/`cpu` do not
  match.

## Constitution check

| Principle | Result |
|---|---|
| Contracts | No MCP contract change; a new install path only |
| Bounded results | Not applicable |
| Secure local operation | No token in the repository or secrets; OIDC and provenance instead |
| Simplicity | Two small Node files plus a release job, no new Go dependency |

## Structure

- `npm/opengrok-go-mcp/`: main package template (`package.json`, `platforms.json`,
  `bin/opengrok-go-mcp.js`, `README.md`).
- `scripts/npm-packages.mjs`: verifies and builds the seven package directories.
- `npm/test/`: `node:test` coverage of the launcher, build script and built
  packages.
- `.github/workflows/ci.yml`: new `npm` job.
- `.github/workflows/release.yml`: `npm` job after `release`.
- `docs/npm.md`, `README.md`, `CONTRIBUTING.md`, `CHANGELOG.md`.

## Decisions

- **Scoped platform packages.** `@opengrok-go-mcp/<platform>-<cpu>` groups the
  six names under the project scope instead of six unrelated top-level names.
- **The build script verifies checksums.** `release-assets` is a workflow
  artifact, but checking every archive against `checksums.txt` catches an
  incomplete or mixed-up artifact before anything is published.
- **The npm job runs after the GitHub release.** A registry outage or an
  unconfigured trusted publisher then fails only the `npm` job, which can be
  rerun, and never blocks the release assets.
- **Placeholder versions for the first publish.** npm requires a package to
  exist before a trusted publisher can be configured. The setup in
  `docs/npm.md` claims the seven names with `0.0.0` once by hand, then all real
  versions come from the workflow.
- **Launcher uses `spawnSync` with inherited stdio.** It keeps terminal
  behaviour, arguments and exit status identical to running the binary
  directly, and re-raises the child's signal.

## Out of scope

- Homebrew formula (mentioned as an open question in the issue).
- Publishing from the maintainer's machine, or with a long-lived token.
