# Publish the server as an npm package

**Created** 2027-01-01

**Issue** [GitHub #89](https://github.com/rokasklive/opengrok-go-mcp/issues/89)

## User scenarios and testing

### P1 Run without Go

A user has Node 18 or later and no Go. `npx -y opengrok-go-mcp@0.8.0 setup https://host/source` runs the release binary for the computer, and an MCP client configured with `npx -y opengrok-go-mcp@0.8.0` searches OpenGrok.

### P2 A platform or optional package that is missing

The computer is not one of the six release platforms, or npm left the optional package out (`--omit=optional`). The launcher exits 1 and names Go install and the release page, or the missing package and how to get it.

### P3 Publish a tag without a token

Pushing a `v*` tag publishes the seven packages from the release workflow, from the same archives as the GitHub release. The workflow has no npm token; npm trusted publishing authenticates it, and the packages carry provenance. A prerelease tag publishes under `next`.

## Constitution alignment

- **MCP contract**: none. Tool names, inputs, outputs, warnings and errors do not change.
- **Security**: no npm token is stored in the repository or in secrets. Publishing uses OIDC trusted publishing; no install script downloads anything (the platform packages are `optionalDependencies`).
- **Documentation**: README install options, new `docs/npm.md`, `CONTRIBUTING.md` release steps, `CHANGELOG.md`.

## Functional requirements

- **FR-001** The main package is `opengrok-go-mcp` with a `bin` entry `opengrok-go-mcp`. It has no runtime dependencies except six optional packages.
- **FR-002** The optional packages are `@opengrok-go-mcp/<platform>-<cpu>`: `darwin-arm64`, `darwin-x64`, `linux-arm64`, `linux-x64`, `win32-arm64`, `win32-x64`. Each holds the release binary for that OS and CPU and sets `os` and `cpu`.
- **FR-003** All seven packages have the same version as the tag, without the leading `v`.
- **FR-004** The launcher resolves the platform package through Node's module resolution, starts its binary with the same arguments, passes through exit code and signals, and restores the executable bit if npm dropped it.
- **FR-005** On an unsupported platform or missing binary, the launcher prints the supported platforms and how to install with Go or from the release page, and exits 1.
- **FR-006** `scripts/npm-packages.mjs` builds the packages from the release archives and `checksums.txt`. It refuses a missing archive, a checksum mismatch, a bad version, or a package template that does not list exactly the supported platforms.
- **FR-007** The binaries come from the same `release-assets` artifact that the `release` job uploads to GitHub.
- **FR-008** The release workflow publishes platform packages before the main package, with `--access public`, and `--tag next` for a prerelease tag.
- **FR-009** `go run`, `go install`, release archives and `setup` stay supported and documented.
- **FR-010** One-time npm setup (security and placeholder packages) is documented for the maintainer but not automated.

## Edge cases

- npm drops the executable bit of a file that is not the package's own `bin`: the launcher chmods it before starting.
- The computer matches no package, or the optional package is absent: FR-005.
- A release archive or checksum is missing or wrong: the build fails before anything is published.
- A prerelease tag: published under `next`, not `latest`.

## Success criteria

- **SC-001** `node --test "npm/test/*.test.mjs"` proves the launcher, the built package layout and a launch of the built binary.
- **SC-002** A tag publish runs `npm publish` for all seven packages with no `NODE_AUTH_TOKEN`.
- **SC-003** `npm pack --dry-run` for the main package lists only `bin/opengrok-go-mcp.js`, `platforms.json`, `README.md`, `LICENSE` and `package.json`.
