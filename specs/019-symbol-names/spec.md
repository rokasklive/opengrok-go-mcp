# Name listed symbols and give them the right kind

**Created** 2026-12-30

**Issue** [GitHub #64](https://github.com/rokasklive/opengrok-go-mcp/issues/64)

## User scenarios and testing

### P1 List the functions of a file

An agent lists a file with `kind=func`. It gets every function with its name. Before,
functions with parameters were listed as `argument`, so the filter missed them.

### P2 Broad sweep without snippets

An agent lists a directory with `include_snippets=false`. Every symbol still has a name.

## Constitution alignment

- **MCP contract**: `name` is added to symbols, and `SYMBOL_NAMES_UNAVAILABLE` to the
  warnings. A line that defines several symbols now gives one item for each.
- **Bounded cost**: one `/file/defs` request per file on the page, limited in number, time
  and concurrency. A search for one plain name needs none.

## Functional requirements

- **FR-001** Take the name and kind of listed symbols from `/file/defs`.
- **FR-002** Read at most 100 files for at most 5 seconds per page, with
  `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY` requests at a time.
- **FR-003** If definitions are unknown, keep the search hit without a name and warn.
- **FR-004** Leave out arguments on a line that defines something else, unless
  `kind=argument`.
- **FR-005** Compare kinds without OpenGrok's scope, and treat `func` and `function` alike.

## Success criteria

- `kind=func` on `src/query.go` of the sample returns its four functions with names.
- Checked on a real OpenGrok 1.14.21, with Go and Java.
