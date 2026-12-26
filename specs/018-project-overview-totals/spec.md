# Count the whole project in the overview

**Created** 2026-12-27

**Issue** [GitHub #68](https://github.com/rokasklive/opengrok-go-mcp/issues/68)

## User scenarios and testing

### P1 Learn what a project consists of

An agent asks which languages a project uses. The answer covers all of its directories.
Before, only files in the root were counted, so a Java project with a README was 100%
Markdown.

### P2 Large project

An agent asks the same about a project with thousands of directories. It gets an answer
within seconds, and a warning that the counts are minimums.

## Constitution alignment

- **MCP contract**: no field or code is added. `truncated` and `FILE_LIST_TRUNCATED` cover the
  new limits.
- **Bounded cost**: OpenGrok lists one directory per request, so the number of requests, the
  time and the length of the top-level lists are limited.

## Functional requirements

- **FR-001** Count files, directories and languages below the root, level by level.
- **FR-002** Read at most 200 directories below the root, for at most 5 seconds, with
  `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY` requests at a time.
- **FR-003** If a directory was not read, set `truncated=true` and say how many are missing.
- **FR-004** A failed subdirectory does not fail the overview.
- **FR-005** Return at most 50 entries each in `top_dirs` and `top_files`, with a warning.

## Success criteria

- Tests cover each limit, a failed subdirectory and a cancelled call.
- Checked on a real OpenGrok 1.14.21 against counts from the file system.
