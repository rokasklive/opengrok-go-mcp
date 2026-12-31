# Old copies in search results

**Created** 2027-01-01

**Origin** A fresh-agent trial of the browser login. It follows [GitHub #157](https://github.com/rokasklive/opengrok-go-mcp/issues/157).

## User scenarios and testing

### P1 Do not take an old copy for the current code

An agent that finds something learns that the copy may lack later changes. Before, only the project list and searches without results said so.

## Constitution alignment

- **MCP contract**: `PROJECT_COPY_MAY_BE_OLD` also comes with searches, `find`, search-and-read and symbol lists. No new field or code.
- **Resource bounds**: one short sentence, on the first page only. The date of the index and that of the newest commit are looked up
  at most once a minute, shared by simultaneous calls, for at most 2 seconds.
- **Surfaces**: the same on all three.

## Functional requirements

- **FR-001** The warning names the project and the date of its newest commit. It does not claim that changes are missing.
- **FR-002** It comes only if all results of the page are from one project whose newest commit is more than 30 days older than the index.
- **FR-003** `NO_RESULTS` keeps saying it for searches that find nothing, so no response says it twice.
- **FR-004** If a date is unknown or late, the results come without the warning.

## Edge cases

- Results from several projects have no warning, because each project would take a lookup. The project list has it for up to 10 projects.
- File reads have none. Their path usually comes from a search.
