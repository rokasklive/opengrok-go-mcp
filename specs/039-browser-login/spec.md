# Log in with the browser

**Created** 2026-12-31

**Issue** [GitHub #98](https://github.com/rokasklive/opengrok-go-mcp/issues/98), the login part. Several OpenGrok servers are not included.

## User scenarios and testing

### P1 Log in without editing a configuration file

OpenGrok requires a login and none is set. A tool call gives a link to a page on the user's computer. The user logs in there and the call continues, or works when it is repeated. No restart is needed.

### P2 Stay logged in

The user ticks a box, and the login is kept in the credential store of the system for that OpenGrok address. `opengrok-go-mcp login` does the same from a terminal, and `--remove` deletes it.

### P3 Use the page with HTTP mode

The page says that everyone who can reach the MCP server uses the login. If the server listens for other computers, the page is off until a variable turns it on.

## Constitution alignment

- **Principle IV is amended**: a login can also come from the login page and the credential store.
- **MCP contract**: `AUTH_REQUIRED` and `AUTH_REJECTED` have `details.login_url` if there is a page. Clients with URL elicitation get the link as a request. New variable `OPENGROK_MCP_LOGIN_PAGE_URL`. New command `login`.
- **Resource bounds**: one link at a time. It ends after a login, 15 minutes without a tool call, or 5 failed logins. A call waits at most 30 seconds for the user, or 5 over HTTP.
- **Surfaces**: the same on all three.

## Functional requirements

- **FR-001** The password never reaches the MCP client, a log, a URL, a flag or a file. The page never shows a saved login.
- **FR-002** Without `OPENGROK_MCP_LOGIN_PAGE_URL` the page has a listener of its own on `127.0.0.1`, so a proxy in front of the MCP endpoint does not publish it. It refuses other `Host` names.
- **FR-003** A link has a random code. A form sent by another website is refused.
- **FR-004** The page shows every OpenGrok address that gets the login, and warns if the login is shared, if OpenGrok or the page is not encrypted, and if the certificate is not checked.
- **FR-005** A login is tried once with OpenGrok before it is used. A failed one changes nothing.
- **FR-006** A saved login belongs to one pair of API and web address. Logins for HTTP mode are saved apart, so a personal login is never shared without the warning.
- **FR-007** `OPENGROK_MCP_API_TOKEN` takes precedence and turns the page off.
- **FR-008** Without a credential store the login works until the server stops. It is never written to a file.
- **FR-009** If OpenGrok later rejects the login, no more requests are sent with it, and the page is offered again.
- **FR-010** If HTTP mode has no page, the error names the `login` command and the variable.

## Edge cases

- Containers and remote computers, where the browser cannot open the link: the error also names the variable.
- Tool calls that run while the login changes: a late rejection of the old login does not stop the new one.
- A form sent twice: the second page says that the user may already be logged in.

## Success criteria

- **SC-001** With a client that supports links, a tool call returns results after the login, without a second call.
- **SC-002** After a restart a remembered login works without a page.
