# Compact search page size suggestion

**Created** 2026-12-16

**Issue** [GitHub #52](https://github.com/rokasklive/opengrok-go-mcp/issues/52)

## User scenarios and testing

### P1 Recover from using max_results for code search

An agent sends `max_results` to `opengrok_search` with `operation=code`.
The validation error tells the agent to retry with `page_size` and explains
that `max_results` belongs to `operation=read`.

Test through an MCP client with a fake backend and both operations enabled.
Send the invalid call, then verify that code accepts `page_size` and read accepts
`max_results`. An unrelated unknown field still gets the generic suggestion.

## Constitution alignment

- **MCP contract** adds targeted guidance to the compact validation error.
- **Documentation** describes the error and the supported parameters in the
  README, tool contracts, and limitations.
- **OpenGrok semantics and resource bounds** use the existing search and read
  limits. Invalid calls are rejected before reaching OpenGrok.

## Functional requirements

- **FR-001** Reject `max_results` for compact code search with `UNKNOWN_FIELD`.
- **FR-002** Include the targeted suggestion in structured content and text.
- **FR-003** Accept `page_size` for code search and `max_results` for search and
  read when the corresponding operation is enabled.

## Success criteria

- The MCP regression test observes the error code and guidance, then confirms
  that both valid calls succeed.
