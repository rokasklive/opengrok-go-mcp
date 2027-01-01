// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestIndexTimeInProjectsAndCapabilities(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := &fakeBackend{indexTime: time.Date(2026, 1, 1, 12, 0, 0, 0, time.FixedZone("", 3600))}
		service := NewService(testConfig(), backend)
		check := func(want string, wantCalls int) {
			t.Helper()
			projects, err := service.ListProjects(context.Background(), ListProjectsInput{})
			if err != nil {
				t.Fatal(err)
			}
			resource, err := service.capabilitiesResource(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "opengrok://capabilities"}})
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(projects)
			for name, text := range map[string]string{"projects": string(data), "capabilities": resource.Contents[0].Text} {
				if strings.Contains(text, "index_updated_at") != (want != "") || !strings.Contains(text, want) {
					t.Errorf("%s = %s, want index_updated_at %q", name, text, want)
				}
			}
			synctest.Wait() // for a request in the background
			if backend.indexTimeCalls != wantCalls {
				t.Errorf("requests = %d, want %d", backend.indexTimeCalls, wantCalls)
			}
		}

		check("2026-01-01T11:00:00Z", 1)
		if _, err := service.SearchCode(context.Background(), SearchCodeInput{Query: "x"}); err != nil {
			t.Fatal(err)
		}
		check("2026-01-01T11:00:00Z", 1)

		time.Sleep(indexTimeTTL)
		backend.indexTimeErr = errors.New("down")
		check("2026-01-01T11:00:00Z", 2)
		check("2026-01-01T11:00:00Z", 2) // the last answer stays after a failure

		time.Sleep(indexTimeTTL)
		backend.indexTimeErr, backend.indexTime = nil, time.Unix(0, 0)
		service.indexTime(context.Background())
		synctest.Wait()
		check("", 3)
	})
}

// slowIndexTime answers after a second, and stops early if it is canceled.
type slowIndexTime struct{ *fakeBackend }

func (b slowIndexTime) IndexTime(ctx context.Context) (time.Time, error) {
	b.indexTimeCalls++
	select {
	case <-ctx.Done():
		return time.Time{}, ctx.Err()
	case <-time.After(time.Second):
		return b.indexTime, nil
	}
}

func TestIndexTimeSurvivesACanceledCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := &fakeBackend{indexTime: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
		service := NewService(testConfig(), slowIndexTime{backend})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second/2)
		defer cancel()
		service.indexTime(ctx)
		if ctx.Err() == nil {
			t.Fatal("the caller did not give up during the request")
		}
		// Whoever waited for the first request uses its answer.
		if got := service.indexTime(context.Background()); got != "2026-01-01T12:00:00Z" || backend.indexTimeCalls != 1 {
			t.Errorf("got %q after %d requests, want the answer of the first request", got, backend.indexTimeCalls)
		}
	})
}

// A slow OpenGrok delays only the first call.
func TestIndexTimeIsRefreshedInTheBackground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := &fakeBackend{indexTime: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
		service := NewService(testConfig(), slowIndexTime{backend})
		took := func(want string) time.Duration {
			t.Helper()
			start := time.Now()
			if got := service.indexTime(context.Background()); got != want {
				t.Errorf("index time = %s, want %s", got, want)
			}
			return time.Since(start)
		}
		if got := took("2026-01-01T12:00:00Z"); got != time.Second {
			t.Errorf("first call took %v, want that of the request", got)
		}
		backend.indexTime = backend.indexTime.Add(time.Hour)
		time.Sleep(indexTimeTTL)
		for range 2 { // they share the request
			if got := took("2026-01-01T12:00:00Z"); got != 0 {
				t.Errorf("later call waited %v", got)
			}
		}
		time.Sleep(2 * time.Second)
		if took("2026-01-01T13:00:00Z"); backend.indexTimeCalls != 2 {
			t.Errorf("requests = %d, want 2", backend.indexTimeCalls)
		}
	})
}
