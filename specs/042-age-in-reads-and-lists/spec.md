# Age of the copy in file reads and project lists

**Created** 2027-01-01

**Origin** A fresh-agent trial with two servers. [GitHub #174](https://github.com/rokasklive/opengrok-go-mcp/issues/174) and [GitHub #175](https://github.com/rokasklive/opengrok-go-mcp/issues/175).

## User scenarios and testing

### P1 Do not take an old file for the current one

An agent that reads a path it already knows learns that the copy may lack later changes. Before, only searches and lists said so.

### P2 Know that an age is unknown

An agent that lists projects learns which of them have no date, and does not search for the reason.

## Constitution alignment

- **MCP contract**: `PROJECT_COPY_MAY_BE_OLD` also comes with file reads. This replaces the edge case about them in
  [spec 040](../040-old-copy-in-results/spec.md). New warning code `NEWEST_COMMIT_UNKNOWN`.
- **Resource bounds**: one or two short sentences. Reads use the lookups of spec 040: at most once a minute, for at most 2 seconds.
- **Surfaces**: the same on all three, and in file resources.

## Functional requirements

- **FR-001** The first page of a file read has the warning under the condition of spec 040. Pages from a cursor do not.
- **FR-002** The dates are looked up only after the file was read, so that a refused login is sent once.
- **FR-003** A failed or slow lookup does not affect the content.
- **FR-004** `NEWEST_COMMIT_UNKNOWN` names the projects without a date, in an overview and in lists of up to 10 projects. It says whether the project has no history or the lookup failed.
- **FR-006** Searches, symbol lists and file reads have it, on the first page, if their only project has no history. After a failed lookup they have no warning.
- **FR-007** `NO_RESULTS` says it in its own text. The error for the history of a file does not claim that the file is missing if the project has no history.
- **FR-005** It does not come if the server offers no history at all, and does not set `truncated` in an overview.

## Edge cases

- Reading several files or ranges of an old project repeats the warning, because the server does not know what the agent has read before.
- Outlines and histories have no such warning.
