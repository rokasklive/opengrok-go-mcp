# Web address advice only before any file was read

**Created** 2027-01-01

**Origin** [GitHub #180](https://github.com/rokasklive/opengrok-go-mcp/issues/180).

## User scenarios and testing

### P1 Do not blame the web address after a read that worked

An agent that asks for a file that does not exist learns to check the web address of the server, though it read another file from the same server just before. The advice now comes only while no file has been read from this server.

### P2 Still find a wrong web address

When no read has worked, the error for a file keeps naming the setting that holds the web address, so that a wrong one can be found.

## Constitution alignment

- **MCP contract**: the message of `FILE_NOT_FOUND` for a raw request changes. No field, warning, error code or resource changes.
- **Resource bounds**: one boolean per service; no lookup and no request.
- **Surfaces**: the same on the full, compact and gateway surfaces, with a saved server and with environment variables.

## Functional requirements

- **FR-001** A file read that succeeds, through any tool, marks the server as having answered a read.
- **FR-002** The web-address advice is added only if no file has been read from this server since the service started.
- **FR-003** The advice names the setting of the configuration in use: `OPENGROK_MCP_WEB_BASE_URL` for environment variables or flags, and the address of the saved server with `--web-base-url` otherwise.

## Edge cases

- A server whose web address is wrong answers no read, so its file errors keep the advice.
- The mark belongs to one service, so another saved server and a restarted server start without it.
- A read served from the cache counts, because it comes from a read of this server that worked.
