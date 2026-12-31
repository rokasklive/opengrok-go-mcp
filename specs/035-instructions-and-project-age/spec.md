# Server instructions, project age and shorter responses

**Created** 2026-12-31

**Issues** [GitHub #83](https://github.com/rokasklive/opengrok-go-mcp/issues/83),
[GitHub #121](https://github.com/rokasklive/opengrok-go-mcp/issues/121),
[GitHub #144](https://github.com/rokasklive/opengrok-go-mcp/issues/144),
[GitHub #145](https://github.com/rokasklive/opengrok-go-mcp/issues/145),
[GitHub #146](https://github.com/rokasklive/opengrok-go-mcp/issues/146),
[GitHub #147](https://github.com/rokasklive/opengrok-go-mcp/issues/147),
[GitHub #148](https://github.com/rokasklive/opengrok-go-mcp/issues/148),
[GitHub #149](https://github.com/rokasklive/opengrok-go-mcp/issues/149)

## User scenarios and testing

### P1 Know when OpenGrok helps

An agent that only sees the instructions and tool names uses OpenGrok for code outside the checkout.

### P2 Notice an old copy

The agent sees the date of the newest indexed commit where it looks at projects, and when it finds nothing.

### P3 Follow pages without a contradiction

No response says that it is the last page while more follow.

## Constitution alignment

- **MCP contract**: adds instructions, tool titles, `newest_commit_at` and `receiver`. **Breaking**: `page`,
  `total_pages`, `line_number` and `snippet` are left out when they say nothing, and the default profile has no joined
  `warning` and no long citation in file reads.
- **Resource bounds**: one history lookup of one commit per project, with the usual retries, for at most 10 projects and 2 seconds
  in total, kept for a minute. Instructions stay under 1,000 characters.
- **Surfaces**: the same on all three. Instructions name the tools of each.

## Functional requirements

- **FR-001** Instructions name only tools that are enabled, are under 1,000 characters and are counted in the token
  benchmark. They follow the capabilities that OpenGrok turned out to have.
- **FR-002** `page` and `total_pages` never contradict `has_more`.
- **FR-003** `FIRST_MATCH_ONLY` names a word only if the query is one phrase with exactly one name before a
  parenthesis. It does not suggest a reference search, because OpenGrok misses some references.
- **FR-004** `signature` and `receiver` come from the source line that OpenGrok sends. No file is read for them. A
  last line is not returned, because OpenGrok does not have it.
- **FR-005** A commit search does not link to the change. That would take at least one request per commit. The
  descriptions say where the link is.
- **FR-006** No response of the default profile has the same warning text twice.
- **FR-007** The compact tool definitions stay within 21,500 bytes.
