# Test and save the connection with one command

**Created** 2026-12-26

**Issue** [GitHub #82](https://github.com/rokasklive/opengrok-go-mcp/issues/82)

## User scenarios and testing

### P1 Set up once for every client

A user, or an agent for them, runs `opengrok-go-mcp setup https://host/source`. The command tests
the connection, lists the projects and saves the address. Every client's server then works
without `OPENGROK_MCP_BASE_URL`.

### P1 Learn what to change

The connection fails. The command says why and which argument or variable to change, and saves
nothing.

### P2 Keep using only variables

A user who sets `OPENGROK_MCP_BASE_URL` sees no difference, whatever the file contains.

## Constitution alignment

- **Security**: the file has no field for a login, and an address that may contain one is
  refused. A login comes only from `OPENGROK_MCP_API_TOKEN`. A rejected one is tried once.
- **Compatibility**: the file is read only if no variable or flag sets the address.
- **Documentation**: location, format and precedence are in `docs/configuration.md`.

## Functional requirements

- **FR-001** `setup` tests exactly the settings it saves, plus the login. It ignores other
  variables.
- **FR-002** `setup` never prompts, and exits with an error if nothing was saved.
- **FR-003** The file is `.config/opengrok-go-mcp/config.json` in the home directory on every
  system. Clients pass `HOME` to servers, but not `XDG_CONFIG_HOME`.
- **FR-004** The file stores a list of named servers, for #98. This version reads the first
  entry and does not overwrite a file with several.
- **FR-005** Variables and flags override single saved settings. One that sets the address
  makes the server ignore the file, so that no setting reaches another address.
- **FR-006** Errors caused by saved settings name the file.
- **FR-007** The project list is cut after 50 names, with the number left out.
- **FR-008** `--version` prints the release number, also with `go run ...@version`.
