# Project errors that lead to a working call

**Issue** [GitHub #84](https://github.com/rokasklive/opengrok-go-mcp/issues/84)

## Problem

Without a project, the error named `list_projects`, which only the full surface has. For an
unknown project, the error suggested the default project `""` when none was set.

## Requirements

- **FR-001** `PROJECT_REQUIRED` and `UNKNOWN_PROJECT` list up to 50 known projects.
- **FR-002** If there are more, or none are known, they say how to list projects on the active
  surface. They name no tool if projects cannot be listed.
- **FR-003** The default project is mentioned only if it is set.
- **FR-004** The error codes do not change.
