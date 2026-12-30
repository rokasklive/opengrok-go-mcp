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
		check("", 2)

		time.Sleep(indexTimeTTL)
		backend.indexTimeErr, backend.indexTime = nil, time.Unix(0, 0)
		check("", 3)
	})
}
