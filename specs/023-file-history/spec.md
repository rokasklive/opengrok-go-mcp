# File history

**Created** 2026-12-30

**Issue** [GitHub #72](https://github.com/rokasklive/opengrok-go-mcp/issues/72)

## User scenarios and testing

### P1 Learn what changed in a file

An agent asks for the history of a file. It gets the latest 10 commits with revision, date,
author and message, and a cursor for older ones.

## Constitution alignment

- **MCP contract**: a new operation on the full, compact and gateway surfaces, and the
  warnings `NO_HISTORY` and `COMMIT_MESSAGES_SHORTENED`.
- **Bounded cost**: one request per page of 10 commits, at most 100. OpenGrok's own default
  is 1,000. Messages are cut at 500 characters.
- **Privacy**: email addresses are removed from authors, and from trailers such as
  `Co-Authored-By` in messages.

## Functional requirements

- **FR-001** Return the commits of a file, a directory or, without a path, the project, newest
  first.
- **FR-002** Page with a cursor that is tied to the path.
- **FR-003** Say when there is no history, instead of returning an empty list only.
- **FR-004** Check `/history` at startup and hide the operation if it fails.

## Success criteria

- Checked on a real OpenGrok 1.14.21 with a file, a directory and a project without
  version control.
