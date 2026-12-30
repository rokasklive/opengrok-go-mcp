# File outline

**Created** 2026-12-30

**Issue** [GitHub #71](https://github.com/rokasklive/opengrok-go-mcp/issues/71)

## User scenarios and testing

### P1 Learn what a file contains

An agent asks for the outline of a long file. It gets each definition with its name, kind,
signature and line in one call, and reads only the part it needs.

## Constitution alignment

- **MCP contract**: a new operation on the full, compact and gateway surfaces, and the
  warning `OUTLINE_TRUNCATED`.
- **Bounded cost**: one request. A page has 100 definitions, at most 500.

## Functional requirements

- **FR-001** Return the definitions of `/file/defs` in source order, without `argument`
  unless `kind=argument`.
- **FR-002** Page with a cursor that is tied to the file and the kind, and warn when there
  is more.
- **FR-003** Say why an outline is empty: no definitions, or none of this kind.
- **FR-004** Check `/file/defs` at startup and hide the operation if it fails. If no
  indexed file is known, keep it.

## Success criteria

- The outline of `Engine.java` in the sample has its five definitions.
- Checked on a real OpenGrok 1.14.21.

## Assumptions

- It belongs to `opengrok_read`, because it takes the path of a known file like the other
  operations there.
