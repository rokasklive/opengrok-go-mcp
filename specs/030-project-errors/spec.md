# Project errors that lead to a working call

**Issue** [GitHub #84](https://github.com/rokasklive/opengrok-go-mcp/issues/84)

## Problem

Without a project, the error named `list_projects`, which only the full surface has. For an
unknown project, the error suggested the default project `""` when none was set.

## Requirements

- **FR-001** `PROJECT_REQUIRED` and `UNKNOWN_PROJECT` list up to 50 known projects.
- **FR-002** If there are more, they say how to list projects on the active surface, with a
  call that works as written. If none are known, listing returns nothing, so they say to ask
  the user.
- **FR-003** The default project is mentioned only if it is set, with both fields to omit.
- **FR-004** `PROJECT_REQUIRED` also names `projects`, because cross-project references do not
  accept `project`.
- **FR-005** The error codes do not change.
