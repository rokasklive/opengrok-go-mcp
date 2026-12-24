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
  Lucene syntax. Treat a leading `+` or `-`, phrases, `/regex/`, wildcards, `~`,
  escapes and a space after a field as Lucene syntax only when every term can be
  parsed. A wildcard counts only within one word, and a leading one only when it
  is the whole query. A lone `*` matches everything. Pointers, paths between slashes, comments, one- or two-digit
  numbers after a sign, and `&&` or `||` at either end are code.
- **FR-003** Leave a single token alone in definition mode and a qualified name in
  reference mode, whether joined by `.`, `::`, `->` or `#`. In path mode, quote
  only plain words. In history mode, accept a space before a date.
- **FR-004** Emit `AUTO_QUOTED_QUERY` for every query that is quoted, and suggest
  a shorter part when nothing matches.
- **FR-005** Emit `LOOSE_WORD_SEARCH` when a query sent as written has neighbouring
  words that no operator joins, or a name that OpenGrok splits, except in path
  mode and with `tokenized=true`. In definition and reference mode, advise
  searching for the last part of the name, because quoting it can miss the symbol.
- **FR-006** Return a quoted query unchanged when it is sent again.

## Success criteria

- The four queries from the issue no longer fail or match loosely.
- Real source lines, sent unquoted, do not cause `QUERY_PARSER_FAILED`, unless
  they contain a field name or a standalone `AND`, `OR` or `NOT`.
- Lucene queries with filters, wildcards, regexes or paths find what they found
  before.
