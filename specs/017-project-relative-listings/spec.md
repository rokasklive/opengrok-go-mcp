# List files with project-relative paths

**Created** 2026-12-27

**Issue** [GitHub #67](https://github.com/rokasklive/opengrok-go-mcp/issues/67)

## User scenarios and testing

### P1 Browse to a file and read it

An agent lists the project root, then `src`, and passes a returned path to a read call. Each
step works without changing the path. Before, `src` returned nothing and the root entries had
paths such as `/platform/src`.

## Constitution alignment

- **MCP contract**: no field is added or renamed. `path` and `resource_uri` get the form that
  search results already have.
- **Security**: a path that leaves the project is refused before a request is sent.

## Functional requirements

- **FR-001** Convert OpenGrok's `/<project>/<path>` once, in the client, for every caller.
- **FR-002** Ignore slashes around the requested path, and use the same cursor for both forms.
- **FR-003** Refuse a path that leaves the project with `INVALID_FILE_PATH`.

Out of scope: the overview's totals still count only the root directory (#68).

## Success criteria

- Tests use responses captured from a real OpenGrok.
- Checked on a real OpenGrok 1.14.21: every path listed for the sample can be read.
