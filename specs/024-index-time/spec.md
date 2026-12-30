# Show when the index was last updated

**Created** 2026-12-30

**Issue** [GitHub #73](https://github.com/rokasklive/opengrok-go-mcp/issues/73)

## User scenarios and testing

### P1 Judge how old the evidence is

An agent cannot find a function that was added today. The project list shows that the index
was last updated yesterday, so the agent tells the user instead of concluding that the
function does not exist.

## Constitution alignment

- **MCP contract**: adds `index_updated_at` to the project list and to
  `opengrok://capabilities`.
- **Bounded cost**: one small request at most once a minute, for at most 2 seconds, and
  none for a search.

## Functional requirements

- **FR-001** Return the time of `/system/indextime` in both places.
- **FR-002** Leave it out if it is unknown, without failing the call.
- **FR-003** Keep the answer, and a failure, for a minute.

## Success criteria

- Checked on a real OpenGrok 1.14.21.
