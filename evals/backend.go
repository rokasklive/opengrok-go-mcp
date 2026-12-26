// SPDX-License-Identifier: Apache-2.0

package evals

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
)

type route struct {
	Path    string            `json:"path"`
	Match   map[string]string `json:"match"`
	Default bool              `json:"default"`
	Fixture string            `json:"fixture"`
}

type manifest struct {
	Routes []route `json:"routes"`
}

type BackendOptions struct {
	GateReferenceProbe bool
}

// startBackend serves fixtures from testdata according to manifest.json.
func startBackend(_ context.Context, testdataDir string) (env []string, stop func(), err error) {
	return startBackendWithOptions(context.Background(), testdataDir, BackendOptions{})
}

func startBackendWithOptions(_ context.Context, testdataDir string, opts BackendOptions) (env []string, stop func(), err error) {
	raw, err := os.ReadFile(filepath.Join(testdataDir, "manifest.json"))
	if err != nil {
		return nil, nil, err
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, err
	}

	sample, err := os.OpenRoot(filepath.Join(testdataDir, "sample"))
	if err != nil {
		return nil, nil, err
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if opts.GateReferenceProbe && r.URL.Path == "/api/v1/search" && r.URL.Query().Get("symbol") == "test" {
			http.Error(w, "reference probe disabled for eval", http.StatusForbidden)
			return
		}
		q := r.URL.Query()
		if file, ok := strings.CutPrefix(r.URL.Path, "/source/raw/"); ok {
			serveSampleFile(w, sample, file)
			return
		}
		if r.URL.Path == "/api/v1/file/content" {
			serveSampleFile(w, sample, q.Get("path"))
			return
		}

		var fallback string
		for _, rt := range m.Routes {
			if rt.Path != r.URL.Path {
				continue
			}
			if rt.Default {
				if fallback == "" {
					fallback = rt.Fixture
				}
				continue
			}
			if routeMatches(q, rt.Match) {
				serveFixture(w, filepath.Join(testdataDir, rt.Fixture))
				return
			}
		}
		if fallback != "" {
			serveFixture(w, filepath.Join(testdataDir, fallback))
			return
		}
		http.Error(w, "no route", http.StatusNotFound)
	}))

	env = []string{
		"OPENGROK_MCP_BASE_URL=" + srv.URL + "/api/v1",
		"OPENGROK_MCP_WEB_BASE_URL=" + srv.URL + "/source",
		"OPENGROK_MCP_DEFAULT_PROJECT=platform",
		"OPENGROK_MCP_PROBE_FILE=platform/src/Engine.java",
		"OPENGROK_MCP_PROJECTS=platform,infra",
		"OPENGROK_MCP_CURSOR_SECRET=eval-harness-secret",
	}
	stop = func() {
		srv.Close()
		_ = sample.Close()
	}
	return env, stop, nil
}

func routeMatches(q map[string][]string, want map[string]string) bool {
	for k, v := range want {
		got, ok := q[k]
		if !ok || len(got) == 0 || got[0] != v {
			return false
		}
	}
	return true
}

func serveFixture(w http.ResponseWriter, fixture string) {
	body, err := os.ReadFile(fixture)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// serveSampleFile answers like OpenGrok, which sends the source as plain text.
func serveSampleFile(w http.ResponseWriter, sample *os.Root, name string) {
	body, err := sample.ReadFile(name)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write(body)
}
