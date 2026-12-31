# Files of commits, old copies and refused logins

**Created** 2026-12-31

**Issues** [GitHub #156](https://github.com/rokasklive/opengrok-go-mcp/issues/156), [GitHub #157](https://github.com/rokasklive/opengrok-go-mcp/issues/157), [GitHub #159](https://github.com/rokasklive/opengrok-go-mcp/issues/159), [GitHub #160](https://github.com/rokasklive/opengrok-go-mcp/issues/160)

## User scenarios and testing

### P1 See what changed recently

An agent asks for the history of a project and gets the files of each commit in the same response.

### P2 Know that a copy can be old

The project list says if the newest commit of a project is much older than the index.

### P3 Correct the login

`setup` and `opengrok://capabilities` say for what OpenGrok refused the login that is set.

## Constitution alignment

- **MCP contract**: adds `files`, `files_total`, the warnings `COMMIT_FILES_OMITTED` and `PROJECT_COPY_MAY_BE_OLD`, and the
  `reason_code`s `LOGIN_REFUSED` and `LOGIN_REQUIRED`. `list_projects` can have warnings.
- **Resource bounds**: at most 10 files per commit. No new requests, except one without files if the response with files is too large.
- **Surfaces**: the same on all three.

## Functional requirements

- **FR-001** `files` is relative to the project, sorted, and only has files in the requested directory: OpenGrok adds files of other commits there, all outside it. The history of a file does not have it.
- **FR-002** History works without `files` if the lists are too large, and a warning says so.
- **FR-003** The old copy warning needs more than 30 days between the newest commit and the index. It does not claim that commits are missing.
- **FR-004** `setup` still saves a connection that can search. It does not claim that the password is wrong.
  A rejected login for file reads or file lists does not stop search either.
- **FR-005** `LOGIN_REFUSED` needs a configured login and a 401 or 403, from the check or from an earlier one after which it was skipped. Without a login the code is `LOGIN_REQUIRED`, and the advice is to set one.
- **FR-006** The log calls a refusal after a successful request `endpoint_refused`, because success does not prove that the login was accepted.
- **FR-007** The compact tool definitions stay within 21,500 bytes.
