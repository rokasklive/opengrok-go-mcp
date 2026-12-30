# Say what hit counts count

**Created** 2026-12-30

**Issue** [GitHub #94](https://github.com/rokasklive/opengrok-go-mcp/issues/94)

## User scenarios and testing

### P1 Count uses correctly

A search returns 8 lines with `total_hits` 5. The agent sees `total_hits_unit: "files"` and
answers "8 lines in 5 files" instead of "used 5 times".

### P2 Plan a walk

A search with more pages has `total_pages: 2` and `total_pages_is_minimum: true`, so the
agent follows `next_cursor` instead of stopping after page 2.

## Constitution alignment

- **MCP contract**: adds `total_hits_unit` and `total_pages_is_minimum`. Nothing is renamed
  or removed.
- **OpenGrok semantics**: OpenGrok has no count of matching lines, so none is given.
- **Resource bounds**: at most 60 bytes per response.

## Functional requirements

- **FR-001** Every search result on all surfaces has `total_hits_unit: "files"`.
- **FR-002** `total_pages_is_minimum` is `true` on every page of a line search that has more
  than one, and left out if the search fits on one.
- **FR-003** Lists whose results are what `total_hits` counts have neither field.
- **FR-004** Warnings with this number call it files.
