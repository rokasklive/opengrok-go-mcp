// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	indexTimeTTL     = time.Minute
	indexTimeTimeout = 2 * time.Second
	// newestCommitKept is how long the date of a project that is not used is remembered.
	newestCommitKept = time.Hour
)

// get returns the last answer of look, which is asked again after a minute. Callers only
// wait for it if no earlier answer is known. Otherwise it runs in the background, and the
// earlier answer stays if it fails.
func (c *checkedTime) get(look func() (value string, noHistory bool, err error)) (value string, noHistory bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	store := func(value string, noHistory bool, err error) {
		if err == nil {
			c.value, c.noHistory = value, noHistory
		}
		c.checked = time.Now()
	}
	switch {
	case !c.checked.IsZero() && time.Since(c.checked) < indexTimeTTL || c.refreshing:
	case c.value == "" && !c.noHistory:
		store(look())
	default:
		c.refreshing = true
		go func() {
			value, noHistory, err := look()
			c.mu.Lock()
			defer c.mu.Unlock()
			store(value, noHistory, err)
			c.refreshing = false
		}()
	}
	return c.value, c.noHistory
}

// indexTime returns when OpenGrok last updated its index, or "" if it does not
// say. See checkedTime.get for how long the answer is kept.
func (s *Service) indexTime(ctx context.Context) string {
	value, _ := s.indexUpdated.get(func() (string, bool, error) {
		// The lookup goes on if the caller gives up. Whoever waits for the lock then
		// finds an answer, instead of starting over and waiting longer.
		request, cancel := context.WithTimeout(opengrok.BackgroundRead(context.WithoutCancel(ctx)), indexTimeTimeout)
		defer cancel()
		indexed, err := s.backend.IndexTime(request)
		if err != nil || indexed.Unix() <= 0 { // 1970 means never
			return "", false, err
		}
		return indexed.UTC().Format(time.RFC3339), false, nil
	})
	return value
}

// maxDatedProjects is the largest project list that has the date of each project,
// which takes one lookup per project.
const maxDatedProjects = 10

// newestCommit returns the date of the newest commit of a project in the index, or ""
// if OpenGrok does not say by the deadline, and whether that is because the project has
// no history. The date hints at how old the copy of the project
// is, which can be much older than the index. As in indexTime, callers share one lookup
// a minute, which goes on if they give up.
func (s *Service) newestCommit(ctx context.Context, project string, deadline time.Time) (date string, noHistory bool) {
	if !s.cfg.Capabilities.FileHistory || project == "" {
		return "", false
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
			return !old.checked.IsZero() && !old.refreshing && time.Since(old.checked) >= newestCommitKept
		})
		last = &checkedTime{}
		s.newestCommits[project] = last
	}
	s.newestCommitMu.Unlock()

	return last.get(func() (string, bool, error) {
		request, cancel := context.WithDeadline(opengrok.BackgroundRead(context.WithoutCancel(ctx)), deadline)
		defer cancel()
		select {
		case s.historySlots <- struct{}{}:
			defer func() { <-s.historySlots }()
		case <-request.Done():
			return "", false, request.Err()
		}
		history, err := s.backend.History(request, project, "", 0, 1, false)
		var status *opengrok.StatusError
		switch {
		case err == nil && len(history.Entries) == 0 || errors.As(err, &status) && status.Code == http.StatusNotFound:
			return "", true, nil
		case err == nil && history.Entries[0].Date > 0:
			return time.UnixMilli(history.Entries[0].Date).UTC().Format(time.RFC3339), false, nil
		}
		return "", false, err
	})
}

// addNewestCommits dates the projects of a short list, for at most indexTimeTimeout.
// Projects that get no answer by then count as failures, so that only one list a minute
// waits for a slow server.
func (s *Service) addNewestCommits(ctx context.Context, items []ProjectItem) {
	deadline := time.Now().Add(indexTimeTimeout)
	var wg sync.WaitGroup
	for i := range items {
		wg.Go(func() {
			items[i].NewestCommitAt, items[i].noHistory = s.newestCommit(ctx, items[i].Project, deadline)
		})
	}
	wg.Wait()
}

// oldCopyAge is how much older than the index a newest commit is before responses say so.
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

// warnNoDates names the projects that OpenGrok gave no date for, and why. Without any
// history on the server, no project has one.
func (s *Service) warnNoDates(warnings *warningSet, items []ProjectItem) {
	if !s.cfg.Capabilities.FileHistory {
		return
	}
	var without, failed []string
	for _, item := range items {
		switch {
		case item.NewestCommitAt != "":
		case item.noHistory:
			without = append(without, item.Project)
		default:
			failed = append(failed, item.Project)
		}
	}
	if len(without) > 0 {
		warnings.add(warnNoCommitDate, fmt.Sprintf("The age of the copy of %s is unknown, because OpenGrok has no history for it. It can be outdated.", strings.Join(without, ", ")))
	}
	if len(failed) > 0 {
		warnings.add(warnNoCommitDate, fmt.Sprintf("The age of the copy of %s is unknown, because OpenGrok did not return its newest commit in time. Try again in a minute.", strings.Join(failed, ", ")))
	}
}

// warnOldCopy says that the results can lack newer changes, if they are all from one
// project with an old copy, or one of unknown age. NO_RESULTS says it for searches that find nothing. Both
// lookups are kept for a minute, and wait at most indexTimeTimeout together.
func (s *Service) warnOldCopy(ctx context.Context, warnings *warningSet, projects []string) {
	projects = slices.Compact(slices.Sorted(slices.Values(projects)))
	if len(projects) != 1 || projects[0] == "" || !s.cfg.Capabilities.FileHistory {
		return
	}
	item := ProjectItem{Project: projects[0]}
	var indexed string
	var wg sync.WaitGroup
	wg.Go(func() { indexed = s.indexTime(ctx) })
	wg.Go(func() {
		item.NewestCommitAt, item.noHistory = s.newestCommit(ctx, item.Project, time.Now().Add(indexTimeTimeout))
	})
	wg.Wait()
	if item.noHistory { // a lookup that failed is not worth a warning in each response
		s.warnNoDates(warnings, []ProjectItem{item})
	}
	if len(oldCopies([]ProjectItem{item}, indexed)) > 0 {
		warnings.add(warnOldProjectCopy, fmt.Sprintf("The newest commit in the copy of %s is from %s. Later changes, if any, are missing.", item.Project, item.NewestCommitAt[:len(time.DateOnly)]))
	}
}
