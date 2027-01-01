# An enabled alternative for an operation that is off

**Created** 2027-01-01

**Origin** [GitHub #179](https://github.com/rokasklive/opengrok-go-mcp/issues/179).

## User scenarios and testing

### P1 Learn what to use instead

An agent that calls an operation the server has off, such as `opengrok_projects` with `operation=files` on a server without directory lists, is told which enabled operation does the same: `opengrok_search` with `mode=path` on the compact surface, and `search.code` with `mode=path` on the gateway.

### P2 Do not name an operation the server does not have

If that alternative is off too, the error names none.

## Constitution alignment

- **MCP contract**: only the suggestion or message of `UNKNOWN_OPERATION` changes. No field, warning, error code or resource changes.
- **Resource bounds**: one short sentence in an error the call already returns; no lookup and no request.
- **Surfaces**: compact and gateway, where an operation can be off. The full surface has one tool per operation and does not list the ones that are off.

## Functional requirements

- **FR-001** An operation that the tool knows but this server has off names an enabled operation that does the same, when one exists.
- **FR-002** The alternative is named only if it is enabled on the server that answered.
- **FR-003** `opengrok_projects` `files` names a path search: `opengrok_search` with `operation=code` on the compact surface, and `search.code` on the gateway.
- **FR-004** An operation the tool does not know, and an operation with no enabled alternative, name none.

## Edge cases

- A gateway operation that is off keeps its gateway name (`files.list`), and so does the alternative (`search.code`).
- An unknown operation name names no alternative, even when the server has one that does something similar.
