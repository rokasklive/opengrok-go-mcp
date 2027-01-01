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

An MCP server that lets coding agents search, navigate, read and cite the code in
your [OpenGrok](https://oracle.github.io/opengrok/), without cloning it.

- **Search and read:** full text, symbols, references, file outlines, commit history and single line ranges.
- **Citations:** results link to the file and line in OpenGrok, so you can check an answer.
- **Honest results:** warnings say when a result is cut, heuristic or from an old copy of the code.
- **Small replies:** pages, line limits and short formats keep the agent's context free.
- **Only what works:** operations that your OpenGrok does not support are left out. If something is set up wrong, the agent can tell you what to fix.
- **Private logins:** you log in on a page on your own computer. The AI does not see your password.
- **Several servers:** use more than one OpenGrok from the same MCP server.

Coming from 0.7.1? Read [Upgrade from 0.7.1](CHANGELOG.md#upgrade-from-071) first. Before 1.0, tools, responses and settings can
still change between versions. Please report problems on [GitHub](https://github.com/rokasklive/opengrok-go-mcp/issues).

## When To Use It

Use `opengrok-go-mcp` when you want an agent to investigate a large indexed
codebase without cloning it locally. It works best for finding symbols,
reading files, tracing references, narrowing broad searches, and producing
answers with source citations.

It is intentionally honest about OpenGrok's limits. OpenGrok provides full-text
search plus ctags definitions, not a full semantic call graph or AST engine.
For structural questions, use this server to find the right files and symbols,
then verify relationships with language-aware tools when needed.

## Setup

Install the plugin for Claude Code, Codex or OpenCode. It brings the server and teaches your agent how to search well. You need
neither Go nor a configuration file. It works on macOS, Linux and Windows.

**Claude Code**

```bash
claude plugin marketplace add rokasklive/non-human-resources
claude plugin install opengrok@non-human-resources
```

**Codex**

```bash
codex plugin marketplace add rokasklive/non-human-resources
codex plugin add opengrok@non-human-resources
```

**OpenCode 2**

```bash
opencode plugin add 'github:rokasklive/non-human-resources#main::path:plugins/opengrok'
```

Then:

1. Start a new chat and say "Open my OpenGrok servers". A page opens in your browser.
2. Add the address of your OpenGrok. The page asks for a login only if OpenGrok needs one.
   See [where it is stored](#where-your-login-is-stored).
3. Ask something, such as "Use OpenGrok to find which projects use `RetryPolicy`."

To add, change or remove servers later, say the same again, or use `/opengrok:servers` in Claude Code and
`/opengrok-servers` in OpenCode. If you set up
`opengrok-go-mcp` by hand before, remove that entry from your client, so that the agent does not have the tools twice.
For more, see the [plugin](https://github.com/rokasklive/non-human-resources/tree/main/plugins/opengrok).

For Cursor, VS Code, OpenCode 1 and containers, see [Setup Without The Plugin](#setup-without-the-plugin).

## Tools

| Tool | What an agent does with it |
|---|---|
| `opengrok_projects` | List projects, get an overview of one, list its files |
| `opengrok_search` | Search code, file names and commit messages, and read around the hits in the same call |
| `opengrok_symbols` | Find definitions, references and likely implementations, also across projects |
| `opengrok_read` | Read a file, a range of lines, its outline, its history or blame |
| `opengrok_servers` | Open the page where you manage your servers, if they are saved and not set in a variable |

This is the default, compact surface. There is also a full one with one tool for each operation, and an experimental gateway.
See [tool contracts](docs/tool-contracts.md) and [usage patterns](docs/agent-usage-patterns.md).

## Benchmark

The same coding agent answered the same 24 questions about real codebases with 0.7.1 and with 0.8.0, three times each.

<img src="assets/benchmark-0.8.0.svg" alt="0.8.0 compared with 0.7.1, average per question: correct facts 96.4 and 95.9 percent, no proven difference. Input tokens 187 and 163 thousand, 13 percent less. Time 46 and 42 seconds, 10 percent less. Model cost 8.4 and 7.5 cents, 10 percent less. Data from the server 1.09 and 0.17 megabytes, 84 percent less." width="760" />

- **Equally good answers for less:** the agent needed fewer steps and got smaller replies. Calls that failed fell from 18 to 3.
- **Not better every time:** 4 of the 24 questions used more tokens, and the first call after a start is slower.

This was one agent with one model, and the questions were also used while developing 0.8.0. It was measured
shortly before the release. Expect other numbers with your
code and client. The cost is an estimate from list prices.

## Setup Without The Plugin

Use this for other clients, for containers, or to choose the version yourself. `go run` needs Go 1.26.0 or later. The first
run downloads and compiles the server, so if the client gives up waiting, restart it. Without Go, use the released binary below.

**Required:** `OPENGROK_MCP_BASE_URL`, the address of your OpenGrok as you see it in the browser. At startup the server finds the
projects and checks what your OpenGrok supports. A typical instance needs nothing else. Copy a block, replace the address, and restart the client.

Or save the address once for all clients, and leave `OPENGROK_MCP_BASE_URL` out of the blocks:

```bash
go run github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0 setup https://your-opengrok-host/source
```

This tests the connection, lists the projects and says what to change if something fails. If OpenGrok requires a login, a page
opens in your browser. With `--name work` you can save [several servers](docs/configuration.md#several-servers), and the command `servers`
opens the [page to manage them](docs/configuration.md#page-for-servers).

<details>
<summary><strong>Claude Code</strong></summary>

```bash
claude mcp add opengrok --scope user \
  -e OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source \
  -- go run github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0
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
        "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0"
      ],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source"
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
  --env OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source \
  -- go run github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0
```

Or add this to `~/.codex/config.toml`, or to `.codex/config.toml` in a trusted project:

```toml
[mcp_servers.opengrok]
command = "go"
args = ["run", "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0"]

[mcp_servers.opengrok.env]
OPENGROK_MCP_BASE_URL = "https://your-opengrok-host/source"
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
        "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0"
      ],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source"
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
        "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0"
      ],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source"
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
          "github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@v0.8.0"
        ],
        "environment": {
          "OPENGROK_MCP_BASE_URL": "https://your-opengrok-host/source"
        }
      }
    }
  }
}
```

</details>

<details>
<summary><strong>Released binary</strong> (no Go install)</summary>

Download the archive for your OS and architecture from [GitHub Releases](https://github.com/rokasklive/opengrok-go-mcp/releases), verify `checksums.txt`, and unpack it. In any example above, use the full path of the unpacked `opengrok-go-mcp` as the command and leave out `go`, `run` and the package. For Claude Code:

```bash
claude mcp add opengrok --scope user \
  -e OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source \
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
OPENGROK_MCP_BASE_URL=https://your-opengrok-host/source \
go run ./cmd/opengrok-go-mcp
```

MCP endpoint: `http://127.0.0.1:8765/mcp`

</details>

### Common Environment Variables

See [docs/configuration.md](docs/configuration.md) for all of them.

| Variable | Required | When to set |
|---|---|---|
| `OPENGROK_MCP_BASE_URL` | yes, unless saved | Address of the OpenGrok start page, such as `https://host/source`. `/api/v1` is added if missing. Not needed if a server is saved |
| `OPENGROK_MCP_API_TOKEN` | no | Login for OpenGrok, instead of the [login page](docs/configuration.md#login-page). Either `Bearer <token>` or `Basic <user>:<password>`. Never logged. |
| `OPENGROK_MCP_DEFAULT_PROJECT` | no | Multiple projects and you want one implicit on calls that omit `project`. Auto-set when exactly one project is discovered. |

### Login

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

### Where Your Login Is Stored

- You enter it on a page on your own computer. It does not go through the AI, and it is sent only to your OpenGrok.
- With "Remember", it is saved in the credential store of your system: Keychain on macOS, Credential Manager on Windows, or
  Secret Service on Linux, such as GNOME Keyring or KWallet. Without it, the login is kept in memory until the server stops.
- It is never written to the settings file or the log. If there is no credential store, it is not saved at all.
- As with other apps, programs that run as the same user may be able to read a saved login.
- To delete it, log out on the page for servers or remove the server there.

A login in `OPENGROK_MCP_API_TOKEN` is different: it is plain text in the settings of your MCP client.

### Other Advice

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

## Automated Checks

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
