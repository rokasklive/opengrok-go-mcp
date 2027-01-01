// SPDX-License-Identifier: Apache-2.0

package opengrok

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Mode string

const (
	maxResponseBytes   = 32 << 20 // 32 MB
	maxFileListEntries = 5000

	ModeFullText   Mode = "full_text"
	ModeDefinition Mode = "definition"
	ModeReference  Mode = "reference"
	ModePath       Mode = "path"
	ModeHistory    Mode = "history"
)

type Client struct {
	baseURL        string
	webBaseURL     string
	defaultProject atomic.Pointer[string]
	httpClient     *http.Client
	debugLogf      func(string, ...any)
	retryPolicy    *RetryPolicy
	breaker        *authBreaker
}

type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
}

type Option func(*Client)

func WithAuthorizationHeader(value string) Option {
	return func(c *Client) {
		c.SetAuthorizationHeader(value)
	}
}

// WithAPIToken configures Bearer authorization. Prefer WithAuthorizationHeader for new code.
func WithAPIToken(token string) Option {
	return WithAuthorizationHeader(authHeaderValue("Bearer", token))
}

// WithBasicAuthToken configures Basic authorization. Prefer WithAuthorizationHeader for new code.
func WithBasicAuthToken(token string) Option {
	return WithAuthorizationHeader(authHeaderValue("Basic", token))
}

func WithDefaultProject(project string) Option {
	return func(c *Client) {
		c.SetDefaultProject(project)
	}
}

// SetDefaultProject updates the default project used for result-path attribution.
// Startup project resolution constructs the client before the allowlist (and a
// single discovered/derived default project) is known, so this lets the resolved
// default be applied afterward, keeping client attribution consistent with config.
func (c *Client) SetDefaultProject(project string) {
	c.defaultProject.Store(&project)
}

func WithWebBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.webBaseURL = strings.TrimRight(baseURL, "/")
	}
}

func WithDebug(enabled bool) Option {
	return func(c *Client) {
		if enabled {
			c.debugLogf = log.Printf
		}
	}
}

func WithRetryPolicy(policy RetryPolicy) Option {
	return func(c *Client) {
		c.retryPolicy = &policy
	}
}

func WithDebugLogger(logf func(string, ...any)) Option {
	return func(c *Client) {
		c.debugLogf = logf
	}
}

func NewClient(baseURL string, httpClient *http.Client, opts ...Option) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	client := &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
	}
	client.installAuthBreaker()
	client.SetDefaultProject("")
	for _, opt := range opts {
		opt(client)
	}

	return client
}

// Values OpenGrok accepts for SearchRequest.Sort, since version 1.14.5. Older
// versions, and any other value, silently give relevance order.
const (
	SortByPath = "fullpath"
	SortByDate = "lastmodtime"
)

type SearchRequest struct {
	Projects   []string
	Query      string
	Mode       Mode
	PathPrefix string
	FileType   string
	Limit      int
	Offset     int
	Sort       string
}

type SearchResult struct {
	// TotalHits is OpenGrok's resultCount: the number of matching *documents*.
	// Hits below is one entry per matching *line*, so len(Hits) can exceed it.
	// Callers that need a line count must use len(Hits).
	TotalHits int
	Start     int
	End       int
	Hits      []Hit
}

type Hit struct {
	Project              string
	FilePath             string
	LineNumber           int
	Snippet              *string // nil if OpenGrok did not send the source text
	MatchStart           int     // offset of the first match in Snippet, or 0
	MatchEnd             int     // where it ends
	Tag                  string
	AttributionUncertain bool
	AttributionWarning   string
	AttributionSource    string `json:"attribution_source,omitempty"`
}

type FileEntry struct {
	Path            string `json:"path"`
	NumLines        int    `json:"numLines"`
	Loc             int    `json:"loc"`
	Date            int64  `json:"date"`
	Description     string `json:"description"`
	PathDescription string `json:"pathDescription"`
	IsDirectory     bool   `json:"isDirectory"`
	Size            *int64 `json:"size"`
}

func (c *Client) ListFiles(ctx context.Context, project string, path string) ([]FileEntry, error) {
	entries, _, err := c.ListFilesWithMetadata(ctx, project, path)
	return entries, err
}

// ListFilesWithMetadata returns the entries of one directory and whether the
// server-side safety cap omitted additional entries. OpenGrok reports paths as
// /<project>/<path>; the entries have them relative to the project. A .git
// directory is left out.
func (c *Client) ListFilesWithMetadata(ctx context.Context, project string, path string) ([]FileEntry, bool, error) {
	if slices.Contains(strings.Split(path, "/"), "..") {
		return nil, false, fmt.Errorf("list files: %w", ErrInvalidFilePath)
	}

	query := url.Values{}
	fullPath := project
	if path != "" {
		fullPath = project + "/" + path
	}
	query.Set("path", fullPath)

	body, err := c.do(ctx, "/list", query)
	if err != nil {
		return nil, false, fmt.Errorf("list files: %w", err)
	}

	var entries []FileEntry
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, false, fmt.Errorf("list files: decode response: %w", err)
	}

	truncated := false
	if len(entries) > maxFileListEntries {
		entries = entries[:maxFileListEntries]
		truncated = true
		c.logAPI("opengrok: file list truncated at %d entries for project %s", maxFileListEntries, project)
	}
	for i := range entries {
		entries[i].Path = strings.TrimPrefix(entries[i].Path, "/"+project+"/")
	}
	// OpenGrok lists the repository's own data, but does not index it. An
	// overview would spend its requests on the directories in .git/objects.
	entries = slices.DeleteFunc(entries, func(e FileEntry) bool {
		return e.IsDirectory && (e.Path == ".git" || strings.HasSuffix(e.Path, "/.git"))
	})

	return entries, truncated, nil
}

// Definition is one symbol that ctags found in a file.
type Definition struct {
	Symbol    string `json:"symbol"`
	Type      string `json:"type"`
	Signature string `json:"signature"`
	Text      string `json:"text"` // the source line, unless Type is argument
	Line      int    `json:"line"`
	Column    int    `json:"lineStart"`
}

// FileDefinitions returns the definitions of one file in source order.
// OpenGrok's own order changes when it indexes the file again.
func (c *Client) FileDefinitions(ctx context.Context, project string, filePath string) ([]Definition, error) {
	if slices.Contains(strings.Split(filePath, "/"), "..") {
		return nil, fmt.Errorf("file definitions: %w", ErrInvalidFilePath)
	}

	body, err := c.do(ctx, "/file/defs", url.Values{"path": {project + "/" + strings.TrimPrefix(filePath, "/")}})
	if err != nil {
		return nil, fmt.Errorf("file definitions: %w", err)
	}
	var definitions []Definition
	if err := json.Unmarshal(body, &definitions); err != nil {
		return nil, fmt.Errorf("file definitions: decode response: %w", err)
	}
	slices.SortStableFunc(definitions, func(a, b Definition) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Symbol, b.Symbol))
	})
	return definitions, nil
}

// AnnotatedLine says which revision last changed a line of a file.
type AnnotatedLine struct {
	Revision    string `json:"revision"`
	Author      string `json:"author"`
	Description string `json:"description"` // the commit as text, with the author's email address
}

// Annotation returns one entry per line of a file, or none if the file has no
// history. OpenGrok computes it from the repository, which can take seconds.
func (c *Client) Annotation(ctx context.Context, project string, filePath string) ([]AnnotatedLine, error) {
	if slices.Contains(strings.Split(filePath, "/"), "..") {
		return nil, fmt.Errorf("annotation: %w", ErrInvalidFilePath)
	}

	body, err := c.do(ctx, "/annotation", url.Values{"path": {project + "/" + strings.TrimPrefix(filePath, "/")}})
	if err != nil {
		return nil, fmt.Errorf("annotation: %w", err)
	}
	if len(body) == 0 { // 204
		return nil, nil
	}
	var lines []AnnotatedLine
	if err := json.Unmarshal(body, &lines); err != nil {
		return nil, fmt.Errorf("annotation: decode response: %w", err)
	}
	return lines, nil
}

// ErrResponseTooLarge is returned instead of a response that is cut.
var ErrResponseTooLarge = errors.New("response exceeds the limit")

// HistoryEntry is one commit. Author usually includes an email address.
type HistoryEntry struct {
	Revision string `json:"revision"`
	Date     int64  `json:"date"` // milliseconds since 1970
	Author   string `json:"author"`
	Message  string `json:"message"`
	// Files is only set for a directory, and only if it was asked for. The paths start
	// with the project, and include files outside the directory, also ones that
	// only other commits changed.
	Files []string `json:"files"`
}

// History is a page of the commits that changed a path.
type History struct {
	Entries []HistoryEntry `json:"entries"`
	Total   int            `json:"total"`
}

// History returns up to limit commits that changed a file or directory, newest
// first, for a directory with the files they changed if withFiles is set. It is empty if
// OpenGrok has no history for the path.
func (c *Client) History(ctx context.Context, project string, filePath string, start int, limit int, withFiles bool) (History, error) {
	if slices.Contains(strings.Split(filePath, "/"), "..") {
		return History{}, fmt.Errorf("history: %w", ErrInvalidFilePath)
	}

	body, err := c.do(ctx, "/history", url.Values{
		"path":      {project + "/" + strings.TrimPrefix(filePath, "/")},
		"start":     {strconv.Itoa(start)},
		"max":       {strconv.Itoa(limit)},
		"withFiles": {strconv.FormatBool(withFiles)},
	})
	if err != nil {
		return History{}, fmt.Errorf("history: %w", err)
	}
	var history History
	if len(body) == 0 { // 204
		return history, nil
	}
	if err := json.Unmarshal(body, &history); err != nil {
		return History{}, fmt.Errorf("history: decode response: %w", err)
	}
	return history, nil
}

// IndexTime returns when OpenGrok last finished indexing, for the whole server.
func (c *Client) IndexTime(ctx context.Context) (time.Time, error) {
	body, err := c.do(ctx, "/system/indextime", nil)
	if err != nil {
		return time.Time{}, fmt.Errorf("index time: %w", err)
	}
	var indexed time.Time
	if err := json.Unmarshal(body, &indexed); err != nil {
		return time.Time{}, fmt.Errorf("index time: decode response: %w", err)
	}
	return indexed, nil
}

func (c *Client) ListProjects(ctx context.Context) ([]string, error) {
	body, err := c.do(ctx, "/projects/indexed", nil)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}

	projects := []string{}
	if err := json.Unmarshal(body, &projects); err != nil {
		return nil, fmt.Errorf("list projects: decode response: %w", err)
	}

	return projects, nil
}

func (c *Client) Search(ctx context.Context, req SearchRequest) (SearchResult, error) {
	query := url.Values{}
	for _, project := range req.Projects {
		query.Add("projects", project)
	}

	searchParam := modeQueryParam(req.Mode)
	query.Set(searchParam, req.Query)
	if req.Mode != ModePath && req.PathPrefix != "" {
		query.Set("path", req.PathPrefix)
	}
	if req.FileType != "" {
		query.Set("type", req.FileType)
	}
	if req.Limit > 0 {
		query.Set("maxresults", strconv.Itoa(req.Limit))
	}
	query.Set("start", strconv.Itoa(req.Offset))
	if req.Sort != "" {
		query.Set("sort", req.Sort)
	}

	body, err := c.do(ctx, "/search", query)
	if err != nil {
		return SearchResult{Hits: []Hit{}}, fmt.Errorf("search: %w", err)
	}

	var response searchResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return SearchResult{Hits: []Hit{}}, fmt.Errorf("search: decode response: %w", err)
	}

	return response.toResult(req.Projects, *c.defaultProject.Load()), nil
}

// ErrInvalidFilePath reports a file path with a ".." segment. Such a path
// could resolve outside the requested project, so it is rejected before any
// request is sent.
var ErrInvalidFilePath = errors.New(`file path must not contain ".." segments`)

func (c *Client) FileContent(ctx context.Context, project string, filePath string) (string, error) {
	if slices.Contains(strings.Split(filePath, "/"), "..") {
		return "", fmt.Errorf("file content: %w", ErrInvalidFilePath)
	}

	query := url.Values{}
	contentPath := filePath
	if project != "" {
		contentPath = strings.TrimSuffix(project, "/") + "/" + strings.TrimPrefix(filePath, "/")
	}
	query.Set("path", contentPath)

	body, header, err := c.doWithHeader(ctx, "/file/content", query)
	if err != nil {
		if c.webBaseURL == "" {
			return "", fmt.Errorf("file content: %w", err)
		}
		// The web /raw endpoint always serves the file bytes verbatim.
		body, err = c.doRaw(ctx, rawFilePath(project, filePath))
		if err != nil {
			return "", fmt.Errorf("file content: %w", err)
		}
		return string(body), nil
	}

	if contents, ok := decodeContentsEnvelope(header, body); ok {
		return contents, nil
	}
	return string(body), nil
}

// decodeContentsEnvelope unwraps a {"contents": "..."} file-content response.
// It applies only when the server labels the response as JSON and the
// envelope key is present, so JSON source files (package.json, tsconfig.json,
// ...) served as raw text are returned verbatim instead of decoded to "".
func decodeContentsEnvelope(header http.Header, body []byte) (string, bool) {
	mediaType, _, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return "", false
	}
	var envelope struct {
		Contents *string `json:"contents"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Contents == nil {
		return "", false
	}
	return *envelope.Contents, true
}

// rawFilePath builds the escaped web /raw path. Each segment is escaped so
// file names containing '#', '?', '%' or spaces reach the server intact
// instead of truncating the path, starting a query string, or failing to parse.
func rawFilePath(project string, filePath string) string {
	segments := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return "/raw/" + url.PathEscape(strings.TrimSuffix(project, "/")) + "/" + strings.Join(segments, "/")
}

func (c *Client) do(ctx context.Context, path string, query url.Values) ([]byte, error) {
	body, _, err := c.doWithHeader(ctx, path, query)
	return body, err
}

// doWithHeader is do plus the successful response's headers.
func (c *Client) doWithHeader(ctx context.Context, path string, query url.Values) ([]byte, http.Header, error) {
	requestURL := c.baseURL + path
	if len(query) > 0 {
		requestURL += "?" + query.Encode()
	}
	body, _, header, err := c.doGET(ctx, requestURL, path, "api")
	if err != nil {
		return nil, nil, err
	}
	return body, header, nil
}

func (c *Client) doRaw(ctx context.Context, path string) ([]byte, error) {
	requestURL := c.webBaseURL + path
	body, _, _, err := c.doGET(ctx, requestURL, path, "web")
	if err != nil {
		return nil, err
	}
	return body, nil
}

// doGET is a status-aware GET helper with retry/backoff for transient failures.
// It builds the request, adds auth, executes it, reads the capped body, and
// returns the body, HTTP status code, response headers (successful responses
// only), and any error. Retryable errors include transport errors, HTTP 429
// (Too Many Requests), and HTTP 5xx. Non-retryable 4xx statuses are returned
// immediately.
func (c *Client) doGET(ctx context.Context, requestURL string, pathDesc string, logKind string) ([]byte, int, http.Header, error) {
	maxAttempts := 1
	baseDelay := time.Duration(0)
	if c.retryPolicy != nil {
		maxAttempts = c.retryPolicy.MaxAttempts
		baseDelay = c.retryPolicy.BaseDelay
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	var lastBody []byte
	var lastStatusCode int

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
		if err != nil {
			return nil, 0, nil, fmt.Errorf("create GET %s: %w", pathDesc, err)
		}
		c.addAuth(req)

		start := time.Now()
		c.logAPI("opengrok %s request method=%s url=%s", logKind, req.Method, req.URL.Redacted())
		resp, err := c.httpClient.Do(req)
		if err != nil {
			c.logAPI(
				"opengrok %s error method=%s url=%s duration=%s error=%v",
				logKind,
				req.Method,
				req.URL.Redacted(),
				time.Since(start),
				err,
			)
			lastStatusCode = 0
			// Rejected credentials never succeed on retry; each attempt would
			// only be another failed login.
			if attempt < maxAttempts && !IsAuthRejection(err) {
				c.logAPI(
					"opengrok %s retry method=GET url=%s error=%v attempt=%d delay=%s",
					logKind, req.URL.Redacted(), err, attempt+1, baseDelay,
				)
				if err := c.sleepWithContext(ctx, baseDelay, attempt); err != nil {
					return nil, lastStatusCode, nil, err
				}
				continue
			}
			return nil, lastStatusCode, nil, fmt.Errorf("GET %s: %w", pathDesc, err)
		}

		c.logAPI(
			"opengrok %s response method=%s url=%s status=%s duration=%s",
			logKind,
			req.Method,
			req.URL.Redacted(),
			resp.Status,
			time.Since(start),
		)

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		resp.Body.Close()
		if readErr != nil {
			return nil, resp.StatusCode, nil, fmt.Errorf("GET %s: read response: %w", pathDesc, readErr)
		}
		if len(body) > maxResponseBytes && resp.StatusCode < http.StatusMultipleChoices {
			return nil, resp.StatusCode, nil, fmt.Errorf("GET %s: %w of %d bytes", pathDesc, ErrResponseTooLarge, maxResponseBytes)
		}

		lastBody = body
		lastStatusCode = resp.StatusCode

		if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
			return body, resp.StatusCode, resp.Header, nil
		}

		if attempt < maxAttempts && isRetryableStatus(resp.StatusCode) {
			c.logAPI(
				"opengrok %s retry method=GET url=%s status=%s attempt=%d delay=%s",
				logKind, req.URL.Redacted(), resp.Status, attempt+1, baseDelay,
			)
			if err := c.sleepWithContext(ctx, baseDelay, attempt); err != nil {
				return body, resp.StatusCode, nil, err
			}
			continue
		}

		return body, resp.StatusCode, nil, &StatusError{
			Code:   resp.StatusCode,
			Status: resp.Status,
			Path:   pathDesc,
		}
	}

	return lastBody, lastStatusCode, nil, &StatusError{
		Code: lastStatusCode,
		Path: pathDesc,
	}
}

// sleepWithContext waits for an exponentially increasing delay while respecting
// context cancellation. The delay is baseDelay * 2^(attempt-1).
func (c *Client) sleepWithContext(ctx context.Context, baseDelay time.Duration, attempt int) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	delay := baseDelay * (1 << (attempt - 1))
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isRetryableStatus(statusCode int) bool {
	if statusCode == http.StatusTooManyRequests {
		return true
	}
	if statusCode >= 500 && statusCode < 600 {
		return true
	}
	return false
}

func (c *Client) logAPI(format string, args ...any) {
	if c.debugLogf == nil {
		return
	}

	c.debugLogf(format, args...)
}

func (c *Client) addAuth(request *http.Request) {
	if header := c.breaker.login.Load().header; header != "" {
		request.Header.Set("Authorization", header)
	}
}

func authHeaderValue(scheme string, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}

	prefix := scheme + " "
	if len(value) > len(prefix) && strings.EqualFold(value[:len(prefix)], prefix) {
		return scheme + " " + strings.TrimSpace(value[len(prefix):])
	}

	return scheme + " " + value
}

func modeQueryParam(mode Mode) string {
	switch mode {
	case ModeDefinition:
		return "def"
	case ModeReference:
		return "symbol"
	case ModePath:
		return "path"
	case ModeHistory:
		return "hist"
	default:
		return "full"
	}
}

type searchResponse struct {
	ResultCount   int                    `json:"resultCount"`
	StartDocument int                    `json:"startDocument"`
	EndDocument   int                    `json:"endDocument"`
	Results       map[string][]searchHit `json:"results"`
	// resultOrder holds the file paths in the order OpenGrok emitted them,
	// which is relevance order. Ranging over Results alone would use Go's
	// randomized map iteration, making identical queries return different
	// results once the caller truncates to a page — and making any
	// resume-from-offset scheme unimplementable.
	resultOrder []string
}

// UnmarshalJSON decodes the response while recording the emission order of the
// "results" object's keys, which encoding/json discards when filling a map.
func (r *searchResponse) UnmarshalJSON(data []byte) error {
	type alias searchResponse
	var plain alias
	if err := json.Unmarshal(data, &plain); err != nil {
		return err
	}
	*r = searchResponse(plain)

	order, err := resultsKeyOrder(data)
	if err != nil {
		return err
	}
	r.resultOrder = order
	return nil
}

// resultsKeyOrder token-scans the raw body for the key order of the "results"
// object. Returns nil when the response carries no results object.
func resultsKeyOrder(data []byte) ([]string, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, err
	}
	raw, ok := envelope["results"]
	if !ok || string(raw) == "null" {
		return nil, nil
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("decode results object: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("decode results: expected object, got %v", tok)
	}

	var order []string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("decode results key: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("decode results: expected string key, got %v", keyTok)
		}
		order = append(order, key)

		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, fmt.Errorf("decode results value for %q: %w", key, err)
		}
	}
	return order, nil
}

type searchHit struct {
	Line       string             `json:"line"`
	LineNumber flexibleLineNumber `json:"lineNumber"`
	Tag        string             `json:"tag"`
}

func (r searchResponse) toResult(projects []string, defaultProject string) SearchResult {
	result := SearchResult{
		TotalHits: r.ResultCount,
		Start:     r.StartDocument,
		End:       r.EndDocument,
		Hits:      []Hit{},
	}

	for _, path := range r.orderedPaths() {
		hits := r.Results[path]
		project, filePath, source, uncertain := normalizePath(path, projects, defaultProject)
		var attributionWarning string
		if uncertain {
			attributionWarning = "OpenGrok result path did not match any requested project; pass an explicit project or narrow the query."
		}
		for _, hit := range hits {
			snippet, matchStart, matchEnd := cleanSnippet(hit.Line)
			result.Hits = append(result.Hits, Hit{
				Project:              project,
				FilePath:             filePath,
				LineNumber:           int(hit.LineNumber),
				Snippet:              snippet,
				MatchStart:           matchStart,
				MatchEnd:             matchEnd,
				Tag:                  hit.Tag,
				AttributionUncertain: uncertain,
				AttributionWarning:   attributionWarning,
				AttributionSource:    source,
			})
		}
	}

	return result
}

// orderedPaths returns the result paths in OpenGrok's emission order. It falls
// back to sorted order when the order was not captured (a hand-built response
// in a test, or a body without a results object) so callers always get a
// deterministic sequence — never Go's randomized map iteration.
func (r searchResponse) orderedPaths() []string {
	if len(r.resultOrder) == len(r.Results) {
		return r.resultOrder
	}
	paths := make([]string, 0, len(r.Results))
	for path := range r.Results {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// snippetMarkup removes the tags OpenGrok adds to a hit. It escapes the source
// text, so a bare tag is never part of the source.
var snippetMarkup = strings.NewReplacer("<b>", "", "</b>", "", "<br/>", " ")

// cleanSnippet turns OpenGrok's HTML into plain text. When the symbol is a struct,
// OpenGrok also returns its fields, not with the source line, but with "<html>",
// the name of the field and the struct (e.g. `<html>Transportconfig.Config` for a
// line whose source is `Transport string`). The result is nil then.
//
// Tags go before entities are decoded: a literal `<b>` in the source must
// survive, and OpenGrok marks matches after escaping, so a symbol named "lt"
// turns `&lt;` into `&<b>lt</b>;`.
//
// start and end are the offsets of the first match in the plain text.
func cleanSnippet(line string) (text *string, start, end int) {
	if strings.HasPrefix(line, "<html>") {
		return nil, 0, 0
	}
	snippet := html.UnescapeString(snippetMarkup.Replace(line))
	if before, after, marked := strings.Cut(line, "<b>"); marked {
		match, _, _ := strings.Cut(after, "</b>")
		// Cutting inside an entity can give a longer text than the whole line has.
		length := func(text string) int { return min(len(html.UnescapeString(snippetMarkup.Replace(text))), len(snippet)) }
		start = length(before)
		end = max(start, length(before+match))
	}
	return &snippet, start, end
}

func normalizePath(path string, projects []string, defaultProject string) (string, string, string, bool) {
	cleanPath := strings.TrimPrefix(path, "/")
	orderedProjects := append([]string{}, projects...)
	sort.SliceStable(orderedProjects, func(i, j int) bool {
		return len(orderedProjects[i]) > len(orderedProjects[j])
	})
	for _, project := range orderedProjects {
		prefix := project + "/"
		if strings.HasPrefix(cleanPath, prefix) {
			return project, strings.TrimPrefix(cleanPath, prefix), "matched_prefix", false
		}
	}

	if len(projects) == 0 {
		if slash := strings.Index(cleanPath, "/"); slash > 0 && slash < len(cleanPath)-1 {
			return cleanPath[:slash], cleanPath[slash+1:], "path_first_segment", false
		}
		if defaultProject != "" {
			return defaultProject, cleanPath, "default_project_fallback", false
		}
		return "", cleanPath, "unknown", false
	}

	if len(projects) == 1 {
		return projects[0], cleanPath, "first_project_fallback", false
	}

	return "", cleanPath, "unknown", true
}

type flexibleLineNumber int

func (n *flexibleLineNumber) UnmarshalJSON(data []byte) error {
	var number int
	if err := json.Unmarshal(data, &number); err == nil {
		*n = flexibleLineNumber(number)
		return nil
	}

	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return fmt.Errorf("lineNumber: %w", err)
	}
	if text == "" {
		*n = 0
		return nil
	}

	parsed, err := strconv.Atoi(text)
	if err != nil {
		return fmt.Errorf("lineNumber %q: %w", text, err)
	}
	*n = flexibleLineNumber(parsed)
	return nil
}
