# Implementation plan: several OpenGrok servers

## Summary

Today one `Service` has one configuration, client and login. That stays. A router holds one runtime for each saved server and picks it by `server` before the call reaches the tool. The code that searches and reads does not learn about aliases.

Release 0.7.1 has no settings file, no `setup` and no saved login. If this is part of 0.8.0, nobody has old files, and no migration is needed.

## How a call runs

The router is an MCP server with a receiving middleware. For each saved server there is a runtime: a complete MCP server as today, without a client of its own.

1. The router reads the settings file and compares it with the last contents. At most 10 entries, so reading is simpler and safer than comparing times.
2. It takes `server` out of a copy of the arguments and finds the entry. For a resource it uses the address. The coercer and the validator see the same arguments and schemas as now.
3. It hands the request to the runtime of that entry. Its gate connects, offers a login or passes the call on. The offer goes to the client of the router, whose session is in the context.
4. The router adds `server` to the structured result and to its text form.

For `tools/list` with several servers it takes the tools of a runtime that is never checked, so none is missing, and adds `server` to the input and output schemas, in every branch of the compact ones, since each branch refuses unknown fields. That runtime also has the memory tools and `opengrok_discover`. With one server, the list is that of its runtime, unchanged.

The first design took the `Service` from the context in every handler. Complete inner servers need no change there, and a check of one server cannot remove tools of another.

## Structure

- `internal/config/settings.go`: aliases, `id`, add, replace, rename, remove. Every change holds a lock (`flock`, `LockFileEx`) on a separate file, reads the file again, checks that the entry is as the user saw it, writes a new file and renames it.
- `internal/config/config.go`: reading variables is separated from `Validate`, which reads the login today. `ForServer(entry)` starts from the shared settings only.
- `internal/mcpserver/router.go` (new): choice of the server, `SERVER_REQUIRED`, `UNKNOWN_SERVER`, schemas, results and resources. No saved server is a valid state, not an invalid configuration.
- `internal/mcpserver/runtime.go` (new): the inner server of one entry, called without a transport.
- `internal/mcpserver/startup.go`: a gate for each entry. A login offer keeps the `id`, not the alias.
- `internal/cursor`, `internal/links`, `resources.go`: `id` and address in every cursor of a saved server, also if there is only one; alias in resource addresses.
- `internal/opengrok/auth_breaker.go`: the redirect rule of FR-024, for one server too.
- `internal/login/`: one saved login for each login name (see below), still separate for HTTP mode; pages for the list and the form of a server. In HTTP mode one handler finds the page of the right server by the code in the link.
- `cmd/opengrok-go-mcp/servers.go` (new): opens the runtimes; later the command `servers`.

## Decisions

- **`server` is a field, not a prefix of the project.** A prefix would have to be parsed wherever a project is taken, and a search of all projects has none.
- **`server` is required, without a default.** See FR-003.
- **Plain text, not a list of allowed values.** A client with an old list would refuse a new alias before sending it.
- **No new tool.** The field description, the instructions and the errors name the aliases.
- **Checked on first use, not at the start.** A VPN that is off then only delays calls to its own server.
- **Each login has a random name.** The entry in the settings file holds the name, the credential store holds the login under that name, together with the addresses and, for OAuth, the provider and client ID it is for. A new login gets a new name. Logging out, a new address or a new provider removes the name. So other processes notice each change by reading the file, an old login cannot come back, and a login that could not be deleted is no longer used.
- **A login form checks the entry twice.** Before it sends the login to OpenGrok, and again under the lock before it saves. If `id`, address or login name changed in between, the link no longer works.
- **`login <address>` saves for both uses.** The entry with that address, and MCP servers with the address in a variable. With several such entries it asks for the alias.
- **Removal first takes the entry out of the file, then deletes the login.** The other order could leave an entry that another process logs in again.
- **Management only by command.** The link in a tool result is a key for whoever holds it.

## OAuth

It comes last and gets its own spec. A trial on 2027-01-01 with Dex 2.46.1, oauth2-proxy 7.15.6 and OpenGrok 1.14.21 on one computer showed that the approach works. A search with our current binary and a token from the browser login returned results.

| Question | Result |
|---|---|
| Which token does the proxy accept? | Both the access and the ID token, because with Dex both are signed and issued for our client ID. We send the access token. Providers with other access tokens were not tried |
| What must the proxy allow? | `--skip-jwt-bearer-tokens` and `--extra-jwt-issuers=<provider>=<our client ID>`. Without the second, it answers 403 |
| Sign-in | PKCE works without a client secret, and a wrong verifier is refused. A free port on `127.0.0.1` works if the provider allows any port for the client. If one address is registered, every other port is refused |
| Renewal | Each one returns a new refresh token and new access and ID tokens. The old refresh token is refused, but the newest one keeps working |
| Two processes renew at once | One succeeds. The other gets `invalid_request`, not `invalid_grant` |
| The same user signs in twice with one client ID | **The first login ends.** Dex keeps one refresh token for each user and client |
| Expired token | 403 with the sign-in page, 403 as text, or 401 with `--api-route`. No `WWW-Authenticate` in any case |
| Length | Refresh token 72 bytes, access token 778, ID token 824 |
| Opening the provider from the page | A form that redirects is blocked by `form-action 'self'` in the built-in Chromium browser. A link works |

What follows from it:

- **One client ID for each server.** Two aliases with the same provider and client ID are refused. Otherwise a login for one ends the other, and a server could use the token it gets at the other one. HTTP mode and personal use need different client IDs too, and so does the same person on two computers, at least with Dex.
- **Renew before the token expires, by its lifetime, never by the answer.** Today an expired token that gives 403 is reported as missing permission, and one that gives 401 stops the server until a restart. With OAuth, a 401 or 403 causes one renewal and one more try. A second refusal is an answer like now.
- **Renewal holds the lock and reads the saved token again.** Any error from the provider, except a network failure, first reads the saved token again, and only then asks for a new login. A crash between renewal and saving means a new login.
- **The proxy must not pass our token on to OpenGrok.** OpenGrok answers 400 to an unknown `Bearer` token over `http`. oauth2-proxy removed it by default. The docs must say so for other proxies.
- **A free and a fixed port.** The fixed one is a setting.
- **The page opens the provider with a link.**
- Windows stores at most 2560 bytes for a login and macOS about 3000. A longer refresh token is kept for the session only, and the page says so.
- Provider address checked exactly, one-time `state` for each login. Client secrets come later, if anybody needs them.

It uses `golang.org/x/oauth2`, already an indirect dependency.

Not tried: Keycloak, Entra ID, Okta, Google, other proxies, `https`, and the login form in a real browser up to the callback, which a script did.

## Constitution check

| Principle | Result |
|---|---|
| Contracts | New field, two error codes, resource form, command and flag, all tested and documented. No change of tools with one server |
| Bounded results | At most 10 servers, one per call, checked on first use |
| Secure local operation | Logins stay in the credential store, each for one entry and address |
| Simplicity | One router, no migration. Searching and reading stay as they are |

## Pull requests

1. **Several servers**, useful without the page.
2. **The page.**
3. **OAuth**, after its own spec.

Each has a self review, an Astra review and a fresh-agent trial.

## Risks

- A client that never reads the tool list again may remove the unknown field `server` from calls. The error then says to reconnect the MCP server in the client.
- If 0.8.0 is released before part 1, its settings file and saved logins need a migration.
