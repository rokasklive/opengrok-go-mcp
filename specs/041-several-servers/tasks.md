# Tasks: several OpenGrok servers

Tests come first in each part. Fake servers record every login they receive.

## 1. Several servers

- [x] T001 Test: two servers with a project of the same name and different logins, on all three surfaces. Results, links, cursors, cache, resources and logins stay apart while another process renames, edits, logs out and removes servers.
- [x] T002 Test: redirects to a subdomain, another port, another path and `http` do not carry a login. Fix the redirect rule.
- [x] T003 Separate reading variables from `Validate`. Test that a login in a variable never reaches a saved server, including `setup` and after removing down to one.
- [x] T004 Settings file: `id`, alias rules, limit, lock, safe replacement. Test two processes that write at once. This ran on macOS; for Windows it is only compiled.
- [x] T005 Login names in the settings file. Test logout in another process, address A to B to A, a failed deletion, and an old login link after an edit: it sends nothing.
- [x] T006 One complete inner server for each entry, with an unchanged token report for one server. One memory bank for the process.
- [x] T007 Router: `server` in schemas (each compact branch, output schemas) and results, `SERVER_REQUIRED`, `UNKNOWN_SERVER`, going from none to one to two and back to one, for stdio and HTTP.
- [x] T008 A gate for each entry. One server that fails, hangs or rejects its login does not affect the other. The login offer still works in both ways it has now, and in HTTP mode for two servers at once. Test a slow check that ends after a second server was added.
- [x] T009 Cursors and resources.
- [x] T010 `setup --name`, `login <alias>`. `setup` asks for the login on the page before it saves a server that needs one. `login <address>` asks for the alias if two entries have it.
- [x] T011 Token limit for two servers, `docs/configuration.md`, `docs/tool-contracts.md`, `docs/limitations.md`, `docs/agent-usage-patterns.md`.

## 2. The page

- [ ] T012 `opengrok-go-mcp servers`: list, add, test, edit, rename, log in, log out, remove. No saved login in any response.
- [ ] T013 Links in tool results: test that they cannot reach any management address and stop working after an edit, removal or first server.
- [ ] T014 First server from a tool call, without a restart.
- [ ] T015 Keyboard, screen reader, phone width, reduced motion. Chrome, Safari and Firefox.
- [ ] T016 Docs.

## 3. OAuth

- [x] T017 Try a throwaway provider with oauth2-proxy. Results are in `plan.md`.
- [ ] T018 Write the OAuth spec from the results, then build it. Test expiry with 401 and 403, two processes that renew at once, and a second sign-in.
