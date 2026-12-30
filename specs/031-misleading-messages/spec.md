# Fix three results that mislead

**Created** 2026-12-31

**Issues** [GitHub #126](https://github.com/rokasklive/opengrok-go-mcp/issues/126),
[GitHub #127](https://github.com/rokasklive/opengrok-go-mcp/issues/127),
[GitHub #128](https://github.com/rokasklive/opengrok-go-mcp/issues/128)

## User scenarios and testing

### P1 Do not take files for references

A symbol has 46 references in 8 files. The result of `find` says that `total_references: 8`
counts files.

### P2 Do not conclude that code does not exist

`/type.*interface/` finds nothing, because OpenGrok matches a regex against single words. The
empty result says so and names a query that works, with the first line that matches in most files.

### P3 Do not undo what was asked for

An agent sets `expand_context: true` and gets the context without advice to turn it off.

## Constitution alignment

- **MCP contract**: adds `total_references_unit`. Proximity hits get a line number and
  snippet. No field, code or value is removed.
- **Resource bounds**: a proximity search with two words reads files to find the lines, within
  the existing limits for phrases (5 files per page by default, 3 seconds).

## Functional requirements

- **FR-001** `find` returns `total_references_unit: "files"` on all surfaces.
- **FR-002** `NO_RESULTS` for a query with a regex says that a regex must match one whole word,
  and how to match a part of one. Text searches, but not symbol searches or `defs:` and
  `refs:`, also suggest a proximity query. Not for paths, quoted text or `path:` values.
- **FR-003** `EXPANSION_BUDGET_HIGH` only for context that the server added by itself, from 4 KB,
  and it says what it counts. The economy profile adds none, so it is never suggested there.
- **FR-004** A query with two words near each other, in the order of the query, is located like a
  phrase. For more words, no files are read and no positions are promised.
