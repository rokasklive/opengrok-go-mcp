// SPDX-License-Identifier: Apache-2.0

package mcpserver

import "encoding/json"

type SearchCodeInput struct {
	Project          string   `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	Projects         []string `json:"projects,omitempty" jsonschema:"several OpenGrok projects; omit unless the user explicitly names them"`
	Query            string   `json:"query" jsonschema:"REQUIRED. Several words, or text copied from code such as fmt.Errorf(, match as an exact phrase unless tokenized=true. In full_text mode, Lucene fields such as -path:legacy or defs:ClassName work. Case only matters in mode=definition and reference."`
	Mode             string   `json:"mode,omitempty" jsonschema:"full_text (default), path (files, or a directory), history (commit messages), definition, or reference"`
	PathPrefix       string   `json:"path_prefix,omitempty" jsonschema:"only results under this path: whole directory or file names, such as \"src/\" or \"api/client_test.go\", not part of a name"`
	FileType         string   `json:"file_type,omitempty" jsonschema:"OpenGrok analyzer name, NOT a file extension: golang not go, csharp not cs; a wrong value matches nothing"`
	Tokenized        *bool    `json:"tokenized,omitempty" jsonschema:"true finds files or commits that have all words of the query, in any place, instead of the exact phrase"`
	PathExclude      string   `json:"path_exclude,omitempty" jsonschema:"paths to leave OUT, separated by spaces. A plain word drops paths with a name that contains it (test drops query_test.go); with a slash or dot, whole names must match (internal/mcpserver, server.go, .go). * and ? are wildcards within a name (*_test.go), {a,b} lists alternatives (*.{js,ts}), /regex/ matches one name. A name with a wildcard can match anywhere in the path: mock*.go also drops Go files in mocks/. A leading ! is an error."`
	PageSize         int      `json:"page_size,omitempty" jsonschema:"maximum results per page; {page_size}. Follow next_cursor for the rest, until it is null"`
	Cursor           *string  `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	IncludeLinks     *bool    `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	IncludeSnippets  *bool    `json:"include_snippets,omitempty" jsonschema:"false leaves out the snippets"`
	MaxHitsPerFile   int      `json:"max_hits_per_file,omitempty" jsonschema:"maximum results per file; 0 means no limit"`
	Sort             string   `json:"sort,omitempty" jsonschema:"relevance (default), path, or date (file time on the server, newest first)"`
	ExpandContext    *bool    `json:"expand_context,omitempty" jsonschema:"true includes lines of file context around each match"`
	AllowAllProjects *bool    `json:"allow_all_projects,omitempty" jsonschema:"true searches all projects, not only the configured ones"`
	ResponseMode     string   `json:"response_mode,omitempty" jsonschema:"full, or compact, which leaves out fields that repeat the location, and file context that you did not ask for; {response_mode}"`
	ContextBudget    string   `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
}

type SymbolSearchInput struct {
	Project          string   `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	Projects         []string `json:"projects,omitempty" jsonschema:"several OpenGrok projects; omit unless the user explicitly names them"`
	Symbol           string   `json:"symbol" jsonschema:"REQUIRED. Symbol name, case-sensitive, without quotes, such as PaymentProcessor or New*"`
	PathPrefix       string   `json:"path_prefix,omitempty" jsonschema:"only results under this path: whole directory or file names, such as \"src/\" or \"api/client_test.go\", not part of a name"`
	PathExclude      string   `json:"path_exclude,omitempty" jsonschema:"paths to leave OUT, separated by spaces: test drops every name that contains it; vendor/ and server.go match whole names; *_test.go and *.{js,ts} are wildcards"`
	PageSize         int      `json:"page_size,omitempty" jsonschema:"maximum results per page; {page_size}. Follow next_cursor for the rest, until it is null"`
	Cursor           *string  `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	IncludeLinks     *bool    `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	IncludeSnippets  *bool    `json:"include_snippets,omitempty" jsonschema:"false leaves out the snippets"`
	MaxHitsPerFile   int      `json:"max_hits_per_file,omitempty" jsonschema:"maximum results per file; 0 means no limit"`
	Sort             string   `json:"sort,omitempty" jsonschema:"relevance (default), path, or date (file time on the server, newest first)"`
	ExpandContext    *bool    `json:"expand_context,omitempty" jsonschema:"true includes lines of file context around each match"`
	AllowAllProjects *bool    `json:"allow_all_projects,omitempty" jsonschema:"true searches all projects, not only the configured ones"`
	ResponseMode     string   `json:"response_mode,omitempty" jsonschema:"full, or compact, which leaves out fields that repeat the location, and file context that you did not ask for; {response_mode}"`
	ContextBudget    string   `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
}

// Pagination is embedded anonymously into paginated outputs so its fields
// appear at the top level of the JSON response.
//
// Two counts, two units. TotalHits is OpenGrok's global count of matching
// *documents* and is what pagination is measured in. ResultsOnPage is how many
// results this response actually carries; for code search that is one per
// matching *line*, so it can exceed PageSize when a document matches on several
// lines. OpenGrok reports no global line count, so there is no global
// counterpart to ResultsOnPage.
type Pagination struct {
	PageSize   int `json:"page_size"`
	Page       int `json:"page,omitempty"`        // 1-based index of the page in this response; see splitPage
	TotalPages int `json:"total_pages,omitempty"` // ceil(total_hits / page_size); left out if total_hits is 0, see also splitPage
	TotalHits  int `json:"total_hits"`            // global count of matching documents
	// TotalHitsUnit is only set for searches. Elsewhere total_hits counts the same items
	// as the results, and total_pages is exact.
	TotalHitsUnit string `json:"total_hits_unit,omitempty"`
	// TotalResults is only set for searches, and only if all results are on this page
	// and none can be missing. It can be 0.
	TotalResults  *int    `json:"total_results,omitempty"`
	ResultsOnPage int     `json:"results_on_page"` // len(results) in this response
	HasMore       bool    `json:"has_more"`        // true when more pages exist (next_cursor != nil)
	NextCursor    *string `json:"next_cursor"`     // always present (null when no further pages)

	// RemainingInFiles counts the results that the files of this page have left.
	// next_cursor continues with them before it goes on to further files.
	RemainingInFiles int `json:"remaining_in_files,omitempty"`

	TotalPagesIsMinimum bool `json:"total_pages_is_minimum,omitempty"`
}

// totalHitsFiles is the unit of total_hits in searches.
const totalHitsFiles = "files"

type SearchOutput struct {
	Project    string   `json:"project"`
	Projects   []string `json:"projects,omitempty"` // those searched, if several; project is then empty
	Mode       string   `json:"mode"`
	Query      string   `json:"query"`
	Pagination          // embedded: page_size, page, total_pages, total_hits, has_more, next_cursor
	Results    []Result `json:"results"`
	WarningFields
	BestEffort  *bool                 `json:"best_effort,omitempty"`
	Diagnostics *Diagnostics          `json:"diagnostics,omitempty"`
	Expansion   *ExpansionDiagnostics `json:"expansion,omitempty"`

	compact bool // response_mode
}

type Diagnostics struct {
	OffsetUsed         int `json:"offset_used"`
	OpenGrokStart      int `json:"opengrok_start"`
	OpenGrokMaxResults int `json:"opengrok_max_results"`
}

type ExpansionDiagnostics struct {
	Requested            int `json:"requested"`
	ExpandedResults      int `json:"expanded_results"`
	SkippedResults       int `json:"skipped_results"`
	FetchedFiles         int `json:"fetched_files"`
	SkippedFiles         int `json:"skipped_files"`
	FetchConcurrency     int `json:"fetch_concurrency"`
	ExpandedContextBytes int `json:"expanded_context_bytes"`
}

type Result struct {
	ResultID             string         `json:"result_id,omitempty"`
	Project              string         `json:"project,omitempty"` // empty if it is that of the whole response
	FilePath             string         `json:"file_path"`
	AttributionUncertain bool           `json:"attribution_uncertain,omitempty"`
	AttributionWarning   *string        `json:"attribution_warning,omitempty"`
	AttributionSource    string         `json:"attribution_source,omitempty"`
	LineNumber           int            `json:"line_number,omitempty"` // left out if the hit is a file or a commit, or the line is unknown
	ColumnNumber         *int           `json:"column_number,omitempty"`
	Kind                 string         `json:"kind,omitempty"`
	Symbol               *string        `json:"symbol,omitempty"`
	Snippet              *string        `json:"snippet,omitempty"`
	DisplayTitle         string         `json:"display_title,omitempty"`
	DisplayURL           string         `json:"display_url,omitempty"`
	RawURL               *string        `json:"raw_url,omitempty"`
	Citation             Citation       `json:"citation"`
	ResourceURI          string         `json:"resource_uri,omitempty"`
	Score                *float64       `json:"score,omitempty"`
	Context              *ResultContext `json:"context,omitempty"`
	Metadata             map[string]any `json:"metadata,omitempty"`
	// OtherFiles has the other files on this page that the commit in Snippet changed.
	OtherFiles []string `json:"other_files,omitempty"`

	match lineMatch // start of the match in the snippet
	cut   bool      // the snippet is only a part of the line
}

type Citation struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url"`
	Line  int    `json:"line,omitempty"`
	// Markdown is a ready-to-surface clickable link, "[title](url)", populated
	// only when a URL is available. Agents should render this in findings so the
	// user gets a clickable source citation rather than a bare or dropped URL.
	Markdown string `json:"markdown,omitempty"`
}

type ResultContext struct {
	Content   string `json:"content"` // each line starts with its number, as in "12|"
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

type ListProjectsInput struct {
	Cursor *string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response"`
}

type ProjectItem struct {
	Project     string `json:"project"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ProjectURL  string `json:"project_url"`
	ResourceURI string `json:"resource_uri"`
	// NewestCommitAt is as in ProjectOverviewOutput, and only in lists of at most maxDatedProjects.
	NewestCommitAt string `json:"newest_commit_at,omitempty"`
	noHistory      bool   // why NewestCommitAt is missing
}

type ListProjectsOutput struct {
	Projects          []ProjectItem `json:"projects"`
	TotalProjects     int           `json:"total_projects"`
	NextCursor        *string       `json:"next_cursor"`
	CatalogSource     string        `json:"catalog_source"`
	CatalogIsSnapshot bool          `json:"catalog_is_snapshot"`
	// IndexUpdatedAt covers the whole OpenGrok server, not single projects.
	IndexUpdatedAt string `json:"index_updated_at,omitempty"`
	WarningFields
}

type FileContextInput struct {
	Project            string  `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	FilePath           string  `json:"file_path" jsonschema:"REQUIRED. Project-relative path, such as the file_path of a search result"`
	LineNumber         int     `json:"line_number,omitempty" jsonschema:"line to center the window on, such as a line_number of a search result; omit to read the whole file"`
	Before             int     `json:"before,omitempty" jsonschema:"lines before line_number; 0 uses the default of context_budget"`
	After              int     `json:"after,omitempty" jsonschema:"lines after line_number; 0 uses the default of context_budget"`
	StartLine          int     `json:"start_line,omitempty" jsonschema:"first line to read, instead of the whole file"`
	EndLine            int     `json:"end_line,omitempty" jsonschema:"last line to read; default is the end of the file"`
	StartColumn        int     `json:"start_column,omitempty" jsonschema:"first character of each line to return, to read on in a line that was cut; default 1"`
	LineNumbers        *bool   `json:"line_numbers,omitempty" jsonschema:"false leaves out the line number and | that start each line of content"`
	IncludeAnnotations bool    `json:"include_annotations,omitempty" jsonschema:"true adds blame: the commit that last changed each returned line; can take seconds"`
	IncludeLinks       *bool   `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	Cursor             *string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	ContextBudget      string  `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
}

// ReadFileInput is the compact opengrok_read operation=file branch (whole-file read).
type ReadFileInput struct {
	Project            string  `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	FilePath           string  `json:"file_path" jsonschema:"REQUIRED. Project-relative path, such as the file_path of a search result"`
	StartLine          int     `json:"start_line,omitempty" jsonschema:"first line to read, instead of the whole file"`
	EndLine            int     `json:"end_line,omitempty" jsonschema:"last line to read; default is the end of the file"`
	StartColumn        int     `json:"start_column,omitempty" jsonschema:"first character of each line to return, to read on in a line that was cut; default 1"`
	LineNumbers        *bool   `json:"line_numbers,omitempty" jsonschema:"false leaves out the line number and | that start each line of content"`
	Cursor             *string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	IncludeAnnotations bool    `json:"include_annotations,omitempty" jsonschema:"true adds blame: the commit that last changed each returned line; can take seconds"`
	IncludeLinks       *bool   `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	ContextBudget      string  `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
}

// ReadContextInput is the compact opengrok_read operation=context branch.
type ReadContextInput struct {
	Project            string `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	FilePath           string `json:"file_path" jsonschema:"REQUIRED. Project-relative path, such as the file_path of a search result"`
	LineNumber         int    `json:"line_number" jsonschema:"REQUIRED. Line from a search or symbol result"`
	Before             int    `json:"before,omitempty" jsonschema:"lines before line_number; 0 uses the default of context_budget"`
	After              int    `json:"after,omitempty" jsonschema:"lines after line_number; 0 uses the default of context_budget"`
	LineNumbers        *bool  `json:"line_numbers,omitempty" jsonschema:"false leaves out the line number and | that start each line of content"`
	IncludeAnnotations bool   `json:"include_annotations,omitempty" jsonschema:"true adds blame: the commit that last changed each returned line; can take seconds"`
	IncludeLinks       *bool  `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	ContextBudget      string `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
}

type FileContextOutput struct {
	Project              string   `json:"project"`
	FilePath             string   `json:"file_path"`
	LineNumber           int      `json:"line_number,omitempty"` // only for a window around a line
	StartLine            int      `json:"start_line"`
	EndLine              int      `json:"end_line"`
	TotalLines           int      `json:"total_lines"`
	Truncated            bool     `json:"truncated"`
	Content              string   `json:"content"`
	DisplayURL           string   `json:"display_url,omitempty"`
	RawURL               *string  `json:"raw_url,omitempty"`
	Citation             Citation `json:"citation"`
	NextCursor           *string  `json:"next_cursor,omitempty"`
	Hint                 *string  `json:"hint,omitempty"`
	AnnotationsAvailable *bool    `json:"annotations_available,omitempty"` // whether requested annotations were returned
	// Annotations covers the returned lines, ordered by the first line of each revision.
	Annotations []LineAnnotation `json:"annotations,omitempty"`
	ResourceURI string           `json:"resource_uri"`
	WarningFields
}

// LineAnnotation is a revision and the returned lines that it changed last.
type LineAnnotation struct {
	Revision string `json:"revision"`
	Lines    string `json:"lines"` // e.g. "1-12,20"
	Author   string `json:"author,omitempty"`
	Date     string `json:"date,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

type ListSymbolsInput struct {
	Project         string   `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	Projects        []string `json:"projects,omitempty" jsonschema:"several OpenGrok projects; omit unless the user explicitly names them"`
	PathPrefix      string   `json:"path_prefix,omitempty" jsonschema:"only results under this path: whole directory or file names, such as \"src/\" or \"api/client_test.go\", not part of a name"`
	PathExclude     string   `json:"path_exclude,omitempty" jsonschema:"paths to leave OUT, separated by spaces: test drops every name that contains it; vendor/ and server.go match whole names; *_test.go and *.{js,ts} are wildcards"`
	Kind            string   `json:"kind,omitempty" jsonschema:"ctags kind, such as class, interface, struct, func or method; differs by language: a Go method is a func; func and function match each other"`
	Symbol          string   `json:"symbol,omitempty" jsonschema:"Symbol name, case-sensitive, or a wildcard such as New*; omit to list all"`
	FileType        string   `json:"file_type,omitempty" jsonschema:"OpenGrok analyzer name, NOT a file extension: golang not go, csharp not cs; a wrong value matches nothing"`
	PageSize        int      `json:"page_size,omitempty" jsonschema:"maximum results per page; {page_size}. Follow next_cursor for the rest, until it is null"`
	IncludeLinks    *bool    `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	IncludeSnippets *bool    `json:"include_snippets,omitempty" jsonschema:"false leaves out the snippets"`
	Cursor          *string  `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
}

type ListSymbolsOutput struct {
	Symbols    []SymbolItem `json:"symbols"`
	Pagination              // page_size, page, total_pages, total_hits, has_more, next_cursor
	WarningFields
	KindFilterActive  bool   `json:"kind_filter_active,omitempty"`
	KindMatchesOnPage *int   `json:"kind_matches_on_page,omitempty"` // only with a kind filter
	TotalHitsScope    string `json:"total_hits_scope,omitempty"`
}

type SymbolItem struct {
	Name        string  `json:"name,omitempty"`
	Project     string  `json:"project"`
	FilePath    string  `json:"file_path"`
	Kind        string  `json:"kind"`
	LineNumber  int     `json:"line_number"`
	Snippet     *string `json:"snippet"`
	ResourceURI string  `json:"resource_uri"`
	DisplayURL  string  `json:"display_url,omitempty"`
}

type ListFilesInput struct {
	Project      string  `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	Path         string  `json:"path,omitempty" jsonschema:"project-relative directory, such as \"src/api\"; omit for the project root"`
	Kind         *string `json:"kind,omitempty" jsonschema:"file, directory, or both (default)"`
	PageSize     int     `json:"page_size,omitempty" jsonschema:"maximum entries per page; {file_page_size}. Follow next_cursor for the rest"`
	Cursor       *string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	IncludeLinks *bool   `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
}

type FileItem struct {
	Project     string `json:"project"`
	Path        string `json:"path"`
	Name        string `json:"name"`
	IsDirectory bool   `json:"is_directory"`
	NumLines    int    `json:"num_lines,omitempty"`
	Loc         int    `json:"loc,omitempty"`
	Size        *int64 `json:"size,omitempty"`
	Description string `json:"description,omitempty"`
	DisplayURL  string `json:"display_url,omitempty"`
	ResourceURI string `json:"resource_uri,omitempty"`
}

type ListFilesOutput struct {
	Project    string     `json:"project"`
	Path       string     `json:"path"`
	Files      []FileItem `json:"files"`
	Pagination            // page_size, page, total_pages, total_hits, has_more, next_cursor
	Truncated  bool       `json:"truncated"`
	WarningFields
}

type ProjectOverviewInput struct {
	Project string `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
}

type LanguageStat struct {
	Language string  `json:"language"`
	Files    int     `json:"files"`
	Lines    int     `json:"lines"`
	Percent  float64 `json:"percent"`
}

type ProjectOverviewOutput struct {
	Project string `json:"project"`
	// NewestCommitAt shows how old the indexed copy is. It is empty if OpenGrok has no history.
	NewestCommitAt string     `json:"newest_commit_at,omitempty"`
	TotalFiles     int        `json:"total_files"`
	TotalDirs      int        `json:"total_dirs"`
	TopDirs        []FileItem `json:"top_dirs"`
	TopFiles       []FileItem `json:"top_files"`
	Description    string     `json:"description,omitempty"`
	Truncated      bool       `json:"truncated"`
	WarningFields
	Languages    []LanguageStat `json:"languages,omitempty"`
	TotalSymbols int            `json:"total_symbols,omitempty"`
	LastIndexed  *string        `json:"last_indexed,omitempty"`
}

type ImplementationSearchInput struct {
	Project          string   `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	Projects         []string `json:"projects,omitempty" jsonschema:"several OpenGrok projects; omit unless the user explicitly names them"`
	Symbol           string   `json:"symbol" jsonschema:"REQUIRED. Symbol name, case-sensitive, without quotes, such as PaymentProcessor or New*"`
	PathPrefix       string   `json:"path_prefix,omitempty" jsonschema:"only results under this path: whole directory or file names, such as \"src/\" or \"api/client_test.go\", not part of a name"`
	PathExclude      string   `json:"path_exclude,omitempty" jsonschema:"paths to leave OUT, separated by spaces: test drops every name that contains it; vendor/ and server.go match whole names; *_test.go and *.{js,ts} are wildcards"`
	PageSize         int      `json:"page_size,omitempty" jsonschema:"maximum results per page; {page_size}. Follow next_cursor for the rest, until it is null"`
	Cursor           *string  `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	IncludeLinks     *bool    `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	ExpandContext    *bool    `json:"expand_context,omitempty" jsonschema:"true includes lines of file context around each match"`
	MaxHitsPerFile   int      `json:"max_hits_per_file,omitempty" jsonschema:"maximum results per file; 0 means no limit"`
	Sort             string   `json:"sort,omitempty" jsonschema:"relevance (default), path, or date (file time on the server, newest first)"`
	AllowAllProjects *bool    `json:"allow_all_projects,omitempty" jsonschema:"true searches all projects, not only the configured ones"`
	ResponseMode     string   `json:"response_mode,omitempty" jsonschema:"full, or compact, which leaves out fields that repeat the location, and file context that you did not ask for; {response_mode}"`
	ContextBudget    string   `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
}

type CrossProjectReferencesInput struct {
	Symbol           string   `json:"symbol" jsonschema:"REQUIRED. Symbol name, case-sensitive, without quotes, such as PaymentProcessor or New*"`
	PathPrefix       string   `json:"path_prefix,omitempty" jsonschema:"only results under this path: whole directory or file names, such as \"src/\" or \"api/client_test.go\", not part of a name"`
	PathExclude      string   `json:"path_exclude,omitempty" jsonschema:"paths to leave OUT, separated by spaces: test drops every name that contains it; vendor/ and server.go match whole names; *_test.go and *.{js,ts} are wildcards"`
	Projects         []string `json:"projects,omitempty" jsonschema:"several OpenGrok projects; omit unless the user explicitly names them"`
	PageSize         int      `json:"page_size,omitempty" jsonschema:"maximum results per page; {page_size}. Follow next_cursor for the rest, until it is null"`
	Cursor           *string  `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	IncludeLinks     *bool    `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	ExpandContext    *bool    `json:"expand_context,omitempty" jsonschema:"true includes lines of file context around each match"`
	MaxHitsPerFile   int      `json:"max_hits_per_file,omitempty" jsonschema:"maximum results per file; 0 means no limit"`
	Sort             string   `json:"sort,omitempty" jsonschema:"relevance (default), path, or date (file time on the server, newest first)"`
	AllowAllProjects *bool    `json:"allow_all_projects,omitempty" jsonschema:"true searches all projects, not only the configured ones"`
	ResponseMode     string   `json:"response_mode,omitempty" jsonschema:"full, or compact, which leaves out fields that repeat the location, and file context that you did not ask for; {response_mode}"`
	ContextBudget    string   `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
}

type ProjectReferenceGroup struct {
	Project string   `json:"project"`
	Results []Result `json:"results"`
	Total   int      `json:"total"`
}

type GatewayDiscoverInput struct{}

type GatewayOperation struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Examples    []string `json:"examples,omitempty"`
}

type GatewayDiscoverOutput struct {
	Operations []GatewayOperation `json:"operations"`
}

type GatewayCallInput struct {
	Operation string          `json:"operation"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type GatewayCallOutput struct {
	Operation string `json:"operation"`
	Result    any    `json:"result"`
}

type CrossProjectReferencesOutput struct {
	Symbol           string                  `json:"symbol"`
	Projects         []ProjectReferenceGroup `json:"projects"`
	TotalHits        int                     `json:"total_hits"` // matching documents
	TotalHitsUnit    string                  `json:"total_hits_unit"`
	TotalResults     *int                    `json:"total_results,omitempty"`
	RemainingInFiles int                     `json:"remaining_in_files,omitempty"`
	ResultsOnPage    int                     `json:"results_on_page"` // results in this response
	PageSize         int                     `json:"page_size"`
	NextCursor       *string                 `json:"next_cursor,omitempty"`
	WarningFields
	Diagnostics *Diagnostics `json:"diagnostics,omitempty"`
}

type MemorySetInput struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type MemorySetOutput struct {
	Success bool `json:"success"`
}

type MemoryGetInput struct {
	Key string `json:"key"`
}

type MemoryGetOutput struct {
	Value string `json:"value,omitempty"`
	Found bool   `json:"found"`
}

type MemoryListInput struct{}

type MemoryListOutput struct {
	Entries map[string]string `json:"entries"`
}

type MemoryDeleteInput struct {
	Key string `json:"key"`
}

type MemoryDeleteOutput struct {
	Found   bool `json:"found"`
	Deleted bool `json:"deleted"`
}

type MemoryClearInput struct{}

type MemoryClearOutput struct {
	Success bool `json:"success"`
}

type CompactMemoryInput struct {
	Operation string          `json:"operation" jsonschema:"one of: set, get, list, delete, clear"`
	Payload   json.RawMessage `json:"payload"`
}

type SearchAndReadInput struct {
	Project          string   `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	Projects         []string `json:"projects,omitempty" jsonschema:"several OpenGrok projects; omit unless the user explicitly names them"`
	Query            string   `json:"query" jsonschema:"REQUIRED. Several words, or text copied from code such as fmt.Errorf(, match as an exact phrase unless tokenized=true. In full_text mode, Lucene fields such as -path:legacy or defs:ClassName work. Case only matters in mode=definition and reference."`
	Mode             string   `json:"mode,omitempty" jsonschema:"full_text (default), path (files, or a directory), history (commit messages), definition, or reference"`
	PathPrefix       string   `json:"path_prefix,omitempty" jsonschema:"only results under this path: whole directory or file names, such as \"src/\" or \"api/client_test.go\", not part of a name"`
	FileType         string   `json:"file_type,omitempty" jsonschema:"OpenGrok analyzer name, NOT a file extension: golang not go, csharp not cs; a wrong value matches nothing"`
	Tokenized        *bool    `json:"tokenized,omitempty" jsonschema:"true finds files or commits that have all words of the query, in any place, instead of the exact phrase"`
	PathExclude      string   `json:"path_exclude,omitempty" jsonschema:"paths to leave OUT, separated by spaces. A plain word drops paths with a name that contains it (test drops query_test.go); with a slash or dot, whole names must match (internal/mcpserver, server.go, .go). * and ? are wildcards within a name (*_test.go), {a,b} lists alternatives (*.{js,ts}), /regex/ matches one name. A name with a wildcard can match anywhere in the path: mock*.go also drops Go files in mocks/. A leading ! is an error."`
	MaxResults       int      `json:"max_results,omitempty" jsonschema:"maximum matches per call, up to page_size (the default)"`
	LinesBefore      int      `json:"lines_before,omitempty" jsonschema:"lines of context before each match; 0 uses the default of context_budget"`
	LinesAfter       int      `json:"lines_after,omitempty" jsonschema:"lines of context after each match; 0 uses the default of context_budget"`
	IncludeLinks     *bool    `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	IncludeSnippets  *bool    `json:"include_snippets,omitempty" jsonschema:"false leaves out the snippets"`
	ResponseMode     string   `json:"response_mode,omitempty" jsonschema:"full, or compact, which leaves out fields that repeat the location, and file context that you did not ask for; {response_mode}"`
	ContextBudget    string   `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
	Cursor           *string  `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	PageSize         int      `json:"page_size,omitempty" jsonschema:"maximum results per page; {page_size}. Follow next_cursor for the rest, until it is null"`
	AllowAllProjects *bool    `json:"allow_all_projects,omitempty" jsonschema:"true searches all projects, not only the configured ones"`
}

type SearchAndReadOutput struct {
	Project          string                `json:"project"`
	Projects         []string              `json:"projects,omitempty"` // those searched, if several; project is then empty
	Mode             string                `json:"mode"`
	Query            string                `json:"query"`
	TotalHits        int                   `json:"total_hits"` // matching documents
	TotalHitsUnit    string                `json:"total_hits_unit"`
	TotalResults     *int                  `json:"total_results,omitempty"`
	RemainingInFiles int                   `json:"remaining_in_files,omitempty"`
	Results          []SearchAndReadResult `json:"results"`
	ResultsOnPage    int                   `json:"results_on_page"` // results in this response
	PageSize         int                   `json:"page_size"`
	NextCursor       *string               `json:"next_cursor,omitempty"`
	WarningFields
	Diagnostics *Diagnostics `json:"diagnostics,omitempty"`
}

type SearchAndReadResult struct {
	ResultID             string  `json:"result_id,omitempty"`
	Project              string  `json:"project,omitempty"` // empty if it is that of the whole response
	FilePath             string  `json:"file_path"`
	AttributionUncertain bool    `json:"attribution_uncertain,omitempty"`
	AttributionWarning   *string `json:"attribution_warning,omitempty"`
	AttributionSource    string  `json:"attribution_source,omitempty"`
	LineNumber           int     `json:"line_number,omitempty"` // as in Result
	Kind                 string  `json:"kind,omitempty"`
	Symbol               *string `json:"symbol,omitempty"`
	Snippet              *string `json:"snippet,omitempty"`
	Content              string  `json:"content"`
	StartLine            int     `json:"start_line"`
	EndLine              int     `json:"end_line"`
	// SameContentAsLine is the line_number of an earlier result of the same file. Its
	// content has these lines, so this result does not repeat them.
	SameContentAsLine int      `json:"same_content_as_line,omitempty"`
	Citation          Citation `json:"citation"`
	DisplayURL        string   `json:"display_url,omitempty"`
	RawURL            *string  `json:"raw_url,omitempty"`
	ResourceURI       string   `json:"resource_uri,omitempty"`
	OtherFiles        []string `json:"other_files,omitempty"`

	match lineMatch // as in Result
}

type FindSymbolAndReferencesInput struct {
	Project          string   `json:"project,omitempty" jsonschema:"OpenGrok project; omit to use the default, if one is configured"`
	Projects         []string `json:"projects,omitempty" jsonschema:"several OpenGrok projects; omit unless the user explicitly names them"`
	Symbol           string   `json:"symbol" jsonschema:"REQUIRED. Symbol name, case-sensitive, without quotes, such as PaymentProcessor or New*"`
	PathPrefix       string   `json:"path_prefix,omitempty" jsonschema:"only results under this path: whole directory or file names, such as \"src/\" or \"api/client_test.go\", not part of a name"`
	PathExclude      string   `json:"path_exclude,omitempty" jsonschema:"paths to leave OUT, separated by spaces: test drops every name that contains it; vendor/ and server.go match whole names; *_test.go and *.{js,ts} are wildcards"`
	PageSize         int      `json:"page_size,omitempty" jsonschema:"maximum results per page; {page_size}. Follow next_cursor for the rest, until it is null"`
	Cursor           *string  `json:"cursor,omitempty" jsonschema:"next_cursor from the previous response; repeat the other arguments"`
	IncludeLinks     *bool    `json:"include_links,omitempty" jsonschema:"whether to return display_url and raw_url; {include_links}"`
	IncludeSnippets  *bool    `json:"include_snippets,omitempty" jsonschema:"false leaves out the snippets"`
	ResponseMode     string   `json:"response_mode,omitempty" jsonschema:"full, or compact, which leaves out fields that repeat the location, and file context that you did not ask for; {response_mode}"`
	ContextBudget    string   `json:"context_budget,omitempty" jsonschema:"size of file context: minimal, default, or maximal"`
	AllowAllProjects *bool    `json:"allow_all_projects,omitempty" jsonschema:"true searches all projects, not only the configured ones"`
}

// DefinitionLocation is a definition that find did not choose.
type DefinitionLocation struct {
	Project              string  `json:"project"`
	FilePath             string  `json:"file_path"`
	LineNumber           int     `json:"line_number"`
	Kind                 string  `json:"kind,omitempty"`
	Snippet              *string `json:"snippet,omitempty"`
	AttributionUncertain bool    `json:"attribution_uncertain,omitempty"`
}

type FindSymbolAndReferencesOutput struct {
	Project    string               `json:"project"`
	Projects   []string             `json:"projects,omitempty"` // those searched, if several; project is then empty
	Symbol     string               `json:"symbol"`
	Definition *SearchAndReadResult `json:"definition,omitempty"`
	// DefinitionCount covers the first page of definitions and leaves out arguments.
	DefinitionCount  int                  `json:"definition_count"`
	OtherDefinitions []DefinitionLocation `json:"other_definitions,omitempty"`
	References       []Result             `json:"references"`
	TotalHits        int                  `json:"total_hits"` // matching documents
	TotalHitsUnit    string               `json:"total_hits_unit"`
	TotalResults     *int                 `json:"total_results,omitempty"`
	RemainingInFiles int                  `json:"remaining_in_files,omitempty"`
	ResultsOnPage    int                  `json:"results_on_page"`  // references in this response
	TotalRefs        int                  `json:"total_references"` // same as total_hits; kept for compatibility
	TotalRefsUnit    string               `json:"total_references_unit"`
	PageSize         int                  `json:"page_size"`
	NextCursor       *string              `json:"next_cursor,omitempty"`
	WarningFields
	Diagnostics *Diagnostics `json:"diagnostics,omitempty"`
}
