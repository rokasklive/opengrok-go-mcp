// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	indexTimeTTL     = time.Minute
	indexTimeTimeout = 2 * time.Second
)

// indexTime returns when OpenGrok last updated its index, or "" if it does not
// say. The answer is kept for a minute, a failure too.
func (s *Service) indexTime(ctx context.Context) string {
	s.indexTimeMu.Lock()
	defer s.indexTimeMu.Unlock()
	if !s.indexTimeChecked.IsZero() && time.Since(s.indexTimeChecked) < indexTimeTTL {
		return s.indexTimeValue
	}

	// The lookup goes on if the caller gives up. Whoever waits for the lock then
	// finds an answer, instead of starting over and waiting longer.
	request, cancel := context.WithTimeout(opengrok.BackgroundRead(context.WithoutCancel(ctx)), indexTimeTimeout)
	defer cancel()
	indexed, err := s.backend.IndexTime(request)
	s.indexTimeValue = ""
	if err == nil && indexed.Unix() > 0 { // 1970 means never
		s.indexTimeValue = indexed.UTC().Format(time.RFC3339)
	}
	s.indexTimeChecked = time.Now()
	return s.indexTimeValue
}

// maxDatedProjects is the largest project list that has the date of each project,
// which takes one request per project.
const maxDatedProjects = 10

// newestCommit returns the date of the newest commit of a project in the index, or ""
// if OpenGrok does not say. It shows how old the copy of the project is, which can be
// much older than the index. The answer is kept for a minute, a failure too.
func (s *Service) newestCommit(ctx context.Context, project string) string {
	if !s.cfg.Capabilities.FileHistory || project == "" {
		return ""
	}
	s.newestCommitMu.Lock()
	last, ok := s.newestCommits[project]
	s.newestCommitMu.Unlock()
	if ok && time.Since(last.checked) < indexTimeTTL {
		return last.value
	}

	request, cancel := context.WithTimeout(opengrok.BackgroundRead(ctx), indexTimeTimeout)
	defer cancel()
	history, err := s.backend.History(request, project, "", 0, 1)
	if errors.Is(ctx.Err(), context.Canceled) {
		return "" // the client gave up, which says nothing about OpenGrok
	}
	value := ""
	if err == nil && len(history.Entries) > 0 && history.Entries[0].Date > 0 {
		value = time.UnixMilli(history.Entries[0].Date).UTC().Format(time.RFC3339)
	}

	s.newestCommitMu.Lock()
	defer s.newestCommitMu.Unlock()
	if s.newestCommits == nil {
		s.newestCommits = map[string]checkedTime{}
	}
	maps.DeleteFunc(s.newestCommits, func(_ string, last checkedTime) bool { return time.Since(last.checked) >= indexTimeTTL })
	s.newestCommits[project] = checkedTime{value, time.Now()}
	return value
}

// addNewestCommits dates the projects of a short list, for at most indexTimeTimeout.
// Projects that get no answer by then count as failures, so that only one list a minute
// waits for a slow server.
func (s *Service) addNewestCommits(ctx context.Context, items []ProjectItem) {
	ctx, cancel := context.WithTimeout(ctx, indexTimeTimeout)
	defer cancel()
	slots := make(chan struct{}, s.contextFetchConcurrency())
	var wg sync.WaitGroup
	for i := range items {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			items[i].NewestCommitAt = s.newestCommit(ctx, items[i].Project)
		})
	}
	wg.Wait()
}
