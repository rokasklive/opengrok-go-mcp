# Several OpenGrok servers

**Created** 2027-01-01

**Issue** [GitHub #98](https://github.com/rokasklive/opengrok-go-mcp/issues/98), the part about several servers. The browser login is spec 039.

**Status** Several servers and the page are built (tasks 1 and 2). OAuth is not.

## User scenarios and testing

### P1 Search two OpenGrok servers from one MCP server

A user has saved `work` and `oss`. They say "look in work". The agent passes `server: "work"`. Results, links, cursors and resources belong to that server, also if both have a project with the same name.

### P2 Manage the servers on a local page

`opengrok-go-mcp servers` opens a page on this computer. It lists the saved servers and can add, test, rename, edit, log in, log out and remove them. A change counts from the next tool call, without a restart.

### P3 A different kind of login for each server

One server has a user name and password, another an API token, a third signs in through an OAuth provider in the browser and stays signed in.

### P4 Start from nothing

No address is configured. The first tool call offers a link to add a server, and works once that is done.

## Functional requirements

### Choosing a server

- **FR-001** Each saved server has an alias: 1 to 32 characters of `a-z`, `0-9` and `-`, not `-` first, unique. At most 10 servers.
- **FR-002** With several servers, every OpenGrok operation needs the field `server`. It is plain text; its description and the server instructions list the aliases. The user knows what an alias stands for. The agent uses the one the user names, and asks if it is unclear. The memory tools have no `server`.
- **FR-003** There is no default server. A call without `server` returns `SERVER_REQUIRED`, one with another alias `UNKNOWN_SERVER`. Both list the aliases. An answer from the wrong server looks right, so a guess is worse than a question.
- **FR-004** With one server, or an address in a variable or flag, tools, schemas and results are the same as now, byte for byte, except for the content of cursors, which clients cannot read. If a call still names a `server`, it must be the right one. A process that has had several servers keeps asking for `server` until it ends, also if only one is left. Otherwise a client with an old tool list could reach the wrong server without noticing.
- **FR-005** One call searches one server. The agent makes two calls for two servers.
- **FR-006** With several servers, a response has `server` once, at the top.

### Keeping servers apart

- **FR-007** Each server has its own HTTP client, TLS settings, login, stop after a rejected login, cache, project list, checks and index times.
- **FR-008** A server is checked when a call first uses it. If it cannot be reached or refuses the login, only calls to it fail.
- **FR-009** With several servers all tools stay listed. If a server lacks a function, the call returns `TOOL_UNAVAILABLE` with the alias. For an operation of the compact and gateway tools it stays `UNKNOWN_OPERATION`, as with one server.
- **FR-010** A cursor belongs to one server entry and its address. For another entry, after a new address, or if it is from before there were several servers, it returns `INVALID_CURSOR` with the advice to start again.
- **FR-011** With several servers, all resources are below `opengrok://server/{server}/`: capabilities, projects, project and files. The current forms then return an error that names the new form. After a rename the old alias is unknown.

### Settings

- **FR-012** Servers are in the `servers` list of `~/.config/opengrok-go-mcp/config.json`, as now, each with a random `id` that never changes. No login is ever in it.
- **FR-013** `OPENGROK_MCP_BASE_URL` or `--base-url` means one server, and the file is not read, as now.
- **FR-014** Variables and flags that belong to one address (login, web address, projects, default project, probe file, TLS) count only together with an address in a variable or flag. They never apply to a saved server, also if only one is saved. If one is set, the log says so, and for a login the error for a missing login too. A login in a variable therefore cannot reach a server it was not meant for. This changes the unreleased `setup`, which accepts such a login today.
- **FR-015** `setup <address> --name work` adds or replaces one server. Without `--name` it does what it does now, and asks for a name if several are saved.
- **FR-016** A running MCP server uses a changed file with the next call. Servers that did not change keep their state. A missing file means no servers. An invalid file makes calls fail with the reason, instead of using old settings.

### Logins

- **FR-017** A login belongs to one entry and its exact address. A rename keeps it. A new address needs a new login, also if the old address comes back later. The exception is a file edited by hand: if the entry still names the login, it counts again for its own address, never for another one. So does a new OAuth provider or client ID. Two entries can have the same address and different logins.
- **FR-018** Logging out, a new login and removing a server count in all running MCP servers with their next call. Removing a server deletes its login; if that fails, the page says so and offers to try again.
- **FR-019** OAuth uses the authorization code flow with PKCE, in the browser of the user. It needs the address of the provider and a client ID. OpenGrok has no login of its own, so the proxy in front of it must accept the token as `Authorization: Bearer`. Each server needs its own client ID; two servers with the same provider and client ID are refused. The details get their own spec before that part is built.
- **FR-020** For OAuth only the refresh token is saved, in the credential store. Without one, the login lasts until the MCP server ends or the token expires. Then the login is offered again.

- **FR-024** A login is only sent to addresses below the API or web address of its server, including after a redirect. The same address on `https` instead of `http` is allowed. Today Go also sends it to subdomains and other ports of the same host.

### The page

- **FR-021** The rules of spec 039 apply: loopback only, a random code in the link, `Host` and `Origin` checked, no saved login shown, a limit for failed logins.
- **FR-022** Only the command `opengrok-go-mcp servers` opens the page that manages servers. A link in a tool result allows one thing: a login for one entry at its current address, or adding the first server while none is saved. An agent sees that link, so it must not be able to change or remove servers.
- **FR-023** A server is tested before it is saved, with the login typed on the page if it needs one. The page shows its address, whether it works, and the kind of login, never the login.

## Not included

- One search over all servers.
- Several servers from environment variables. For containers: one MCP server for each OpenGrok, as now.
- A page over HTTP that manages servers. HTTP mode reads the same file, and its logins stay apart from personal ones.
- Settings and logins saved by builds between 0.7.1 and this change. No release has them; `setup` is run again.
- Proxies that only accept a browser cookie after single sign-on.

## Success criteria

- **SC-001** From no configuration to a working search on a server with a login, without editing a file or restarting.
- **SC-002** Two servers with different logins and a project of the same name never mix results, links, cursors or cache.
- **SC-003** Each fake server only ever receives its own login, including after renames, edits, redirects and a rejected login.
- **SC-004** With one server the token report does not change. With two, the compact tool definitions are at most 22,500 bytes, also with the longest names.
- **SC-005** A fresh agent with two aliases picks the one the user names, and asks if none is named.
