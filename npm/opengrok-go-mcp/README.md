# opengrok-go-mcp

MCP server for [OpenGrok](https://github.com/oracle/opengrok): search, navigate
and read indexed source code from AI agents.

This npm package starts the release binary for your operating system and CPU. The
binary is in a small optional package (`@opengrok-go-mcp/<platform>-<cpu>`) that
npm chooses from your `os` and `cpu`. Node 18 or later is needed only to start
the binary; the server itself does not use Node.

## Run it

```bash
npx -y opengrok-go-mcp@0.8.0
```

Set `OPENGROK_MCP_BASE_URL` to the address of your OpenGrok instance, such as
`https://opengrok.example.com/source`. Run `npx -y opengrok-go-mcp@0.8.0 setup
https://opengrok.example.com/source` once to test the connection and save it for
all MCP clients.

Claude Code:

```bash
claude mcp add opengrok --scope user \
  -e OPENGROK_MCP_BASE_URL=https://opengrok.example.com/source \
  -- npx -y opengrok-go-mcp@0.8.0
```

Any MCP client that takes a command and arguments:

```json
{
  "mcpServers": {
    "opengrok": {
      "command": "npx",
      "args": ["-y", "opengrok-go-mcp@0.8.0"],
      "env": {
        "OPENGROK_MCP_BASE_URL": "https://opengrok.example.com/source"
      }
    }
  }
}
```

In containers, or where a browser cannot open, set `OPENGROK_MCP_API_TOKEN`
instead of using the login page: `Bearer <token>` or `Basic <user>:<password>`.

## Platforms

macOS, Linux and Windows on amd64 and arm64. On any other platform, or if the
optional package was left out (`--omit=optional`), the launcher says how to
install with Go or from a release archive instead.

## Links

- [README](https://github.com/rokasklive/opengrok-go-mcp#readme)
- [Configuration](https://github.com/rokasklive/opengrok-go-mcp/blob/main/docs/configuration.md)
- [Release workflow and npm setup](https://github.com/rokasklive/opengrok-go-mcp/blob/main/docs/npm.md)

Apache-2.0.
