# Name the cause of a query parse error

**Created** 2026-12-25

**Issue** [GitHub #63](https://github.com/rokasklive/opengrok-go-mcp/issues/63)

## User scenarios and testing

### P1 Correct a query in one step

An agent searches for `foo AND bar(`. The error names the `(` and shows `"bar("`, so
the next search works.

## Constitution alignment

- **MCP contract** keeps `QUERY_PARSER_FAILED` and its fields. Only the text of the
  suggestion changes.
- **Documentation** describes the suggestion in the tool contracts.
- **OpenGrok semantics**: OpenGrok answers 400 without a reason, so the cause is
  worked out from the query and worded as likely.

## Functional requirements

- **FR-001** Say once that the query could not be parsed.
- **FR-002** Name the unescaped character or operator that probably caused the error,
  and show the quoted form. Limit the length of the example.
- **FR-003** For symbols, say that names are indexed without punctuation instead.
- **FR-004** Do not blame syntax that OpenGrok accepts. Without a likely cause, keep
  the general advice.

## Success criteria

- On a live server, the hints agree with which queries are rejected, and the quoted
  forms are accepted.
