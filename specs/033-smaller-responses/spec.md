# One result per commit, and smaller definitions and results

**Created** 2026-12-31

**Issues** [GitHub #75](https://github.com/rokasklive/opengrok-go-mcp/issues/75),
[GitHub #87](https://github.com/rokasklive/opengrok-go-mcp/issues/87),
[GitHub #117](https://github.com/rokasklive/opengrok-go-mcp/issues/117),
[GitHub #133](https://github.com/rokasklive/opengrok-go-mcp/issues/133),
[GitHub #134](https://github.com/rokasklive/opengrok-go-mcp/issues/134)

## User scenarios and testing

### P1 Find a commit

A commit search returns each commit once per page, with the files it changed, without the email
addresses of its authors.

### P2 Pay less for each call

The compact tool definitions and a search with 20 hits take about half the bytes. Every hit still
has a URL to cite, and a search across projects still shows the project of each hit.

### P3 Ask for the largest page at once

The agent sees the default and maximum `page_size` before the first call.

## Constitution alignment

- **MCP contract**: adds `other_files`, `COMMITS_SPAN_PAGES`, and `project` in `find`. **Breaking**: compact search results
  lose the fields that repeat the location, and commit searches return one result per commit.
  `response_mode=full` keeps all fields.
- **Resource bounds**: commits in search results are cut at 2000 characters with a warning. No new
  requests.
- **Surfaces**: `response_mode` and commit searches work the same on all three. The gateway sends no
  field descriptions.

## Functional requirements

- **FR-001** Hits without a line whose text is a commit are grouped by project and commit, in
  `mode=history` and with `hist:`. The first file is `file_path`, the others are `other_files`.
- **FR-002** Paging still follows files, so that every match is reachable. A commit can be on several pages, which
  `COMMITS_SPAN_PAGES` says.
- **FR-003** The addresses of authors are removed from commits only, never from source lines.
- **FR-004** `response_mode=compact` keeps the path, line, kind, snippet, source and `citation.url` of a hit.
  `project` is left out only if all hits have the project at the top level. Hits with uncertain
  attribution keep everything that says so.
- **FR-005** Compact schemas have types and descriptions only at the top level. The branches keep the
  accepted and required fields of each operation.
- **FR-006** The token benchmark fails if the compact tool definitions exceed 21,500 bytes.
- **FR-007** `page_size` states the default and maximum that the server uses.
- **FR-008** A `path_prefix` without Lucene syntax matches whole names only, so `cursor.go` leaves out
  `cursor_test.go`.
