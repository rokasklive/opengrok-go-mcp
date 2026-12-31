# Directory reads, total results and missing operations

**Created** 2026-12-31

**Issues** [GitHub #162](https://github.com/rokasklive/opengrok-go-mcp/issues/162), [GitHub #163](https://github.com/rokasklive/opengrok-go-mcp/issues/163), [GitHub #164](https://github.com/rokasklive/opengrok-go-mcp/issues/164)

## User scenarios and testing

### P1 Know which operations are missing

`opengrok://capabilities` names the operations that a missing capability turns off, in the words of the current tool surface.

### P2 Count results

An agent reports the number of symbols, not of files.

### P3 Correct a path

An agent that reads a directory as a file learns that it can be one, and how to find its files.

## Constitution alignment

- **MCP contract**: adds `total_results`, and `operations` in `gated`. The message of `FILE_NOT_FOUND` changes, its code does not.
- **Resource bounds**: an error for a path looks up the newest commit of the project, for at most 2 seconds and once a minute.
  The response grows by at most one number.
- **Surfaces**: the same on all three.

## Functional requirements

- **FR-001** `operations` follows from the code that registers the operations, so that it cannot differ from it.
- **FR-002** `ProjectList` and `ServerSideSort` have no `operations`, because these still work in part.
- **FR-003** `total_results` is only there if the first page has all results. It equals `results_on_page`.
  It is left out if a warning says that results can be missing or stand for several matches, and with `max_hits_per_file`.
  A known total of 0 is there.
- **FR-004** The error does not claim that the path is a directory, because OpenGrok gives the same answer for a file that does not exist.
  An outline of a directory is empty, and its warning says the same.
- **FR-005** The advice for a path only names a search or file list that works.
- **FR-006** `tools` has an entry for each memory tool, because each is a tool of its own.
- **FR-007** The error names the path, the project and the date of its newest commit, and only a failed raw read names the request.
- **FR-008** An operation that exists but is off is not called invalid.
