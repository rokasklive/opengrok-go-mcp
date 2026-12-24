# Locate phrase hits without a line number

**Created** 2026-12-24

**Issue** [GitHub #58](https://github.com/rokasklive/opengrok-go-mcp/issues/58)

## User scenarios and testing

### P1 Search for a line of code

An agent searches for `if err != nil {`. OpenGrok finds the files but returns no
line number and `...` as the text. The agent still gets the line, its source
text and a citation that links to it.

Test with OpenGrok's real response shape for such a phrase, served over HTTP.

### P1 Read the matches

The same query with `operation=read` returns source content for every file on
the page, with one fetch per file.

### P2 See what is missing

When a position cannot be found, the agent is told that the file matches and the
position is unknown. It does not get a citation to line 0.

Test with more files than the limit, a file that changed and a failed read.

## Constitution alignment

- **MCP contract** adds two warning codes. Result fields are unchanged.
- **Documentation** covers the codes in the tool contracts, the behavior in the
  limitations, and the wider meaning of `OPENGROK_MCP_MAX_EXPANDED_FILES`.
- **OpenGrok semantics and resource bounds** follow the index: case and
  whitespace are ignored. Extra reads stay within the existing file and
  concurrency limits, which context expansion shares.

## Functional requirements

- **FR-001** Locate hits without a line by searching the file for the quoted
  phrases of the query.
- **FR-002** Read at most `MaxExpandedFiles` files per search for locating and
  expansion together, shared in page order. Search-and-read covers its whole
  page.
- **FR-003** Emit `FIRST_MATCH_ONLY` when a located file has more matches.
- **FR-004** Emit `LINE_NUMBER_UNKNOWN` for hits that still have no line, and
  leave `:0` out of citation titles.
- **FR-005** Leave path and history hits alone; they describe files.
- **FR-006** Leave out phrases aimed at another field, alone (`path:"x"`) or in a
  group (`path:("x" OR "y")`).
- **FR-007** Wait at most 3 seconds for files in a search, and return the hits
  without a line when time runs out.
- **FR-008** Emit `FILE_READ_FAILED` when a file cannot be read.
- **FR-009** A login rejected while locating stops further locating reads, not
  the other tools.

## Success criteria

- `if err != nil {` returns real lines within the file limit and a warning for
  the rest.
- `operation=read` returns content for every located hit.
