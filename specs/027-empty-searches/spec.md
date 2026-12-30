# Say why a search is empty

**Created** 2026-12-30

**Issue** [GitHub #85](https://github.com/rokasklive/opengrok-go-mcp/issues/85)

## User scenarios and testing

### P1 Do not mistake an old index for missing code

An agent searches for a type that was added after the last index update. The empty result
says when the index was updated, so the agent tells the user instead of concluding that the
type does not exist.

### P2 Correct a strict search

A definition search for `newclient` says that symbol names are case-sensitive. A phrase
suggests `tokenized:true`. A search with `file_type: golang` says that the filter limits it,
without listing mistakes that were not made.

## Constitution alignment

- **MCP contract**: adds the warning `NO_RESULTS`. `FILE_TYPE_NO_MATCH` is no longer sent for
  known analyzer names.
- **Resource bounds**: a search looks up the index time only when it is empty, at most once
  a minute for the whole server and for at most 2 seconds, retries included.

## Functional requirements

- **FR-001** Every empty search on all surfaces has `NO_RESULTS`, with the index time if known.
- **FR-002** Name what may be too strict: case, whole names, a phrase, or the filters used.
- **FR-003** `FILE_TYPE_NO_MATCH` only for names that OpenGrok's analyzers do not have.
- **FR-004** No request for the index time if a search has results.
