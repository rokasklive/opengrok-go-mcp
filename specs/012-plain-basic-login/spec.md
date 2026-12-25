# Accept a plain login for Basic auth

**Created** 2026-12-25

**Issue** [GitHub #77](https://github.com/rokasklive/opengrok-go-mcp/issues/77)

## User scenarios and testing

### P1 Log in without encoding anything

A user sets `OPENGROK_MCP_API_TOKEN` to `Basic jane:s3cret`, and searches work. Before,
the value was accepted but sent as is, OpenGrok rejected it, and every tool failed until a
restart.

## Constitution alignment

- **MCP contract** adds a form to an existing variable. The suggestions of `AUTH_REQUIRED`
  and `AUTH_REJECTED` show it.
- **Documentation** shows the plain form, and when the encoded one is still needed.
- **Security**: neither form appears in logs or errors.

## Functional requirements

- **FR-001** Encode the value after `Basic` if it contains a colon. Base64 never does, so
  an encoded login is recognized and sent unchanged.
- **FR-002** Leave `Bearer` tokens alone.

## Success criteria

- Both forms log in to a server that checks the login, also with colons, spaces and
  non-ASCII characters in it.
