# Problems found by the agent benchmark

**Created** 2027-01-01

**Origin** #189

## User scenarios and testing

### P1 Search a repository with generated files

An agent searches a repository that has a file with a line of more than a million characters. The reply shows the match with the text around it, says that the line was cut and how to read the rest. The session goes on.

### P2 Use a client that reads only the branch of an operation

The client sends numbers, booleans and lists in the right type, because the branch has them.

### P3 Start with an OpenGrok that answers quickly

The agent sees only operations that work, from the first list on. With a slow OpenGrok the server starts as before.

## Constitution alignment

- **MCP contract**: a new optional input `start_column`, the warnings `LINES_SHORTENED` and `REPLY_SIZE_LIMITED`, the error `REPLY_TOO_LARGE` and two variables. Text in a reply can be shorter than before.
- **Security**: no change.
- **Surfaces**: the same limits on all three, and for resources.

## Functional requirements

- **FR-001** A line in a reply has at most `OPENGROK_MCP_MAX_LINE_LENGTH` characters. Searches keep the match.
- **FR-002** A reply or error has at most `OPENGROK_MCP_MAX_REPLY_BYTES` bytes, with its JSON and its text. File reads continue with a cursor. Searches keep all results and leave out text.
- **FR-003** A warning says what was left out and how to get it.
- **FR-004** Each branch of `oneOf` has the type of every field and the items of every list. Descriptions stay at the top level.
- **FR-005** The instructions and the first tool list wait for the first check of OpenGrok, until 300 ms after the start.
- **FR-006** A call does not wait for the index time or the newest commit if an older answer is known.
- **FR-007** The project overview has only the first line of a commit message, up to 120 characters.
- **FR-008** The instructions say to skip the project list if the project is known.

## Success criteria

- A search, a search with source and a file read work with a line of more than a million characters, on all surfaces.
- The compact tool definitions stay below 24,500 bytes, and below 26,000 with two saved servers, which add `server` to each operation.
