# Open the page for servers from the agent

**Created** 2027-01-01

**Origin** Testing the plugin of GitHub [#90](https://github.com/rokasklive/opengrok-go-mcp/issues/90): adding a second server, or changing one, needed a command in a terminal.

## User scenarios and testing

### P1 Change servers without a terminal

A user asks the agent for their OpenGrok servers, or uses a command of a plugin. The page opens in their browser, with no, one or several saved servers.

## Constitution alignment

- **MCP contract**: new tool `opengrok_servers` without input. Existing tools do not change.
- **Resource bounds**: one page per process, which closes after 30 minutes without use. One small tool definition.
- **Secrets**: the link of the page is enough to change servers, and the agent reads text that others wrote. So the link goes only to the browser.
- **Surfaces**: the same tool on all three.

## Functional requirements

- **FR-001** The tool opens the page in the browser on the computer of the MCP server. Another call shows the same page while it is open.
- **FR-002** No result, error or log has the link.
- **FR-003** It exists only over stdio and for saved servers. Over HTTP, the user can be at another computer. With `OPENGROK_MCP_BASE_URL`, saved servers are not used.
- **FR-004** If no browser can be opened, the error names the command that shows the link in a terminal.
- **FR-005** The instructions and errors that named the command for the page name the tool instead, if there is one.
