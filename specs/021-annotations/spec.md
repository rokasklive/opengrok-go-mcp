# Return the blame data that include_annotations promises

**Created** 2026-12-30

**Issue** [GitHub #69](https://github.com/rokasklive/opengrok-go-mcp/issues/69)

## User scenarios and testing

### P1 See who changed a line

An agent reads a window with `include_annotations=true`. It gets the revisions that last
changed these lines, with author, date and summary.

### P2 No blame data

The file has no history, or blame is slow. The agent gets the content and a warning.

## Constitution alignment

- **MCP contract**: adds `annotations`, warnings on file reads, and
  `ANNOTATIONS_UNAVAILABLE`. `annotations_available` no longer repeats the input.
- **Bounded cost**: one request, only if asked for, for at most 5 seconds. The output is
  limited by the 500 lines of a read, and grouped by revision.
- **Privacy**: email addresses are removed.

## Functional requirements

- **FR-001** Return annotations for the returned lines only, grouped by revision.
- **FR-002** Set `annotations_available` only if annotations were returned.
- **FR-003** A missing or slow blame adds a warning and does not fail the read.
- **FR-004** Return the author's name without the email address.

## Success criteria

- Checked on a real OpenGrok 1.14.21 with a file changed in two commits.
