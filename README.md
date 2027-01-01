<div align="center">

<img src="assets/groky.png" alt="opengrok-go-mcp mascot" width="400" />

# opengrok-go-mcp

**Source-code intelligence for agents, powered by OpenGrok and Go.**

*I have seen things you people wouldn’t grep.* — Senior Architect, probably.

<br/>

[![License](https://img.shields.io/badge/License-Apache_2.0-blue?style=for-the-badge&logo=apache&logoColor=white)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=for-the-badge&logo=go&logoColor=white)](go.mod)
[![CI](https://img.shields.io/github/actions/workflow/status/rokasklive/opengrok-go-mcp/ci.yml?style=for-the-badge&label=CI)](.github/workflows/ci.yml)
[![MCP](https://img.shields.io/badge/MCP-Server-1f6feb?style=for-the-badge)](docs/tool-contracts.md)
[![Evals](https://img.shields.io/badge/Evals-Tracked-success?style=for-the-badge)](evals/README.md)

</div>

---

Agent-oriented MCP server for searching, navigating, and reading code through
OpenGrok.

It turns OpenGrok into a safer code-intelligence surface for LLM agents:

- capability-gated tools that only appear when the backing OpenGrok feature works
- paginated search and file reads with stable cursors
- compact code search errors that point callers from `max_results` to `page_size`
- source citations with file-level links and warnings when a fetched file no
  longer contains the indexed line
- warnings for broad, heuristic, truncated, or best-effort results (`warnings[]`
  codes plus a legacy `warning` string in full responses)
- automatic context expansion around search hits with explicit limits
- full, compact, and experimental gateway tool surfaces for different agent styles

> **Pre-1.0 note:** this MCP server is still evolving. Some tools, responses,
> and configuration paths may be broken or change before a stable 1.0 release.
> Please report issues on [GitHub](https://github.com/rokasklive/opengrok-go-mcp/issues).

## When To Use It

Use `opengrok-go-mcp` when you want an agent to investigate a large indexed
codebase without cloning it locally. It works best for finding symbols,
reading files, tracing references, narrowing broad searches, and producing
answers with source citations.

It is intentionally honest about OpenGrok's limits. OpenGrok provides full-text
search plus ctags definitions, not a full semantic call graph or AST engine.
For structural questions, use this server to find the right files and symbols,
then verify relationships with language-aware tools when needed.

## Client Setup

**Required:** `OPENGROK_MCP_BASE_URL` — the address of your OpenGrok, as in the browser. On
startup the server discovers projects, probes capabilities, and keeps only tools that
work. If a setting is wrong or OpenGrok cannot be reached, the tools say why. A typical reverse-proxied instance needs nothing else.

Copy a block below, replace the URL, and restart the client. The `go run` and
`go install` commands require Go 1.26.0 or later. Release binaries are built
with the Go patch pinned in [`.go-version`](.go-version). The first
`go run` downloads and compiles the server. If the client gives up waiting on a slow
machine, restart it.

From v0.8.0 the release binary is also on npm, with no Go needed: `npx -y
opengrok-go-mcp@0.8.0` runs the binary for your operating system and CPU and
needs Node 18 or later only to start it. See [npm package](docs/npm.md).

From v0.8.0 you can also save the address once for all clients:

```bash
go run github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0 setup https://your-opengrok-host/source
```

It tests the connection, lists the projects and says what to change if something fails. Then
leave `OPENGROK_MCP_BASE_URL` out of the blocks below. If OpenGrok requires a login, a page opens in your browser. With
`--name work` you can save [several servers](docs/configuration.md#several-servers); see also
[Settings File](docs/configuration.md#settings-file). The command `servers` opens a page to manage them.

See [docs/configuration.md](docs/configuration.md) for every environment variable.

<details open>
<summary><strong>Claude Code</strong></summary>

```bash
claude mcp add opengrok --scope user \
  -e OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source/api/v1 \
  -- go run github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.7.1
```

Or, to share it with a project, add this to `.mcp.json` in the project root:

```json
{
  "mcpServers": {
    "opengrok": {
      "type": "stdio",
      "command": "go",
      "args": [
        "run",
        "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.7.1"
      ],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source/api/v1"
      }
    }
  }
}
```

</details>

<details>
<summary><strong>Codex</strong></summary>

```bash
codex mcp add opengrok \
  --env OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source/api/v1 \
  -- go run github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.7.1
```

Or add this to `~/.codex/config.toml`, or to `.codex/config.toml` in a trusted project:

```toml
[mcp_servers.opengrok]
command = "go"
args = ["run", "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.7.1"]

[mcp_servers.opengrok.env]
OPENGROK_MCP_BASE_URL = "https://your-opengrok-host/source/api/v1"
```

</details>

<details>
<summary><strong>Cursor</strong></summary>

Add to `~/.cursor/mcp.json`, or to `.cursor/mcp.json` in the project root:

```json
{
  "mcpServers": {
    "opengrok": {
      "type": "stdio",
      "command": "go",
      "args": [
        "run",
        "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.7.1"
      ],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source/api/v1"
      }
    }
  }
}
```

</details>

<details>
<summary><strong>VS Code</strong> (GitHub Copilot)</summary>

Add to `.mcp.json` in the workspace root, or to `~/.copilot/mcp-config.json` for every workspace:

```json
{
  "mcpServers": {
    "opengrok": {
      "type": "stdio",
      "command": "go",
      "args": [
        "run",
        "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.7.1"
      ],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source/api/v1"
      },
      "tools": ["*"]
    }
  }
}
```

The older `.vscode/mcp.json` uses `servers` instead of `mcpServers`. VS Code has deprecated it.

</details>

<details>
<summary><strong>OpenCode</strong></summary>

Add to `opencode.json` in the project root, or to `~/.config/opencode/opencode.json`:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "opengrok": {
        "type": "local",
        "command": [
          "go",
          "run",
          "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.7.1"
        ],
        "environment": {
          "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source/api/v1"
        }
      }
    }
  }
}
```

</details>

<details>
<summary><strong>npm</strong> (no Go install, needs Node 18+)</summary>

From v0.8.0 the release binaries are also published to npm, one small package
per OS and CPU that npm chooses for the computer. Replace the `go run
github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@...` arguments in any
block above with `npx -y opengrok-go-mcp@0.8.0`. For Claude Code:

```bash
claude mcp add opengrok --scope user \
  -e OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source/api/v1 \
  -- npx -y opengrok-go-mcp@0.8.0
```

In a JSON or TOML file, use `"command": "npx"` with `"args": ["-y",
"opengrok-go-mcp@0.8.0"]` in place of `"command": "go"` and its `"args"`. See
[docs/npm.md](docs/npm.md) for the supported platforms and for what the launcher
prints if the optional package for the computer is missing.

</details>

<details>
<summary><strong>Released binary</strong> (no Go install)</summary>

Download the archive for your OS and architecture from [GitHub Releases](https://github.com/rokasklive/opengrok-go-mcp/releases), verify `checksums.txt`, and unpack it. In any example above, use the full path of the unpacked `opengrok-go-mcp` as the command and leave out `go`, `run` and the package. For Claude Code:

```bash
claude mcp add opengrok --scope user \
  -e OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source/api/v1 \
  -- /path/to/opengrok-go-mcp
```

</details>

<details>
<summary><strong>Local clone</strong> (replace <code>go run</code> package path)</summary>

Use the same `env` / `environment` block as above. Example command for Claude Code:

```json
"command": "sh",
"args": [
  "-c",
  "cd /path/to/opengrok-go-mcp && go run ./cmd/opengrok-go-mcp --read-timeout=30s --write-timeout=30s"
]
```

Optional HTTP mode from a clone:

```bash
OPENGROK_MCP_TRANSPORT=http \
OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source/api/v1 \
go run ./cmd/opengrok-go-mcp
```

MCP endpoint: `http://127.0.0.1:8765/mcp`

</details>

### Common environment variables

| Variable | Required | When to set |
|---|---|---|
| `OPENGROK_MCP_BASE_URL` | **yes** | Address of the OpenGrok start page, such as `https://host/source`. `/api/v1` is added if missing |
| `OPENGROK_MCP_API_TOKEN` | no | Login for OpenGrok, instead of the [login page](docs/configuration.md#login-page). Either `Bearer <token>` or `Basic <user>:<password>`. Never logged. |
| `OPENGROK_MCP_DEFAULT_PROJECT` | no | Multiple projects and you want one implicit on calls that omit `project`. Auto-set when exactly one project is discovered. |

If OpenGrok requires a login, the first tool call gives you a link to a page on your computer. Log in there with your user
name and password, or an API token; the AI does not see it. Tick "Remember" to keep the login in the credential store of your
system. See [Login Page](docs/configuration.md#login-page), also for HTTP mode, where everyone who can reach the server shares the login.

In containers and on remote computers, set `OPENGROK_MCP_API_TOKEN` instead and restart the server.
Add it next to `OPENGROK_MCP_BASE_URL`, with the word `Bearer` or `Basic` in front. The setup
commands above save that setting in `~/.claude.json` and `~/.codex/config.toml`.

In JSON files, with a comma between the two lines:

```json
"OPENGROK_MCP_API_TOKEN": "Bearer your-token"
```

In Codex's TOML file:

```toml
OPENGROK_MCP_API_TOKEN = "Bearer your-token"
```

Do not commit a file that contains it.

## Security

Avoid passing secrets as CLI flags. Use the login page or `OPENGROK_MCP_API_TOKEN` for
OpenGrok auth; the server never logs token values. Do not put a login in an OpenGrok URL: the
server refuses it, because those URLs appear in citations and logs.

Operational caveats:

- HTTP mode does not add inbound client authentication. Keep the default
  loopback bind address or put it behind trusted network/auth controls.
- For a private or self-signed certificate, set `OPENGROK_MCP_CA_FILE`; for a server that
  supports only outdated TLS, `OPENGROK_MCP_ALLOW_LEGACY_TLS=true`. See
  [Certificates And Old TLS](docs/configuration.md#certificates-and-old-tls).
- `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=true` is only for controlled internal
  instances with broken certificates. Do not use it for public or untrusted
  hosts.
- Raw file fallback uses `OPENGROK_MCP_WEB_BASE_URL` with the same configured
  credentials. Treat that URL as part of the trusted OpenGrok boundary.
- Memory tools are **full-surface only** (stdio). They are process-scoped,
  ephemeral, and disabled over HTTP because memory is not isolated by client
  session.
- Set `OPENGROK_MCP_CURSOR_SECRET` for shared deployments if cursor integrity
  matters.

## Evaluation

Hermetic stdio evals in [`evals/`](evals/) run the real binary against a fake
OpenGrok backend on every PR: MCP contract checks plus a token-economy
benchmark per surface.

```bash
go test ./evals/ -count=1
```

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Known Limitations

- Large project traversal is bounded, and some search and discovery
  operations are best-effort rather than language-semantic.
- HTTP transport is intended for controlled local or internal setups and does
  not add inbound client authentication.

See [docs/limitations.md](docs/limitations.md) for the detailed current list,
behavioral impact, and mitigations.

## License

`opengrok-go-mcp` is licensed under the Apache License 2.0 (`Apache-2.0`) for
new releases starting with `v0.3.0-beta.2`.

Earlier published releases up to and including `v0.3.0-beta.1` were released
under `CC0-1.0` and remain available under those terms.
