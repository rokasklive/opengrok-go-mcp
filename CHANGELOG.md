# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.8.0] - 2027-01-01

In short:

- **A plugin is the default setup** for Claude Code, Codex and OpenCode. It needs neither Go nor a configuration file.
- **Add servers and log in on a page** on your computer. The AI does not see your password, and one MCP server can use several OpenGrok servers.
- **More to ask:** file outlines, commit history, blame, line ranges and links to what a commit changed.
- **Smaller replies:** long lines and large replies are limited, and searches repeat less.
- **Fewer wrong turns:** copied code is searched as an exact phrase, and warnings say what a search left out or how old the code is.
- **Setup problems are explained:** the server starts even if OpenGrok cannot be reached, and says what to fix.

### Upgrade From 0.7.1

Most setups with only `OPENGROK_MCP_BASE_URL` need no change; an address that ends in `/api/v1` still works. Check these before you upgrade:

| If you have | Do this |
|---|---|
| A login in the address, such as `https://user:password@host` | Set `OPENGROK_MCP_API_TOKEN` to `Basic <user>:<password>` and change that password. The address is refused now |
| Numbers, booleans or times in another form, such as `yes` or `on` | Use the [accepted form](docs/configuration.md). They were ignored before and are refused now |
| An MCP entry made by hand, and now the plugin | Remove the old entry, so that the agent does not have the tools twice |
| A program that reads the replies | Read the entries marked **Breaking** below. Lines of `content` start with their number, compact results have fewer fields, and snippets are plain text instead of HTML |
| Memory operations over the gateway | Use the full surface over stdio. The gateway no longer has them |
| Saved cursors | Repeat the search. Some old ones return `INVALID_CURSOR` |

### Security

- **Breaking:** a login in an OpenGrok address, such as `https://user:password@host`, is refused, whether it comes from
  `OPENGROK_MCP_BASE_URL`, `OPENGROK_MCP_WEB_BASE_URL`, the matching flags or the settings file. That form worked, but the
  password was included in citation links returned to the agent, in the startup log and in usage output. Set
  `OPENGROK_MCP_API_TOKEN` to `Basic <user>:<password>` instead, and change any password that was used this way. It is sent to both the API and the web
  address, if they differ. `--help` no longer shows the addresses that are set.

### Added

- Lines are cut after 2,000 characters, in searches around the match, and replies have at most 500,000 bytes. Before, one long line in a generated file
  could end the session. `LINES_SHORTENED` and `REPLY_SIZE_LIMITED` say how to get the rest, and `REPLY_TOO_LARGE` is the error if nothing can be left out.
  `start_column` reads a later part of a long line. `OPENGROK_MCP_MAX_LINE_LENGTH` and `OPENGROK_MCP_MAX_REPLY_BYTES` change the limits (#189).
- Log in with the browser: if OpenGrok requires a login, tool calls offer a link to a page on the user's computer. No restart is needed,
  the login does not go through the AI, and it can be remembered in the credential store of the system. `opengrok-go-mcp login`
  opens the same page and `--remove` deletes a saved login. In HTTP mode the page warns that everyone who can reach the server shares the
  login, and `OPENGROK_MCP_LOGIN_PAGE_URL` offers the page to other computers (#98).
- Several OpenGrok servers in one MCP server: `setup <address> --name work` saves each with a name and its own login, and tool calls
  choose one with `server`. A change of the settings file counts from the next call, without a restart. With one server, the tools stay as
  they are (#98).
- With several servers, the instructions name the default project of each (#169), and the schema of each operation requires `server` (#171).
- `opengrok-go-mcp servers` opens a page on the user's computer to add, test, rename, edit and remove saved servers, and to log in and out of
  each. While none is saved, a tool call over stdio offers a link that can only add the first one (#98).
- The tool `opengrok_servers` opens that page too, so that nobody needs a terminal for it. The agent does not get the link (#90).
- `setup` opens the login page if OpenGrok requires a login. Variables that belong to one address, such as `OPENGROK_MCP_API_TOKEN`, are
  not used for saved servers (#98).
- A login is only sent below the address it belongs to. After a redirect to another host, port, path or from `https://` to `http://`, the request has no login (#98).
- File reads have `PROJECT_COPY_MAY_BE_OLD` too, on their first page (#174).
- `NEWEST_COMMIT_UNKNOWN` names projects without `newest_commit_at` in the project overview and in lists of up to 10 projects. Searches, symbol lists and file reads have it if their project has no history (#175).
- The history of a file no longer says that the path is missing if the project has no history.
- Searches in several projects list them in `projects`, and `project` is empty instead of the first one (#177).
- `NO_RESULTS` says if only the default project was searched, and names others (#178).
- The error for `operation=files` or `overview`, if they are off, says how to find files with a search (#179).
- The history of a directory or project has the `files` that each commit changed, up to 10, with `files_total` and
  `COMMIT_FILES_OMITTED` if there are more (#156). For a directory, these are the files in it.
- `PROJECT_COPY_MAY_BE_OLD` names projects in the project list whose newest commit is more than 30 days older than the index (#157).
  Searches and symbol lists have it too, if the results on the first page are all from one such project.
- `setup` says which functions are missing or limited because OpenGrok refused the login, and saves the connection if searches work (#159). `opengrok://capabilities` has `LOGIN_REFUSED` for
  them, instead of advice to set a token that is already set, and `LOGIN_REQUIRED` if none is set (#160).
- The error for a path that a read, an outline or history does not find names it and the date of the newest commit in the copy, says how to check it, and that a file path can be that of a directory (#162).
- The error for an operation that is off says so, instead of calling it invalid.
- `total_results` says how many results a search or symbol list has, if all are on the page. `total_hits` counts files (#163).
- Entries of `gated` in `opengrok://capabilities` have the `operations` that need the missing capability (#164). In `tools`, each memory tool has
  its own entry. Before, all five were operations of `memory_set`.
- `remaining_in_files` says how many results the files of a page have left, in searches and symbol lists. `total_hits_unit` comes directly
  after `total_hits` (#152).
- `find` says how to list the files that use a symbol if references in a few files fill the page, with the
  new warning `REFERENCES_IN_FEW_FILES` (#153).
- `COMMITS_PER_FILE_LIMITED` names files for which OpenGrok returned only some of the matching commits. Before, nothing
  said that they can be missing (#151).
- `COMMON_WORDS_IGNORED` names the words of a commit search that OpenGrok ignores, such as `the` (#151).
- `SORT_DATE_IS_FILE_TIME` says what `sort=date` sorts by (#120).
- The server sends instructions that tell agents when to use OpenGrok and in which order, for the tools of the
  active surface. Every tool has a `title` (#83).
- `newest_commit_at` is the date of the newest commit in the indexed copy of a project, in the overview and in lists of up to 10
  projects. An empty search in one project says it too (#121).
- Outlines have the parameters of Go methods, and their type in `receiver` (#146).
- `FIRST_MATCH_ONLY` suggests a search for one word, which returns every line, if the phrase has one name
  before a parenthesis, such as `client.Do(` (#145).
- `start_line` and `end_line` read a part of a file, with `operation=file` and the file tools of the
  other surfaces. A range that cannot be read returns `INVALID_LINE_RANGE` (#86).
- `path_exclude` and `path_prefix` work in every symbol operation, on all surfaces (#136).
- Commits have links. In the history of a file, `url` shows what each commit changed in it. In a
  commit search, `citation.url` shows the file as the commit left it, not the current version (#138).
- `opengrok_read` with `operation=outline` (`get_file_outline`, `file.outline` in the
  gateway) lists the name, kind, signature and line of what a file defines, 100 per page
  (#71).
- `opengrok_read` with `operation=history` (`get_file_history`, `file.history` in the
  gateway) lists the commits that changed a file, a directory or the project, 10 per page, without email
  addresses (#72).
- The project list and `opengrok://capabilities` say when OpenGrok last updated its index, in
  `index_updated_at`. It covers the whole server, not a single project (#73).
- `opengrok-go-mcp setup <address>` tests the connection and login, lists the projects and
  saves the address, default project, certificate and TLS settings in
  `~/.config/opengrok-go-mcp/config.json`, which the server then reads in every MCP client.
  It never writes a login to the file. It is optional: if `OPENGROK_MCP_BASE_URL` is
  set, the file is not read (#82).
- `--version` prints the version. It is the release number with `go run ...@version` and
  `go install` too, which reported `dev` before (#82).
- `OPENGROK_MCP_CA_FILE` trusts the certificates in a PEM file in addition to the
  system's, so a private authority or self-signed certificate no longer needs
  verification turned off. `OPENGROK_MCP_ALLOW_LEGACY_TLS=true` allows TLS 1.0 and 1.1 and
  outdated ciphers. The defaults stay strict, and turning off verification does not allow
  outdated TLS. When a connection fails on a certificate or TLS version, the error names
  the setting to try. Startup logs a warning when a login is sent over plain HTTP (#76).
- `OPENGROK_MCP_API_TOKEN` accepts a plain login, `Basic user:password`. Before, it had to be
  base64-encoded, and the plain form was sent as is and rejected. Encoded logins are sent
  unchanged (#77).
- `OPENGROK_MCP_BASE_URL` accepts the address of the OpenGrok start page, such as
  `https://host/source/`, and adds `/api/v1` itself. Nothing changes if
  `OPENGROK_MCP_WEB_BASE_URL` is set. Connection errors name the full API address that was
  tried (#78).

### Changed

- The README starts with the plugin, and describes the setup by hand for other clients. It has a short benchmark of 0.7.1 and 0.8.0.
- Updated the MCP Go SDK to v1.9.1, `jsonschema-go` to v0.4.4 and `golang.org/x/net` to v0.65.0.
- The schema of each operation has the `type` of its fields and the `items` of lists, for clients that read only that part (#189).
- The first tool list has only the operations that work, if OpenGrok answers within 300 ms (#189).
- Calls no longer wait for a new index time or newest commit date if an older one is known. It is refreshed in the background (#189).
- `description` in the project overview is the first line of the commit message, up to 120 characters (#189).
- The instructions say to skip the project list if the project is known (#189).
- **Breaking:** left out members of a symbol, such as struct fields, have the new warning `MEMBERS_OMITTED`.
  `PARAMETERS_OMITTED` is only for parameters (#154).
- `find` returns a type as `definition` if one has the name, before methods, fields and constants (#116).
- `operation=read` (`search_and_read`) reads files in parallel, up to `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY` at once (#74).
- **Breaking:** `page` and `total_pages` are left out when the matches in the files of one page take several
  responses. Before, each of them said page 1 of 1. `total_pages` is also left out if nothing matched (#144).
- **Breaking:** `line_number` is left out instead of 0, and `snippet` instead of `...`, for files, commits and
  lines that are not known. The `line_number` of a whole-file read is left out too (#147).
- **Breaking:** with the `economy` profile, the default, lists, outlines, histories, overviews and file reads have no
  joined `warning` next to `warnings`, as compact searches already did, and file reads and outlines have only `citation.url` (#147).
- `AUTO_QUOTED_QUERY` is one short sentence if the search found something (#147).
- Descriptions say that a reference search includes the definition and how to recognize it, and where the
  link to the change of a commit is (#148, #149).
- **Breaking:** each line of `content` starts with its line number and `|`, as in `12|text`, in file reads,
  search-and-read, `find`, the `context` of search results and file resources. File reads return the plain
  text with `line_numbers=false`; elsewhere, remove everything up to the first `|` (#95).
- **Breaking:** `search_and_read` returns lines that several matches share only once. The other
  results have an empty `content` and `same_content_as_line`, the line of the result that has
  them (#137).
- **Breaking:** fields that say nothing are left out: `kind_matches_on_page` without a `kind`,
  `annotations_available` without `include_annotations`, and `display_url` and `raw_url` of a file
  read without links (#139, #140).
- Errors for an unknown field start with the right one, such as `Use page_size instead of limit.` The full
  surface now returns `UNKNOWN_FIELD`, `MISSING_REQUIRED_FIELD` and `INVALID_FIELD_TYPE` like the
  compact one. The gateway does too. **Breaking:** it ignored unknown fields in a payload before (#86).
- **Breaking:** search results with `response_mode=compact`, the default, no longer repeat the
  location. `result_id`, `resource_uri`, `symbol`, `attribution_source`, `citation.title`,
  `citation.line`, `citation.markdown` and the legacy `warning` are left out. `project` is only at
  the top level if all hits share it. A search with 20 hits is 60% smaller. Use
  `response_mode=full` for all fields. Fields that were `null` (`symbol`, `raw_url`) are left out in
  both modes (#87).
- `include_links=true` now also works with `response_mode=compact`, in `operation=read` and for the
  definition of `find` (#87).
- The compact tool definitions are half the size. Each field is described once instead of once per
  operation, in shorter text (#75).
- `page_size` states its configured default and maximum in every tool that has it (#134).
- `find` returns the `project` that was searched (#87).

### Fixed

- If the credential store cannot be read, `AUTH_REQUIRED` says that a login is saved and how to use it again, and the log has the reason. Before, it said that none is configured.
- The page for servers offers to connect anyway, after a warning, if the certificate of OpenGrok cannot be verified or it only supports outdated TLS. Before, that needed a setting in a closed part of the form. Errors for a saved server name this page instead of a command, if the page can be opened.
- The release archives contain `THIRD_PARTY_NOTICES`, with the licenses of Go and of the libraries in the program. Before, they only had the license of this project.
- A file that is not found no longer suggests checking the web address once a file has been read from that server (#180).
- The error for the history of a whole project no longer asks to check a file path or query that the call did not have (#170).
- A commit search for several words only returns commits that have all of them, with the new warning
  `COMMITS_WITHOUT_ALL_WORDS`. Before, one word was enough (#151).
- Simultaneous project lists no longer look up the newest commit of a project twice now and then.
- The description of symbol lists says that types declared inside functions can be missing, because ctags leaves them
  out (#122).
- `query` in search responses is what was sent, without the `path_exclude` and `path_prefix` that the
  server adds (#141).
- `page_size` counts commits in a commit search, not their files. Before, `PAGE_SIZE_TRUNCATED` could promise
  more commits when only more files of the same one followed.
- `INVALID_CURSOR` says how to continue. The description of `tokenized` and an empty search say that all words
  must be in the file.
- An empty commit search suggests another form of the word or a wildcard, and how to find the commit
  behind a line of code (#142).
- **Breaking:** a commit search returns one result per commit instead of one per file. The new
  `other_files` has the rest of its files on that page, and `COMMITS_SPAN_PAGES` says when a commit
  can be on other pages too. Commits are cut at 2000 characters, with
  `COMMIT_MESSAGES_SHORTENED` (#117).
- `path_prefix` with a file name, such as `cursor.go`, no longer also returns `cursor_test.go`, and a
  leading slash is accepted. A cursor from an earlier version for a search with `path_prefix` returns
  `INVALID_CURSOR`. Repeat the search without it.
- Commit searches no longer return the email addresses of authors (#133).
- Definition searches and symbol lists leave out lines that only have the symbol as the name or
  type of a parameter, or are fields of it, with the new warning `PARAMETERS_OMITTED`, and give methods their real
  `kind`. Before, a search for `Error` on OpenGrok 1.14.14 also returned the fields of the struct
  (#118). Reference searches return the same kinds, and no fields on lines without the name.
- Snippets no longer contain text that is not in the source, such as `Codemcpserver.Error`, in any
  search. They have the source line, or are left out if it is not available (#118).
- A cursor from an earlier version for a search with `max_hits_per_file` can return
  `INVALID_CURSOR`. Repeat the search without it.
- A search with `defs:` or `refs:` says that it returns all lines with the name, not only
  definitions or references, with the new warning `INLINE_FIELDS_PICK_FILES` (#130).
- `LINE_NUMBER_UNKNOWN` no longer advises to look for the line if the query has only filters such
  as `date:` (#123).
- `LARGE_SYMBOL_LIST` suggests a larger `page_size` and `file_type` instead of `kind`, which saves no calls. It is
  only sent on the first page (#131).
- **Breaking:** the gateway no longer has the operations `memory.set`, `memory.get`,
  `memory.list`, `memory.delete` and `memory.clear`. As documented, memory is on the full surface
  only (#124).
- `total_references` in the result of `find` counts files. The new `total_references_unit` says
  so (#126).
- `EXPANSION_BUDGET_HIGH` no longer appears for context that was asked for with
  `expand_context: true`, or for less than 4 KB (#127).
- An empty search with a regex, and the tool descriptions, say that a regex must match one
  whole word (#128).
- A search for two words near each other, such as `"type interface"~5`, returns the line. Before,
  `LINE_NUMBER_UNKNOWN` promised positions that no search returned.
- Project errors name a tool that exists on the active surface and list up to 50 known
  projects. They mention a default project only if one is set (#84).
- `HIGH_HIT_COUNT` no longer tells symbol searches to use filters that they do not accept.
- The examples in the usage guide work. Before, some were rejected or found nothing (#88).
- Symbol lists return at most `page_size` symbols. Before, they returned every symbol of up to
  `page_size` files. The rest follow through `next_cursor`, with a `PAGE_SIZE_TRUNCATED`
  warning, so a list without `page_size` can take more calls.
- A `page_size` above the maximum returns a `PAGE_SIZE_CAPPED` warning. Before, it was lowered
  without one.
- `path_prefix` limits searches with `mode=path`. Before, it was ignored without a warning,
  so files outside it were returned. Descriptions no longer call it a substring: it matches
  whole directory or file names.
- Empty searches no longer look like proof that the code does not exist. `NO_RESULTS` says
  when the index was last updated and what may be too strict: a whole word, a case-sensitive
  symbol name, a phrase or a filter. `FILE_TYPE_NO_MATCH` is only sent for unknown file
  types (#85).
- Searches say what they count: `total_hits_unit: "files"`, and `total_pages_is_minimum: true`
  when lines that match in the same file can make the walk longer than `total_pages`. The
  warnings for many hits and for `kind` filters no longer call files hits or definitions (#94).
- **Breaking:** the warning `DATE_IGNORED_OUTSIDE_HISTORY` is gone. It was wrong: `date:`
  filters full-text searches, by the time of the file on the server, which can be later
  than its last commit. Inline fields (`date:`, `-path:`, `hist:`, `defs:` and so on) are searched as text in every other mode, history included,
  and the new warning `INLINE_FIELDS_SEARCHED_AS_TEXT` says so and how to search commits by
  date. Descriptions and docs no longer claim the opposite (#97).
- `read` and `find` keep indexed hits when the file cannot be read.
  `FILE_READ_FAILED` counts each unreadable file once, and `find` no longer
  reports an indexed definition as missing (#66).
- A number, boolean or duration that is not valid, such as
  `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY=yes`, is now reported as a wrong setting with the
  variable's name and the accepted form. Before, the default was used without a word.
  **This can stop a setup that started before**: tools return `CONFIG_INVALID`, and in HTTP
  mode the server exits. An invalid `DEBUG` only logs a warning, because other programs
  use that name too. The `explicit overrides` line in the log lists every variable in
  effect, and no others (#80).
- The setup examples in the README work when copied. The Codex one stopped Codex from
  starting. Cursor and VS Code have their own examples, OpenCode's uses the current
  layout, and the Go badge shows 1.26. `docs/example.json`, whose token was refused, is
  gone: the README covers it (#81).
- Phrase searches that OpenGrok answers without a line number, such as
  `if err != nil {`, now return the line and source text of the first match in
  each file, and `operation=read` returns its content. Code search reads up to
  `OPENGROK_MCP_MAX_EXPANDED_FILES` files per page to do this, for at most 3
  seconds. New warnings:
  `FIRST_MATCH_ONLY` when a file contains more matches, and
  `LINE_NUMBER_UNKNOWN` when a position could not be found (#58).
- Citation titles of file-level results no longer end in `:0`.
- Queries copied from code, such as `map[string]any`, `fmt.Errorf(` or
  `git commit --allow-empty`, are now searched as exact phrases instead of
  failing with `QUERY_PARSER_FAILED` or matching their words separately. This
  includes single tokens with punctuation: `http.Client` now finds that text, not
  every line with `http`, `.` or `Client`. Deliberate Lucene syntax is still
  sent as written, except that `!word`, boosts (`word^2`), unknown field names and
  wildcards across a dot or hyphen (`strings.Trim*`, which never matched) now
  count as code, as does a space after `type:`, `date:` or `project:` unless a
  range follows. A leading `*` next to another word is
  a pointer (`return *param`): write `cursor AND *Service` for a wildcard. Write
  `-"10"` to exclude a number of one or two digits. New warning:
  `LOOSE_WORD_SEARCH` when a query is sent as written and its words, or the parts
  of a name such as `http.Client`, match separately (#59).
- `path_exclude` now leaves out what its description promises. A plain word such as
  `test` excludes every path with a name that contains it, not only names equal to
  it. Values with a slash, such as `internal/mcpserver`, no longer fail with
  `QUERY_PARSER_FAILED`. Extensions and patterns such as `.go`, `*.pb.go` and
  `_test.go` now work, `*.{js,ts}` lists alternatives, and apart from a `/regex/` no
  value is read as Lucene syntax. A value that starts with `!` fails with the new
  error code `INVALID_PATH_EXCLUDE`.
  It also works in definition, reference and history mode, where OpenGrok searched
  for the exclusion as text. New warning: `PATH_EXCLUDE_MATCHES_PROJECT` when a value
  also matches a project name and so leaves out more than intended (#60).
- Snippets now contain the source text instead of HTML: `2>&1`, not `2&gt;&amp;1`.
  The `<b>` tags that OpenGrok puts around matches are removed, so a `<b>` in a
  snippet is part of the source. Clients that decode entities or look for `<b>` to
  find the match must stop doing so (#61).
- `sort=date` and `sort=path` now apply to the whole result set, on OpenGrok 1.14.5
  or later. Before, `date` was refused and `path` sorted each page by itself. With
  several projects, `path` now sorts by project first. Startup checks that the server
  really sorts; if not, `SORT_UNSUPPORTED` is returned, now also for `path` with more
  than one page. Cursors carry the sort order: repeat the same `sort` with each
  cursor, or the call fails with `INVALID_CURSOR` (#62).
- The suggestion of a `QUERY_PARSER_FAILED` error now names the character or operator
  that probably caused it and shows the quoted form, and the error no longer says
  twice that the query could not be parsed (#63).
- The server now connects at once and checks OpenGrok in the background, so an agent
  learns why OpenGrok cannot be used. Before, a wrong setting or an unreachable
  OpenGrok ended the process, and a missing login hid the search tools. Now every
  tool returns `CONFIG_INVALID`, `OPENGROK_UNREACHABLE`, `OPENGROK_API_NOT_FOUND` or
  `AUTH_REQUIRED` with the cause and the setting to change. Each call checks again, so
  the tools work without a restart once OpenGrok is reachable. All tools are listed at
  first; those that OpenGrok does not support disappear after the check and return
  `TOOL_UNAVAILABLE` if called. Over HTTP the process still exits on a wrong setting,
  but no longer when OpenGrok is unreachable. An OpenGrok address that is not a valid
  `http://` or `https://` address is now refused (#79).

- Listing files in a subdirectory now returns its entries instead of none. Paths and
  resource links in listings and in the project overview are relative to the project:
  `src`, not `/platform/src`, so they work in read calls. The overview's `top_dirs` and
  `top_files`, which were always empty, are filled in. Slashes around the requested path
  are ignored, and one that leaves the project fails with `INVALID_FILE_PATH` (#67).

- `include_annotations=true` returns blame data: the revision, author, date and summary for
  the returned lines, grouped by revision and without email addresses. Before, it returned
  none and still set `annotations_available`. If OpenGrok has none or takes longer than 5
  seconds, the read succeeds with the warning `ANNOTATIONS_UNAVAILABLE` (#69).
- Finding a symbol with its references says when there are several definitions: it adds
  `definition_count`, up to 10 `other_definitions` and the warning `AMBIGUOUS_SYMBOL`.
  Before, it returned the first and did not mention the rest. Parameters no longer count
  as definitions (#65).
- Listing symbols returns the `name` of each symbol, and `kind=func` finds functions with
  parameters, which were listed as `argument`. `func` and `function` match each other, and
  `method` matches OpenGrok's `method in Engine`. This takes one more request to OpenGrok
  per file on the page, unless `symbol` is a plain name. If definitions cannot be read, the
  new warning `SYMBOL_NAMES_UNAVAILABLE` says so (#64).
- File listings and the project overview no longer include the email address of the last
  commit's author.
- An operation that is off fails with one clear message that says how to enable it, and the
  compact tool descriptions say what `opengrok://capabilities` really contains.
- File listings and the project overview leave out the `.git` directory, which OpenGrok lists
  but does not index. The overview of a git project spent its requests on it and called
  itself incomplete.
- The project overview counts the files, directories and languages of the whole project,
  not only of its root directory. It reads up to 200 directories, for at most 5 seconds,
  which means one request to OpenGrok for each; beyond that the counts are minimums, with
  `truncated=true` and a `FILE_LIST_TRUNCATED` warning. `top_dirs` and `top_files` hold at
  most 50 entries each (#68).


## [0.7.1] - 2026-12-16

### Fixed

- Search tools reject unknown explicit project scopes with `UNKNOWN_PROJECT`
  when the server has a known project list, including when project selection is
  optional. Update requests that use retired or misspelled project names.
- Search results whose indexed line is beyond the end of a fetched file keep
  the indexed hit and return a file-level citation with `STALE_SEARCH_HIT`.
  Hits with uncertain project attribution emit `ATTRIBUTION_UNCERTAIN` and omit
  source links and context windows.
- Compact code search still returns `UNKNOWN_FIELD` for `max_results` and now
  suggests `page_size` in the structured error and text response.

### Security

- Upgraded the CI and release toolchain to Go 1.27.5 and `golang.org/x/net` to
  v0.64.0 to address advisories reported by the pinned vulnerability scan.

### Changed

- Updated the MCP Go SDK to v1.9.0.

### Removed

- Repository-only clutter with no runtime effect: vendored Spec Kit commands for
  Copilot, OpenCode, and Codex, generic Go agent skills, shipped feature specs,
  `ROADMAP.md`, process docs, the pre-push hook, and the README eval-table
  generator. Spec Kit keeps the constitution and spec/plan/tasks templates.

## [0.7.0] - 2026-11-23

### Security

- Updated `golang.org/x/net` from v0.55.0 to v0.63.0 for security fixes.
- CI and tagged releases run `govulncheck` v1.10.0 with Go 1.27.4, the same
  Go patch used to build the release archives.

### Changed

- **Source builds require Go 1.26.0 or later.** Update the Go toolchain used by
  `go run`, `go install`, or source builds. You can also point your MCP client
  at the prebuilt binary on systems with an older Go installation.
- **Tagged releases verify the archives before publishing.** The workflow
  requires the pinned vulnerability scan, the race suite, all four eval reports,
  and MCP smoke tests against the staged macOS arm64 and Windows amd64 archives.
- **The eval suite builds the server once per invocation.** Race runs instrument
  the server subprocess and report subprocess failures to the test suite.
- Dependabot checks Go modules and GitHub Actions weekly. Repository alerts and
  security updates are enabled.

### Fixed

- **Compact tool field descriptions identify which operations accept each field.**
  `opengrok_search` documents `page_size` for search pages and `max_results`
  for the number of matches selected for context with `operation=read`.

## [0.6.3] - 2026-10-11

### Security
- **Release binaries are built with Go 1.26.** CI and the release workflow
  used Go 1.25, which has no fix for four `net/http` advisories (GO-2026-6611,
  GO-2026-6612, GO-2026-6613, GO-2026-6617 — HTTP/2 server crash and CPU
  exhaustion, HTTP/1 connection desynchronization) that are reachable in HTTP
  mode; they are fixed in Go 1.26.9. CI's `govulncheck` did not flag them
  because it analyzed the newer toolchain it switched to, not the one the
  binaries were built with. The module still requires Go 1.25+ for
  `go run`/`go install`; those builds use the caller's toolchain.
- **Rejected credentials no longer lock directory accounts.** Startup sent five
  or six requests with credentials OpenGrok had already rejected, then exited,
  so MCP clients restarted it — each request a failed LDAP/AD login, enough to
  lock the account. Now the first response rejecting the credentials (a 401
  with a `WWW-Authenticate` challenge for the scheme sent, or any 401 from
  search) stops all traffic for the life of the process. The server stays up
  and every tool returns the new `AUTH_REJECTED` error, telling the agent to
  have the user fix the token (or reset the password to match it) and restart
  the server. A bare 401 from another endpoint (OpenGrok's per-endpoint API
  token check) does not count. Nothing changes when no credentials are set.
- **`file_path` values with a `..` segment are rejected.** Such a path could
  resolve outside the requested project (and its allowlist); it now fails with
  the new `INVALID_FILE_PATH` error before any request is sent. Names that only
  contain dots (`..hidden`, `a..b.txt`) are unaffected.
- **A forged projects cursor can no longer crash the server.** An unsigned
  cursor with a huge `page_size` overflowed `offset+page_size` in
  `list_projects`; the decoded page size is now capped at the server's page
  size.
- **Negative `lines_before`/`lines_after` no longer crash the server.**
  `search_and_read` passed negative values to the window extractor, which
  panicked on inverted slice bounds and killed the process. Negative values now
  mean zero context lines, matching `get_file_context`.

### Changed
- **Line-centred context windows are capped at 500 lines** (one page of a paged
  file read). `before`/`after` on file context and `lines_before`/`lines_after`
  on search-and-read could return a whole file (up to 32 MiB) in one response.
  When the cap bites, the smaller side keeps its full span. Capped file-context
  windows set `truncated: true` with a `hint`; search-and-read adds the new
  `CONTEXT_WINDOW_CAPPED` warning.
- **`search_and_read` fetches each file once per call** instead of once per
  matching line.
- **`max_hits_per_file` applies to the whole file window before paging**, and
  the pagination cursor carries it (like `page_size`), so later pages keep the
  value the walk started with.

### Fixed
- **JSON source files are no longer read back as empty.** `FileContent` decoded
  every response as a `{"contents": ...}` envelope, so files such as
  `package.json` returned `""` (and a file with a top-level `"contents"` key
  returned that value). The envelope is now unwrapped only when the API
  response is labeled `application/json` and the key is present; `/raw`
  fallback bodies are returned verbatim.
- **`search_and_read` `max_results` no longer skips results.** The page was
  trimmed to `max_results` after `next_cursor` had already advanced past the
  untrimmed page, so the trimmed results were unreachable while
  `PAGE_SIZE_TRUNCATED` said they were "NOT lost". `max_results` now caps the
  lines per call inside the search, before the cursor is minted, and
  `PAGE_SIZE_TRUNCATED` names the limiting field.
- **`max_hits_per_file` no longer repeats a file across pages.** The cap ran
  after each page was cut, so a line-dense file resurfaced on every page of its
  window and the truncation count included discarded lines.
- **Raw-file fallback paths are escaped.** File names containing `#`, `?`, `%`
  or spaces truncated, split or broke the `/raw` fallback URL.
- **`opengrok_read` errors keep their structured `error_code`.** Its handler
  declared a concrete output type, so go-sdk replaced the error body in
  `StructuredContent` with an empty file result and agents saw the error only
  as text.
- **Result counts are consistent.** `search_and_read` `results_on_page` no
  longer counts files that failed to read; `cross_project` references now set
  `results_on_page`; `find` (symbol and references) now returns `total_hits`
  and `results_on_page` alongside `total_references`.
- **`page_size` descriptions no longer say paging loses results.** Search
  schemas told agents that lines beyond `page_size` were "dropped and not
  reachable by paging"; they now point to `next_cursor`. `list_files` gets its
  own entry-based wording.

### Compatibility Notes
- No breaking changes and no new environment variables or defaults.
- New error codes `AUTH_REJECTED` and `INVALID_FILE_PATH`; new warning code
  `CONTEXT_WINDOW_CAPPED`.
- New `find` output fields `total_hits` and `results_on_page`;
  `total_references` is kept with the same value as `total_hits`.
- `search_and_read` `results_on_page` now always equals `len(results)`.
- Compact `opengrok_read` no longer advertises an `outputSchema`, matching the
  other compact tools; successful `structuredContent` is unchanged.
- The 500-line context-window cap is not configurable; page through the file
  (`opengrok_read` without `line_number`) to read more.
- With rejected credentials the server now stays up instead of exiting at
  startup with "no search capabilities are available".
- Search cursors minted by earlier versions still decode; they carry no
  `max_hits_per_file`, so the request's value is not applied on later pages of
  such a walk.

## [0.6.2] - 2026-09-09

### Fixed
- **Reference searches now use OpenGrok's REST API `symbol` parameter.** The
  server previously sent the legacy web-UI `refs` parameter to `/api/v1/search`,
  which returned HTTP 400 on affected OpenGrok instances and disabled
  `search_symbol_references` during capability probing.

## [0.6.0] - 2026-08-01

### Security
- **Upgraded `modelcontextprotocol/go-sdk` from v1.4.0 to v1.7.0**, which clears
  two HIGH advisories affecting v1.4.0: `GHSA-89xv-2j6f-qhc8` (CVE-2026-33252,
  cross-site tool execution against Streamable HTTP servers without inbound
  auth) and `GHSA-q382-vc8q-7jhj` (null-Unicode JSON parsing).
- **HTTP transport now verifies request origin explicitly.** The SDK applied
  cross-origin protection by default in v1.4.1–v1.5.0 but made it opt-in again
  in v1.6.0, so the handler now passes its own `http.CrossOriginProtection`.
  Browser cross-origin `POST` requests to `/mcp` are rejected with `403`.
  Non-browser clients (no `Origin`/`Sec-Fetch-Site` header) are unaffected.

- **Cursors are always signed in HTTP mode.** When `OPENGROK_MCP_CURSOR_SECRET`
  is unset and the transport is HTTP, the server generates a random 32-byte
  process-local HMAC key at startup instead of leaving cursors unsigned. Over
  HTTP a cursor is an attacker-reachable blob, so unsigned was the wrong
  default. Cursors signed with a generated key are invalidated on restart and
  are not valid across replicas — set `OPENGROK_MCP_CURSOR_SECRET` explicitly
  for either. Stdio behavior is unchanged (unsigned, with the existing startup
  warning). Implements ROADMAP item 001, Option A.

### Fixed
- **Search paging no longer drops results.** OpenGrok pages by file while
  `page_size` caps returned lines, so line matches beyond the cap inside an
  already-fetched file were discarded and unreachable by any cursor — a
  `page_size` of 2 over a query with 85 line matches in the first two files
  surfaced 2 and lost 83. Cursors now carry a line offset that resumes inside
  the file window, so a full walk yields every matching line exactly once
  (verified live: 910 results, 910 unique, 0 duplicates, matching the corpus).
  Previously minted cursors decode with a zero line offset and stay valid.
  `total_pages` counts file pages and is therefore a lower bound on a full
  walk — stop on a null `next_cursor`, not on `total_pages`.
- **Identical searches now return identical results.** The OpenGrok response was
  decoded into a map and ranged over directly, so Go's randomized map iteration
  reordered results on every call; combined with page truncation, the same query
  returned different hits run to run. The decoder now records and follows
  OpenGrok's emission order, preserving relevance ranking.
- **`PAGE_SIZE_TRUNCATED` no longer reports data loss.** Same code, same
  trigger, but it now states the surplus lines are reachable via `next_cursor`
  instead of implying they were dropped.
- **`expand_context` is no longer silently ignored.** Expansion was skipped
  whenever `response_mode` resolved to `compact`, which is the default under the
  economy profile — so an explicit `expand_context: true` had no effect on a
  stock server. An explicitly passed `expand_context` now outranks the compact
  default. Omitting it still keeps economy responses lean.
- **Search modes the instance cannot serve report a capability gap, not a parse
  error.** OpenGrok answers `400` both for an unparseable query and for a mode it
  does not serve. When startup probing already found the mode unavailable, the
  new `SEARCH_MODE_UNSUPPORTED` error says so instead of offering query-syntax
  advice that cannot help. Genuine parse failures still return
  `QUERY_PARSER_FAILED`.
- **`file_type` documents that it takes an analyzer name, and warns when it
  matches nothing.** `file_type` maps to OpenGrok's `type` parameter, which wants
  the analyzer name (`golang`), not the extension (`go`). A wrong value is not an
  upstream error — it silently returns zero hits. The schema now says so, and a
  new `FILE_TYPE_NO_MATCH` warning fires when a `file_type` filter yields no hits.
- **Snippets no longer leak OpenGrok's `<html>` marker.** For struct-field
  definition hits OpenGrok returns a synthesized symbol+scope string prefixed
  with `<html>` rather than the source line. The marker is stripped; `<b>` match
  highlighting is preserved.
- **Tool errors now carry their remediation in the text content.** The
  `suggestion` field (which valid fields to use, what to change) was only
  present in `structuredContent`. Many MCP clients never forward that to the
  model, so an agent hitting e.g. `UNKNOWN_FIELD` saw only `Unknown field
  "max_results" for operation "code".` with no indication that `page_size` was
  the field it wanted. `suggestion` is now appended to the text content.
  `structuredContent` is unchanged.

### Added
- **`results_on_page` on every paginated response.** `total_hits` is OpenGrok's
  count of matching **files**, but code-search results are one per matching
  **line**, so `len(results)` could exceed `total_hits` with no way to tell from
  the response. `results_on_page` always equals `len(results)`, making the two
  units reconcilable. OpenGrok reports no global line count (`resultCount` is
  constant regardless of how much is fetched), so there is deliberately no
  global counterpart. `total_hits` semantics are unchanged — this is additive.
- **Compact schemas mark fields that only some operations accept.** The
  top-level property bag is the union of every operation's fields (so strict
  clients stop stripping them), while each `oneOf` branch rejects fields it does
  not own. Six such fields — `max_results`, `lines_before`, `lines_after`,
  `expand_context`, `sort`, `max_hits_per_file` — now carry an
  `(operation=... only)` note, so agents stop discovering ownership by rejection.
  Costs ~1,800 bytes on `tools/list`.

### Changed
- **`page_size` documents that paging is file-based while it caps lines.**
  OpenGrok pages by file; `page_size` caps returned line results. Line matches
  beyond `page_size` inside an already-fetched file are dropped and cannot be
  reached by paging — raise `page_size` instead. Behavior is unchanged; this
  documents a pre-existing defect now tracked in `docs/limitations.md`.
- **`tools/list` now emits `"idempotentHint": false` on every tool.** The SDK
  dropped `omitempty` from `ToolAnnotations.IdempotentHint` in v1.7.0. Read-only
  annotations are otherwise unchanged.
- **List results carry SDK-emitted `ttlMs` and `cacheScope` fields** (SEP-2549
  cache hints, `ttlMs: 0` / `cacheScope: "public"`). These are protocol-level
  fields written by the SDK, not part of this server's tool contract.

## [0.5.1] - 2026-06-30

### Fixed
- **Compact tool schemas now work with strict MCP clients.** Per-operation input
  fields such as `query`, `symbol`, `file_path`, and `line_number` are declared
  at the top level of compact tool schemas as optional properties, while
  operation-specific required fields and validation remain enforced by the
  existing `oneOf` branches. This prevents clients that ignore nested `oneOf`
  properties during argument filtering from dropping required fields before the
  server receives the call.

## [0.5.0] - 2026-06-25

### Changed
- **Auto-quote note is informational, not a nudge to opt out.** The
  `AUTO_QUOTED_QUERY` warning and the `query`/`tokenized` schema text no longer
  frame `tokenized=true` as "opting out"; they state that the exact-phrase match
  is the default and usually the most precise result for code, and that
  `tokenized=true` is only for broader independent-term matching. Prevents agents
  from switching to tokenized before inspecting the phrase results.
- **`MISSING_REQUIRED_FIELD` also flags unrecognized fields** in the same error
  (message plus `details.unknown_fields`). Calling `opengrok_read` with
  `offset`/`limit` and no `file_path` now reports both causes at once, and the
  `opengrok_read` description clarifies there is no `offset`/`limit`: page a
  truncated file with `cursor` (from `next_cursor`) and read a slice with
  `operation=context`.
- **Compact tool descriptions** are now grounded by a claim registry and include
  explicit claim IDs for OpenGrok's text+ctags/non-AST nature, supported syntax,
  unsupported pitfalls, examples, and the configured default project.
- **Compact schemas no longer strip optional field descriptions.** Field docs on
  compact now match the full surface; token benchmarks report schema size as a
  secondary anomaly check and gate on cost per successful task.
- **Search diagnostics are opt-in.** Response `diagnostics` blocks are omitted
  by default and appear only when `OPENGROK_MCP_DIAGNOSTICS=true`.
- **Tool errors are more specific.** Compact validation failures now return
  structured `ToolErrorBody` values with `suggestion` and concrete codes such
  as `UNKNOWN_OPERATION`, `MISSING_REQUIRED_FIELD`, `INVALID_FIELD_TYPE`,
  `UNKNOWN_FIELD`, and `QUERY_PARSER_FAILED`.
- **Capability manifest (`opengrok://capabilities`)** now pins `interface_version`
  (`ergonomics-1`), emits `project_catalog.project_required` and nullable
  `default_project`, and generates tool `summary` strings from enabled
  operations only (gated families no longer oversold).
- **Compact tool descriptions** use capability-aware lead sentences and center
  token economy on `OPENGROK_MCP_AGENT_PROFILE` instead of `response_mode=compact`
  disambiguation prose.
- **Search responses** with auto-expanded context may emit `EXPANSION_BUDGET_HIGH`
  when expansion bytes exceed ~50% of page payload; `expansion.expanded_context_bytes`
  is always reported when expansion runs.
- **Default `OPENGROK_MCP_AGENT_PROFILE` is now `economy`** (lean payloads, no auto
  context expansion). Set `rich` to restore prior default behavior. Per-call
  `expand_context`, `response_mode`, and `include_links` still override.
- **`response_mode=compact`** now omits only redundant URL/title fields and
  skips context expansion; `citation` is always preserved. Dead fields
  (`column_number`, `score`, empty `metadata`) are no longer emitted on search
  results.
- **Default tool surface is now `compact`** (four consolidated tools with typed
  per-operation schemas). Set `OPENGROK_MCP_TOOL_SURFACE=full` to restore the
  previous fine-grained tool set unchanged.

### Added
- **`citation.markdown`** output field on every search, symbol, and file result —
  a ready-to-surface `[title](url)` clickable link, present only when a URL is
  available; tool descriptions (compact and full) nudge agents to surface it so
  users get clickable source citations instead of bare or dropped URLs.
- `OPENGROK_MCP_DIAGNOSTICS`: optional debug switch for internal search
  diagnostic counters in responses. Default is off.
- Live conformance coverage for registry-backed query-syntax claims, plus
  Pass^k trajectory evals and cost-per-successful-task token reporting.
- `OPENGROK_MCP_AGENT_PROFILE` (`economy` | `rich`): bundles default expansion,
  response detail, and link fields; per-call overrides win. Default is `economy`.
- `opengrok://capabilities` resource: runtime tool/gate manifest for cold agents.
- `list_projects` catalog metadata (`catalog_source`, `catalog_is_snapshot`).
- `list_symbols` kind-filter metadata (`kind_filter_active`, `kind_matches_on_page`,
  `total_hits_scope`).
- Trajectory eval suite with deterministic graders; compact `ListTools` byte ceiling
  in `evals/baselines/token_report.json`.
- Compact parity: `opengrok_projects` `files` and `overview` operations; symbol
  work consolidated in `opengrok_symbols` (`find`, `cross_project`, etc.).
- Eval harness runs contract cases on both `full` and `compact` with cross-surface
  equivalence checks.

### Removed
- Compact `opengrok_compound` and `opengrok_memory` tools (use `opengrok_search.read`,
  `opengrok_symbols.find`, or the full surface for memory).

### Migration
- **Default tool surface is now `compact`.** Set `OPENGROK_MCP_TOOL_SURFACE=full` to
  keep the previous fine-grained tools (`search_code`, `read_file`, etc.) unchanged.
- **Default agent profile is now `economy`.** Set `OPENGROK_MCP_AGENT_PROFILE=rich`
  to restore prior auto context expansion and fuller payloads; per-call
  `expand_context` / `response_mode` / `include_links` still override.
- **Diagnostics are opt-in.** Set `OPENGROK_MCP_DIAGNOSTICS=true` to restore the
  `diagnostics` block in responses.
- **Token economy note:** compact `ListTools` roughly doubled (~3.5k → ~6.8k est.
  tokens) because schemas are no longer slimmed and descriptions are
  registry-grounded — a deliberate transparency tradeoff. The benchmark now gates
  on cost-per-successful-task rather than raw schema bytes; reducing description
  cost is a focus for the next cycle.

## [0.4.0] - 2026-06-10

### Added
- **Minimal setup surface:** `OPENGROK_MCP_BASE_URL` alone is sufficient for
  typical instances; projects and capabilities are discovered at startup.
- `OPENGROK_MCP_DISABLE_PROJECT_SCRAPE` opt-out for web-UI project discovery.
- Web-UI project discovery via startup resolution ladder (`configured → api →
  scraped → none`) when the REST project list is unavailable.
- Startup probe failure classification in logs (TLS hostname mismatch with cert
  SAN hostnames, endpoint-restricted vs unauthorized, feature-unsupported).
- Actionable startup log when OpenGrok returns unauthorized responses and no auth
  token is configured.
- Hermetic stdio subprocess eval harness in `evals/` (dataset-driven cases,
  markdown/JSON reports, `go test ./evals/`).
- GitHub Actions CI (`.github/workflows/ci.yml`): full test suite on PR/push;
  README eval summary auto-update on push to `main`.
- GoReleaser release workflow on `v*` tags: cross-compiled binaries for
  linux/darwin/windows on amd64/arm64, `checksums.txt`, SPDX SBOMs, and GitHub
  Release attachments (`.github/workflows/release.yml`, `.goreleaser.yml`).
- `internal/mcpserver/README.md` contributor file map after server split.

### Changed
- **Breaking:** Web-UI project discovery runs by default when the REST project
  list fails (was opt-in via `OPENGROK_MCP_PROJECT_SCRAPE=true`). Set
  `OPENGROK_MCP_DISABLE_PROJECT_SCRAPE=true` to restore the old no-scrape behavior.
- **Breaking:** `OPENGROK_MCP_API_TOKEN` now takes the full `Authorization` header
  value (`Bearer <token>` or `Basic <credentials>`). `OPENGROK_MCP_BASIC_AUTH_TOKEN`
  is removed.
- `OPENGROK_MCP_DEFAULT_PROJECT` is never required at startup; auto-set when
  exactly one project is discovered.
- Startup no longer exits when all search probes are unauthorized without a
  configured token; search tools are capability-gated with auth guidance in logs.
- Split `internal/mcpserver` monolith into per-concern files (non-functional
  refactor; MCP contract unchanged).
- `list_projects` serves the startup-resolved project snapshot consistently with
  search-project validation.
- Default-project validation is deferred until after startup project discovery.
- README client setup: collapsible per-agent configs, released-binary install
  path, CI status badge; trimmed duplicated tool-surface and workflow sections
  (canon remains in `docs/`).

### Fixed
- `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY` now preserves default transport
  behavior including `http.ProxyFromEnvironment` for forward-proxy setups.
- Non-2xx OpenGrok HTTP responses surface as typed `StatusError` for clearer
  probe diagnostics.

### Migration

| Old setup | New equivalent |
|---|---|
| Base URL + default project + auth + `PROJECT_SCRAPE=true` | Base URL + auth (scrape is default) |
| `PROJECT_SCRAPE=false` (default) on restricted instances | `DISABLE_PROJECT_SCRAPE=true` if you want zero web-UI fetches |
| `OPENGROK_MCP_BASIC_AUTH_TOKEN` | `OPENGROK_MCP_API_TOKEN="Basic <credentials>"` |
| Bare `OPENGROK_MCP_API_TOKEN=<token>` (no scheme) | `OPENGROK_MCP_API_TOKEN="Bearer <token>"` |

### Compatibility Notes
- Pre-1.0 release: minor-version changes may still alter tool descriptions,
  documentation, and configuration defaults.
- MCP tool names, schemas, and response shapes are unchanged in this release;
  the `internal/mcpserver` split is a maintainability refactor only.
- Install via `go run …@v0.4.0` or download cross-compiled binaries from GitHub
  Releases (verify `checksums.txt`).

## [0.3.0] - 2026-05-27

### Added
- Automatic search-result context expansion with configurable line windows,
  result/file limits, concurrency, diagnostics, and `minimal` / `default` /
  `maximal` context budgets.
- `list_symbols` for ctags definition inventory, including kind filtering,
  pagination, and cost warnings for broad enumerations.
- `tokenized` and `path_exclude` search parameters, with multiple
  space-separated exclude terms supported.
- Auto-quoting of bare multi-word code queries, with a warning when applied.
- Warnings for `date:` misuse, broad tokenized result sets, heuristic
  cross-project attribution, truncation, and best-effort operations.
- Pagination fields (`page`, `total_pages`, `has_more`, `next_cursor`) across
  search and listing responses.
- `ReadOnlyHint` annotations on all tools.
- Configurable retries, optional in-process response caching, optional cursor
  signing, and context-expansion budget overrides.
- Process-scoped memory tools for stdio sessions.
- Experimental compact and gateway tool surfaces for clients that prefer fewer
  static tools.
- Spec Kit setup: constitution, templates, and contribution-workflow policy.
- Contributor and project documentation: tool contract reference, agent UX
  guide, review checklist, release process, changelog, security policy, PR and
  issue templates, and a documentation source-of-truth map.
- Local-clone and remote MCP client setup examples for OpenCode, Claude Code,
  Codex, and manual HTTP mode.

### Changed
- Default tool surface is now `full`.
- `list_files` pagination now reports `total_files` as `total_hits` for a
  consistent pagination shape.
- `list_symbols` no longer reports a misleading global `filtered_total_hits`;
  responses instead expose normal pagination plus an explicit kind-filter
  warning when filtering is page-local.
- Search and tool descriptions were rewritten to be usable by cold,
  uninitiated agents without relying on repository-specific context.
- OpenGrok structural-query guidance now explicitly separates full-text/ctags
  search from AST- or call-graph-level analysis.
- README and configuration docs now document remote OpenGrok use, local clone
  development, expired TLS certificate handling, and full environment-variable
  coverage.
- Upgraded `github.com/modelcontextprotocol/go-sdk` from v1.2.0 to v1.4.0.
- License posture changed to Apache-2.0 for releases starting with
  `v0.3.0-beta.2`.

### Fixed
- `date:` warning detection now matches the field token instead of unrelated
  substrings.
- String-encoded scalar tool arguments are coerced for clients that pass JSON
  scalars as strings.
- Compact wrapper tools accept object payloads.
- Cursor round trips remain valid when the original bare query is auto-quoted
  deterministically.
- File-content fetches in tests are guarded for concurrent context expansion.
- Several known limitations were clarified or handled with explicit warnings,
  including page-local sorting, optimistic file-read capability detection, and
  project traversal truncation.

### Compatibility Notes
- Pre-1.0 release: minor-version changes may still alter tool descriptions,
  response details, configuration defaults, and experimental surfaces.
- `full` is now the default tool surface. Set
  `OPENGROK_MCP_TOOL_SURFACE=compact` to prefer the smaller wrapper-tool
  surface, or `gateway` for the experimental discovery/dispatch surface.
- `list_symbols` kind filtering is page-local because OpenGrok does not expose
  server-side ctags-kind filtering. Use `next_cursor` or narrower paths for
  broader inventories.
- Search outputs now favor explicit pagination fields over ad hoc total fields.
  Clients should rely on `has_more` and `next_cursor` for paging.
- Gateway mode remains experimental and may change before 1.0.

## [0.3.0-beta.2] - 2026-05-26

### Added
- `tokenized` and `path_exclude` search parameters (multiple space-separated
  exclude terms supported).
- Auto-quoting of bare multi-word code queries, with a warning when applied.
- Warnings for `date:` misuse and large tokenized result sets.
- Pagination fields (`page`, `total_pages`, `has_more`) on search results.
- `ReadOnlyHint` annotations on all tools.

### Changed
- Default tool surface is now `full`.
- Unified `list_files` pagination (`total_files` reported as `total_hits`).
- Replaced `filtered_total_hits` with pagination plus an honest kind-filter
  warning.
- Upgraded go-sdk from v1.2.0 to v1.4.0.

### Fixed
- `date:` warning now matches the field token instead of a substring.
- Coerce string-encoded scalar tool arguments.
- Accept object payloads in compact wrapper tools.

## [0.3.0-beta.1] - 2026-04-25

### Added
- `list_symbols` tool with ctags kind filtering and a pagination cost warning,
  gated behind the `ListSymbols` capability.
- Automatic search-result context expansion (`expand_context`, with
  `AutoExpandContext`, `ContextBefore`, `ContextAfter` config).
- `Result.Kind` wired from the ctags tag rather than search mode.

### Fixed
- Added a mutex for concurrent file-content fetches.

## [0.2.0] - 2026-04-22

### Added
- Cursor pagination for `list_projects` and `read_file` (500-line page cap).
- Pagination and warning fields on MCP types.
- Search warning when `total_hits` exceeds 500.
- `OPENGROK_MCP_INSECURE_SKIP_TLS_VERIFY` for legacy TLS certificates.

### Fixed
- Guard against empty-file panic in `pagedFileContext`.
- Guard against out-of-bounds offset in `list_projects` pagination.

## [0.1.0] - 2026-04-22

### Added
- Initial release: OpenGrok-backed MCP server with code search, file read, and
  symbol search; required default project; 32 MiB response-body cap.
