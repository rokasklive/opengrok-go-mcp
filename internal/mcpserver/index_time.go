// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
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
// which takes one lookup per project.
const maxDatedProjects = 10

// newestCommit returns the date of the newest commit of a project in the index, or ""
// if OpenGrok does not say by the deadline. It hints at how old the copy of the project
// is, which can be much older than the index. The answer is kept for a minute, a
// failure too. As in indexTime, callers share one lookup, which goes on if they give up.
func (s *Service) newestCommit(ctx context.Context, project string, deadline time.Time) string {
	if !s.cfg.Capabilities.FileHistory || project == "" {
		return ""
	}
	s.newestCommitMu.Lock()
	last := s.newestCommits[project]
	if last == nil {
		if s.newestCommits == nil {
			s.newestCommits = map[string]*checkedTime{}
		}
		maps.DeleteFunc(s.newestCommits, func(_ string, old *checkedTime) bool {
			if !old.mu.TryLock() {
				return false // in use
			}
			defer old.mu.Unlock()
			// Without a time, its lookup is about to start.
			return !old.checked.IsZero() && time.Since(old.checked) >= indexTimeTTL
		})
		last = &checkedTime{}
		s.newestCommits[project] = last
	}
	s.newestCommitMu.Unlock()

	last.mu.Lock()
	defer last.mu.Unlock()
	if !last.checked.IsZero() && time.Since(last.checked) < indexTimeTTL {
		return last.value
	}
	request, cancel := context.WithDeadline(opengrok.BackgroundRead(context.WithoutCancel(ctx)), deadline)
	defer cancel()
	history, err := s.backend.History(request, project, "", 0, 1, false)
	last.value = ""
	if err == nil && len(history.Entries) > 0 && history.Entries[0].Date > 0 {
		last.value = time.UnixMilli(history.Entries[0].Date).UTC().Format(time.RFC3339)
	}
	last.checked = time.Now()
	return last.value
}

// addNewestCommits dates the projects of a short list, for at most indexTimeTimeout.
// Projects that get no answer by then count as failures, so that only one list a minute
// waits for a slow server.
func (s *Service) addNewestCommits(ctx context.Context, items []ProjectItem) {
	deadline := time.Now().Add(indexTimeTimeout)
	slots := make(chan struct{}, s.contextFetchConcurrency())
	var wg sync.WaitGroup
	for i := range items {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			items[i].NewestCommitAt = s.newestCommit(ctx, items[i].Project, deadline)
		})
	}
	wg.Wait()
}

// oldCopyAge is how much older than the index a newest commit is before the list says so.
const oldCopyAge = 30 * 24 * time.Hour

// oldCopies returns the projects whose newest commit is much older than the index.
func oldCopies(items []ProjectItem, indexed string) []string {
	indexTime, err := time.Parse(time.RFC3339, indexed)
	if err != nil {
		return nil
	}
	var old []string
	for _, item := range items {
		if newest, err := time.Parse(time.RFC3339, item.NewestCommitAt); err == nil && indexTime.Sub(newest) > oldCopyAge {
			old = append(old, item.Project)
		}
	}
	return old
}
