// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

func TestCommitsWithoutAllWords(t *testing.T) {
	commit := func(text string) opengrok.Hit { return opengrok.Hit{Snippet: &text} }
	hits := []opengrok.Hit{commit("Fix the Cursor"), commit("fix paging in read-file (#57)"), commit("add max_hits to cursors")}
	for query, want := range map[string][]bool{
		"fix cursor":        {false, true, true},
		"+fix +cursor":      {false, true, true},
		"fix AND cursor":    {false, true, true},
		"FIX curs*":         {false, true, true},
		"add cursor?":       {true, true, false},
		"max_hits add":      {true, true, false},
		"hits add":          {true, true, false},
		"fix for a cursor":  {false, true, true}, // OpenGrok ignores for and a
		"The fix to cursor": {false, true, true},
		"fix read-file":     {true, false, true},
		"fix #57":           {true, false, true},
		"fix,cursor":        {false, true, true},
		"add max_cursors":   {true, true, false}, // some versions split it
		"add max_cursor":    {true, true, true},
		"fix.":              nil,
		"fix the":           nil,
		"fix":               nil,
		`"fix cursor"`:      nil,
	} {
		if got, checked := commitsWithoutAllWords(query, hits); !checked || !slices.Equal(got, want) {
			t.Errorf("%s: checked = %t, omitted = %v, want %v", query, checked, got, want)
		}
	}
	for _, query := range []string{"fix OR cursor", "fix NOT cursor", "fix -cursor", "(fix cursor) a", "fix~ cursor", "author:x cursor", `fix "the cursor"`, `"a b" OR "c d"`, "/fix.*/ cursor"} {
		if got, checked := commitsWithoutAllWords(query, hits); checked || got != nil {
			t.Errorf("%s: checked = %t, omitted = %v, want neither", query, checked, got)
		}
	}
}

func TestCommitSearchNamesIgnoredWords(t *testing.T) {
	for query, want := range map[string]string{
		"fix the":           `ignored: "the". The commits may`,
		"The fix for +the":  `ignored: "the", "for". The commits may`,
		"the":               `ignored: "the". Nothing can match`,
		`"for the"`:         `ignored: "for", "the". Nothing can match`,
		`"fix the cursor"`:  "",
		"fix AND cursor":    "",
		"fix OR cursor":     "",
		"fix NOT paging":    "",
		"theme they_ cache": "",
	} {
		service := NewService(testConfig(), &fakeBackend{})
		yes := true
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: query, Mode: "history", Tokenized: &yes})
		if err != nil {
			t.Fatal(err)
		}
		if got := hasWarning(out.WarningFields, warnCommonWords); got != (want != "") || got && !strings.Contains(*out.Warning, want) {
			t.Errorf("%s: warnings = %+v, want %q", query, out.Warnings, want)
		}
	}
	out, err := NewService(testConfig(), &fakeBackend{}).SearchCode(context.Background(), SearchCodeInput{Query: "the"})
	if err != nil || hasWarning(out.WarningFields, warnCommonWords) {
		t.Errorf("err = %v, warnings = %v, want it only for commits", err, warningCodes(out.WarningFields))
	}
}

func TestCommitWordsAreInTheResult(t *testing.T) {
	const text = "a95706f Wed Apr 22 17:24:39 UTC 2026 Ada <ada@cursor.example> fix paging"
	hits := []opengrok.Hit{{Snippet: strPtr(text)}}
	for query, want := range map[string]bool{"fix cursor": true, "ada paging": false, "fix 2026": false} {
		if got, _ := commitsWithoutAllWords(query, hits); !slices.Equal(got, []bool{want}) {
			t.Errorf("%s: omitted = %v, want %t", query, got, want)
		}
	}
}

// Counts what is left as the next pages return it, by walking through them.
func TestRemainingCommitsAreThoseOfTheNextPages(t *testing.T) {
	for _, files := range []string{"XYZ X", "XYZ XY X", "XY XY XY", "XXYZ YZXW WX", "X X X", "ABCDE EDCBA"} {
		for _, pageSize := range []int{1, 2, 3} {
			var hits []opengrok.Hit
			for f, commits := range strings.Fields(files) {
				for _, c := range commits {
					hits = append(hits, opengrok.Hit{Project: "platform", FilePath: fmt.Sprintf("f%d.go", f), Snippet: strPtr("fix " + string(c))})
				}
			}
			service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: hits}})
			input := SearchCodeInput{Query: "fix", Mode: "history", PageSize: pageSize}
			var left, returned []int
			total := 0
			for {
				out, err := service.SearchCode(context.Background(), input)
				if err != nil {
					t.Fatal(err)
				}
				total += len(out.Results)
				left, returned = append(left, out.RemainingInFiles), append(returned, total)
				if out.NextCursor == nil {
					break
				}
				input.Cursor = out.NextCursor
			}
			for i := range left {
				if left[i] != total-returned[i] {
					t.Errorf("%s, page size %d: page %d says %d left, but %d follow", files, pageSize, i+1, left[i], total-returned[i])
				}
			}
		}
	}
}

func TestCommitSearchSaysWhenWordsAreNotChecked(t *testing.T) {
	yes := true
	for _, tt := range []struct {
		query     string
		tokenized *bool
		loose     bool
	}{
		{"fix@cursor", &yes, true}, {"fix~", nil, false},
		{`fix "next cursor"`, &yes, true}, {"fix -cursor", nil, true}, {"fix OR cursor", nil, true},
		{"+fix cursor", nil, false}, {"fix cursor", &yes, false}, {"fix cursor", nil, false}, {"fix*", nil, false},
	} {
		service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: []opengrok.Hit{
			{Project: "platform", FilePath: "a.go", Snippet: strPtr("fix cursor")},
		}}})
		out, err := service.SearchCode(context.Background(), SearchCodeInput{Query: tt.query, Mode: "history", Tokenized: tt.tokenized})
		if err != nil {
			t.Fatal(err)
		}
		if got := hasWarning(out.WarningFields, warnLooseWordSearch); got != tt.loose || len(out.Results) != 1 {
			t.Errorf("%s: %d results, warnings = %v, want loose %t", tt.query, len(out.Results), warningCodes(out.WarningFields), tt.loose)
		}
	}
}

func TestCommitSearchReturnsCommitsWithAllWords(t *testing.T) {
	var hits []opengrok.Hit
	for i := range 6 {
		for _, text := range []string{"fix paging", fmt.Sprintf("fix cursor %d", i)} {
			hits = append(hits, opengrok.Hit{Project: "platform", FilePath: fmt.Sprintf("f%d.go", i), Snippet: &text})
		}
	}
	service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 6, Hits: hits}})
	yes := true
	input := SearchCodeInput{Query: "fix cursor", Mode: "history", Tokenized: &yes, PageSize: 4}
	first, err := service.SearchCode(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Results) != 4 || first.RemainingInFiles != 2 || !hasWarning(first.WarningFields, warnCommitsOmitted) {
		t.Errorf("%d results, %d remaining, warnings %v", len(first.Results), first.RemainingInFiles, warningCodes(first.WarningFields))
	}
	input.Cursor = first.NextCursor
	second, err := service.SearchCode(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range append(first.Results, second.Results...) {
		got = append(got, *r.Snippet)
	}
	if want := []string{"fix cursor 0", "fix cursor 1", "fix cursor 2", "fix cursor 3", "fix cursor 4", "fix cursor 5"}; !slices.Equal(got, want) {
		t.Errorf("commits = %q, want %q", got, want)
	}
}

func TestCommitSearchWarnsAboutLimitPerFile(t *testing.T) {
	for _, tt := range []struct {
		mode    string
		commits int
		want    bool
	}{{"history", 10, true}, {"history", 9, false}, {"full_text", 10, false}} {
		hits := []opengrok.Hit{{Project: "platform", FilePath: "b.go", Snippet: strPtr("fix b")}}
		for i := range tt.commits {
			hits = append(hits, opengrok.Hit{Project: "platform", FilePath: "a.go", Snippet: strPtr(fmt.Sprintf("fix %d", i))})
		}
		service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 2, Hits: hits}})
		input := SearchCodeInput{Query: "fix", Mode: tt.mode, PageSize: 5}
		out, err := service.SearchCode(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if got := hasWarning(out.WarningFields, warnCommitsLimited); got != tt.want || got && (!strings.Contains(*out.Warning, `"a.go"`) || strings.Contains(*out.Warning, `"b.go"`)) {
			t.Errorf("%+v: warnings = %+v", tt, out.Warnings)
		}
		if !tt.want {
			continue
		}
		input.Cursor = out.NextCursor
		if out, err = service.SearchCode(context.Background(), input); err != nil || hasWarning(out.WarningFields, warnCommitsLimited) {
			t.Errorf("err = %v, warnings = %v, want it only once per file page", err, warningCodes(out.WarningFields))
		}
	}
}

func TestDateSortSaysWhatItSortsBy(t *testing.T) {
	for _, tt := range []struct {
		sort            string
		sorted, history bool
		want            string
	}{
		{"date", true, true, warnSortFileTime}, {"date", true, false, warnSortFileTime},
		{"date", false, true, warnSortUnsupported}, {"path", true, true, ""}, {"", true, true, ""},
	} {
		cfg := testConfig()
		cfg.Capabilities.ServerSideSort, cfg.Capabilities.FileHistory = tt.sorted, tt.history
		out, err := NewService(cfg, placeholderBackend(2, "x := 1\n")).SearchCode(context.Background(), SearchCodeInput{Query: "x", Sort: tt.sort})
		if err != nil {
			t.Fatal(err)
		}
		for _, code := range []string{warnSortFileTime, warnSortUnsupported} {
			if hasWarning(out.WarningFields, code) != (code == tt.want) {
				t.Errorf("%+v: warnings = %v", tt, warningCodes(out.WarningFields))
			}
		}
		if tt.want == warnSortFileTime && strings.Contains(*out.Warning, "read the history") != tt.history {
			t.Errorf("%+v: %s", tt, *out.Warning)
		}
	}
}

func TestFindPrefersTypes(t *testing.T) {
	hit := func(line int, tag string) opengrok.Hit {
		return opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: line, Tag: tag, Snippet: strPtr("x")}
	}
	for _, tt := range []struct {
		tags []string
		want []int
	}{
		{[]string{"func", "struct", "func"}, []int{2, 1, 3}},
		{[]string{"method in Error", "class in errors", "interface"}, []int{2, 3, 1}},
		{[]string{"member", "func", "const"}, []int{1, 2, 3}},
	} {
		var hits []opengrok.Hit
		for i, tag := range tt.tags {
			hits = append(hits, hit(i+1, tag))
		}
		out, err := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: hits}}).
			FindSymbolAndReferences(context.Background(), FindSymbolAndReferencesInput{Symbol: "Error"})
		if err != nil {
			t.Fatal(err)
		}
		got := []int{out.Definition.LineNumber}
		for _, d := range out.OtherDefinitions {
			got = append(got, d.LineNumber)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%v: lines = %v, want %v", tt.tags, got, tt.want)
		}
	}
}

func TestFewFilesWarning(t *testing.T) {
	page := func(lines, files, total int, more bool) SearchOutput {
		out := SearchOutput{Pagination: Pagination{TotalHits: total, HasMore: more}}
		for i := range lines {
			out.Results = append(out.Results, Result{FilePath: fmt.Sprint(i % files)})
		}
		return out
	}
	if got := fewFilesWarning(page(20, 2, 15, true), ""); !strings.Contains(got, "only 2 of 15 files") || !strings.Contains(got, "path_exclude") {
		t.Errorf("warning = %q", got)
	}
	if got := fewFilesWarning(page(20, 2, 15, true), "test"); got == "" || strings.Contains(got, "path_exclude") {
		t.Errorf("warning = %q, want no advice that was followed", got)
	}
	for _, out := range []SearchOutput{page(20, 5, 15, true), page(20, 2, 2, true), page(20, 2, 15, false), page(0, 1, 15, true), {}} {
		if got := fewFilesWarning(out, ""); got != "" {
			t.Errorf("warning = %q, want none", got)
		}
	}
}

// parallelFiles counts how many files are read at once.
type parallelFiles struct {
	*fakeBackend
	reads, now, most atomic.Int32
}

func (b *parallelFiles) FileContent(ctx context.Context, project, filePath string) (string, error) {
	b.reads.Add(1)
	now := b.now.Add(1)
	defer b.now.Add(-1)
	for most := b.most.Load(); now > most && !b.most.CompareAndSwap(most, now); most = b.most.Load() {
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(time.Second):
	}
	return filePath + "\nx\nx\n", nil
}

func TestSearchAndReadReadsFilesInParallel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hits []opengrok.Hit
		for i := range 6 {
			for line := 2; line <= 3; line++ {
				hits = append(hits, opengrok.Hit{Project: "platform", FilePath: fmt.Sprintf("f%d.go", i), LineNumber: line, Snippet: strPtr("x")})
			}
		}
		cfg := testConfig()
		cfg.ContextFetchConcurrency = 3
		backend := &parallelFiles{fakeBackend: &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 6, Hits: hits}}}
		start := time.Now()
		out, err := NewService(cfg, backend).SearchAndRead(context.Background(), SearchAndReadInput{Query: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took != 2*time.Second || backend.most.Load() != 3 || backend.reads.Load() != 6 {
			t.Errorf("%d reads, %d at once, in %v, want 6, 3 and 2s", backend.reads.Load(), backend.most.Load(), took)
		}
		for i, r := range out.Results {
			if r.FilePath != hits[i].FilePath || r.LineNumber != hits[i].LineNumber || r.SameContentAsLine == 0 && !strings.Contains(r.Content, r.FilePath) {
				t.Errorf("result %d = %+v, want the order and content of %s", i, r, hits[i].FilePath)
			}
		}

		// Cancelling stops the reads that have not started.
		backend.reads.Store(0)
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_, _ = NewService(cfg, backend).SearchAndRead(ctx, SearchAndReadInput{Query: "x"})
		if backend.reads.Load() != 3 {
			t.Errorf("%d reads after cancelling, want 3", backend.reads.Load())
		}
	})
}

func TestSymbolListSaysHowManyAreLeft(t *testing.T) {
	var hits []opengrok.Hit
	for line := 1; line <= 5; line++ {
		hits = append(hits, opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: line, Tag: "func", Snippet: strPtr("x")})
	}
	service := NewService(testConfig(), &fakeBackend{searchResult: opengrok.SearchResult{TotalHits: 1, Hits: hits}})
	input := ListSymbolsInput{Symbol: "Do", PageSize: 2}
	var left []int
	for {
		out, err := service.ListSymbols(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		left = append(left, out.RemainingInFiles)
		if out.NextCursor == nil {
			break
		}
		input.Cursor = out.NextCursor
	}
	if !slices.Equal(left, []int{3, 1, 0}) {
		t.Errorf("remaining_in_files = %v, want 3, 1, 0", left)
	}
}

func TestEverySearchSaysHowManyAreLeft(t *testing.T) {
	var hits []opengrok.Hit
	for line := 1; line <= 5; line++ {
		hits = append(hits, opengrok.Hit{Project: "platform", FilePath: "a.go", LineNumber: line, Tag: "func", Snippet: strPtr("Do")})
	}
	service := NewService(testConfig(), &fakeBackend{fileContent: "Do\nDo\nDo\nDo\nDo\n", searchResult: opengrok.SearchResult{TotalHits: 1, Hits: hits}})
	ctx := context.Background()
	left := map[string]int{}
	code, err1 := service.SearchCode(ctx, SearchCodeInput{Query: "Do", PageSize: 2})
	left["search"] = code.RemainingInFiles
	read, err2 := service.SearchAndRead(ctx, SearchAndReadInput{Query: "Do", MaxResults: 2})
	left["read"] = read.RemainingInFiles
	find, err3 := service.FindSymbolAndReferences(ctx, FindSymbolAndReferencesInput{Symbol: "Do", PageSize: 2})
	left["find"] = find.RemainingInFiles
	cross, err4 := service.SearchCrossProjectReferences(ctx, CrossProjectReferencesInput{Symbol: "Do", Projects: []string{"platform"}, PageSize: 2})
	left["cross_project"] = cross.RemainingInFiles
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		t.Fatal(err)
	}
	for operation, n := range left {
		if n != 3 {
			t.Errorf("%s: remaining_in_files = %d, want 3", operation, n)
		}
	}
}
