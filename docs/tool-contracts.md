# Tool Contract Guidelines

This is the detailed reference for anyone changing an MCP tool's input or
output. The *normative* rules live in
[`.specify/memory/constitution.md`](../.specify/memory/constitution.md)
(Principle I) and the quick rules in [`AGENTS.md`](../AGENTS.md). This doc is
the detailed *how* — what each field means, when it is required, and what breaks
compatibility. Do not look here for the full limitations list; that lives in
[`docs/limitations.md`](limitations.md).

> **Warnings, pagination metadata, truncation indicators, and attribution
> uncertainty are user-facing contract fields. They are not decorative.**

---

## Inputs

Every tool input field is either required or optional with a documented safe
default.

Compact tools publish the enabled operations' fields at the top level. A field
that applies to only some operations starts its description with the operations
that accept it. For example, with `opengrok_search`, use `page_size` to cap results
per page. Use `max_results` with `operation=read` to cap matches selected for file
context below `page_size`.

**Project scoping** is controlled by three mutually exclusive fields:

- `project` (string) — search within a single named project.
- `projects` (array of strings) — search within a specific subset of projects.
- `allow_all_projects` (boolean, default `false`) — explicitly search all
  projects accessible to the upstream credentials when neither project field
  is supplied.

Supply one of these fields per call. An explicit project scope takes
precedence over `allow_all_projects`. Without an explicit scope or all-projects
opt-in, search uses the configured default project when available. Without a
default, search returns `PROJECT_REQUIRED` unless
`OPENGROK_MCP_PROJECT_REQUIRED=false` permits an unscoped search. The error lists up to 50
known projects, and if there are more, how to list them.

When the startup-resolved allowlist is non-empty (`configured`, `api`, or
`scraped` source), explicitly naming a project outside that list returns
`UNKNOWN_PROJECT` before the server contacts OpenGrok. This applies even when
project selection is optional. The error message lists up to 50 known projects and
their catalog source, and names the default project if there is one.

**`list_projects` result source:** returns a paginated view of the startup-resolved
project snapshot (`cfg.Projects`), not a live `/projects/indexed` fetch. Responses
include `catalog_source` (how the list was resolved: `configured`, `api`, `scraped`,
or `none`) and `catalog_is_snapshot` (always `true` in v1 — restart after OpenGrok
adds or removes projects). When the
source is `none` and no allowlist exists, the tool lists the configured default
project only. Pagination cursors remain deterministic over the snapshot for the
process lifetime.

**Pagination inputs:**

- `page_size` (integer) — controls how many results are returned per page.
  A value above the maximum (`OPENGROK_MCP_PAGE_SIZE_MAX`, 100 by default) is lowered to
  it, with a `PAGE_SIZE_CAPPED` warning. File outlines and histories have their own
  maximum. The schema of each tool states the default and the maximum. The `results` array length never exceeds the
  effective `page_size`: if the files on a page hold more, the rest follow on the next
  page, with a `PAGE_SIZE_TRUNCATED` warning. The one exception is a symbol list where a
  single line defines more symbols than that, because a line is not split.
- `cursor` (string) — opaque token from a previous response's `next_cursor`.
  Pass it verbatim to retrieve the next page. Do not construct or modify cursors
  manually.

**`path_prefix`** (string) limits results to a path, in searches and in every symbol
operation. In `find_symbol_and_references` it and `path_exclude` limit the definition as well as
the references. It matches whole directory or file
names anywhere in the path: `src/`, `internal/opengrok` or `client_test.go`, but not
`_test.go`.

**`path_exclude`** (string) takes one or more values separated by spaces, on
search, search-and-read and every symbol operation. A cursor is only valid with the same
value. It works in every mode, together with `path_prefix`, which
also limits `path` searches:

| Value | Leaves out |
|---|---|
| `test` | Every path with a file or directory name that contains `test`, such as `query_test.go` |
| `internal/mcpserver`, `vendor/` | Paths with these whole names in this order, but not `vendor.go` |
| `server.go`, `.go`, `*.pb.go` | Files with this whole name or extension |
| `.github`, `.git*`, `docs/.*` | Hidden files and directories |
| `*.{js,ts}` | The same as `*.js *.ts`, for at most 50 values |
| `*_test.go`, `_test.go`, `mock*` | Paths matching the pattern, where `*` and `?` stay within one name |
| `/.*(test\|mock).*/` | Paths with a name that the regex matches completely |

A name here is a part between slashes and dots, as in OpenGrok's index. Letter
case is ignored. Apart from a regex, values are never read as Lucene syntax, and
`[ab]` stands for itself. A value between slashes counts as a regex only if it
contains regex syntax: `/vendor/` is a directory. A value that starts with `!`, or
too many values from lists in braces, fails with `INVALID_PATH_EXCLUDE`.

**`start_line`** and **`end_line`** (integers) read exactly these lines of a file, both included,
with `opengrok_read` `operation=file`, `read_file`, `get_file_context` and `file.read`.
Either can be left out: the range then starts at line 1, or ends with the file. A range of more than 500
lines has `truncated: true` and `next_cursor`, which stops at `end_line`. With `cursor`, `start_line` is ignored. If the file got shorter in the meantime and the rest of the range is gone, the call fails with `INVALID_LINE_RANGE`. An `end_line` after the end of the file
is lowered to it. A `start_line` after it, a range that ends before it starts, a
negative value, and a range together with `line_number` fail with `INVALID_LINE_RANGE`.

**`start_column`** (integer, 1 by default) on the same file reads is the first character of each line to return. It is for lines that are
cut, see [long lines](#long-lines-and-large-replies): read the line alone, with `start_line` and `end_line` set to its number. A negative value
fails with `INVALID_LINE_RANGE`.

**`line_numbers`** (boolean, default `true`) on file reads: `false` returns `content` without line
numbers.

**Compatibility rule:** adding a *required* input field to an existing tool is
a breaking change. New inputs must be optional with a safe default. Removing
or renaming an existing input is equally breaking and requires a spec and
migration note.

**Schema prose rule:** a compact tool describes each field once, at the top level, in the same
words as the full surface. If operations differ, the description has the text for each. The
`oneOf` branch of an operation has the names of the fields that it accepts and requires, with the `type` of each and the `items` of lists,
because some clients read only the branch. It has no descriptions. The
token benchmark fails if the compact tool definitions exceed their budget, so shorten a text
before you raise it. `page_size` and `response_mode` state the configured default and maximum.

---

## Page For Servers

**`opengrok_servers`** opens the [page for servers](configuration.md#page-for-servers) in the browser on the computer of the MCP server. All three
surfaces have it, over stdio only, and only if `OPENGROK_MCP_BASE_URL` is not set. It has no input, no `server` field and is not in the capabilities.
The result is a text without the link, because the link is enough to change the servers. Another call shows the same page while it is open. If
no browser can be opened, `CONFIG_INVALID` names the command `opengrok-go-mcp servers`.

---

## Instructions

The server sends instructions of less than 1,000 characters (more with [several servers](#several-servers)) when a client connects, because some clients
load only them and the tool names at first. They say when to use OpenGrok, the order that works, the
default project and the main limit. They say to skip the project list if the project is known. They name only tools of the active surface. The
instructions and the first tool list wait for the first check of OpenGrok, until 300 ms after the start of the server. If it takes
longer, they can name a tool that turns out not to be available. Every tool has a `title`.

## Several Servers

This applies if two or more servers are saved in the [settings file](configuration.md#several-servers). With one, or with
`OPENGROK_MCP_BASE_URL`, nothing below is visible.

- Every tool that calls OpenGrok requires `server`, the name of a saved server. Its description and the server instructions list the
  names, and the instructions also name the default project that the user saved for a server, up to 300 bytes in all, as it was when the client connected. A call can use another one: if OpenGrok has only one project, it uses that. `project` in the result says which. In the gateway surface it goes next to `operation`, not into `payload`. `opengrok_discover` and the memory tools have no `server`.
- `SERVER_REQUIRED` and `UNKNOWN_SERVER` list the names in `message` and `details.servers`. Nothing is sent to any server. Use the
  server that the user named, and ask if it is unclear.
- Results and errors have `server` as the first field. The text of an error starts with `Server <name>:`.
- All tools stay listed. If one server lacks a function, the call returns `TOOL_UNAVAILABLE`, or `UNKNOWN_OPERATION` for an operation.
- A cursor belongs to one server and its address. Any other use returns `INVALID_CURSOR`. This also ends cursors when the address
  of the only saved server changes.
- Resources are below `opengrok://server/{server}/`: `capabilities`, `projects`, `project/{project}` and
  `project/{project}/files/{+path}`. The forms without a server return an error that names the new one.
- The list of servers is read with each call. `tools/list_changed` and `resources/list_changed` are sent when it changes.
- After a process has had several servers, it keeps requiring `server` until it ends, also if one or none is left.

With one saved server, a call may contain its name in `server`. Another name returns `UNKNOWN_SERVER`.

## Outputs

**Search and paginated responses** always carry:

- `total_hits` (integer) — the count of all matching **files**, *before*
  pagination, and the unit `page_size`/`total_pages` are measured in. Because a
  file can hold more line matches than `page_size`, `total_pages` is a lower
  bound on the pages a full walk takes, and is left out when a file page is split; stop on a null `next_cursor`. Use this before deciding
  to paginate. It reflects the pre-kind-filter count for tools like
  `list_symbols` where kind filtering is page-local.
- `total_hits_unit` (`"files"`) — in searches, which count files and return lines or
  symbols. `find_symbol_and_references` also has `total_references_unit`, because its
  `total_references` is the same number. `total_hits_unit` is left out where `total_hits`
  counts the results themselves: file listings and file outlines, and commits in the
  history of a path.
- `total_results` (integer, optional) — in searches and symbol lists, the number of results if all of them are on this
  page, also if it is 0. It is left out if there are more pages, on later pages, with `max_hits_per_file`, and with a warning after which results
  can be missing or stand for several matches: `COMMITS_PER_FILE_LIMITED`, `FIRST_MATCH_ONLY`,
  `LINE_NUMBER_UNKNOWN`, `SYMBOL_NAMES_UNAVAILABLE` or `ATTRIBUTION_UNCERTAIN`.
- `remaining_in_files` (integer, optional) — in searches and symbol lists, how many results the files of
  this page have left. `next_cursor` continues with them before it goes on to further files. It is no
  total: how many results the files of later pages have is not known.
- `total_pages_is_minimum` (boolean) — `true` in a search or symbol list that does not
  fit on one page, because a file with many matching lines can fill several. Left out if
  `total_pages` is exact.
- `results_on_page` (integer) — the number of results in this response, always
  equal to `len(results)`. Code-search results are one per matching **line**, so
  this and `total_hits` are different units and need not agree. OpenGrok reports
  no global line count, so the only global counterpart is `total_results`, if everything fits on one page.

**`list_projects`** and `opengrok://capabilities` carry `index_updated_at` (RFC 3339, UTC):
when OpenGrok last updated its index, for the whole server. It is fetched at most once a
minute, in the background if an earlier answer is known: the call then returns that one, and the next call the new one. It is left out if OpenGrok does not report it. Results cannot include a later
change. A project can be older than that. `newest_commit_at` is the date of the newest commit in its
indexed copy. It is in `get_project_overview`, and for each project in a list of at most 10
projects. Each date takes one lookup in the history, with the usual [retries](configuration.md#retry), which
simultaneous calls share. A response waits at most 2 seconds for them, and dates and failures are kept for a minute. Like the index time, a date that is known is then refreshed in the background, and stays if that fails. It is left out if OpenGrok
has no history for the project or does not answer in time, and `NEWEST_COMMIT_UNKNOWN` names the projects without it and says which of the two it is, unless the server offers no history at all. `NO_RESULTS` has it too if one project was searched.
If the newest commit is more than 30 days older than the index, the list warns with `PROJECT_COPY_MAY_BE_OLD`: later changes, if any, are missing. The project
may also just have no newer commits, which OpenGrok does not tell. The first page of a search or symbol list has the same warning
if all its results are from one such project, and so has the first page of a file read. For that, they look up both dates after the results or the file, at most once a minute, and wait at most 2 seconds.
If that project has no history, they have `NEWEST_COMMIT_UNKNOWN` instead. A lookup that fails adds no warning to them.

**`get_file_outline`** (`opengrok_read` with `operation=outline`, `file.outline` in the
gateway) lists what one file defines, in source order: `name`, `kind`, `signature`, `receiver` and
`line_number`. `receiver` is the type of a Go method, such as `*Service`. `signature` has the parameters, not the return type. For Go
methods, which OpenGrok 1.14.14 sends without them, they come from the source line, and end with `…` if they
go on in the next line or are very long. There is no last line, because OpenGrok does not have it.
`kind` filters as in `list_symbols`; without it, function parameters
(`argument`) are left out. A page has 100 definitions by default and 500 at most;
`truncated=true` comes with `OUTLINE_TRUNCATED` and `next_cursor`, and `total_hits` counts
definitions. If nothing matches, `NO_DEFINITION_FOUND` names the kinds the file has. The
operation is hidden if `/file/defs` failed a check at startup. The check uses
`OPENGROK_MCP_PROBE_FILE`, or a file that a search returns.

**`get_file_history`** (`opengrok_read` with `operation=history`, `file.history` in the
gateway) lists the commits that changed a file or directory, or the whole project without
`file_path`, newest first: `revision`,
`date`, `author`, `message` and `url`. `url` shows what the commit changed in the file, compared
to the commit before it, or for the first commit the file itself. OpenGrok has no web page for a
whole commit, so commits of a directory or a project have no `url`: list the history of one of the files
to get one. It is also missing if OpenGrok does not return the current file within 5 seconds, for example because it was deleted. The commits of a directory or a project have `files`
instead: up to 10 changed files, relative to the project and including deleted ones. For a directory, these are only the files in it, because
OpenGrok mixes up the others; the history of the project has all. If there are more, `files_total` is their number and
`COMMIT_FILES_OMITTED` says how to find them. It also says so if the lists of files are too large to load, and the commits have none.
A page has 10 commits by default and 100 at most; pass
`next_cursor` for more. Here `total_hits` counts commits. Messages are cut at 500
characters with `COMMIT_MESSAGES_SHORTENED`. The email addresses of authors are
removed, also from trailers such as `Co-Authored-By`; others in a message stay. `NO_HISTORY` means that OpenGrok has none for this path. If OpenGrok answers 404 to the history of a whole
project, the error says that dates and authors are not available for it and, if the list of projects is unknown, that the project may not exist. The
operation is hidden if `/history` failed the same check at startup.

**Source in `content`** has the line number and `|` before each line, as in `12|text`, in file reads,
search-and-read, the definition of `find_symbol_and_references`, the `context` of search
results and file resources. They are the line numbers of the file, on later pages too. Removing everything up to the first `|` of each line
restores the text exactly, except for [long lines](#long-lines-and-large-replies). File reads leave the numbers out with `line_numbers=false`.
File reads return `display_url` and `raw_url` only if links are on.

**`search_and_read`** returns no line twice in one response. If the lines around several matches in a file overlap,
the first of these results has all of them in `content`. The others have an empty
`content`, the same `start_line` and `end_line`, and `same_content_as_line`, the `line_number` of
the result that has the lines. Each match is still one result, with its own `line_number` and
`citation`, and counts for `page_size` and `max_results`.

**File reads with `include_annotations=true`** also return `annotations`: for each revision
its `lines` (such as `1-12,20`), `author`, `date` and the first line of the message as
`summary`. They cover only the returned lines. The email addresses of authors
are removed.
`annotations_available` is only in these responses, and true only if there are any. Blame takes one more request, for
at most 5 seconds; if it fails or covers only some of the lines, the read succeeds with
`ANNOTATIONS_UNAVAILABLE`. The content is then read again, not taken from the cache.

**`find_symbol_and_references`** returns one `definition` with its source.
`definition_count` says how many there are, and `other_definitions` has the project, file,
line, kind and snippet of up to 10 more. Only the first 100 matches are looked at; if OpenGrok has more, a warning says so.
`definition` is a type, such as a class, struct or interface, if there is one among them, and otherwise the first in the order of OpenGrok.
Parameters do not count as definitions. Unlike in a definition search, lines that could not be
checked are left out, with `SYMBOL_NAMES_UNAVAILABLE`.

**Definition searches** (`search_symbol_definitions`, `mode=definition`, and `list_symbols` with a
name or wildcard) return only lines that define the symbol. OpenGrok also returns those that have
it as the name or type of a parameter, and the fields of a struct with this name, tagged `argument` like some methods.
The server checks lines with this tag in `/file/defs`, one request per file, for at most 100 files
and 5 seconds. It returns methods with their real `kind` and leaves out the rest with
`PARAMETERS_OMITTED` or `MEMBERS_OMITTED`. Lines that it cannot check, also because
the query is fuzzy or combines regexes, stay in the results as `argument`, with
`SYMBOL_NAMES_UNAVAILABLE`. `total_hits` counts files before this, and a page can be empty while
`next_cursor` is set. **Reference searches** are checked the same way for the real `kind`. They keep
parameters, and leave out only fields on lines that do not contain the name.

**`snippet` is missing** (`null` in `list_symbols`) if OpenGrok did not send the source line, as for the fields of a
struct with the name searched for, and the server could not get it from `/file/defs`. Text from there has no
indentation and at most 500 bytes.

**Symbols from `list_symbols`** carry the `name`, `kind` and `line_number` of each
definition. The search result has only one kind per line and no name, so the server reads
the definitions of each file on the page from `/file/defs`: one request per file, for at
most 100 files and 5 seconds. A plain `symbol` such as `Engine` needs one only for lines tagged `argument`.
Where definitions cannot be read, or the project of a hit is uncertain, `name` is missing, `kind` is a guess, and
`SYMBOL_NAMES_UNAVAILABLE` says how many lines are affected. A function's parameters are
listed only with `kind=argument`, or, in a list without `symbol`, if they are on a line of their own.

`kind` takes the ctags kinds, which differ by language: a Go method is a `func`, a Java
method is a `method`. `func` and `function` match each other. The scope that OpenGrok adds
is ignored, so `method` matches `method in Engine`.

When `list_symbols` is called with `kind` set, the response also includes:

- `kind_filter_active` (boolean, `true`) — kind filtering was applied page-locally.
- `kind_matches_on_page` (integer) — count of symbols on this page after the kind filter, also if it is 0.
- `total_hits_scope` (`"pre_kind_filter"`) — `total_hits` counts the files with
  definitions before the kind filter.

**Individual result items** carry:

- `line_number` (integer, optional) — left out if the hit is a file or a commit, or if its line is unknown.
- `kind` (string, optional) — the ctags kind of the definition on the line. Reference searches include the
  definition of the symbol: a hit with a kind other than `argument` defines it. `argument` is a line with a parameter
  that has the symbol as name or type.
- `snippet` (string, optional) — the matching text as plain text, with OpenGrok's
  HTML decoded: `<`, `>`, `&` and quotes appear as in the source. Matches are not
  marked, so a `<b>` is part of the source. For some definitions, such as struct
  fields, OpenGrok sends the symbol and its scope instead of the source line.
- `citation.url` (string) — a URL pointing to the matching file or symbol in
  the OpenGrok web UI. Always preserve this in answers so users can navigate
  to source, as `[path:line](citation.url)`. This is the canonical link field.
- `citation.markdown` (string, optional) — a ready-to-surface clickable link,
  `[title](url)`. Not in searches with `response_mode=compact`, nor in file reads and outlines with the
  `economy` profile, which only have `citation.url`. Only if a URL is available.
  In a commit search it shows the file as the commit left it, and so do `display_url` and `raw_url`. For the change, use the
  `url` of the commit in the history of the file.
- `other_files` (array of strings, optional) — in a commit search, the other files on this page
  that the commit changed.

**Response detail** (`response_mode` on search tools; default from agent profile —
`economy` → `compact`, `rich` → `full`; per-call value overrides):

- `full` — normal result shape including `display_url` / `raw_url`
  when `include_links` is true, and automatic context expansion when
  `expand_context` is true, or left out with the `rich` profile.
- `compact` — skips automatic context expansion, but not that of `expand_context=true`,
  and leaves out what repeats. Each hit keeps `file_path`, `line_number`, `kind`,
  `snippet`, any source or context, and `citation.url`. Left out are `result_id`, `resource_uri`,
  `symbol`, `attribution_source`, the other fields of `citation`, and the legacy `warning`.
  `project` is only at the top level if all hits have that project, and otherwise in every hit.
  A search in several `projects` has an empty `project` at the top level in each mode, and lists them in `projects`.
  `include_links=true` returns `display_url` and `raw_url`.

`response_mode` is independent of the tool surface (`compact` vs `full` tools).
The shipped compact **tool surface** does not imply `response_mode=compact`.

Prefer `OPENGROK_MCP_AGENT_PROFILE=economy` (shipped default) or per-call
`expand_context`, `include_links`, and `page_size` when you need fine control.
Set `OPENGROK_MCP_AGENT_PROFILE=rich` or `response_mode=full` for answer-ready
payloads.

**Commit searches** (`mode=history`, or `hist:` in a `full_text` query) return one result per commit
and page. `snippet` has the revision, date, author and message, `line_number` is left out, `file_path` is
the first file and `other_files` has the rest. OpenGrok pages by file, so a commit that changed many files can
be on several pages, each with a part of its files. `page_size` and `max_results` count commits here: further files of a commit on the page do not fill it. `COMMITS_SPAN_PAGES` says so when there is more than one page. The email addresses of authors are removed as in `get_file_history`. If an
author has none, an address in the first words of the message can be removed instead. Long
commits are cut at 2000 characters with `COMMIT_MESSAGES_SHORTENED`. Addresses in source code stay.
For several words, with `tokenized=true` or joined by `AND`, OpenGrok returns each commit with one of them if the history of the file has
them all. The server leaves out commits that do not have all words, with `COMMITS_WITHOUT_ALL_WORDS`. `total_hits`
counts files before this, and a page can be empty while `next_cursor` is set. Common words that OpenGrok ignores, such as `the` and
`for`, do not count, with `COMMON_WORDS_IGNORED`, nor do words that are only in a removed address. Queries with other syntax, such as `OR`, `-word` or a phrase next to a word, are not checked, and
`LOOSE_WORD_SEARCH` says so.

**Diagnostics:** internal search counters are omitted by default. When
`OPENGROK_MCP_DIAGNOSTICS=true`, search-like outputs include a `diagnostics`
block with `offset_used`, `opengrok_start`, and `opengrok_max_results`. Do not
depend on this block unless the deployment explicitly enables it.

**Additive-only rule:** new output fields may be added freely — they are
additive and do not break existing consumers. Never repurpose or rename an
existing output field without a spec, a migration note, and a version bump.

---

## Errors

Fail explicitly; never return a silent empty result where an error is correct.

Failed tool calls return structured error content in MCP `StructuredContent`:

- `error_code` (string) — machine-readable code for branching (e.g.
  `FILE_NOT_FOUND`, `INVALID_CURSOR`, `UPSTREAM_HTTP_ERROR`).
- `message` (string) — actionable human-readable explanation.
- `suggestion` (string, optional) — concrete next step for validation and query
  parser failures.
- `details` (object, optional) — extra context such as `http_status` and
  `path` for upstream HTTP failures.

The MCP result `Content` text duplicates `message` for clients that do not read
structured content. Agents should prefer `error_code` over parsing prose.

Concrete error conditions that must fail with a clear message:

- **32 MiB response-body cap** — API and raw fallback responses exceeding this
  limit fail with an explicit error. Do not silently truncate or return partial
  data; report that the response exceeded the size limit and suggest narrowing
  the search or requesting a smaller file.
- **Malformed or mismatched cursors** — rejected with `INVALID_CURSOR`, not
  silently discarded.
- **Rejected credentials** — once OpenGrok rejects the configured credentials,
  every tool fails with `AUTH_REJECTED` (with a `suggestion` telling the agent to
  report it to the user, and `details.rejected_at`/`details.path`) and no further
  request is sent until the server restarts, or until the user logs in again on the
  [login page](configuration.md#login-page).
- **OpenGrok not usable yet** — the server connects to its client before it has
  checked OpenGrok. Until a check succeeds, every tool, memory tools included (except with saved servers), fails
  with one of these codes. `message` gives the cause and `suggestion` the setting to
  change. Reading a resource fails with the same text.

  | `error_code` | Cause | What helps |
  | --- | --- | --- |
  | `CONFIG_INVALID` | A setting is missing or wrong, or no server is configured | Correct it and restart; for saved servers no restart |
  | `OPENGROK_UNREACHABLE` | No connection, no answer yet, an untrusted certificate, or HTTP 5xx | Fix the network or VPN and call again; no restart |
  | `OPENGROK_API_NOT_FOUND` | The address answers, but not as the OpenGrok API | Correct `OPENGROK_MCP_BASE_URL` and restart; for a saved server run `setup` again, no restart |
  | `AUTH_REQUIRED` | OpenGrok wants a login and none is set, the credential store with the saved one cannot be read, or the login may not search | If the message names the credential store, unlock it first. Otherwise log in on the page, no restart; or set `OPENGROK_MCP_API_TOKEN` and restart |

  A call waits at most 5 seconds for the check. After a failed check the next call
  starts another; calls made at the same time share one. No message contains the token
  or the full OpenGrok address.
- **Login page** — unless `OPENGROK_MCP_API_TOKEN` is set, `AUTH_REQUIRED` and `AUTH_REJECTED` have
  the link to the [login page](configuration.md#login-page) in `suggestion` and `details.login_url`. Pass it to the user,
  and call the tool again after the login. Clients that support elicitation with `mode: "url"` get the link as such a request
  first: an input request with the ID `opengrok_login` for protocol 2026-07-28, and `elicitation/create` for older ones, which works only over stdio. The
  call waits up to 30 seconds in total for the answer and the login (5 over HTTP) and then runs. If the user declines, the error says so and has no link. Reading a
  resource only returns the text. If HTTP mode has no page, `suggestion` names the command to run and there is no `login_url`.
- **First server** — while no server is saved, `CONFIG_INVALID` has a link in `suggestion` and `details.add_server_url` to a page where the
  user can add one, over stdio only. Pass it on, and call the tool again afterwards; no restart. With several
  servers, the instructions over stdio name the tool `opengrok_servers`, which adds more. The link cannot show or change saved
  servers. Clients with `mode: "url"` elicitation get it as for the login page, with the ID `opengrok_first_server`.
- **File-read failures** — HTTP 404 on raw file fetch maps to `FILE_NOT_FOUND`
  with project/path guidance; other upstream HTTP errors use
  `UPSTREAM_HTTP_ERROR` with `details.http_status`.
- **Path traversal** — a `file_path`, or a `path` to list, that leaves the project with
  `..` is rejected with `INVALID_FILE_PATH` (and a `suggestion`) before any OpenGrok
  request is sent.
- **Unsupported exclusions** — a `path_exclude` value that starts with `!`, or lists
  in braces that stand for more than 50 values, are rejected with
  `INVALID_PATH_EXCLUDE` (and a `suggestion`) before any OpenGrok request is sent.
- **Validation failures** — wrong operation, missing required fields,
  invalid field types, and unknown fields return `UNKNOWN_OPERATION`,
  `MISSING_REQUIRED_FIELD`, `INVALID_FIELD_TYPE`, or `UNKNOWN_FIELD` with a
  `suggestion`, on every surface. Gateway payloads are checked like the arguments of a tool. If an unknown
  field has a known equivalent, the message starts with it, as in `Use page_size instead of limit.`, or
  with the operations that accept it, as in `Only operation=context accepts line_number.` Such names are not accepted as aliases. Errors must not leak a raw JSON Schema `oneOf` failure to agents.
  When a call both omits a required field and passes unrecognized ones,
  `MISSING_REQUIRED_FIELD` also names the unrecognized fields (message plus
  `details.unknown_fields`) so the agent corrects both causes in one round trip.
  Note: tools take no `offset`/`limit`; pagination is cursor-based
  (`next_cursor` → `cursor`), and a part of a file is read with `start_line` and `end_line`, or
  around a line with `operation=context` / `get_file_context`.
- **Line ranges** — a `start_line` or `end_line` that cannot be read fails with
  `INVALID_LINE_RANGE`. The message starts with what to send instead.
- **OpenGrok query parser failures** — upstream search `400` responses map to
  `QUERY_PARSER_FAILED` when the query parser rejected the syntax. The
  suggestion names the character or operator that probably caused it and shows the
  quoted form, such as `"bar("` for `foo AND bar(`. For symbols it says to leave out
  punctuation. OpenGrok does not report the cause, so this is a guess from the query.
  If nothing stands out, the suggestion covers quoting text copied from code,
  slash-delimited regex (`/.../`), and wildcard caveats.

Error messages must be actionable: tell the agent *why* the call failed and
what to try next.

---

## Warnings

Responses carry structured warnings:

- `warnings` (array) — `{ "code": "<CODE>", "message": "<text>" }` entries.
  Prefer matching on `code` rather than parsing `message`.
- `warning` (string, legacy) — space-joined messages from `warnings`; kept for
  backward compatibility, but not in searches with `response_mode=compact`, nor in other responses
  with the `economy` profile, the default.

Agents must read warnings — they carry information that changes how results
should be interpreted.

**Warning codes** (non-exhaustive):

| Code | Meaning |
|---|---|
| `PAGE_SIZE_TRUNCATED` | The page's files hold more matching lines, commits or symbols than `page_size` (or search-and-read `max_results`); the rest follow via `next_cursor` |
| `COMMITS_SPAN_PAGES` | A commit search has more than one page. A commit can be on several, and `other_files` only has its files on this page |
| `LINES_SHORTENED` | Lines longer than `OPENGROK_MCP_MAX_LINE_LENGTH` were cut. Says how to read the rest with `start_column` |
| `REPLY_SIZE_LIMITED` | The reply would be too large. A file read has fewer lines, and `next_cursor` or a range for the others. Searches have all results, but some without snippet, `context` or `content` |
| `PAGE_SIZE_CAPPED` | The requested `page_size` is above the maximum, which was used instead |
| `AUTO_QUOTED_QUERY` | Bare multi-word query, or text that looks like code, auto-wrapped in quotes |
| `LOOSE_WORD_SEARCH` | Query sent as written, with words or parts of a name that match separately. In a commit search: the query has syntax such as `OR`, `-word` or a phrase next to a word, so a commit may have only some of the words |
| `PATH_EXCLUDE_MATCHES_PROJECT` | A `path_exclude` value matches the names of searched projects, so nothing from them is returned, or the names satisfy its wildcard, so only the rest of the value counts |
| `INLINE_FIELDS_SEARCHED_AS_TEXT` | Fields such as `date:` or `-path:` outside `full_text` mode, where OpenGrok searches them as text |
| `NO_RESULTS` | Nothing matched. Names the projects that were searched, up to 5, if there were several, or if the call named none and the default project was used. Then it also names up to 5 others that were not searched, if they are known. Says when the index was last updated and the date of the newest commit in the copy of the project, if known, and what may be too strict: whole words, case-sensitive symbol names, a phrase, a regex, a date format, or a filter. For commit searches it also says how to find the commit behind a line of code, if files can be read |
| `FILE_TYPE_NO_MATCH` | Nothing matched, and `file_type` is not a known analyzer name |
| `HIGH_HIT_COUNT` | `total_hits` above advisory threshold |
| `SORT_UNSUPPORTED` | OpenGrok did not sort a test search at startup; sorting needs 1.14.5 or later. With `sort=date` the results are in relevance order. With `sort=path` they are sorted only within each page. |
| `SORT_DATE_IS_FILE_TIME` | On the first page with `sort=date`. The order follows the time of each file on the OpenGrok server, which can be later than its last change. OpenGrok does not send the time with a result. |
| `KIND_FILTER_PAGE_LOCAL` | `list_symbols` kind filter applied page-locally |
| `NO_HISTORY` | OpenGrok has no history for the path of a history request |
| `COMMIT_FILES_OMITTED` | Commits in the history of a directory or project changed more than 10 files, or their lists of files were too large to load |
| `PROJECT_COPY_MAY_BE_OLD` | In the project list, or on the first page of a file read, or of a search or symbol list whose results are all from one project: the newest commit of a project is more than 30 days older than the index |
| `NEWEST_COMMIT_UNKNOWN` | In a project overview, or a list of up to 10 projects: the age of the copies of the named projects is unknown, because OpenGrok has no history for them or did not return it in time. On the first page of a file read, or of a search or symbol list whose results are all from one project: that project has no history |
| `COMMIT_MESSAGES_SHORTENED` | Commit messages were cut: at 500 characters in the history of a file, at 2000 in a commit search |
| `OUTLINE_TRUNCATED` | A file outline has more definitions than the page; the rest follow via `next_cursor` |
| `ANNOTATIONS_UNAVAILABLE` | A file read has no blame data, or only for some lines, because OpenGrok has no more, failed, or took longer than 5 seconds. The content is complete. |
| `AMBIGUOUS_SYMBOL` | `find_symbol_and_references` found several definitions and returned one, a type if there is one; the others are in `other_definitions` |
| `REFERENCES_IN_FEW_FILES` | On its first page, `find_symbol_and_references` returned at least 5 references per file on average, and more follow in further files. Says how to list the files. |
| `SYMBOL_NAMES_UNAVAILABLE` | Definitions of some files could not be read, so their lines in `list_symbols` have no `name` and may have the wrong `kind`, `find_symbol_and_references` may miss a definition, a definition search may include parameters, or a `snippet` is missing |
| `PARAMETERS_OMITTED` | A definition search or symbol list left out lines that only have the symbol as the name or type of a parameter. |
| `MEMBERS_OMITTED` | A definition search or symbol list left out members of the symbol, such as struct fields. A reference search left them out only on lines without the name. |
| `COMMITS_PER_FILE_LIMITED` | A commit search got about 10 commits for a file, which is the most that OpenGrok returns. Names the files, whose other commits can be missing. |
| `COMMON_WORDS_IGNORED` | A commit search has words such as `the` that OpenGrok does not index in commit messages. Names them. The commits may not have them, and a search for nothing else finds nothing. |
| `COMMITS_WITHOUT_ALL_WORDS` | A commit search for several words left out commits that do not have all of them. |
| `INLINE_FIELDS_PICK_FILES` | The query has `defs:` or `refs:`, which pick files. The results are all lines in them that contain the name. |
| `LARGE_SYMBOL_LIST` | Definitions matched in more than 100 files. Says how many calls the whole list takes, and with the largest `page_size`. Only on the first page |
| `FILE_LIST_TRUNCATED` | A listing hit the 5,000-entry `/list` cap, or a project overview did not read every directory or left out top-level entries |
| `FILE_READ_FAILED` | A compound read keeps the indexed hit without a source window. The warning counts unreadable files once each. If phrase lookup failed, the hit has no `line_number`. |
| `STALE_SEARCH_HIT` | One or more indexed lines are past EOF in fetched source. Those hits have no source window and link to the file. |
| `ATTRIBUTION_UNCERTAIN` | One or more hits have uncertain project attribution. Those hits have no source window or links. |
| `CONTEXT_WINDOW_CAPPED` | Search-and-read context windows were capped at 500 lines |
| `FIRST_MATCH_ONLY` | OpenGrok matched a phrase per file, not per line. Each file is listed once, at its first match, and at least one file contains more. If the phrase has one name before a parenthesis, as in `client.Do(`, it suggests a search for that word alone, which returns every line. |
| `LINE_NUMBER_UNKNOWN` | One or more hits have no `line_number` and no snippet. The file matches, but the position is unknown, or the query has only filters such as `date:` and there is no line to find. Their citations link to the file. |
| `EXPANSION_BUDGET_HIGH` | Context that was added without `expand_context=true` is at least 4 KB and ~50% of the snippet and context text on the page; use economy profile or `expand_context=false` |
| `NO_DEFINITION_FOUND` | The definition search returned no hits. |
| `BEST_EFFORT_IMPLEMENTATION` | Implementation search is heuristic |

Live warning triggers:

- **Auto-quoting of bare multi-word queries and code.** When `tokenized=true` is
  not set and no Lucene syntax is detected, the server wraps a query of several
  words, or a single token with punctuation such as `map[string]any` or
  `http.Client`, in quotes and emits a warning. It escapes quotes and backslashes
  inside. These count as Lucene syntax:
  - a field (`full:`, `defs:`, `refs:`, `path:`, `hist:`, `type:`, `date:`,
    `project:`) directly followed by its value, or a standalone `AND`, `OR` or
    `NOT`
  - when the rest of the query is also valid Lucene: a word with a leading `+` or
    `-`, a quoted phrase, `/regex/`, wildcard within one word (`foo*`), fuzzy term
    (`foo~`), backslash escape, or a space between a field and its value. After
    `type:`, `date:` and `project:` the space is only accepted before a range

  A lone `*` is sent as written too and matches every file. In `history` mode it
  shows only one commit per file. To list the commits of a file, set `path_prefix`
  and search for something they all contain, such as the year (`2026`).

  Some signs of code outweigh these. A leading `*` next to other words is a
  pointer (`return *param`); write `cursor AND *Service` for a wildcard. A leading
  `+` or `-` does not count before a number of one or two digits (`return -1`;
  write `-"10"`), or when the query has a backtick or a standalone symbol such as
  `=`, `|` or `#`. Text between slashes next to other words is a path
  (`GET /api/`) unless the query has regex syntax such as `/a.*b/`.

  Some modes differ, because OpenGrok indexes them by name or path component.
  `definition` sends a single token as written, and `reference` a qualified name
  such as `Service.Search` or `Service::Search`. `path` sends a single token as written, and several
  words too if they contain any of `" + - : * ?` or a boolean operator.

  The phrase match is the default and usually the most precise result for code;
  the warning is informational, not a correction. Agents should inspect the
  returned hits before setting `tokenized=true`, which is only for broader
  independent-term (bag-of-words) matching — not a routine "opt out".
- **Loose word searches.** In a query sent as written, neighbouring words that no
  operator joins (`git commit -m`) and the parts of a name with punctuation
  (`http.Client -path:test`) match separately. `LOOSE_WORD_SEARCH` says so and how
  to search for the literal text instead, or, in `definition` and `reference`
  mode, for the last part of the name. It is not emitted in `path` mode, or for
  `tokenized=true`, which asks for this.
- **Inline fields outside `full_text` mode.** `full:`, `defs:`, `refs:`, `path:`,
  `hist:`, `type:`, `date:` and `project:` only work in `full_text` mode. `date:` is
  the time of the file on the OpenGrok server, which can be later than its last commit, and
  needs dates without dashes, as in
  `date:[20260101 TO 20261231]`. In `definition`, `reference`, `path` and `history` mode
  OpenGrok searches them as text, and `INLINE_FIELDS_SEARCHED_AS_TEXT` says so. To find
  commits by date, list the history of the project or a path.
- **`defs:` and `refs:`.** OpenGrok uses them to pick files and returns every line in those files
  that contains the name, also calls and comments. `INLINE_FIELDS_PICK_FILES` says so. For
  definitions only, use `mode=definition` or a definition search with the bare name.
- **Queries with only filters.** `date:`, `path:`, `type:`, `project:` and `hist:` match whole
  files. Results have no `line_number`, and `LINE_NUMBER_UNKNOWN` says that there is no line to find,
  except with `hist:`, which returns commits.
- **`total_hits > 500`.** High result counts trigger a warning advising the
  agent to narrow with `path_prefix`, `file_type`, or a more specific query.
  Searches for definitions and references do not accept these filters, so there it
  suggests a code search with `mode=definition` or `mode=reference`. Treat this as a signal to iterate rather than paginate through hundreds of
  pages.
- **Page-local kind filtering in `list_symbols`.** OpenGrok has no server-side
  ctags-kind filter. The MCP layer filters the returned page. When a `kind`
  filter is active and more pages exist, a warning is emitted. `total_hits`
  counts all definitions before the filter; the per-page kind match count is
  reported separately.
- **Truncation.** Any response that hits a cap emits a warning alongside
  `truncated=true`. See `## Truncation` below.
- **Attribution uncertainty.** When a search hit has uncertain project
  attribution, the result carries `attribution_uncertain=true`,
  `attribution_warning`, and `attribution_source` when available. These fields
  are also returned for compound text search and compound symbol definitions.
  Retry with one verified project before using a flagged hit as evidence.

---

## Pagination

Paginated tools use a `next_cursor` / `cursor` round-trip.

**Response fields:**

- `next_cursor` (string) — present when more pages exist; absent or empty when
  there are no more results. Pass the value verbatim as `cursor` on the next
  call.
- `page` (integer, optional) — current page number (1-based).
- `total_pages` (integer, optional) — total number of pages for the current query, or the least
  number if `total_pages_is_minimum` is `true`. Left out if nothing matched.
  Both count pages of files. In searches and symbol lists they are left out, with
  `total_pages_is_minimum`, when the matches in the files of one page are split over several responses.
- `has_more` (boolean) — `true` when `next_cursor` is present.

**Cursor internals:** the cursor encodes the original query context — query,
mode, project, sort order, offset, and page size. When `OPENGROK_MCP_CURSOR_SECRET` is set,
cursors are HMAC-signed to prevent tampering; without it they are unsigned.
Malformed or mismatched cursors are always rejected with an explicit error.

**Stopping condition:** when `next_cursor` is absent or empty, there are no
more pages. Do not re-request the last page.

**When to stop early:** if `total_hits > 500` and a warning is present, narrow
the query rather than consuming more pages. If `truncated=true`, further
pagination will not retrieve the truncated entries — narrow the path instead.

---

## Citations

When `citation.url` is present and non-empty, write `[path:line](citation.url)`
to link the user to the location supplied by OpenGrok.

If the source file cannot be read, `search_and_read` and the definition in
`find_symbol_and_references` retain the indexed location, citation and any snippet.
The response includes `FILE_READ_FAILED`, with empty `content` and zero
`start_line` and `end_line` for those hits. Verify the location before citing it.

In `search_and_read`, the definition returned by
`find_symbol_and_references`, and search context expansion, the fetched file
may end before the indexed line. Affected hits have a positive `line_number`
and no `citation.line`. They keep the indexed location and any search snippet.
The response emits `STALE_SEARCH_HIT`, omits the
expanded context or returns an empty compound window with zero bounds, and
returns file-level URLs and resource URIs with no line anchor. With
`response_mode=compact`, which has no `citation.line`, these are the hits whose
`citation.url` does not end in `#` and the line. Re-run a
narrow search or read the file to locate the current line before citing it.
For hits flagged `attribution_uncertain`, `citation.url` is empty, and
`citation.markdown` and `resource_uri` are absent.

---

## File listings

`list_files`, and `opengrok_projects` with `operation=files`, return the entries of one
directory; subdirectories are not expanded. Every `path` is relative to the project root,
such as `src/main.go`: pass it as the `file_path` to read, or as the `path` to list.
`get_project_overview` uses the same form in `top_dirs` and `top_files`. Slashes around
the requested `path` are ignored, so `/src/` lists `src`. In the overview, `description` is the first line of the last commit message, 120
characters at most. A missing directory fails with
`FILE_NOT_FOUND`; a `path` that is a file gives an empty list.

## Truncation

When a response hits a cap, it sets `truncated=true` and adds an entry to `warnings`.
Truncation is never silent.

Known truncation points:

- **5,000-entry `/list` cap.** Each directory listing is capped at
  5,000 entries. `list_files` and `get_project_overview` report
  `truncated=true` and a warning when this limit is reached. Further pagination
  cannot retrieve entries beyond the cap — narrow the requested `path` instead.
- **Project overview limits.** `get_project_overview` reads the root and up to 200
  directories below it, level by level, for at most 5 seconds. If more remain, or some
  cannot be read, `total_files`, `total_dirs` and `languages` are minimums. `top_dirs` and
  `top_files` hold at most 50 entries each. Both cases set `truncated=true` with a
  `FILE_LIST_TRUNCATED` warning that says what is missing.
- **Automatic context expansion limits.** When search results include fetched
  source context, results beyond the configured result limit, file limit, or
  fetch concurrency are skipped. The `expansion` diagnostics field describes
  what was and was not expanded, including `expanded_context_bytes`. When
  context that the caller did not ask for is at least 4 KB and ~50% of the snippet
  and context text on the page, `EXPANSION_BUDGET_HIGH` is emitted.
  Never assume every result includes expanded context.

### Long lines and large replies

Generated files can have lines of millions of characters. Every surface, operation and resource that returns source has two limits:

- **Length of a line**, 2,000 characters by default. Searches keep the part around the match, and file reads the start, or what follows `start_column`.
  A file read that cut a line at its end has `truncated=true`. Without `next_cursor`, all lines are there, and `hint` says so.
  `[N characters left out]…` and `…[N characters left out]` stand for the rest, and `LINES_SHORTENED` says how to read it. A cut `snippet` of a search ends
  with `…[the line may go on]` instead, because OpenGrok does not say how long the line is. A `start_column` after the end of every line read has `LINES_SHORTENED` too.
- **Size of a reply**, 500,000 bytes by default, for the whole result or error, without the id of the request. It has the same content twice, as `structuredContent` and as text, and both count. File reads end a page earlier, with `truncated=true`. Searches keep every result and its
  line, and leave out the text of the last ones. Both have `REPLY_SIZE_LIMITED`. A reply or an error that is still too large is not sent, and the call fails with `REPLY_TOO_LARGE`.

Both can be [configured](configuration.md#size-of-replies).

If you add a new cap, you must also add a `truncated=true` indicator and an
entry in `warnings` with a narrowing suggestion. Silent truncation is a contract
violation.

---

## Tool Surfaces

The server exposes three tool surfaces via `OPENGROK_MCP_TOOL_SURFACE`. When
unset, the shipped default is **`compact`**. Set `full` to restore the
fine-grained tool list unchanged from prior releases.

| Surface | Tools | Call shape |
|---|---|---|
| **`compact`** (default) | `opengrok_projects`, `opengrok_search`, `opengrok_symbols`, `opengrok_read` | Flattened: `{ "operation": "<op>", …fields }` — no `payload` wrapper |
| **`full`** | `search_code`, `read_file`, `list_symbols`, … | One tool per operation; top-level typed fields |
| **`gateway`** (experimental) | `opengrok_discover`, `opengrok_call` | `{ "operation": "<gw-op>", "payload": {…} }` |

**Compact operation inventory** (capability-gated per operation; absent ops are
omitted from both schema enum and tool description):

| Tool | Operations |
|---|---|
| `opengrok_projects` | `list`, `files`, `overview` |
| `opengrok_search` | `code`, `read` |
| `opengrok_symbols` | `definitions`, `references`, `find`, `implementations`, `cross_project`, `list` |
| `opengrok_read` | `file`, `context`, `outline`, `history` |

**Deliberate full-only divergence:** memory tools (`memory_*`) are not registered
on compact (stdio-only on full). This is the single intentional capability gap
between surfaces.

**Schema/description coherence:** each compact tool's `ListTools` description
lists only the operations present in that tool's discriminated input schema
(both derived from the same capability-gated operation set).

---

## Capability Gates

Tools are gated by probing the backing OpenGrok instance in the background after
startup. The first tool list waits for it up to 300 ms and then has only the tools and operations that
work. If the probe takes longer or fails, the server lists every tool of the surface at first. When a probe
succeeds later, it removes those that do not work and sends `tools/list_changed`; a client
that still calls one gets `TOOL_UNAVAILABLE`. If a tool is absent from the tool list
after that, the server could not verify the required OpenGrok capability — not necessarily that the feature is
permanently unavailable.

Examples:

- File-read and compound-read tools require the `GetFileContext` capability.
- If `OPENGROK_MCP_PROBE_FILE` is not configured, the server uses a configured
  web fallback URL to establish the capability; actual failures surface on the
  first real read.
- File reads, file lists, outlines and history are checked on their own. Rejected credentials there
  do not stop search. They do stop the other optional requests until a restart (blame, the
  index time and symbol names), because each rejection can count as a failed login. If the checked file no longer exists they are hidden too; set
  `OPENGROK_MCP_PROBE_FILE` to a file that does.
- `opengrok://capabilities` lists missing capabilities in `gated`, each with a `reason_code`, a `remediation` and, in
  `operations`, the operations of the current tool surface that need it, such as `opengrok_projects operation=files`. An operation can need several. `PROBE_FAILED` means that
  the check failed. `LOGIN_REFUSED` means that OpenGrok answered it with 401 or 403 although a login is set, `LOGIN_REQUIRED` the same
  without one. `LOGIN_REFUSED` can also mean that it was
  skipped because an earlier check had the login rejected. `ProjectList` and `ServerSideSort` are only listed for these two reasons: `list_projects` and sorting still work in part, so they have no `operations`. Other requests can work
  even without a valid login, so check the login as well as its permissions.
- Gateway mode (`OPENGROK_MCP_TOOL_SURFACE=gateway`) is experimental; its
  manifest and operation names may change before 1.0.

Do not treat a missing tool as a permanent failure. Check capability
configuration and retry after adjusting the probe target.

---

## Backward Compatibility

Stable defaults stay stable. Do not change a public default, rename a field,
or alter pagination or cursor semantics without:

1. A feature spec documenting the change.
2. A migration note explaining what agents must update.
3. A version bump consistent with the severity of the break.

This is grounded in constitution Principle V — see
[`.specify/memory/constitution.md`](../.specify/memory/constitution.md).

Additive changes (new optional inputs, new output fields, new warning triggers)
do not require a migration note but do require tests and docs updated in the
same change.

---

## Experimental Fields

Any field, tool, or behavior introduced as experimental must be explicitly
labeled as such in:

- The tool description (schema-level, visible to agents).
- The relevant `docs/` file.
- The environment variable or config name (e.g. `OPENGROK_MCP_TOOL_SURFACE=gateway`).

Experimental behavior may change between minor versions. It must not silently
alter stable tool behavior or defaults — the experimental path must be
explicitly opted into. If an experimental feature increases response size,
tool-call count, or automatic file fetching, it must define explicit limits,
defaults, and warnings before shipping.
