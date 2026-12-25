# Return source text in snippets

**Created** 2026-12-25

**Issue** [GitHub #61](https://github.com/rokasklive/opengrok-go-mcp/issues/61)

## User scenarios and testing

### P1 Read a snippet as code

An agent searches for a line with generics or a shell redirect. The snippet shows
`List<Foo>` and `2>&1`, as in the file, in every search and symbol operation.

## Constitution alignment

- **MCP contract** keeps the `snippet` field and changes its content from HTML to
  plain text. The `<b>` match markers are removed.
- **Documentation** describes the field in the tool contracts.
- **OpenGrok semantics** decide the order: OpenGrok escapes the source, then adds
  tags, so tags are removed before entities are decoded.

## Functional requirements

- **FR-001** Decode HTML entities in snippets exactly once.
- **FR-002** Remove the `<b>` match markers. Keep a literal `<b>` in the source.

## Success criteria

- Snippets of code and definition hits match the text that a file read returns,
  except where OpenGrok synthesizes, joins or shortens the line.
