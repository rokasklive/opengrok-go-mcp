# Sort the whole result set

**Created** 2026-12-25

**Issue** [GitHub #62](https://github.com/rokasklive/opengrok-go-mcp/issues/62)

## User scenarios and testing

### P1 Find the latest changes

An agent searches with `sort=date`. The first page holds the most recently modified
files of all matches, and `next_cursor` continues in that order.

### P2 Use an old server

OpenGrok before 1.14.5 ignores the sort parameter. The agent is told that the results
are not sorted, instead of trusting a wrong order.

## Constitution alignment

- **MCP contract** keeps the `sort` values. `SORT_UNSUPPORTED` now depends on the
  server, and cursors carry the order.
- **Documentation** covers the warning and cursor in the tool contracts and the
  version differences in the limitations.
- **Resource bounds**: startup sends two or three small searches instead of one.
  Searches send no extra requests.

## Functional requirements

- **FR-001** Send `lastmodtime` for `date` and `fullpath` for `path`.
- **FR-002** Enable sorting only if it changes the order of a test search at startup,
  because old servers ignore the parameter without an error.
- **FR-003** Without it, emit `SORT_UNSUPPORTED` for `date`, and for `path` when there
  is more than one page.
- **FR-004** Sort by project and path before cutting a file window into pages.
- **FR-005** Reject a cursor from another sort order with `INVALID_CURSOR`.

## Success criteria

- On a live server, walking all pages gives the same file order as one large page.
