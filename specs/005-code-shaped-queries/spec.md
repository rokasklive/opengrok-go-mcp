# Search for text copied from code

**Created** 2026-12-25

**Issue** [GitHub #59](https://github.com/rokasklive/opengrok-go-mcp/issues/59)

## User scenarios and testing

### P1 Search for a piece of code

An agent pastes `map[string]any`, `fmt.Errorf(`, `git commit --allow-empty` or
`func (s *Service) search` as the query. It gets the lines that contain that
text, and a warning that the query was matched as an exact phrase.

### P1 Use Lucene syntax on purpose

Queries such as `defs:Name`, `Foo -path:x`, `/regex/`, `foo*`, `A AND B` and
quoted phrases reach OpenGrok exactly as written.

### P2 See an ambiguous query

`git commit -m` is valid Lucene and plausible text. It is sent as written, and
the agent is told that the words matched separately and how to search for the
text instead.

## Constitution alignment

- **MCP contract** adds one warning code and quotes more queries. Fields are
  unchanged.
- **Documentation** covers the rules in the tool contracts and the ambiguous
  cases in the limitations.
- **OpenGrok semantics** decide the rules: quoting finds the literal text, while
  escaping punctuation makes OpenGrok match the pieces separately.

## Functional requirements

- **FR-001** Send a query without Lucene syntax as one quoted phrase, escaping
  quotes and backslashes, if it has several words or any punctuation.
- **FR-002** Treat an OpenGrok field or a standalone `AND`, `OR` or `NOT` as
  Lucene syntax. Treat phrases, `/regex/`, wildcards, `~`, escapes and leading
  `+` or `-` as Lucene syntax only when every term can be parsed. A wildcard
  counts only within one word.
- **FR-003** Leave a single token alone in definition and path mode.
- **FR-004** Emit `AUTO_QUOTED_QUERY` for every query that is quoted, and suggest
  a shorter part when nothing matches.
- **FR-005** Emit `LOOSE_WORD_SEARCH` when Lucene syntax leaves two or more words
  uncombined, except with `tokenized=true`.
- **FR-006** Return a quoted query unchanged when it is sent again.

## Success criteria

- The four queries from the issue no longer fail or match loosely.
- Real source lines, sent unquoted, never cause `QUERY_PARSER_FAILED`.
