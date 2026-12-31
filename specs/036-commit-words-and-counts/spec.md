# Commits with all words, clearer counts and better definitions

**Created** 2026-12-31

**Issues** [GitHub #74](https://github.com/rokasklive/opengrok-go-mcp/issues/74),
[GitHub #116](https://github.com/rokasklive/opengrok-go-mcp/issues/116),
[GitHub #120](https://github.com/rokasklive/opengrok-go-mcp/issues/120),
[GitHub #122](https://github.com/rokasklive/opengrok-go-mcp/issues/122),
[GitHub #151](https://github.com/rokasklive/opengrok-go-mcp/issues/151),
[GitHub #152](https://github.com/rokasklive/opengrok-go-mcp/issues/152),
[GitHub #153](https://github.com/rokasklive/opengrok-go-mcp/issues/153),
[GitHub #154](https://github.com/rokasklive/opengrok-go-mcp/issues/154)

## User scenarios and testing

### P1 Trust the results

Each commit has every word that the agent searched for. `find` shows the type that the agent looked up, not a method with its name.

### P2 Know what a number or an order means

The unit is next to `total_hits`, the response says how many results are left in its files, and `sort=date` says what it sorts by.

### P3 Get answers in fewer calls

`find` says how to list all files, and `operation=read` reads files in parallel.

## Constitution alignment

- **MCP contract**: adds `remaining_in_files` and the warnings `COMMITS_WITHOUT_ALL_WORDS`, `COMMITS_PER_FILE_LIMITED`, `COMMON_WORDS_IGNORED`, `REFERENCES_IN_FEW_FILES`,
  `SORT_DATE_IS_FILE_TIME` and `MEMBERS_OMITTED`. **Breaking**: `PARAMETERS_OMITTED` no longer covers members.
- **Resource bounds**: no new requests. Parallel reads keep the limit of
  `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY` and one read per file.
- **Surfaces**: the same on all three.

## Functional requirements

- **FR-001** A commit is only left out if the query is plain words, wildcards, `+` or `AND`, and the commit lacks one of
  the words. Words that OpenGrok ignores, such as `the`, do not count, and a warning names them. Words with punctuation, such as
  `read-file`, count as their parts. The author and date count, but not an email address, which the result does not show. Other syntax is not checked, and a warning says so. Paging reaches every commit with all words that OpenGrok returned.
- **FR-008** A warning names the files for which OpenGrok returned about 10 commits, its limit.
- **FR-002** `find` puts types first and otherwise keeps the order of OpenGrok.
- **FR-003** `total_hits` keeps its name and meaning. `total_hits_unit` follows it directly.
- **FR-004** `remaining_in_files` is left out at 0. It does not claim to be a total.
- **FR-005** The results do not get dates, because OpenGrok only sends them in file lists, which would take one request
  per directory.
- **FR-006** Types declared inside functions are documented as missing. `/file/defs` of OpenGrok 1.14.14 does not have them.
- **FR-007** The compact tool definitions stay within 21,500 bytes.
