# Scope of searches and exact error hints

**Created** 2027-01-01

**Origin** A fresh-agent trial with two servers. GitHub [#177](https://github.com/rokasklive/opengrok-go-mcp/issues/177), [#178](https://github.com/rokasklive/opengrok-go-mcp/issues/178) and [#179](https://github.com/rokasklive/opengrok-go-mcp/issues/179).

## User scenarios and testing

### P1 Know what was searched

An agent that finds nothing can tell which projects were searched, and does not repeat the search or conclude that the code does not exist.

### P2 Follow an error without a detour

An agent that calls an operation that is off gets advice that fits.

## Constitution alignment

- **MCP contract**: new field `projects` in searches, search-and-read and `find`, only if several projects were searched. **Breaking**: `project` is
  then empty. It was the first one, which looked as if only that was searched.
- **Resource bounds**: `projects` repeats the request. `NO_RESULTS` names at most 5 projects.
- **Surfaces**: the same on all three. The full surface does not list tools that are off, so it has no such error.

## Functional requirements

- **FR-001** A search in several projects lists them in `projects`.
- **FR-002** `NO_RESULTS` names the projects if there were several. If the call named none, it says that only the default project was searched, and names others if they are known.
- **FR-003** It says neither if the call named one project, or if the default project is the only one.
- **FR-004** The error for the list of files or the overview, if it is off, points to a path search, if searches are on.

## Edge cases

- `search_cross_project_references` uses `projects` for its groups, so only `NO_RESULTS` names the projects there. The same goes for symbol lists, which have no project at the top level.
