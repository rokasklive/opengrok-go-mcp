# Configuration Reference

Every environment variable and default. This is the canonical list — the
README shows only required and common optional vars, with a link here.

| Kind of value | Accepted form |
|---|---|
| Boolean | `true` or `false`; `1` and `0` work too, `yes` and `on` do not |
| Number | A whole number, 0 or more. `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY`, `OPENGROK_MCP_RETRY_MAX_ATTEMPTS` and `OPENGROK_MCP_CACHE_MAX_SIZE` must be 1 or more |
| Duration | A time above zero with a unit, such as `200ms` or `5m` |

An empty value counts as not set, and a command-line flag replaces the variable of the same
name. Any other value is reported as a wrong setting; see
[Wrong Settings And Unreachable Servers](#wrong-settings-and-unreachable-servers).

## Settings File

`opengrok-go-mcp setup <address>` tests the connection, lists the projects and saves the
settings in one file that the server reads in every MCP client. It is optional, asks only for a
login if OpenGrok requires one, and saves nothing if the test fails.

```bash
opengrok-go-mcp setup https://opengrok.example.com/source --default-project platform
```

| Flag | Saves |
|---|---|
| `--name` | Short name of the server, such as `work`: 1 to 32 characters of `a-z`, `0-9` and `-`, not `-` first. Needed for [several servers](#several-servers) |
| `--default-project` | Project used when tool calls omit `project`. It must exist in OpenGrok |
| `--web-base-url` | Address of the web UI, only if it differs from the API's. `<address>` must then be the full API address |
| `--ca-file` | PEM file as in `OPENGROK_MCP_CA_FILE` |
| `--allow-legacy-tls` | As `OPENGROK_MCP_ALLOW_LEGACY_TLS=true` |
| `--insecure-skip-tls-verify` | As `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=true`. Last resort |

A run with the name of a saved server replaces its settings. Without `--name`, it replaces the only server, or saves the first
one as `default`. MCP servers that already use the file notice the change with the next call.

To check the connection, `setup` uses only its arguments and the saved login. It ignores `OPENGROK_MCP_*` variables, which
a client may not have. If the connection uses a proxy from `HTTPS_PROXY` or `HTTP_PROXY`,
`setup` says so: set that variable in each client too, because clients may not pass it on.

If OpenGrok refuses the login only for some functions, such as file lists, `setup` names them and still saves the
connection. The login can lack a permission or be wrong: some servers allow searches without a valid login.
Without a login, `setup` names what needs one. In a client, `opengrok://capabilities` names the operations.

**This file never contains a login.** If OpenGrok requires one, `setup` opens the [login page](#login-page) in the browser and
saves the login in the credential store of the system. The file only has a random name for it. An address that contains an
`@` is refused, because it may contain a login.

**Location:** `.config/opengrok-go-mcp/config.json` in the home directory, on macOS, Linux and
Windows. `XDG_CONFIG_HOME` is not used, because MCP clients do not pass it to servers.

**Format:** JSON.

```json
{
  "servers": [
    {
      "id": "M2QK7XTB5WZ3C6YJ4RLNHDPFVA",
      "name": "work",
      "address": "https://opengrok.example.com/source",
      "web_address": "https://web.example.com/source",
      "default_project": "platform",
      "ca_file": "/etc/ssl/company.pem",
      "allow_legacy_tls": true,
      "insecure_skip_tls_verify": true,
      "login": "J7Q2V5RYKXN4ZB6TWCM3HDLPGF",
      "http_login": "T4BX9KQM2WRZ7NYC5VJ6HDLPGA"
    }
  ]
}
```

Only `name` and `address` are required. `id` ties logins and cursors to the server, so keep it when you change the name.
`login` and `http_login` are the names of logins in the credential store, not logins.

**Precedence:**

1. If `OPENGROK_MCP_BASE_URL` or `--base-url` is set, there is only that server, and the file is not read.
2. Otherwise the servers come from the file. Settings that belong to one address then come only from there: login, web
   address, projects, default project, probe file and TLS. The variables and flags for them, such as
   `OPENGROK_MCP_API_TOKEN` or `--default-project`, are ignored with a warning in the log, so a login cannot reach a server it was not meant for. All
   others, such as `OPENGROK_MCP_TOOL_SURFACE`, count for every server.

If the file cannot be used, each call returns `CONFIG_INVALID` with the reason. After a correction the next call works,
without a restart.

### Several Servers

Give each server a name:

```bash
opengrok-go-mcp setup https://opengrok.example.com/source --name work
opengrok-go-mcp setup https://grok.example.org/source --name oss
```

Then tell your agent which one to use, such as "look in work". Only you know what a name stands for, so put that in the
instructions of your agent if it should choose by itself. With several servers:

- Every tool that calls OpenGrok needs the field `server`. There is no default, because an answer from the wrong server looks right.
- One call uses one server.
- Each has its own login, project list, cache and checks. If one cannot be reached, the others still work.
- At most 10 servers can be saved.
- To change or remove one, use the [page for servers](#page-for-servers).

An MCP server that has had several keeps asking for `server` until it is restarted, also if only one is left.
A client that does not update its list of tools must be reconnected after the second server is saved.

### Page For Servers

Ask your agent to open your OpenGrok servers, or run `opengrok-go-mcp servers`. A page opens in the browser that lists the saved servers. There
you can add, test, rename, edit and remove them, and log in and out of each. The agent does not see the page or its link.

- A new or changed server is tested first and saved only if it works. If it needs a login, the page asks for it. A new name alone is saved without a test.
- The page shows the kind of each login, never the login itself. Logins that are replaced or whose server is removed are
  deleted. If the credential store refuses that, the page says so and can try again.
- If a server was changed elsewhere in the meantime, the page changes and sends nothing, and shows how it is now.
- It is only reachable from this computer and only with its link, which has a random code. Anyone who has the link can change the servers,
  so do not pass it on. The page closes with **Done**, with Ctrl+C in the terminal, after 30 minutes without use, or after 5 failed logins in a row.
- It changes only the login for stdio. For that of HTTP mode, use `opengrok-go-mcp login <name> --http`.

While no server is saved, a tool call over stdio returns a link to add the first one. That link can do nothing else, works only as long as no server is
saved, and closes after 15 minutes without use. The call works afterwards without a restart.

In a container, use one MCP server for each OpenGrok, with `OPENGROK_MCP_BASE_URL`.

## Required

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_BASE_URL` | *(required, unless a server is saved in the [settings file](#settings-file))* | Address of the OpenGrok start page, such as `https://host/source`. `/api/v1` is added if missing, and a query or fragment is dropped. Used exactly as given when `OPENGROK_MCP_WEB_BASE_URL` is set, so it must then be the full API address. Must not contain a login: a value with `@` is refused. Use `OPENGROK_MCP_API_TOKEN`, and write a literal `@` in a path as `%40` |

## Optional Project And Discovery

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_DEFAULT_PROJECT` | *(none)* | Project used when tool calls omit `project`. Auto-set when exactly one project is discovered at startup |
| `OPENGROK_MCP_PROJECTS` | *(none)* | Comma-separated known OpenGrok projects. When set, takes precedence over API and web-UI discovery |
| `OPENGROK_MCP_DISABLE_PROJECT_SCRAPE` | `false` | When `true`, skip web-UI project discovery when `/projects/indexed` is unavailable or empty |
| `OPENGROK_MCP_PROJECT_SCRAPE` | *(deprecated)* | Legacy shim: `false` disables scraping. Prefer `OPENGROK_MCP_DISABLE_PROJECT_SCRAPE`. Ignored when disable flag is set |
| `OPENGROK_MCP_PROJECT_REQUIRED` | `true` | Require a project scope for search unless a default is available or the caller explicitly opts into all projects. With `false`, search may omit the scope when there is no default. Explicit project names are always validated against a non-empty project catalog. |
| `OPENGROK_MCP_PROBE_FILE` | *(none)* | Optional indexed `project/path/to/file` that the startup checks of file reads, outline and history use. Without it, outline and history are checked with a file that a search returns |

## Transport And Surface

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_TRANSPORT` | `stdio` | Set to `http` to enable Streamable HTTP mode |
| `OPENGROK_MCP_LISTEN` | `127.0.0.1:8765` | HTTP listen address |
| `OPENGROK_MCP_LOGIN_PAGE_URL` | *(none)* | HTTP mode only: offers the [login page](#login-page) to other computers. The address at which they reach this server, without `/mcp`, such as `https://mcp.example.com` |
| `OPENGROK_MCP_TOOL_SURFACE` | `compact` | `compact` (consolidated wrapper tools), `full` (fine-grained tools), or `gateway` (experimental) |
| `OPENGROK_MCP_AGENT_PROFILE` | `economy` (unset) | `rich` bundles expanded defaults (auto-expand on, `response_mode=full`, `include_links` on, the joined `warning` and full `citation` in every response). Per-call fields override the profile. Invalid values are reported as a wrong setting; see [Wrong Settings And Unreachable Servers](#wrong-settings-and-unreachable-servers) |
| `OPENGROK_MCP_MEMORY_ENABLED` | `true` | Process-scoped memory on the **full** surface only (stdio). Disabled over HTTP regardless of this setting |

## Authentication And URLs

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_API_TOKEN` | *(none)* | `Bearer <token>` or `Basic <user>:<password>`, such as `Basic jane:s3cret`; see [Basic Login](#basic-login). Scheme must be `Bearer` or `Basic` (case-insensitive). Sent to both the API and the web address, so both must be trusted. Token values are never logged. `OPENGROK_MCP_BASIC_AUTH_TOKEN` is removed — use `Basic …` in this variable instead |
| `OPENGROK_MCP_WEB_BASE_URL` | derived from `BASE_URL` | OpenGrok web UI base URL, used for citations and raw file fallback. Set it only if the web UI and the API have different addresses. Derived from `OPENGROK_MCP_BASE_URL` without `/api/v1`. Must not contain a login, as above |

### Basic Login

Write the user name and password as they are, without encoding or quoting. The password may
contain spaces and colons. In a JSON file, write `\"` for a quote and `\\` for a backslash,
as in `Basic CORP\\jane:s3cret`.

The login is encoded as UTF-8. The base64 form of `user:password` works too and is sent
unchanged. Use it if the password ends with a space, which would be removed, or if the
server expects another character encoding.

## Login Page

If OpenGrok requires a login and `OPENGROK_MCP_API_TOKEN` is not set, tool calls offer a link to a page
where the user logs in with a user name and password, or an API token. MCP clients that can show links ask the user directly
and continue the call after the login. Others get the link in the error, for the agent to pass on. No restart is
needed, and the login does not go through the client or the AI.

The server tries the login once with OpenGrok before it uses it. A link stops working after a login, after 5 failed
ones, or 15 minutes after a tool call last gave it out. If OpenGrok later rejects the login, the page is offered again.

**Saved logins.** With "Remember", the login is saved in the credential store of the system: Keychain on macOS,
Credential Manager on Windows, and Secret Service (such as GNOME Keyring) on Linux. Without one, the login works until the
server stops; it is never written to a file. If the store cannot be read later, for example because it is locked, the error says so:
unlock it and restart the MCP server. Other programs that run as the same user may be able to read it.

**Where a login is sent.** Only to the API and web address of the server it was entered for, and what is below them. If OpenGrok
redirects to another host, port or path, the request goes there without the login. The same address with `https://` instead of `http://` is allowed.
A login belongs to one saved server and its address: a new name keeps it, a new address needs a new login. In a copy of an entry, remove `id`, `login` and `http_login`.

The command `login` does the same without a tool call, and always saves:

```bash
opengrok-go-mcp login work
```

Give the name of a saved server, or the address in `OPENGROK_MCP_BASE_URL` of an MCP server. If a saved server has that address, both use the login.
With one saved server, the name can be left out.

| Flag | Effect |
|---|---|
| `--remove` | Deletes the saved login. Saved servers stop using it with the next call; servers with `OPENGROK_MCP_BASE_URL` keep it until they are restarted |
| `--http` | Saves or deletes the login for [HTTP mode](#login-page-in-http-mode) |
| `--web-base-url`, `--ca-file`, `--allow-legacy-tls`, `--insecure-skip-tls-verify` | As for [`setup`](#settings-file) |

**Containers and remote computers.** The page works only in a browser on the computer where the server runs. If the
server runs elsewhere, set `OPENGROK_MCP_BASE_URL` and `OPENGROK_MCP_API_TOKEN`.

**Servers that allow searches without a login.** Tool calls do not offer the page there. If a login shows more
projects or functions, use the command `login`. MCP servers with `OPENGROK_MCP_BASE_URL` must then be restarted. `opengrok://capabilities` says what OpenGrok refused.

**Without an installed binary**, put `go run github.com/rokasklive/opengrok-go-mcp/cmd/opengrok-go-mcp@<version>` in place of `opengrok-go-mcp`.

**Precedence.** With `OPENGROK_MCP_BASE_URL`, `OPENGROK_MCP_API_TOKEN` turns the page and saved logins off. For saved servers it is ignored.

### Login Page In HTTP Mode

A server in HTTP mode has one login for each OpenGrok. **Everyone who can reach the server searches and reads OpenGrok with it**, because
HTTP mode does not identify its users. The page and the error say so. A login saved for stdio is not used:
it must be entered on the page of the HTTP server, or with `opengrok-go-mcp login --http`.

| `OPENGROK_MCP_LISTEN` | Page |
|---|---|
| Only this computer (default) | On this computer, on a port of its own. A proxy in front of `/mcp` does not publish it |
| Other computers too | Off. Run `opengrok-go-mcp login --http <name or address>` on the computer of the server, or turn the page on |

`OPENGROK_MCP_LOGIN_PAGE_URL` turns the page on for other computers, below `/login/` on the port of the MCP
endpoint. Use an `https://` address of a proxy: with `http://`, others on the network can read the login, and the page
warns about that. Anyone who can call the tools gets the link, and could send it to somebody else.

## Logging And Debug

| Variable | Default | Description |
|---|---|---|
| `DEBUG` | `false` | Set to `1` to log OpenGrok API and web requests to stderr. Other programs use this name too, so an invalid value only logs a warning |
| `OPENGROK_MCP_LOG_LEVEL` | `info` | Reserved logging level setting |
| `OPENGROK_MCP_DIAGNOSTICS` | `false` | Include internal pagination/search diagnostic counters in tool responses. Leave disabled for normal agent use |

## Security

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_CA_FILE` | *(none)* | Absolute path of a PEM file with one or more certificates to trust in addition to the system's |
| `OPENGROK_MCP_ALLOW_LEGACY_TLS` | `false` | Set to `true` to allow TLS 1.0 and 1.1 and outdated ciphers. Certificates are still verified |
| `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY` | `false` | Disable TLS certificate verification. Last resort, for internal instances whose certificate cannot be corrected. Does not allow outdated TLS |
| `OPENGROK_MCP_CURSOR_SECRET` | *(none)* | HMAC secret for cursor signing. In HTTP mode an unset value generates a random process-local key (cursors invalidated on restart, not shared across replicas); in stdio mode an unset value leaves cursors unsigned. Set explicitly for restart-stable cursors or multi-replica deployments |

### Certificates And Old TLS

By default certificates are verified and TLS 1.2 or later is required. If a connection
fails on that, tools return `OPENGROK_UNREACHABLE` and name the setting to try. Start
with the one that gives up the least:

| Problem | Setting |
|---|---|
| Certificate from a private authority | `OPENGROK_MCP_CA_FILE` with the certificate of that authority |
| Self-signed certificate, or one signed with SHA-1 | `OPENGROK_MCP_CA_FILE` with the server's own certificate |
| Certificate for another host name | Use a name or IP address from the certificate in `OPENGROK_MCP_BASE_URL` |
| Server supports only TLS 1.0 or 1.1, or only RSA key exchange | `OPENGROK_MCP_ALLOW_LEGACY_TLS=true` |
| Expired certificate, or one without a subject alternative name | Have the certificate replaced. Last resort: `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=true` |

On the page for servers (`opengrok_servers` or `opengrok-go-mcp servers`), a test that fails on the certificate
or on outdated TLS offers to connect anyway, after a warning. The server is then saved with that setting, and
the list shows "Certificate: Not checked".

Without verification, anyone on the network path can pose as OpenGrok and read the login.
A server with both problems needs both settings. They apply to every request to OpenGrok:
the API, raw files and project discovery.

Plain `http://` addresses work too. The server logs a warning if a login is then sent
unencrypted. A login is never sent on [after a redirect](#login-page) to another address, such as from `https://` to `http://`.

## Context Expansion

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_AUTO_EXPAND_CONTEXT` | `true` | Set to `false` to disable automatic context expansion |
| `OPENGROK_MCP_CONTEXT_BEFORE` | `5` | Lines before a match to include |
| `OPENGROK_MCP_CONTEXT_AFTER` | `10` | Lines after a match to include |
| `OPENGROK_MCP_MAX_EXPANDED_RESULTS` | `10` | Max search results to expand context for |
| `OPENGROK_MCP_MAX_EXPANDED_FILES` | `5` | Max unique files to read per search, for context and for locating phrase matches that OpenGrok returns without a line. `0` turns both off |
| `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY` | `3` | Concurrent file fetches during context expansion, directory listings during a project overview, and symbol names in a symbol listing |

## Size Of Replies

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_MAX_LINE_LENGTH` | `2000` | Most characters of a source line in a reply, 500 or more. Longer lines are [cut](tool-contracts.md#long-lines-and-large-replies) around the match |
| `OPENGROK_MCP_MAX_REPLY_BYTES` | `500000` | Most bytes of a reply, 50000 or more, with its JSON and its text. It also limits the characters of a line to a 25th of it. Clients can have a lower limit of their own |

## Retry

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_RETRY_MAX_ATTEMPTS` | `2` | Max retry attempts for transient OpenGrok errors (transport failures, HTTP 429, HTTP 5xx) |
| `OPENGROK_MCP_RETRY_BASE_DELAY` | `200ms` | Base delay for exponential backoff between retries |

## Cache

| Variable | Default | Description |
|---|---|---|
| `OPENGROK_MCP_CACHE_ENABLED` | `false` | Enable in-process response cache |
| `OPENGROK_MCP_CACHE_TTL` | `5m` | Cache entry lifetime |
| `OPENGROK_MCP_CACHE_MAX_SIZE` | `1000` | Maximum cache entries |

## Context Budgets

Each tier (`MINIMAL`, `DEFAULT`, `MAXIMAL`) has four overridable values.
The table shows defaults for each tier.

| Tier | `_BEFORE` | `_AFTER` | `_RESULTS` | `_FILES` |
|---|---|---|---|---|
| `MINIMAL` | 2 | 3 | 3 | 2 |
| `DEFAULT` | 5 | 10 | 10 | 5 |
| `MAXIMAL` | 15 | 30 | 25 | 10 |

Override examples:

```
OPENGROK_MCP_BUDGET_MINIMAL_BEFORE=1
OPENGROK_MCP_BUDGET_DEFAULT_RESULTS=15
OPENGROK_MCP_BUDGET_MAXIMAL_AFTER=50
```

## Wrong Settings And Unreachable Servers

The server connects to its client without waiting for OpenGrok, then checks OpenGrok
in the background for at most `--read-timeout` (10 seconds).

| Problem | stdio | HTTP |
|---|---|---|
| Missing or wrong setting | Stays connected; every tool returns `CONFIG_INVALID` until you correct the setting and restart | Exits with the reason in the log |
| OpenGrok unreachable, wrong path, or login required | Stays connected; tools return the reason, and each call checks again | Same as stdio |

This table is for `OPENGROK_MCP_BASE_URL`. With [saved servers](#settings-file), a missing or wrong setting of a server only affects calls to it, and
no restart is needed after a correction. Without any server, HTTP mode exits.

HTTP mode exits on a wrong setting because whoever starts the process sees it stop,
while a stdio client usually hides the log. The exception is an
`OPENGROK_MCP_DEFAULT_PROJECT` that OpenGrok does not have: that shows only once OpenGrok
answers, so tools return `CONFIG_INVALID` in both modes. An unknown command-line flag or an
unsupported `OPENGROK_MCP_TRANSPORT` ends the process in both modes.

The error codes are listed in [`tool-contracts.md`](tool-contracts.md#errors).

## Project Resolution Precedence

At startup the server resolves a single project allowlist used by `list_projects`
and search-project validation. Precedence (first match wins):

1. **`configured`** — `OPENGROK_MCP_PROJECTS` is non-empty (API and scraping are
   skipped).
2. **`api`** — `GET /projects/indexed` returns a non-empty list (scraping is
   skipped).
3. **`scraped`** — when scraping is not disabled and the API is unavailable,
   returns an empty list, or returns `401`/`403`/errors; the web UI landing page
   is fetched once and `<select id="project">` option values are parsed
   (best-effort).
4. **`none`** — no allowlist discovered; startup still succeeds. `list_projects`
   lists only an explicit default project if configured. Scoped searches require
   `project` at call time when no default is set.

The resolved list is a startup snapshot; it does not refresh until restart. See
[`limitations.md`](limitations.md).

**Auth:** If tools return `AUTH_REQUIRED`, log in on the [login page](#login-page), or set
`OPENGROK_MCP_API_TOKEN` to `Bearer <token>` or `Basic <user>:<password>` and restart.

**Disable scraping:** Set `OPENGROK_MCP_DISABLE_PROJECT_SCRAPE=true` when you do
not want the web-UI fallback (corporate policy or API-only setups).

**Troubleshooting:** To override discovery entirely, enumerate projects in
`OPENGROK_MCP_PROJECTS`, then call `list_projects` before scoped searches.
