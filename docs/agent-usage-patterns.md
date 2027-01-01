# Agent Usage Patterns

**Document status:** live — this file is tracked by git and reflects the
current stable surface. If you are iterating on a pre-release branch, check for
uncommitted changes or a newer version in the working tree before treating this
as authoritative.

This document describes effective patterns for AI agents using the
opengrok-go-mcp server. **Compact is the default surface**; set
`OPENGROK_MCP_TOOL_SURFACE=full` for fine-grained tools. Patterns below show
compact first, then full equivalents. The full tools take the same fields without
`operation`.

**Capability ground truth:** before planning multi-step workflows, read the
`opengrok://capabilities` MCP resource (JSON manifest with `interface_version`,
registered tools, gated families with remediation, active `agent_profile`, and
`project_catalog` including `project_required` when no default project). Tool
`operation` enums from `ListTools` must match the manifest.

**Several servers:** if the tools have a field `server`, more than one OpenGrok is saved. Add `server` to every call in the
patterns below. Take the name from the user, or from instructions that say what each name stands for; otherwise ask. Do not try one server
after the other: a result from the wrong one looks right. To compare two, make one call for each. Cursors, links and resources belong to the server that returned them.
The resource is then `opengrok://server/<server>/capabilities`.

---

## 1. Symbol Investigation: find → read context → follow references

The most common pattern for understanding a piece of code.

**Step 1 — locate the symbol.**

Using compact tools (`opengrok_symbols`):

```json
{
  "operation": "definitions",
  "symbol": "ValidateEmail",
  "project": "platform"
}
```

Using full tools:

`search_symbol_definitions` with `symbol: "ValidateEmail"`.

Returns the file path, line, snippet and citation URL of each definition. Pass
`expand_context: true` for the surrounding lines, which the default economy profile
leaves out. Parameters are left out. A result with `kind` `argument` could not be checked.

**Step 2 — read the definition file.**

If the snippet isn't enough, read the file with `opengrok_read`:

```json
{
  "operation": "file",
  "project": "platform",
  "file_path": "src/validation/email.go"
}
```

Or `read_file` in full mode. Add `start_line` and `end_line` to read only a part. Each line of
`content` starts with its number, as in `12|text`, so you can cite it without counting.

Alternatively, use `get_file_context` (or `operation=context`) with the exact
`line_number` from the search result to get a targeted window.

**Step 3 — follow references.**

Find the usages of the symbol in the project (`opengrok_symbols`), and follow
`next_cursor` for more:

```json
{
  "operation": "references",
  "symbol": "ValidateEmail",
  "project": "platform",
  "path_exclude": "test"
}
```

`path_exclude` is optional. Here it leaves out tests.

Or `search_symbol_references` in full mode.

The results also include the definition itself, and can include text such as a
string that contains the name.

Each reference result includes the file path, line number, snippet, and citation
URL. Include `citation.url` when answering about a specific symbol so the user
can navigate to the source.

**Step 3b — find implementations.**

For interfaces and abstract types, search for candidate implementations
(`opengrok_symbols`):

```json
{
  "operation": "implementations",
  "symbol": "Notifier",
  "project": "platform"
}
```

Results are best-effort reference matches, not guaranteed implementations.

---

## 2. Structural Exploration: project overview → list symbols → drill into files

Useful for understanding a project's architecture before diving into specific
code.

**Step 1 — get the project overview** (`opengrok_projects`):

```json
{
  "operation": "overview",
  "project": "platform"
}
```

Or `get_project_overview` in full mode.

This needs the `ListFiles` capability, as does listing a directory with `operation=files`
(`list_files` in full mode). If `opengrok://capabilities` lists it as gated, skip this step:
list symbols as in step 2, or find files with `mode=path` as in section 3.

Returns the files, directories and languages of the whole project, and its top-level
entries. `total_dirs` and `total_files` give a sense of project scale. In a large project
they may be minimums: `truncated` is then true and a warning says what was not read.

**Step 2 — list symbols by kind** (`opengrok_symbols`):

```json
{
  "operation": "list",
  "project": "platform",
  "kind": "interface",
  "path_prefix": "src/api/"
}
```

Gives you a bird's-eye view of the API surface. Kinds come from ctags and differ by
language: Java has `class` and `method`, while Go has `struct`, and its methods are
`function` too. If a kind finds nothing, list without `kind` to see which ones the code
has. The filter applies to one page at a time, so an empty page with a `next_cursor` does
not mean that there are none.

Set `include_snippets=false` for broad sweeps to reduce token cost.

This tool is available in full mode as `list_symbols`. In compact mode, use
`opengrok_symbols` with `operation=list`.

**Step 3 — read interesting files.**

Once you've identified files of interest, read them directly (`opengrok_read`):

```json
{
  "operation": "file",
  "project": "platform",
  "file_path": "src/api/handler.go"
}
```

Or in full mode, use `read_file`.

Before reading a long file, list what it defines with `operation=outline`
(`get_file_outline` in full mode) and then read the lines you need with
`operation=context`.

For very large files, use paginated reads: pass `next_cursor` from the response
to retrieve subsequent pages.

---

## 3. Broad Search → Narrow Query

When a query returns too many results, the server returns structured warnings
(`warnings[]` with codes such as `HIGH_HIT_COUNT`, and in full responses a legacy
`warning` string) at `total_hits > 500` for search tools.

**Example warning message:**

> `Query matched 873 files. Consider narrowing with path_prefix, file_type, or a more specific query.`

**Narrowing strategies (in order of effectiveness).** Code searches take all of these, and
symbol lists take `path_prefix` and `file_type`. Searches for definitions and references take
neither: use a code search for the symbol with `mode=definition` or `mode=reference`.

1. **Add `path_prefix`.** Restrict to a specific directory tree:
   `path_prefix: "src/auth/"` or `path_prefix: "internal/middleware/"`.

2. **Add `file_type`.** Filter by OpenGrok's analyzer name, not the file extension:
   `file_type: "golang"`, `file_type: "java"`, `file_type: "python"`.

3. **Use a more specific `query`.** If you searched for `error`, try a phrase such
   as `error handling`, or a name such as `ErrNotFound`. A regex needs slashes and
   matches a single word, as in `/err.*/`.

4. **Use `mode=path` to find files by name.** Names must match completely, so use a
   wildcard if you know only a part (`opengrok_search`):
   ```json
   {
     "operation": "code",
     "project": "platform",
     "query": "auth*",
     "mode": "path",
     "path_prefix": "src/"
   }
   ```
   A wildcard does not reach past a dot: use `*_test`, not `*_test.go`.

5. **Limit by project.** When searching across multiple projects, pass an
   explicit `project` to scope to a single project. Use `projects` (array) for
   a specific subset; `operation=cross_project` takes only `projects`. The `total_hits` in the response always reflects the
   true count — use it to decide whether more narrowing is needed.

When `total_hits > 500`, a `HIGH_HIT_COUNT` warning is emitted. Treat it as a
signal to iterate on the query rather than consuming more cursor pages.

---

## 4. Pagination: handling large result sets

Multiple tools return paginated results via a `next_cursor` field.

**Cursor contract:**

- Pass the literal `next_cursor` value from one response into the next request
  as `cursor`.
- The cursor encodes the original query context (query, mode, project, offset,
  page size). If the server has `OPENGROK_MCP_CURSOR_SECRET` set, cursors are
  HMAC-signed to prevent tampering.
- When `next_cursor` is absent or empty, there are no more pages.

**Example — paginating through search results** (`opengrok_search`):

```json
// First page
{ "operation": "code", "project": "platform", "query": "validateEmail", "page_size": 20 }
// → response includes "next_cursor": "eyJvZmZzZXQiOjIwfQ.Kd7..."

// Second page
{ "operation": "code", "project": "platform", "query": "validateEmail", "page_size": 20, "cursor": "eyJvZmZzZXQiOjIwfQ.Kd7..." }
```

The same pattern applies to all searches and lists, and to reading a long file.

**When `/projects/indexed` is restricted:** call `opengrok_projects` with
`operation=list` (`list_projects` in full mode) first. By default
the server scrapes the web UI project picker at startup unless
`OPENGROK_MCP_DISABLE_PROJECT_SCRAPE=true`. The result is a startup snapshot —
restart the server after projects change on the OpenGrok instance.

**When to stop paginating:**

- The agent has found the specific information it needs.
- The query returned a warning about high hit counts — narrow the query
  instead of paginating through hundreds of results.

`truncated: true` in a file listing (`opengrok_projects` with `operation=files`) is no reason to stop. The pages up to the cap of 5,000
entries can still be read, but the entries beyond it cannot: list subdirectories instead.

---

## 5. Cross-project search

You can search several projects at once. To stay within the configured ones, name them in
`projects`. `allow_all_projects` searches every project that the OpenGrok login can read,
which can be more than the server lists.

**Search across all projects** (`opengrok_search`):

```json
{
  "operation": "code",
  "query": "func Handler",
  "allow_all_projects": true
}
```

Results include a `project` field to identify the source project. Cross-project
attribution is heuristic. If a path matches none of several requested projects, the
result has `attribution_uncertain: true` and no link: repeat the search with a single
`project` before you cite it.

**Search references across projects** (`opengrok_symbols`):

```json
{
  "operation": "cross_project",
  "symbol": "Config",
  "projects": ["platform", "api-gateway"]
}
```

This is available as `search_cross_project_references` in full mode or
`opengrok_symbols` with `operation=cross_project` in compact mode.

Results are grouped by project. Per-result `attribution_uncertain` and search-level
`warnings` (e.g. attribution uncertainty) apply on both surfaces.

---

## 6. Compound operations

When file context is available, use these single-call patterns to reduce round-trips:

- **`search_and_read`** (full) / `opengrok_search` with `operation=read` (compact):
  search then automatically fetch file context around each hit.

- **`find_symbol_and_references`** (full) / `opengrok_symbols` with `operation=find`
  (compact): finds a symbol's definition and a page of its references in one call.
  Returns the first definition with its source, the locations of up to 10 others, and
  the references as snippets. Follow `next_cursor` for more references.

These tools need the `GetFileContext` capability. Without it, the server cannot read files
at all, so work with the snippets and links of a search. `opengrok://capabilities` says how
to enable it.

---

## 7. Structural queries (subclasses / implementers / call graphs)

OpenGrok finds *definitions* and text matches, not semantic relationships. An
exact-phrase text search such as `"extends Foo"` can find subclass candidates,
but it is not proof of a type hierarchy: it can still match comments, examples,
or non-code text, and it will miss relationships expressed differently. Do not
invent unsupported query forms such as `subclass:Foo`, call-graph operators, or
bare regex like `class.*extends`.

Two-step workflow:

1. **Scope with OpenGrok.** Use `opengrok_symbols` with `operation=list`, `kind` and
   `path_prefix`, or with `operation=definitions` (`list_symbols` and
   `search_symbol_definitions` in full mode), or an exact-phrase text search such as
   `"extends BaseController"` to locate candidate files. Regex requires
   slash-delimited Lucene syntax (`/.../`) where supported. Follow
   `next_cursor` until `has_more` is false to see everything; when a
   `kind` filter is active, remember `total_hits` is the pre-filter count.
2. **Match precisely with a local AST tool.** Run ast-grep (or similar) scoped to
   the paths from step 1, e.g. `class $NAME extends BaseController`.

This replaces the "search → truncated output → shell grep → cross-reference →
repeat" loop with two deterministic calls. `operation=implementations`
(`search_implementations` in full mode) remains best-effort (textual references, not semantic implementers) for the same reason.

---

## Notes for agent implementors

- **Citations** point to the OpenGrok web UI. With `STALE_SEARCH_HIT`, use the
  file link to identify the file. To cite a specific line, locate it in a
  fresh read using `read_file`, `opengrok_read` with `operation=file`, or the
  gateway operation `file.read`. With `ATTRIBUTION_UNCERTAIN`, retry in one
  verified project before citing the hit.
- **The `total_hits` field** is returned on every search response. It counts
  matching **files** (`total_hits_unit: "files"`), not results — code-search results are one per matching
  **line**, so `len(results)` can exceed `total_hits`. `total_results` is their number, if all are on the page and none can be missing. Use `results_on_page` to
  reconcile what you actually received, and `total_hits` to gauge volume before
  paginating.
- **Walk with `next_cursor`, not `total_pages`.** Paging is file-based while
  `page_size` caps lines, so a line-dense file spans several pages and
  `total_pages` (file units) understates the walk, and is left out on those pages. Following `next_cursor`
  until it is null yields every result exactly once. That is not every matching line if
  you set `max_hits_per_file`, or if `FIRST_MATCH_ONLY` says that a phrase was only found
  once per file: read those files to see the rest. `page_size` bounds
  the results per call, not the total you can reach.
- **Memory tools** (`memory_set`, `memory_get`, etc.) are **full-surface only**,
  process-scoped, and available only on stdio transport. They are not exposed on
  compact, on the gateway or over HTTP. Use them to retain context across invocations when the
  agent supports it.
- **Gateway mode** (`OPENGROK_MCP_TOOL_SURFACE=gateway`) exposes only two
  tools: `opengrok_discover` (list available operations) and `opengrok_call`
  (dispatch any operation by name). Use `discover` first to learn what's
  available, then call by name. This is useful for agents that prefer a
  dynamic discovery contract over a static tool list.
