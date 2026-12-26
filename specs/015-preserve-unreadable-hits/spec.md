# Keep indexed hits when a file read fails

**Created** 2026-12-26

**Issue** [GitHub #66](https://github.com/rokasklive/opengrok-go-mcp/issues/66)

## User scenarios and testing

### P1 Locate a definition when its file is unavailable

An agent asks where `Example` is defined. OpenGrok returns a definition at
`example.go:7` and the file read fails. The agent can report the indexed
location and explain that it could not verify the source.

### P1 Keep every hit on a page

Two matches share an unreadable file. A third match is readable. The agent
gets all three hits in order, one source window and one failed file.

## Constitution alignment

- **MCP contract** uses the same result fields and warning codes across full,
  compact and gateway tools. Page limits, cursors and file requests stay the same.
- **OpenGrok semantics** distinguish the indexed match from current file content.
- **Documentation** covers the fallback in the tool contracts and limitations.

## Functional requirements

- **FR-001** Preserve the path, indexed line, citation and any snippet in
  `read` and `find`. Return empty `content` and zero window bounds on read failure.
- **FR-002** Count each unreadable file once in `FILE_READ_FAILED`, even when it
  has several matches.
- **FR-003** Reserve `NO_DEFINITION_FOUND` for an empty definition search.

## Success criteria

- All three tool surfaces return the indexed hit with a warning.
- A failed read leaves `results_on_page` equal to the full page of matches.
