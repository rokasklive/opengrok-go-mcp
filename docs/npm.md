# npm package

`opengrok-go-mcp` is published to npm as a launcher plus one small optional
package per release platform:

| Package | Release archive | Binary |
|---|---|---|
| `@opengrok-go-mcp/darwin-arm64` | `opengrok-go-mcp_<version>_darwin_arm64.tar.gz` | `bin/opengrok-go-mcp` |
| `@opengrok-go-mcp/darwin-x64` | `opengrok-go-mcp_<version>_darwin_amd64.tar.gz` | `bin/opengrok-go-mcp` |
| `@opengrok-go-mcp/linux-arm64` | `opengrok-go-mcp_<version>_linux_arm64.tar.gz` | `bin/opengrok-go-mcp` |
| `@opengrok-go-mcp/linux-x64` | `opengrok-go-mcp_<version>_linux_amd64.tar.gz` | `bin/opengrok-go-mcp` |
| `@opengrok-go-mcp/win32-arm64` | `opengrok-go-mcp_<version>_windows_arm64.zip` | `bin/opengrok-go-mcp.exe` |
| `@opengrok-go-mcp/win32-x64` | `opengrok-go-mcp_<version>_windows_amd64.zip` | `bin/opengrok-go-mcp.exe` |

`opengrok-go-mcp` lists the six as `optionalDependencies` with the exact same
version. Each platform package sets `os` and `cpu`, so npm downloads only the
one that matches the computer. The launcher needs Node 18 or later to start
the binary; the server does not use Node.

## Using it

```bash
npx -y opengrok-go-mcp@0.8.0
```

or in an MCP client configuration:

```json
{
  "mcpServers": {
    "opengrok": {
      "command": "npx",
      "args": ["-y", "opengrok-go-mcp@0.8.0"],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source"
      }
    }
  }
}
```

`go run`, `go install` and the release archives stay supported. If the optional
package for the computer was not installed (`--omit=optional`, `--no-optional`)
or the platform is not one of the six, the launcher prints the Go install
command and the release page instead of starting.

## Source layout

- `npm/opengrok-go-mcp/package.json` — the main package manifest, without the
  release version (`0.0.0` is replaced when building).
- `npm/opengrok-go-mcp/platforms.json` — the six platforms and their Node
  `process.platform` and `process.arch` names. The launcher and the build
  script both read it.
- `npm/opengrok-go-mcp/bin/opengrok-go-mcp.js` — the launcher. It resolves the
  platform package with Node's module resolution, puts the executable bit back
  if npm dropped it, starts the binary with the same arguments and copies its
  exit code and signals.
- `npm/opengrok-go-mcp/README.md` — the README shown on npm.
- `scripts/npm-packages.mjs` — builds the seven package directories from a
  release's `release-assets` artifact.
- `npm/test/` — Node tests for the launcher, the build script and the built
  packages.

## Building and testing locally

The release archives and `checksums.txt` are enough; no Go build is needed.

```bash
# release-assets/ holds the six archives and checksums.txt
node scripts/npm-packages.mjs --dist release-assets --out npm-dist --version 0.8.0
(cd npm-dist/opengrok-go-mcp && npm pack --dry-run)
node --test "npm/test/*.test.mjs"
```

The build script checks every archive against `checksums.txt` before unpacking
it, takes the binary at the root of the archive, writes `package.json` for each
platform package and sets the main package's version and `optionalDependencies`.
It refuses to write into the repository root.

## Publishing in the release workflow

The `npm` job in `.github/workflows/release.yml` runs after the GitHub release
is created, on tag pushes that match `v*`:

1. It downloads the same `release-assets` artifact that the `release` job
   uploaded to GitHub, so the npm binaries are the files in the release.
2. `scripts/npm-packages.mjs` verifies the checksums and builds the packages.
3. It publishes the six platform packages, then `opengrok-go-mcp`, with
   `--access public`. A prerelease tag publishes with `--tag next`; other tags
   use `latest`.

It uses npm trusted publishing (OIDC), not an npm token: the job has
`id-token: write` and no `NODE_AUTH_TOKEN`, and npm creates the provenance
attestation automatically. The job is last in the workflow, so a registry
failure never blocks the GitHub release; rerun the failed `npm` job after
fixing the cause.

### One-time setup before the first publish

npm only lets you add a trusted publisher to a package that exists. Do this
once, before the first release that should reach npm:

1. Create the npm account (with two-factor authentication) and, for the scoped
   packages, the `opengrok-go-mcp` organization or user that owns the scope.
2. Claim the seven names with an empty placeholder version `0.0.0`: publish
   `opengrok-go-mcp` and each `@opengrok-go-mcp/<platform>-<cpu>` once from
   your computer with a temporary login or token. Do not use a real release
   version for this step; npm does not let a version be replaced.
3. For each of the seven packages, open Settings → Trusted publishing → GitHub
   Actions and enter:
   - Organization or user: `rokasklive`
   - Repository: `opengrok-go-mcp`
   - Workflow filename: `release.yml`
   - Environment name: leave empty
   - Allowed actions: enable **Allow npm publish** (the job runs `npm publish`,
     not staged publishing)
4. Optional but recommended: for each package, set Settings → Publishing
   access to "Require two-factor authentication and disallow tokens", and
   delete the temporary token used in step 2.

A new trusted publisher configuration must have its first successful publish
within two days, so add the trusted publishers just before tagging the release.
The next `v*` tag publishes the real version of all seven packages from the
workflow; the `0.0.0` placeholders stay behind it and are never chosen by
`latest`.
