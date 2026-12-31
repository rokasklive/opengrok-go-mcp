# Line numbers, line ranges, symbol path filters and commit links

**Created** 2026-12-31

**Issues** [GitHub #86](https://github.com/rokasklive/opengrok-go-mcp/issues/86),
[GitHub #95](https://github.com/rokasklive/opengrok-go-mcp/issues/95),
[GitHub #136](https://github.com/rokasklive/opengrok-go-mcp/issues/136),
[GitHub #137](https://github.com/rokasklive/opengrok-go-mcp/issues/137),
[GitHub #138](https://github.com/rokasklive/opengrok-go-mcp/issues/138),
[GitHub #139](https://github.com/rokasklive/opengrok-go-mcp/issues/139),
[GitHub #140](https://github.com/rokasklive/opengrok-go-mcp/issues/140),
[GitHub #141](https://github.com/rokasklive/opengrok-go-mcp/issues/141),
[GitHub #142](https://github.com/rokasklive/opengrok-go-mcp/issues/142)

## User scenarios and testing

### P1 Cite a line without counting

The agent reads a file, a part of it, or the lines around matches, and sees the number of every line.

### P2 Find uses outside tests

The agent leaves out paths in every symbol operation, as in a text search.

### P3 Link to a commit

The history of a file has a link to what each commit changed in it.

### P4 Guess a field name wrong only once

The error for `limit`, `path` or `offset` starts with the field to use.

## Constitution alignment

- **MCP contract**: adds `start_line`, `end_line`, `line_numbers`, `path_prefix` and `path_exclude` in symbol
  operations, `same_content_as_line`, `url` of a commit and `INVALID_LINE_RANGE`. **Breaking**: `content` has
  line numbers, overlapping windows come once, fields that say nothing are left out, and the
  gateway rejects unknown fields.
- **Resource bounds**: a range is read in pages of 500 lines. The history of a path makes one more
  request, for the content of the file, which is cached. Joined windows never have more lines than the windows had.
- **Surfaces**: the same on all three.

## Functional requirements

- **FR-001** Every line of source in a response starts with its number in the file and `|`. Removing that
  restores the text exactly.
- **FR-002** `start_line` and `end_line` return exactly these lines. The cursor of a long range keeps its end.
- **FR-003** A range that cannot be read fails with `INVALID_LINE_RANGE`, and never returns other lines.
- **FR-004** No line of a file is in one search-and-read response twice. Matches keep their own result,
  line and citation.
- **FR-005** `path_prefix` and `path_exclude` mean the same in symbol operations as in searches, and are part of
  the cursor.
- **FR-006** `query` in a response never has the path filters. Cursors still do.
- **FR-007** Links to commits are only returned for files, because OpenGrok has no page for a whole commit.
- **FR-008** Names from other tools are not accepted as aliases, because that would add to the contract. The
  error starts with the right name.
- **FR-009** The compact tool definitions stay within 21,500 bytes.
