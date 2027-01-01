// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestFirstMatchSuggestsWord(t *testing.T) {
	for query, want := range map[string]string{
		"client.Do(":             "Do",
		`"client.Do("`:           "Do",
		"return client.Do(":      "Do",
		"Do(Do(":                 "Do",
		"func Run(":              "Run",
		"if (x":                  "",
		"if(x":                   "",
		"foo(bar(":               "",
		"err != nil {":           "",
		"http.Client":            "",
		`"client.Do(" -path:a`:   "",
		`"client.Do(" OR "f(x"`:  "",
		`client AND (Do OR Run)`: "",
	} {
		_, autoQuoted, _ := normalizeCodeQuery(query, defaultSearchMode, false)
		got := wordHint(searchRequest{userQuery: query, autoQuoted: autoQuoted})
		if (got != "") != (want != "") || want != "" && !strings.Contains(got, "single word "+want+" ") {
			t.Errorf("%s: hint = %q, want word %q", query, got, want)
		}
	}

	backend := placeholderBackend(1, "x := client.Do(a)\ny := client.Do(b)\n")
	out, err := NewService(testConfig(), backend).SearchCode(context.Background(), SearchCodeInput{Query: "client.Do(", PathExclude: "test"})
	if err != nil || out.Warning == nil || !strings.Contains(*out.Warning, "single word Do ") {
		t.Errorf("warnings = %+v, err = %v, want the hint with path filters too", out.Warnings, err)
	}
}

func TestFieldsWithoutContentAreLeftOut(t *testing.T) {
	marshal := func(value any, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	ctx := context.Background()
	backend := placeholderBackend(1, "package a\n")
	backend.definitions = map[string][]opengrok.Definition{"platform:a.go": {{Symbol: "a", Type: "package", Line: 1}, {Symbol: "B", Type: "func", Line: 2}}}
	for _, profile := range []string{config.AgentProfileEconomy, config.AgentProfileRich} {
		cfg := testConfig()
		cfg.AgentProfile = profile
		service := NewService(cfg, backend)

		found := marshal(service.SearchCode(ctx, SearchCodeInput{Query: "f0*", Mode: "path"}))
		if strings.Contains(found, "line_number") || strings.Contains(found, `"snippet"`) {
			t.Errorf("%s: path search = %s, want no line_number and no snippet", profile, found)
		}
		outline := marshal(service.GetFileOutline(ctx, FileOutlineInput{FilePath: "a.go", PageSize: 1}))
		read := marshal(service.GetFileContext(ctx, FileContextInput{FilePath: "a.go"}))
		if strings.Contains(read, `"line_number"`) {
			t.Errorf("%s: file = %s, want no line_number", profile, read)
		}
		rich := profile == config.AgentProfileRich
		if strings.Contains(outline, `"warning":`) != rich || !strings.Contains(outline, `"warnings":`) {
			t.Errorf("%s: outline = %s, want the joined warning only with the rich profile", profile, outline)
		}
		if strings.Contains(read, `"markdown"`) != rich || !strings.Contains(read, `"citation":{`) {
			t.Errorf("%s: file = %s, want the long citation only with the rich profile", profile, read)
		}
	}
}

func TestOutlineOfGoMethods(t *testing.T) {
	for _, tt := range []struct {
		definition          opengrok.Definition
		signature, receiver string
	}{
		{opengrok.Definition{Symbol: "Run", Type: "func", Signature: "job.Task", Text: "func (t *Task) Run(ctx context.Context, f func(int) error) (int, error) {"}, "(ctx context.Context, f func(int) error)", "*Task"},
		{opengrok.Definition{Symbol: "Error", Type: "func", Signature: "()", Text: "func (*Error) Error() string {"}, "()", "*Error"},
		{opengrok.Definition{Symbol: "Get", Type: "func", Text: "func (l List[K, V]) Get(k K) V {"}, "(k K)", "List[K, V]"},
		{opengrok.Definition{Symbol: "Long", Type: "func", Text: "func (t Task) Long("}, "(…", "Task"},
		{opengrok.Definition{Symbol: "Part", Type: "func", Text: "func (t Task) Part(a int,"}, "(a int,…", "Task"},
		{opengrok.Definition{Symbol: "Run", Type: "func", Text: "func (s *Service) Run (ctx context.Context) error {"}, "(ctx context.Context)", "*Service"},
		{opengrok.Definition{Symbol: "Get", Type: "func", Text: "func (c Cache) Get(x struct { A int `json:\")\"` }) {"}, "(x struct { A int `json:\")\"` })", "Cache"},
		{opengrok.Definition{Symbol: "run", Type: "method", Text: `void run(@Pattern(regexp = "\\)") String value) {`}, `(@Pattern(regexp = "\\)") String value)`, ""},
		{opengrok.Definition{Symbol: "get", Type: "method", Text: "int budget(int a) { return get(a); }"}, "(a)", ""},
		{opengrok.Definition{Symbol: "Parse", Type: "func", Signature: "(text string)", Text: "func Parse(text string) error {"}, "(text string)", ""},
		{opengrok.Definition{Symbol: "run", Type: "method in A", Text: "void run(int steps) {"}, "(int steps)", ""},
		{opengrok.Definition{Symbol: "Name", Type: "member", Signature: "job.Task", Text: "Name string"}, "", ""},
		{opengrok.Definition{Symbol: "handler", Type: "var", Text: "var handler = handler(1)"}, "", ""},
	} {
		tt.definition.Line = 1
		backend := &fakeBackend{definitions: map[string][]opengrok.Definition{"platform:a.go": {tt.definition}}}
		out, err := NewService(testConfig(), backend).GetFileOutline(context.Background(), FileOutlineInput{FilePath: "a.go"})
		if err != nil {
			t.Fatal(err)
		}
		if got := out.Definitions[0]; got.Signature != tt.signature || got.Receiver != tt.receiver {
			t.Errorf("%s: signature %q, receiver %q, want %q and %q", tt.definition.Text, got.Signature, got.Receiver, tt.signature, tt.receiver)
		}
	}
}

// countedHistory counts the requests for the history, and can fail.
type countedHistory struct {
	*fakeBackend
	mu    sync.Mutex
	calls int
	err   error
	delay time.Duration
}

func (b *countedHistory) History(ctx context.Context, project, filePath string, start, limit int, withFiles bool) (opengrok.History, error) {
	select {
	case <-ctx.Done():
		return opengrok.History{}, ctx.Err()
	case <-time.After(b.delay):
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	if b.err != nil {
		return opengrok.History{}, b.err
	}
	return b.fakeBackend.History(ctx, project, filePath, start, limit, withFiles)
}

// slowHistory never answers.
type slowHistory struct{ *fakeBackend }

func (b slowHistory) History(ctx context.Context, _, _ string, _, _ int, _ bool) (opengrok.History, error) {
	<-ctx.Done()
	return opengrok.History{}, ctx.Err()
}

func TestProjectListWaitsOnceForSlowHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Capabilities = allCapabilities()
		cfg.Projects = []string{"a", "b", "c", "d", "e", "f"}
		service := NewService(cfg, slowHistory{&fakeBackend{}})
		for _, want := range []time.Duration{indexTimeTimeout, 0} {
			start := time.Now()
			list, err := service.ListProjects(context.Background(), ListProjectsInput{})
			if err != nil || len(list.Projects) != 6 || time.Since(start) != want {
				t.Errorf("%d projects after %v, err = %v, want 6 after %v", len(list.Projects), time.Since(start), err, want)
			}
		}
	})
}

// A client that gives up must not hide the dates from others, and clients share a
// lookup. This uses real time, because synctest does not see who waits for a mutex.
func TestProjectListsShareLookups(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	cfg.Projects = []string{"a", "b", "c", "d", "e", "f"}
	backend := &countedHistory{delay: 100 * time.Millisecond, fakeBackend: &fakeBackend{history: []opengrok.HistoryEntry{{Revision: "a1", Date: time.Now().UnixMilli()}}}}
	service := NewService(cfg, backend)
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	for _, ctx := range []context.Context{short, context.Background()} {
		wg.Go(func() {
			list, err := service.ListProjects(ctx, ListProjectsInput{})
			if err != nil || list.Projects[5].NewestCommitAt == "" {
				t.Errorf("projects = %+v, err = %v, want dates", list.Projects, err)
			}
		})
	}
	wg.Wait()
	if backend.calls != 6 {
		t.Errorf("history requests = %d, want one per project", backend.calls)
	}
}

func TestNewestCommitKeepsLookupsThatAreAboutToStart(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities = allCapabilities()
	service := NewService(cfg, &fakeBackend{})
	starting, old := &checkedTime{}, &checkedTime{checked: time.Now().Add(-newestCommitKept)}
	service.newestCommits = map[string]*checkedTime{"starting": starting, "old": old}
	service.newestCommit(context.Background(), "other", time.Now().Add(time.Second))
	if service.newestCommits["starting"] != starting || service.newestCommits["old"] != nil {
		t.Errorf("entries = %v, want starting and other", service.newestCommits)
	}
}

func TestNewestCommitShowsAgeOfProject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		backend := &countedHistory{fakeBackend: &fakeBackend{history: []opengrok.HistoryEntry{{Revision: "a1", Date: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC).UnixMilli()}}}}
		cfg := testConfig()
		cfg.Capabilities = allCapabilities()
		service := NewService(cfg, backend)
		const date = "2026-02-03T04:05:06Z"

		overview, err := service.GetProjectOverview(ctx, ProjectOverviewInput{})
		if err != nil || overview.NewestCommitAt != date {
			t.Errorf("newest_commit_at = %q, err = %v, want %s", overview.NewestCommitAt, err, date)
		}
		empty, err := service.SearchCode(ctx, SearchCodeInput{Query: "word"})
		if err != nil || empty.Warning == nil || !strings.Contains(*empty.Warning, "platform is from "+date) {
			t.Errorf("warnings = %+v, err = %v, want the date", empty.Warnings, err)
		}
		if backend.calls != 1 {
			t.Errorf("history requests = %d, want 1 per minute", backend.calls)
		}

		cfg.Projects = []string{"platform", "infra"}
		listing := &countedHistory{fakeBackend: backend.fakeBackend}
		list, err := NewService(cfg, listing).ListProjects(ctx, ListProjectsInput{})
		if err != nil || list.Projects[0].NewestCommitAt != date || list.Projects[1].NewestCommitAt != date {
			t.Errorf("projects = %+v, err = %v, want a date for each", list.Projects, err)
		}
		listing.calls = 0
		for len(cfg.Projects) <= maxDatedProjects {
			cfg.Projects = append(cfg.Projects, "p")
		}
		if list, err := NewService(cfg, listing).ListProjects(ctx, ListProjectsInput{}); err != nil || list.Projects[0].NewestCommitAt != "" || listing.calls != 0 {
			t.Errorf("long list: %+v after %d requests, err = %v, want no dates", list.Projects[0], listing.calls, err)
		}

		// Several projects have no single date.
		several, err := service.SearchCode(ctx, SearchCodeInput{Query: "word", Projects: []string{"platform", "infra"}})
		if err != nil || strings.Contains(*several.Warning, date) || backend.calls != 1 {
			t.Errorf("warnings = %+v, requests = %d, err = %v", several.Warnings, backend.calls, err)
		}

		time.Sleep(indexTimeTTL)
		backend.err = &opengrok.StatusError{Code: 500}
		if got, _ := service.newestCommit(ctx, "platform", time.Now().Add(indexTimeTimeout)); got != date {
			t.Errorf("date = %q, want the last one without waiting", got)
		}
		synctest.Wait()
		if got, _ := service.newestCommit(ctx, "platform", time.Now().Add(indexTimeTimeout)); got != date || backend.calls != 2 {
			t.Errorf("date = %q after %d requests, want the last one after a failure", got, backend.calls)
		}
		service.cfg.Capabilities.FileHistory = false
		if service.newestCommit(ctx, "infra", time.Now().Add(indexTimeTimeout)); backend.calls != 2 {
			t.Error("asked for a history that OpenGrok does not serve")
		}
	})
}

func TestProjectListWarnsAboutOldCopies(t *testing.T) {
	newest := time.Date(2026, 6, 3, 0, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name    string
		indexed time.Time
		want    bool
	}{
		{"recent", newest.Add(oldCopyAge), false},
		{"old", newest.Add(oldCopyAge + time.Second), true},
		{"unknown index time", time.Time{}, false},
	} {
		backend := &fakeBackend{indexTime: test.indexed, history: []opengrok.HistoryEntry{{Date: newest.UnixMilli()}}}
		cfg := testConfig()
		cfg.Projects = []string{"platform"}
		cfg.Capabilities.FileHistory = true
		list, err := NewService(cfg, backend).ListProjects(context.Background(), ListProjectsInput{})
		if err != nil {
			t.Fatal(err)
		}
		if got := len(list.Warnings) == 1 && list.Warnings[0].Code == warnOldProjectCopy && strings.Contains(list.Warnings[0].Message, "copy of platform is"); got != test.want {
			t.Errorf("%s: warnings = %+v, want one: %t", test.name, list.Warnings, test.want)
		}
	}
}

func TestResultsWarnAboutAnOldCopy(t *testing.T) {
	ctx := context.Background()
	newest := time.Date(2026, 6, 3, 9, 0, 0, 0, time.UTC)
	hit := func(project string) opengrok.Hit {
		text := "func Client() {}"
		return opengrok.Hit{Project: project, FilePath: "a.go", LineNumber: 1, Snippet: &text}
	}
	one, two := []opengrok.Hit{hit("platform")}, []opengrok.Hit{hit("platform"), hit("infra")}
	yes := true
	search := func(s *Service) (WarningFields, error) {
		out, err := s.SearchCode(ctx, SearchCodeInput{Query: "Client", AllowAllProjects: &yes})
		return out.WarningFields, err
	}
	for name, test := range map[string]struct {
		hits []opengrok.Hit
		age  time.Duration
		call func(*Service) (WarningFields, error)
		want int
	}{
		"search":           {one, oldCopyAge + time.Second, search, 1},
		"recent copy":      {one, oldCopyAge, search, 0},
		"several projects": {two, oldCopyAge + time.Second, search, 0},
		"nothing found":    {nil, oldCopyAge + time.Second, search, 0}, // NO_RESULTS says it
		"search and read": {one, oldCopyAge + time.Second, func(s *Service) (WarningFields, error) {
			out, err := s.SearchAndRead(ctx, SearchAndReadInput{Project: "platform", Query: "Client"})
			return out.WarningFields, err
		}, 1},
		"find": {one, oldCopyAge + time.Second, func(s *Service) (WarningFields, error) {
			out, err := s.FindSymbolAndReferences(ctx, FindSymbolAndReferencesInput{Project: "platform", Symbol: "Client"})
			return out.WarningFields, err
		}, 1},
		"read": {one, oldCopyAge + time.Second, func(s *Service) (WarningFields, error) {
			out, err := s.GetFileContext(ctx, FileContextInput{Project: "platform", FilePath: "a.go"})
			return out.WarningFields, err
		}, 1},
		"read around a line": {one, oldCopyAge + time.Second, func(s *Service) (WarningFields, error) {
			out, err := s.GetFileContext(ctx, FileContextInput{Project: "platform", FilePath: "a.go", LineNumber: 1})
			return out.WarningFields, err
		}, 1},
		"read of a recent copy": {one, oldCopyAge, func(s *Service) (WarningFields, error) {
			out, err := s.GetFileContext(ctx, FileContextInput{Project: "platform", FilePath: "a.go"})
			return out.WarningFields, err
		}, 0},
		"list symbols": {one, oldCopyAge + time.Second, func(s *Service) (WarningFields, error) {
			out, err := s.ListSymbols(ctx, ListSymbolsInput{Project: "platform"})
			return out.WarningFields, err
		}, 1},
	} {
		backend := &fakeBackend{indexTime: newest.Add(test.age), history: []opengrok.HistoryEntry{{Date: newest.UnixMilli()}},
			fileContent: "func Client() {}", searchResult: opengrok.SearchResult{TotalHits: len(test.hits), Hits: test.hits}}
		cfg := testConfig()
		cfg.Projects = []string{"platform", "infra"}
		cfg.Capabilities.FileHistory = true
		fields, err := test.call(NewService(cfg, backend))
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		got := 0
		for _, warning := range fields.Warnings {
			if warning.Code != warnOldProjectCopy {
				continue
			}
			got++
			if !strings.Contains(warning.Message, "copy of platform is from 2026-06-03.") {
				t.Errorf("%s: message = %q", name, warning.Message)
			}
		}
		if got != test.want {
			t.Errorf("%s: %d warnings about the copy, want %d: %+v", name, got, test.want, fields.Warnings)
		}
	}
}

func TestOnlyTheFirstPageOfAReadWarnsAboutAnOldCopy(t *testing.T) {
	newest := time.Date(2026, 6, 3, 9, 0, 0, 0, time.UTC)
	backend := &fakeBackend{indexTime: newest.Add(2 * oldCopyAge), history: []opengrok.HistoryEntry{{Date: newest.UnixMilli()}},
		fileContent: strings.Repeat("a line of code that is long enough\n", 5000)}
	cfg := testConfig()
	cfg.Capabilities.FileHistory = true
	service := NewService(cfg, backend)
	first, err := service.GetFileContext(t.Context(), FileContextInput{Project: "platform", FilePath: "a.go"})
	if err != nil || first.NextCursor == nil || len(first.Warnings) != 1 {
		t.Fatalf("first page: %v, %+v", err, first.Warnings)
	}
	second, err := service.GetFileContext(t.Context(), FileContextInput{Project: "platform", FilePath: "a.go", Cursor: first.NextCursor})
	if err != nil || second.StartLine != first.EndLine+1 || len(second.Warnings) != 0 {
		t.Errorf("second page: %v, %+v", err, second.Warnings)
	}
}

// datedBackend has the history of one project only.
type datedBackend struct{ *fakeBackend }

func (b datedBackend) History(ctx context.Context, project, path string, start, limit int, files bool) (opengrok.History, error) {
	if project != "platform" {
		return opengrok.History{}, &opengrok.StatusError{Code: 404, Path: "/history"}
	}
	return b.fakeBackend.History(ctx, project, path, start, limit, files)
}

func TestProjectsWithoutADateAreNamed(t *testing.T) {
	many := make([]string, maxDatedProjects+1)
	for i := range many {
		many[i] = fmt.Sprintf("project%d", i)
	}
	for name, test := range map[string]struct {
		projects []string
		history  bool
		want     string
	}{
		"one of two":         {[]string{"platform", "infra"}, true, "copy of infra is unknown"},
		"all dated":          {[]string{"platform"}, true, ""},
		"too many for dates": {many, true, ""},
		"server has none":    {[]string{"platform", "infra"}, false, ""},
	} {
		cfg := testConfig()
		cfg.Projects, cfg.DefaultProject = test.projects, ""
		cfg.Capabilities.FileHistory = test.history
		service := NewService(cfg, datedBackend{&fakeBackend{history: []opengrok.HistoryEntry{{Date: time.Now().UnixMilli()}}}})
		list, err := service.ListProjects(t.Context(), ListProjectsInput{})
		if err != nil {
			t.Fatal(err)
		}
		last := test.projects[len(test.projects)-1]
		if name != "too many for dates" { // the overview of one project always has a date
			overview, err := service.GetProjectOverview(t.Context(), ProjectOverviewInput{Project: last})
			if err != nil || overview.Truncated || (len(overview.Warnings) == 1 && overview.Warnings[0].Code == warnNoCommitDate) != (test.want != "") {
				t.Errorf("%s: overview = %v, truncated %v, %+v", name, err, overview.Truncated, overview.Warnings)
			}
		}
		if test.want == "" && len(list.Warnings) == 0 {
			continue
		}
		if len(list.Warnings) != 1 || list.Warnings[0].Code != warnNoCommitDate || !strings.Contains(list.Warnings[0].Message, test.want) {
			t.Errorf("%s: %+v, want %q", name, list.Warnings, test.want)
		}
	}
}

// expiredLogin refuses everything, and counts the requests.
type expiredLogin struct {
	*fakeBackend
	requests atomic.Int32
}

func (b *expiredLogin) refuse() error {
	b.requests.Add(1)
	return &opengrok.AuthRejectedError{Method: "GET", Path: "/raw"}
}

func (b *expiredLogin) FileContent(context.Context, string, string) (string, error) {
	return "", b.refuse()
}

func (b *expiredLogin) IndexTime(context.Context) (time.Time, error) {
	return time.Time{}, b.refuse()
}

func (b *expiredLogin) History(context.Context, string, string, int, int, bool) (opengrok.History, error) {
	return opengrok.History{}, b.refuse()
}

// Each request with a refused login can count towards locking the account.
func TestAReadSendsARefusedLoginOnce(t *testing.T) {
	cfg := testConfig()
	cfg.Capabilities.FileHistory = true
	backend := &expiredLogin{fakeBackend: &fakeBackend{}}
	_, err := NewService(cfg, backend).GetFileContext(t.Context(), FileContextInput{Project: "platform", FilePath: "a.go"})
	time.Sleep(20 * time.Millisecond) // for a request in the background
	if got := backend.requests.Load(); err == nil || got != 1 {
		t.Errorf("%d requests, want 1; error = %v", got, err)
	}
}

func TestResultsNameAProjectWithoutHistory(t *testing.T) {
	text := "const keepYears = 10"
	failing := &opengrok.StatusError{Code: 500, Path: "/history"}
	missing := &opengrok.StatusError{Code: 404, Path: "/history"}
	for name, test := range map[string]struct {
		err  error
		want int
	}{"no history": {missing, 1}, "empty history": {nil, 1}, "failed lookup": {failing, 0}} {
		cfg := testConfig()
		cfg.Capabilities.FileHistory = true
		service := NewService(cfg, historyErrorBackend{&fakeBackend{fileContent: text, searchResult: opengrok.SearchResult{
			TotalHits: 1, Hits: []opengrok.Hit{{Project: "platform", FilePath: "a.go", LineNumber: 1, Snippet: &text}}}}, test.err})
		read, err := service.GetFileContext(t.Context(), FileContextInput{Project: "platform", FilePath: "a.go"})
		if err != nil {
			t.Fatal(err)
		}
		search, err := service.SearchCode(t.Context(), SearchCodeInput{Project: "platform", Query: "keepYears"})
		if err != nil {
			t.Fatal(err)
		}
		for tool, fields := range map[string]WarningFields{"read": read.WarningFields, "search": search.WarningFields} {
			got := 0
			for _, warning := range fields.Warnings {
				if warning.Code == warnNoCommitDate {
					got++
				}
			}
			if got != test.want {
				t.Errorf("%s, %s: %d warnings, want %d: %+v", name, tool, got, test.want, fields.Warnings)
			}
		}
		list, err := service.ListProjects(t.Context(), ListProjectsInput{})
		if err != nil || len(list.Warnings) != 1 || strings.Contains(list.Warnings[0].Message, "Try again") != (test.want == 0) {
			t.Errorf("%s: list = %v, %+v", name, err, list.Warnings)
		}
		if test.err == missing {
			_, err = service.GetFileHistory(t.Context(), FileHistoryInput{Project: "platform", FilePath: "a.go"})
			if err == nil || strings.Contains(err.Error(), "has no path") || !strings.Contains(err.Error(), "does not mean that a.go is missing") {
				t.Errorf("history of a file that exists: %v", err)
			}
		}
	}
}

type historyErrorBackend struct {
	*fakeBackend
	err error
}

func (b historyErrorBackend) History(context.Context, string, string, int, int, bool) (opengrok.History, error) {
	return opengrok.History{}, b.err
}

// peakHistory records how many lookups run at once.
type peakHistory struct {
	*fakeBackend
	mu        sync.Mutex
	now, peak int
}

func (b *peakHistory) History(context.Context, string, string, int, int, bool) (opengrok.History, error) {
	b.mu.Lock()
	b.now++
	b.peak = max(b.peak, b.now)
	b.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	b.mu.Lock()
	b.now--
	b.mu.Unlock()
	return opengrok.History{Entries: []opengrok.HistoryEntry{{Revision: "a1", Date: 1}}}, nil
}

func TestRefreshKeepsToTheConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Capabilities = allCapabilities()
		cfg.ContextFetchConcurrency = 1
		cfg.Projects = []string{"a", "b", "c", "d", "e"}
		backend := &peakHistory{fakeBackend: &fakeBackend{}}
		service := NewService(cfg, backend)
		for _, want := range []time.Duration{500 * time.Millisecond, 0} {
			start := time.Now()
			if list, err := service.ListProjects(context.Background(), ListProjectsInput{}); err != nil || list.Projects[4].NewestCommitAt == "" || time.Since(start) != want {
				t.Errorf("list after %v, err = %v, want %v", time.Since(start), err, want)
			}
			time.Sleep(indexTimeTTL)
		}
		backend.mu.Lock()
		defer backend.mu.Unlock()
		if backend.peak != 1 {
			t.Errorf("%d lookups at once, want 1", backend.peak)
		}
	})
}
