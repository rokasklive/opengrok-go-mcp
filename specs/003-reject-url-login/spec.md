# Refuse a login in the OpenGrok URL

**Created** 2026-12-24

## User scenarios and testing

### P1 Learn the right place for a login

A user sets `OPENGROK_MCP_BASE_URL` to `https://user:password@host/source/api/v1`.
Go sends that login, so searches work. The URL is also the base of every
citation, so the password reaches the agent, and it is written to the startup
log and to usage output.

The server now refuses the setting. The error names the variable and says to put
the login in `OPENGROK_MCP_API_TOKEN`, without repeating the URL. An HTTP server
exits with it. Over stdio every tool returns it, like other invalid settings.

Test through config validation and flag registration, for both URL settings and
for logins that do not parse as URL user info.

## Constitution alignment

- **Secure local operation** keeps secrets out of logs, usage output and tool
  results.
- **Compatibility** breaks setups that put a login in the URL. The same login
  works through `OPENGROK_MCP_API_TOKEN`.
- **Documentation** updates the README, configuration reference and changelog.

## Functional requirements

- **FR-001** Refuse `@` in `OPENGROK_MCP_BASE_URL` and
  `OPENGROK_MCP_WEB_BASE_URL`, and in the matching flags. A password with a
  reserved character can make URL parsing fail or hide the login in the path, so
  the check does not depend on parsing.
- **FR-002** Usage output does not print the addresses that are set, because a
  mistyped login does not always contain `@`. A flag with a clean address still replaces it.
- **FR-003** Never include the URL or the login in the error.
- **FR-004** The same applies to addresses in the settings file. The error then
  says how to correct the file.
- **FR-005** The error says that the login is sent to both addresses, and how to
  write an `@` that belongs to a path.

## Success criteria

- Regression tests cover both settings and every login form listed in FR-001.
- A server started with a login in the URL never contacts OpenGrok, and neither its
  output nor its log contains the password.
