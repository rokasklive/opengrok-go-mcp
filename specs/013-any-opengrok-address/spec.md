# Accept any OpenGrok address as the base URL

**Created** 2026-12-26

**Issue** [GitHub #78](https://github.com/rokasklive/opengrok-go-mcp/issues/78)

## User scenarios and testing

### P1 Paste the address from the browser

A user sets `OPENGROK_MCP_BASE_URL` to `https://host/source/`, and searches work. Before,
the address was refused unless it ended in `/api/v1`.

### P2 See which address was tried

The address is wrong. The error names the full API address, so the user can see what the
server made of the setting.

## Constitution alignment

- **MCP contract** accepts more values for an existing variable. Error codes stay the same.
- **Documentation** describes the start page address, and when the full API address is needed.
- **Security**: an address in a message has no login or query.

## Functional requirements

- **FR-001** Without `OPENGROK_MCP_WEB_BASE_URL`, drop a query or fragment and a final
  slash, add `/api/v1` if it is missing, and use the rest as the web address.
- **FR-002** With `OPENGROK_MCP_WEB_BASE_URL`, use both addresses as given.
- **FR-003** `OPENGROK_UNREACHABLE`, `OPENGROK_API_NOT_FOUND` and `AUTH_REQUIRED` name the
  API address that was tried.

## Success criteria

- `https://host/source`, `https://host/source/` and `https://host/source/api/v1` give the
  same configuration.
