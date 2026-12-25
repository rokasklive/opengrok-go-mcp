# Report invalid environment values

**Created** 2026-12-26

**Issue** [GitHub #80](https://github.com/rokasklive/opengrok-go-mcp/issues/80)

## User scenarios and testing

### P1 Learn that a setting is wrong

A user sets `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=yes`. The tools say that the variable must
be `true` or `false`. Before, verification stayed on and nothing said why.

### P2 See which settings are in effect

The `explicit overrides` line in the startup log lists the environment variables that were
applied.

## Constitution alignment

- **MCP contract** uses the existing `CONFIG_INVALID`. Values that were ignored now stop the
  tools, because stdio clients usually hide a warning in the log.
- **Documentation** lists the accepted forms.
- **Security**: messages never contain the value, which may be a misplaced login.

## Functional requirements

- **FR-001** Report every invalid number, boolean and duration together, each with the
  variable's name and accepted form.
- **FR-002** An invalid `DEBUG` only logs a warning, because other programs use that name.
- **FR-003** A blank value counts as not set.
- **FR-004** Leave a variable out of `explicit overrides` if it was invalid, blank, or
  replaced by a command-line flag. Do not report a replaced variable as invalid.

## Success criteria

- Each numeric, boolean and duration variable is tested with an invalid value.
