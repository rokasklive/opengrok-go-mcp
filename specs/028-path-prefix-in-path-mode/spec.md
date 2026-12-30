# Apply path_prefix to searches for file paths

## Problem

With `mode=path`, `path_prefix` was dropped without a warning, because the query already
fills OpenGrok's path field. A search for `*_test` with `path_prefix: internal/` also
returned files outside `internal/`.

## Scenario

A search for `cursor_test.go` with `mode=path` and `path_prefix: docs/` finds nothing, and
the warning says that `path_prefix` also limited the search. With `path_prefix: internal/`
it finds the file.

## Requirements

- **FR-001** In `path` mode the query and `path_prefix` must both match.
- **FR-002** This also holds with `path_exclude`, with `OR` in the query, and if the query or
  `path_prefix` is a regex.
- **FR-003** Searches without `path_prefix` and in other modes send the same request as before.
