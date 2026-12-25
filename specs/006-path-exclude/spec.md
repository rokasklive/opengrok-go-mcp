# Leave paths out of a search

**Created** 2026-12-25

**Issue** [GitHub #60](https://github.com/rokasklive/opengrok-go-mcp/issues/60)

## User scenarios and testing

### P1 Leave out tests

An agent passes `path_exclude: "test"`, `_test.go` or `*_test.go`. No result comes
from a test file.

### P1 Leave out a directory

An agent passes `internal/mcpserver` or `vendor/`. The search succeeds without
results from that directory.

### P2 Use any search mode

The same value works in full-text, path, definition, reference and history mode,
together with `path_prefix`.

## Constitution alignment

- **MCP contract** keeps the field, changes which paths it matches and adds one
  warning code.
- **Documentation** covers the value forms in the tool contracts and matching by
  name in the limitations.
- **OpenGrok semantics** decide the forms: paths are split at slashes and dots, a
  phrase cannot hold wildcards, and only full text accepts field names in the query.

## Functional requirements

- **FR-001** Match a plain word anywhere within a file or directory name.
- **FR-002** Match a value with a slash or dot as whole names in order. Treat a
  leading dot as a hidden name or a file extension. An extension does not match a
  directory with the same name, and a directory does not match `name.go`.
- **FR-003** Support `*` and `?` within a name. When a pattern spans several names,
  require each of them, and keep names without a wildcard next to each other. Expand
  lists such as `{a,b}` to at most 50 values.
- **FR-004** Accept a `/regex/` for one name. Escape all other Lucene syntax.
- **FR-005** Send exclusions in the query in full-text and path mode, and in
  OpenGrok's path field in the other modes. A regex path keeps working.
- **FR-006** Emit `PATH_EXCLUDE_MATCHES_PROJECT` when a value matches the name of a
  searched project, or when the name satisfies all wildcards of a value, because
  OpenGrok paths start with it. Name up to five such projects and count the rest,
  also when all known projects are searched.
- **FR-007** When OpenGrok rejects a leading wildcard, repeat the search once with a
  regex, and send later searches that way directly.
- **FR-008** Reject a value that starts with `!`, and too many values from lists,
  with `INVALID_PATH_EXCLUDE`, instead of ignoring them.

## Success criteria

- No value except an invalid regex causes `QUERY_PARSER_FAILED`, also on servers
  that reject a leading wildcard.
- Search and search-and-read leave out the same paths, on every page.
