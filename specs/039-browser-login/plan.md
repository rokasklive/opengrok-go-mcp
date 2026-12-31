# Implementation plan: log in with the browser

## Summary

A small package has the page and the credential store. The command package connects them with OpenGrok, and the startup gate of the MCP server offers the link.

## Technical context

- **New dependency**: `github.com/zalando/go-keyring`. The standard library has no access to credential stores. It works without cgo on macOS, Linux and Windows.
- **Link requests**: clients with protocol 2026-07-28 get an input request in the tool result, older ones an `elicitation/create` request. Others get the link in the text of the error.

## Constitution check

| Principle | Result |
|---|---|
| Contracts | New details, variable and command are documented and tested |
| Bounded results | Links, attempts and waiting have limits |
| Secure local operation | Amended for the page and the credential store. HTTP stays loopback first, and the page for other computers is opt-in |
| Simplicity | One package, one dependency, one variable |

## Structure

- `internal/login/`: page and store
- `internal/opengrok/auth_breaker.go`: the login can be replaced
- `internal/mcpserver/startup.go`: offers the link and connects again
- `cmd/opengrok-go-mcp/login.go`: tests and applies a login, and the command

## Decisions

- **The server does not open the browser.** Only the `login` command does, because the user ran it. A window with a password field that appears by itself teaches people to trust such windows.
- **The picture is part of the program.** The page is a sea of paper pieces on planes in CSS 3D. Waves are sequences of drawings that are put down, moved, swapped and hidden, played as a stop-motion loop by a small script while the pointer moves, and almost stopped while it rests. The content policy allows only that script, by its hash, and no connection it could send data with. The pictures in `internal/login/art/` were drawn with an image generator for this project.
- **No form in the chat.** The MCP specification forbids asking for passwords there.
- **No login per user over HTTP.** That needs authorization of the MCP clients first.
