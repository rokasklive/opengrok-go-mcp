# Connect to servers with bad certificates or old TLS

**Created** 2026-12-25

**Issue** [GitHub #76](https://github.com/rokasklive/opengrok-go-mcp/issues/76)

## User scenarios and testing

### P1 Trust a private authority

OpenGrok has a certificate from the company's own authority. A search fails and names
`OPENGROK_MCP_CA_FILE`. With that set, it works, and verification stays on.

### P2 Reach an old server

OpenGrok supports only TLS 1.0. A search names `OPENGROK_MCP_ALLOW_LEGACY_TLS`. With that
set, it works.

## Constitution alignment

- **MCP contract** adds two environment variables. `OPENGROK_UNREACHABLE` keeps its
  fields; only the suggestion changes.
- **Documentation** says which setting to try first, and what stays out of reach.
- **Security**: the defaults stay strict, and each risky option is separate, opt-in and
  logged. Turning verification off does not allow old TLS.

## Functional requirements

- **FR-001** Trust the certificates in the file in addition to the system roots. Report a
  file that cannot be used as `CONFIG_INVALID`.
- **FR-002** With legacy TLS allowed, accept TLS 1.0 and all ciphers Go implements.
- **FR-003** Use the same settings for search, raw files and project discovery.
- **FR-004** When TLS fails, name the setting that gives up the least. Name turning
  verification off only as a last resort.
- **FR-005** Log one warning when a login is sent over plain HTTP.

## Success criteria

- Each kind of server in the issue fails with the defaults and works with the setting
  that the error names.
