# Connect despite a bad certificate

**Created** 2027-01-01

**Origin** Test of the plugin with an old OpenGrok server whose certificate cannot be verified. It worked in 0.7.1 with `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=true`. The page for servers only showed the error, and the setting was in a closed part of the form.

## User scenarios and testing

### P1 Connect to an old server

A user enters the address. The test fails on the certificate. The page says what can go wrong without the check and offers to connect anyway. After that it asks for the login, or saves the server.

## Constitution alignment

- **MCP contract**: the `suggestion` for a saved server names the page instead of a command over stdio. Codes and fields do not change.
- **Security**: certificates are still verified by default. Leaving that out needs a choice for each server, after a warning. An agent cannot make it.
- **Surfaces**: the same on all three.

## Functional requirements

- **FR-001** If a test fails on the certificate or on outdated TLS, the page offers to connect without that one check.
- **FR-002** The offer says what the risk is. The Enter key does not accept it.
- **FR-003** A server with both problems gets both offers, one after the other.
- **FR-004** The list shows which servers are saved without a check of the certificate.
- **FR-005** A saved server that fails later on its certificate gets the same offer under Edit.
