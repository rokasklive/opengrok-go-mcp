# Say when a symbol has several definitions

**Created** 2026-12-30

**Issue** [GitHub #65](https://github.com/rokasklive/opengrok-go-mcp/issues/65)

## User scenarios and testing

### P1 Explain the right symbol

An agent finds `Error`, which is a struct and a method. It gets the first definition with
its source, the location of the other one, and a warning that the symbol is ambiguous.

## Constitution alignment

- **MCP contract**: adds `definition_count`, `other_definitions` and `AMBIGUOUS_SYMBOL`.
- **Bounded cost**: one request for the definitions of each file with a line tagged
  `argument`, limited as in `list_symbols`. The definition search asks for 100 results instead
  of the default page, and at most 10 other definitions are returned.

## Functional requirements

- **FR-001** Return the number of definitions and the location of up to 10 others.
- **FR-002** Warn with `AMBIGUOUS_SYMBOL` if there is more than one.
- **FR-003** Do not count parameters. A line tagged `argument` counts only if the definitions
  of the file have the symbol there as something else.

## Success criteria

- `Error` in the sample reports lines 8 and 13 on responses of a real OpenGrok.
