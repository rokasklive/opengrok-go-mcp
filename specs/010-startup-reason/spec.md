# Tell the agent why startup failed

**Created** 2026-12-25

**Issue** [GitHub #79](https://github.com/rokasklive/opengrok-go-mcp/issues/79)

## User scenarios and testing

### P1 Learn what to fix

The OpenGrok address, the token or the network is wrong. The server still connects, and
a search returns an `error_code`, the cause and the setting to change, which the agent
passes on to the user.

### P1 Connect the VPN late

The client starts without the VPN. The user connects it, and the next search works
without a restart.

## Constitution alignment

- **MCP contract** adds `CONFIG_INVALID`, `OPENGROK_UNREACHABLE`,
  `OPENGROK_API_NOT_FOUND`, `AUTH_REQUIRED` and `TOOL_UNAVAILABLE`. The tool list may
  shrink once after startup, announced with `tools/list_changed`. All three surfaces
  behave the same.
- **Documentation** covers the codes in the tool contracts, both transports in the
  configuration and the changing tool list in the limitations.
- **Security**: messages are built from known parts and contain no token and no full
  address.
- **Resource bounds**: one check runs at a time, for at most the read timeout. It is
  started by startup or a tool call, never by a timer. A call waits at most 5 seconds.

## Functional requirements

- **FR-001** Answer the client before OpenGrok answers.
- **FR-002** Until a check succeeds, fail each call with the cause and the remedy, and
  let the next call check again.
- **FR-003** After it succeeds, remove tools that OpenGrok does not support.
- **FR-004** Keep rejected credentials as they are: one request, then `AUTH_REJECTED`
  until restart.
- **FR-005** Over HTTP, exit on a wrong setting, because the operator sees it. Treat an
  unusable OpenGrok as over stdio.

## Success criteria

- For every situation in the issue, the built server connects and a search returns the
  code, cause and setting.
- With an OpenGrok that never answers, the tool list still arrives at once.
