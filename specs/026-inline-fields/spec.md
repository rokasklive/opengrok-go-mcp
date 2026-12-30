# Say where inline fields such as date: work

**Created** 2026-12-30

**Issue** [GitHub #97](https://github.com/rokasklive/opengrok-go-mcp/issues/97)

## User scenarios and testing

### P1 Filter files by date

`cursor date:[20200101 TO 20200102]` in `full_text` mode returns no warning that the filter
was ignored, because OpenGrok applies it.

### P2 Search commits by date

`date:[20260501 TO 20260531]` in `history` mode finds nothing. A warning says that the field
was searched as text, and suggests the history of the project, which shows dates.

## Constitution alignment

- **MCP contract**: breaking. `INLINE_FIELDS_SEARCHED_AS_TEXT` replaces
  `DATE_IGNORED_OUTSIDE_HISTORY`, which said the opposite of what happens.
- **OpenGrok semantics**: OpenGrok escapes the colon in every search field except full text.

## Functional requirements

- **FR-001** No warning for inline fields in `full_text` mode.
- **FR-002** In every other mode, name the fields used and say what to do instead. This
  includes searches by symbol.
- **FR-003** Text in quotes and names such as `candidate:` are not fields.
- **FR-004** `date: 2026` in `history` mode is a phrase, as in other modes.
- **FR-005** Descriptions and docs say where fields work, on all surfaces.
