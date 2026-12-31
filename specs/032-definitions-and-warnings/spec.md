# Return only definitions, and fix three smaller contract problems

**Created** 2026-12-31

**Issues** [GitHub #118](https://github.com/rokasklive/opengrok-go-mcp/issues/118),
[GitHub #123](https://github.com/rokasklive/opengrok-go-mcp/issues/123),
[GitHub #124](https://github.com/rokasklive/opengrok-go-mcp/issues/124),
[GitHub #130](https://github.com/rokasklive/opengrok-go-mcp/issues/130),
[GitHub #131](https://github.com/rokasklive/opengrok-go-mcp/issues/131)

## User scenarios and testing

### P1 Cite a real definition

A definition search for `Error` returns the struct and the methods, and not the fields of the
struct or parameters of that type. No snippet has text that is not in the source.

### P2 Know what `defs:` returns

A code search with `defs:New` says that calls and comments are included, and how to get only
definitions.

### P3 Do not follow advice that cannot help

A search with only `date:` does not send the agent to look for a line. A long symbol list suggests
a larger page, not a filter that saves no calls.

## Constitution alignment

- **MCP contract**: adds the warnings `PARAMETERS_OMITTED` and `INLINE_FIELDS_PICK_FILES`.
  `snippet` can be missing (`null` in `list_symbols`) when OpenGrok sent no source text. **Breaking**: the gateway loses its
  memory operations, which the documentation never offered.
- **Resource bounds**: one `/file/defs` request per file that has a line tagged `argument`, for at
  most 100 files and 5 seconds per page, cached, in definition and reference searches. Other searches only make them for lines without
  source text.

## Functional requirements

- **FR-001** Definition searches on all surfaces, `mode=definition` and symbol lists leave out
  lines where the symbol is only an argument, and return the real kind of the others.
  Reference searches return the same kinds and leave out fields on lines without the name.
- **FR-002** Lines that cannot be checked are returned with `SYMBOL_NAMES_UNAVAILABLE`. `find`
  leaves them out, as before.
- **FR-003** The start of the next page does not depend on which files could be read.
- **FR-004** `max_hits_per_file` counts only lines that are returned. The cursor carries the count of
  the current file. An older cursor that lacks it is rejected.
- **FR-005** `INLINE_FIELDS_PICK_FILES` for `defs:` and `refs:` in `full_text` mode, unless they are
  negated or nothing matched.
- **FR-006** `LINE_NUMBER_UNKNOWN` for a query with only filters says that there is no line.
- **FR-007** `LARGE_SYMBOL_LIST` only on the first page, with the number of calls at the current and
  the largest `page_size`, and without `kind`.
- **FR-008** The gateway has no memory operations.
