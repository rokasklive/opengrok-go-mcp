# Known Limitations

This document describes current operational limitations of `opengrok-go-mcp`.
The project is pre-1.0, so experimental surfaces and configuration may still
change before a stable release.

## Search And Discovery

- **Compact search fields depend on the operation.** The top-level schema can
  show `max_results` when `operation=read` is available. If you send it with
  `operation=code`, the server returns `UNKNOWN_FIELD` and suggests
  `page_size` to limit results per page.

- **Multi-project result attribution is heuristic.** OpenGrok search results
  provide paths rather than a distinct project field. The server attributes
  results using the longest matching requested project prefix; when none
  matches in a multi-project search, code and symbol search responses mark
  affected hits with `attribution_uncertain=true` and emit
  `ATTRIBUTION_UNCERTAIN`. These hits omit links and source windows. Retry
  with an explicit project to verify attribution.

- **A directory listing is capped at 5,000 entries.** The cap applies to each
  directory, before `list_files` pagination and `get_project_overview`
  aggregation. These operations report `truncated=true` and a warning, but
  cannot page beyond that cap. The entries of a directory with more are only
  partly reachable; list its subdirectories by `path`, or use a path search.

- **`.git` is left out of listings.** OpenGrok lists this directory but does not index it, so
  `list_files` and `get_project_overview` skip it.

- **Project overviews of large projects are partial.** OpenGrok lists one directory per
  request, so `get_project_overview` reads at most 200 directories below the root, for at
  most 5 seconds. `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY` sets how many it reads at once.
  Beyond that the counts are minimums, the language shares describe only the directories
  that were read, and `truncated=true` comes with a warning. Languages are told by file
  extension. OpenGrok sends no line count for some files, such as `.txt`; they are
  counted as files with 0 lines, so they do not affect the shares.

- **`list_symbols` kind filtering is page-local.** OpenGrok supplies a page of
  definition matches and the MCP filters that page by ctags `kind`; OpenGrok has
  no server-side ctags-kind filter. `total_hits` therefore counts the files with
  definitions *before* the kind filter, and a global kind-filtered inventory is not available
  in one call. The response counts the kind matches on the current page and warns
  when a `kind` filter is active with more pages. Continue with `next_cursor` or
  narrow `path_prefix`.

- **Searches for definitions and references need extra requests.** OpenGrok tags parameters, fields of the
  symbol, and some methods alike, as `argument`. The server reads the definitions of
  their files to tell them apart, for at most 100 files and 5 seconds per page. Lines that it
  cannot check are returned with a warning.

- **Reference searches can miss uses.** OpenGrok 1.14.14 leaves out some references. This was seen in a Go file
  below a raw string with a quotation mark, which may be the cause. To be sure, search for the name as a single word in `full_text` mode. It
  ignores case, so it can return more.

- **`defs:`, `refs:` and reference searches do not separate definitions from uses.** They return
  every line that contains the name in the files that OpenGrok picks, also comments. A search with
  `defs:`, `refs:` or plain text also returns the fields of a struct with that name, on lines that do
  not contain it. Only a definition search
  is limited to definitions.

- **`list_symbols` needs one request per file for names.** They come from OpenGrok's
  `/file/defs`, for at most 100 files and 5 seconds per page.
  `OPENGROK_MCP_CONTEXT_FETCH_CONCURRENCY` sets how many are read at once. If it fails,
  symbols have no `name`, functions with parameters are listed as `argument`, and a warning
  says so.

- **Types declared inside functions can be missing.** ctags does not report them for some languages, such as Go, so
  symbol lists, definition searches and outlines do not have them. A full-text search finds them.

- **Commit searches can miss commits.** OpenGrok returns only about 10 commits per file, also if more match, and only
  those of files that still exist. `COMMITS_PER_FILE_LIMITED` names the files that reached this. The history of a file or
  of the project has all commits.

- **Common words cannot be found in commit messages.** OpenGrok ignores 35 English words there, such as `the`, `for`
  and `not`. `COMMON_WORDS_IGNORED` names those in a query.

- **`sort=date` does not show dates.** It follows the time of the file on the OpenGrok server, and search results do
  not have it. All files can have the same time, for example after a fresh checkout. `SORT_DATE_IS_FILE_TIME` says so.

- **The index time covers the whole server.** `index_updated_at`, in the project list and in
  `opengrok://capabilities`, is when OpenGrok last finished indexing. It does not say when a
  single project was last updated or whether its source was fetched before that. It can be
  older than a minute after a pause, because a call returns the last known time and asks for
  a new one in the background. It is missing if OpenGrok does not report it.

- **The age of a project is that of its newest commit.** `newest_commit_at` cannot tell an old copy
  from a project without recent changes. It is missing for lists of more than 10 projects, and, with the warning `NEWEST_COMMIT_UNKNOWN`, for projects without history.
  `PROJECT_COPY_MAY_BE_OLD` can therefore be about a project that is up to date. Searches and symbol lists have these two warnings only
  if all results of the first page are from one project, and file reads only on the first page. Outlines and histories never do.

- **Commits name at most 10 files.** The history of a directory or project has the first ones, and `files_total`.
  A commit search can find others, but can miss some. OpenGrok has no request for a single commit.

- **The history of a directory can leave out merges.** OpenGrok decides which commits it has. The history of the
  project can have more. For a directory, `files` has only the files in it, because OpenGrok adds files of other commits.

- **Outlines have no last line.** ctags in OpenGrok does not say where a definition ends. The next definition of
  the outline that is not inside it starts after that. `receiver` is only known for Go.

- **Commit searches link to the file, not to the change.** The link to a change needs the commit before it, which a
  search result does not have. The history of the file has the link.

- **Blame can be slow or missing.** OpenGrok computes it from the repository for the whole
  file. `include_annotations` waits at most 5 seconds and is not cached, so each page of a
  long file asks again. Without blame, the read returns the content and a warning.

- **`search_implementations` is best-effort.** OpenGrok does not expose
  language-semantic implementation relationships. This operation returns
  candidate symbol-reference matches, not guaranteed implementations.

- **No structural or AST-aware search.** OpenGrok is a full-text index plus ctags
  *definition* metadata. It does not model relationships (`extends`, `implements`,
  call graphs) and exposes no AST query. There is intentionally no `ast_query` tool,
  and this server has no local source checkout to run one. For structural questions,
  use OpenGrok to scope to packages, then a local AST tool (e.g. ast-grep) for
  precise matching — see [agent-usage-patterns.md](agent-usage-patterns.md).

- **Sorting needs OpenGrok 1.14.5 or later.** There, `sort=path` and `sort=date`
  (time of the file on the OpenGrok server, newest first) apply to the whole result set. Older versions ignore
  the parameter, so the server checks at startup whether sorting changes the order of
  a search for `test`. If it does not, `sort=path` sorts only within each page,
  `sort=date` keeps relevance order, and both return `SORT_UNSUPPORTED` when that
  affects the results. This can also happen on a newer version when the first
  configured or discovered project has very few files that contain `test`.
- **Dates can be mixed within a page before OpenGrok 1.14.12.** With `sort=date`,
  versions 1.14.5 to 1.14.11 put the right files on each page, but in no particular
  order. There is no warning for this.

- **`max_hits_per_file` applies to the whole file window.** The cap is applied
  to every line match of the files fetched for a page before the page is cut,
  so a capped file does not reappear on later pages. The cursor carries the
  cap (like `page_size`), so later pages keep the value the walk started with.
  A cursor from 0.7 that has a cap and points into the middle of a window returns `INVALID_CURSOR`.

- **Query normalization is helpful but not semantic.** Bare multi-word queries
  and text that looks like code, such as `fmt.Errorf(`, are auto-quoted as exact
  phrases unless `tokenized=true` is set or the query appears to use Lucene
  syntax. The rules are in [tool-contracts.md](tool-contracts.md). Some text is
  both valid Lucene and plausible code: in `git commit -m`, Lucene reads `-m` as
  "without m". Such a query is sent as written, and `LOOSE_WORD_SEARCH` says that
  its words were matched separately. `char *p` is read as code instead, so the
  wildcard search `cursor *Service` must be written `cursor AND *Service`. A code snippet that contains a standalone
  `AND`, `OR` or `NOT` or starts a word with an OpenGrok field name, such as
  `type:string`, is also read as Lucene; quote it. Agents should still inspect
  `query` and `warnings` in the response.

- **Only a whole query is quoted.** `http.Client` alone is matched exactly, but in
  `http.Client -path:vendor` it is sent as written and its parts match separately,
  with `LOOSE_WORD_SEARCH`. Write `"http.Client" -path:vendor`.

- **A quoted phrase must match in full.** Auto-quoting `s.cfg.CacheEnabled` finds
  that text only, not `cfg.CacheEnabled` or its separate words. When nothing
  matches, the warning suggests a shorter part.

- **`AND` applies to files, not lines.** `cursor AND secret` finds files that
  contain both words and returns every line with either one. OpenGrok also
  indexes `CursorSecret` as a single word, which neither word matches.

- **`path_exclude` works on names, not on the raw path.** OpenGrok splits a path
  at slashes and dots. A value with a slash or dot therefore needs whole names:
  `server/query` does not exclude `mcpserver/query.go`, while `client.go` also
  excludes `x.client.go`. OpenGrok cannot require a name with a wildcard to be next
  to another one, so `mock*.go` also leaves out every Go file in a `mocks` directory,
  and `internal/*_test.go` those at any depth. A directory with a wildcard, such as
  `mock*/`, also leaves out files such as `mocks.go`. Paths start with the project
  name, so `mcp` leaves out all of `opengrok-go-mcp`, and `opengrok*.go` all its Go
  files. `PATH_EXCLUDE_MATCHES_PROJECT` says so, unless all projects are searched and
  the server does not know their names.

- **OpenGrok before 1.4 rejects a leading wildcard by default.** When that makes a
  search with `path_exclude` fail, the server repeats it once with a regex, and uses
  the regex from then on.

- **Phrase matches can lack a position.** For many phrases with punctuation,
  such as `"if err != nil {"`, OpenGrok returns one entry per file without a
  line number or source text. The server reads those files and searches for the
  phrase itself, ignoring case and whitespace as OpenGrok does. Search looks in
  at most `OPENGROK_MCP_MAX_EXPANDED_FILES` files per page (default 5, or the
  limit of the chosen `context_budget`) and waits at most 3 seconds for them.
  Context expansion shares the file limit, in page order. Search-and-read covers
  every file on the page without a time limit, because it reads them all anyway.
  Only the first match in each file is returned;
  `FIRST_MATCH_ONLY` says when there are more. A hit has no `line_number` and
  adds `LINE_NUMBER_UNKNOWN` when its file is over the limit, cannot be read in
  time (also `FILE_READ_FAILED`), or has changed since it was indexed, and for
  wildcard, regex and proximity queries that OpenGrok did not place. Of the proximity
  queries, the server locates two words in the order of the query, as in `"a b"~5`.

- **Structured contract fields.** Failed tool calls return `error_code` in MCP
  structured error content; successful responses carry `warnings[]` with machine-
  readable codes. Prefer these over parsing prose in `message` or `warning`.

- **Web-UI project discovery is best-effort.** When the REST project list fails,
  the server parses the landing-page `<select id="project">` element once at
  startup unless `OPENGROK_MCP_DISABLE_PROJECT_SCRAPE=true`. Markup changes, auth
  differences on the web UI, truncated responses, or missing dropdowns fall
  through to the `none` source. The resolved list is a startup snapshot — projects
  added after startup are rejected as unknown until restart.

- **The tool list can change shortly after startup.** The first list waits up to 300 ms
  for the check of OpenGrok. If that takes longer, or fails, for example because a login
  is missing, the server lists every tool and removes those that do not work afterwards.
  With several servers, all tools are always listed. A
  client that ignores `tools/list_changed` keeps showing them; calling one returns
  `TOOL_UNAVAILABLE`. Once a check has succeeded, the list stays as it is until
  restart, even if one of the probes failed only for a moment.

- **Rejected credentials stop all requests until they are replaced.** Behind OpenGrok is
  usually a directory (LDAP/AD) where each rejected request is a failed login, so
  the first response that rejects the configured credentials — a 401 with a
  `WWW-Authenticate` challenge for the scheme sent, or any 401 from search — ends
  all traffic with them. The server stays up (exiting would make
  clients restart it and try again) and every tool returns `AUTH_REJECTED`.
  If they come from `OPENGROK_MCP_API_TOKEN`, fix the token, or reset the password
  to match it, then restart the server. If they come from the login page or the
  credential store, log in again; no restart is needed. A bare
  401 from another endpoint can be OpenGrok's API-token check with valid
  credentials, so it does not count. When a search reads files only to locate a
  phrase and one of those reads is rejected, only such reads stop until
  then; search keeps working.

- **Zero discovered projects is a valid startup state.** When API and scrape
  discovery both fail and no explicit project list or default is configured, the
  server still starts with `source=none`. Agents must pass `project` explicitly or
  configure projects before scoped searches succeed.

- **`list_projects` serves the startup snapshot.** The tool no longer calls
  `/projects/indexed` per request; it paginates over the resolved allowlist (or
  the default project when the source is `none`). Responses expose
  `catalog_source` and `catalog_is_snapshot=true`. The `opengrok://capabilities`
  manifest also exposes `project_catalog.project_required` (true when no
  `default_project`) and nullable `default_project` — read it before scoped calls
  on multi-project hosts. Restart the MCP server after OpenGrok adds or removes
  projects. `UNKNOWN_PROJECT` errors include restart guidance. Explicitly named
  projects outside a non-empty allowlist are rejected with `UNKNOWN_PROJECT`
  even when project selection is optional. Passing only
  `allow_all_projects=true` for project scope searches all projects accessible
  to the OpenGrok credentials.

- **Startup probe failures are classified in logs.** TLS hostname mismatches log
  certificate SAN hostnames; `401`/`403` on a restricted endpoint (when another
  authenticated probe succeeded) is labeled separately from credential failure;
  unsupported search modes (`400`) are distinguished from unauthorized responses.

- **Some Lucene syntax is mode-sensitive.** Inline fields such as `date:`,
  `-path:` or `hist:` only work in `full_text` mode; in other modes OpenGrok searches
  them as text, which a warning says. `date:` is the time of the file on the
  OpenGrok server, which can be later than its last commit.
  Wildcards (`*` and `?`) cannot be used inside quoted phrases and only
  work within one word: `Trim*` matches, but `strings.Trim*` cannot, so it is
  searched as an exact phrase instead. Use tokenized queries or unquoted Lucene
  syntax when wildcard matching is required.

- **Regex must use OpenGrok/Lucene regex syntax.** Bare regex-looking text such
  as `class.*extends` is not a semantic regex search. Use slash-delimited regex
  (`/.../`) where OpenGrok supports it; `path:` regex also requires the path
  value to start and end with `/`. A regex is matched against single words and
  must match one completely: `/rror/` does not find `error`, but `/.*rror.*/` does, and
  `/type.*interface/` does not find `type Client interface`. Use `"type interface"~5`
  for words near each other.

## Capability And Response Boundaries

- **File-read capability detection can be optimistic.** Without
  `OPENGROK_MCP_PROBE_FILE`, a configured web fallback URL is sufficient to
  expose file-read and compound-read operations. If access is unavailable,
  failure appears on the first real read. Configure a readable
  `project/path/to/file` probe to verify access during startup.

- **OpenGrok response bodies are limited to 32 MiB.** API and raw fallback
  responses exceeding this bound fail explicitly. Narrow searches or
  directory listings, and avoid requesting very large files through the raw
  fallback.

- **Long lines are cut, and replies have a maximum size.** A line has at most 2,000
  characters and a reply 500,000 bytes by default. `LINES_SHORTENED` and
  `REPLY_SIZE_LIMITED` say what is missing. If OpenGrok does not mark the match in a long
  line, its start is returned, and the match may not be visible. See
  [long lines and large replies](tool-contracts.md#long-lines-and-large-replies).

- **Snippets can end before the line does.** OpenGrok ends a line some characters after the last match, often about 100,
  and does not say so. Read the line to see all of it.

- **Automatic context expansion is bounded and best-effort.** Search results may
  include fetched source context, but only within the configured context budget,
  result limit, file limit, and fetch concurrency. Results beyond those limits
  are skipped, and `response_mode=compact` skips *automatic* expansion for that
  call — an explicitly passed `expand_context` still expands, since it is a
  direct request rather than a profile default. Failed file fetches leave
  matching results without expanded context.
  Inspect the `expansion` diagnostics before assuming every search hit includes
  source context.

- **An indexed file may be unavailable.** When a compound read fails,
  `read` keeps the hit and `find` keeps the indexed definition. With
  `FILE_READ_FAILED`, treat a preserved line or snippet as index evidence
  only. Verify it against the current file before quoting source.

- **Search and file reads can observe different revisions.** Compound reads
  and search expansion emit `STALE_SEARCH_HIT` when the indexed line exceeds
  the fetched file length. They preserve the indexed match and give a file
  link without attaching a source window. An in-range line establishes only
  that the line exists in the fetched file. An edit can still shift it to
  different content, so verify the snippet before treating it as evidence.

- **Symbol searches with path filters do not see the rest.** `find` with `path_prefix` or
  `path_exclude` returns no definition if it is outside them.

- **Line-centred context windows are capped at 500 lines.** `before`/`after`
  on file context and `lines_before`/`lines_after` on search-and-read cannot
  pull more than 500 lines (one page of a paged file read) around a line. The
  smaller side keeps its full span and the larger side gets the rest. A capped
  file-context window sets `truncated: true` with a `hint`; search-and-read adds
  `CONTEXT_WINDOW_CAPPED`. Request another window or page through the file to
  read further.

- **Context budgets trade completeness for response size.** `minimal`,
  `default`, and `maximal` budgets change how many lines, results, and files may
  be expanded. Operators can override these defaults with environment variables,
  so agents should treat budget names as deployment-specific policy hints rather
  than exact token counts.

- **Gateway mode is experimental.** `OPENGROK_MCP_TOOL_SURFACE=gateway` exposes
  a discovery-and-dispatch surface instead of the full static tool list. Gateway
  operations use the same backend behavior, pagination, warnings, and capability
  gating, but the gateway manifest and operation names may change before 1.0.

## State And Transport

- **Some old TLS servers stay out of reach.** `OPENGROK_MCP_ALLOW_LEGACY_TLS` covers TLS
  1.0 to 1.2 with the ciphers that Go still implements. Servers that offer only SSL 3.0,
  or only finite-field Diffie-Hellman (`DHE`) ciphers, need a proxy in front.

- **Memory is process-scoped and ephemeral.** Memory tools use one in-process
  store for the lifetime of a stdio server. Data is not durable or separated
  by client session. **Compact and gateway omit memory tools**; use the full surface for
  `memory_*` tools (stdio only).

- **HTTP mode has no inbound client authentication.** The MCP HTTP handler
  relies on its loopback default bind address or external authentication and
  network controls. Do not expose it directly to untrusted networks. Browser
  cross-origin `POST` requests are rejected with `403` (origin verification is
  enabled explicitly, since the SDK stopped applying it by default in v1.6.0),
  but this only blocks browsers — it is not a substitute for authentication.

- **HTTP mode has one login for everyone.** It cannot tell its users apart, so whoever logs in on the
  [login page](configuration.md#login-page-in-http-mode) shares the login with all who can reach the server. The page is
  only on the computer of the server, unless `OPENGROK_MCP_LOGIN_PAGE_URL` is set.

- **The page for servers has no login with a provider (OAuth).** It takes a user name and password or a token.
- **One call searches one server.** With [several servers](configuration.md#several-servers), results are not merged, and the
  server cannot say which one has the code: it only knows their names. A client that ignores `tools/list_changed` does not see the
  field `server` until it is reconnected, and its calls return `SERVER_REQUIRED`.

- **The agent can only open the page for servers over stdio, in the browser of the computer that runs the MCP server.** In a remote session, run
  `opengrok-go-mcp setup` or `login` there. If a system reports that a browser opened but it did not, the agent does not know.

- **The login page takes a user name and password, or an API token.** Single sign-on in front of OpenGrok is not supported.
  In a container the page cannot be reached with stdio; use `OPENGROK_MCP_API_TOKEN`.

- **`file_type` takes an OpenGrok analyzer name, not a file extension.** It maps
  to OpenGrok's `type` parameter, which expects the analyzer name (`golang`,
  `csharp`, `python`) rather than the extension (`go`, `cs`, `py`). An
  unrecognized value is not an upstream error — the search returns zero hits.
  A `FILE_TYPE_NO_MATCH` warning fires when an unknown name yields nothing.

- **An empty search is not proof of absence.** The index may be older than the code,
  and a project in it older than the last index update. Words must match completely,
  symbol names are case-sensitive, and phrases must match exactly. `NO_RESULTS` says
  when the index was last updated, if OpenGrok tells. A search looks that
  up only when it is empty, at most once a minute and for at most 2 seconds, retries included.

- **`total_hits` counts matching files; `results[]` contains matching lines.**
  OpenGrok reports a file count, which the server flattens into one result per
  matching line. Compare `len(results)` against `results_on_page`, and
  `total_hits` against `total_pages`/`page_size` — they are different units by
  design. There is **no global line count**: OpenGrok's `resultCount` does not
  change with how many results are fetched. Searches say so in
  `total_hits_unit: "files"`, and have `total_results` if all
  results are on one page and none can be missing.

- **A commit can be on several pages.** OpenGrok pages commit searches by file, and this server
  groups the files of a commit only within a page. `COMMITS_SPAN_PAGES` says when there is more than
  one page. `total_hits` counts files, not commits.
- **A commit has no page of its own.** The OpenGrok web UI shows what a commit changed in one file, not
  the whole commit. The history of a file links to that, compared to the commit before it in this
  history. For a file that was renamed, the link can fail, because the older version has another path.
  Links in commit searches show the file as the commit left it, and fail if the commit deleted it.
  To tell a file from a directory, a history request for a path also reads its content,
  for at most 5 seconds. Without it, as for a deleted file, the commits have no links.
- **A page can hold fewer results than `page_size` suggests is available.**
  OpenGrok pages by file while `page_size` caps returned *lines*, so a
  line-dense file spans several pages. The surplus is not lost — `next_cursor`
  resumes inside the same file window (`PAGE_SIZE_TRUNCATED` says so) — but
  `total_pages` counts *file* pages and is therefore a **lower bound** on the
  pages a full walk takes, which `total_pages_is_minimum: true` marks. The responses for such
  a split window leave out `page` and `total_pages`.
  Use `has_more`/`next_cursor`, not `total_pages`, to decide when to stop. Search-and-read's `max_results` caps the lines per call
  the same way; the results beyond it stay reachable through `next_cursor`.

- **Cursor integrity depends on transport.** Pagination cursors encode query
  context and offsets. In **HTTP mode**, an unset `OPENGROK_MCP_CURSOR_SECRET`
  makes the server generate a random process-local signing key at startup, so
  cursors are always signed — but they are invalidated on restart and are not
  shared across replicas. Set `OPENGROK_MCP_CURSOR_SECRET` explicitly for either
  of those. In **stdio mode**, an unset secret leaves cursors unsigned (the
  cursor never leaves the process); malformed or mismatched cursors are still
  rejected by validation, but not tamper-evident.

- **The response cache is in-process and optional.** When
  `OPENGROK_MCP_CACHE_ENABLED=true`, supported project, file-list, file-content,
  and project-overview calls are cached with a TTL and max-entry bound. Search
  results are not cached. Cache entries are not shared across server processes,
  are not durable, and may reflect stale OpenGrok state until the TTL expires.

- **Stdio mode does not install signal-aware graceful shutdown.** HTTP mode
  handles `SIGINT` and `SIGTERM` through a shutdown context; stdio mode runs
  the MCP transport using a background context. Clients should close stdio
  transport streams when ending a session.
