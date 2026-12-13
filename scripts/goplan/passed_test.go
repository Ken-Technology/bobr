// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeRuns serves the runs of ci.yml that succeeded on commit abc, and each run's jobs. A run is on its
// first attempt unless it names its run_attempt, and a rerun's jobs are never read.
func fakeRuns(t *testing.T, runs []map[string]any, jobs map[int64][]map[string]string) *httptest.Server {
	t.Helper()
	reruns := map[int64]bool{}
	for _, run := range runs {
		if a, ok := run["run_attempt"]; ok && a != 1 {
			reruns[int64(run["id"].(int))] = true
		}
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/o/r/actions/workflows/ci.yml/runs":
			q := r.URL.Query()
			if q.Get("head_sha") != "abc" || q.Get("status") != "success" {
				t.Errorf("runs asked with %v", q)
			}
			var out []map[string]any
			for _, run := range runs {
				run["jobs_url"] = fmt.Sprintf("%s/repos/o/r/actions/runs/%d/jobs", srv.URL, run["id"])
				if _, ok := run["run_attempt"]; !ok {
					run["run_attempt"] = 1
				}
				out = append(out, run)
			}
			json.NewEncoder(w).Encode(map[string]any{"workflow_runs": out})
		default:
			var id int64
			if _, err := fmt.Sscanf(r.URL.Path, "/repos/o/r/actions/runs/%d/jobs", &id); err != nil {
				http.NotFound(w, r)
				return
			}
			if reruns[id] {
				t.Errorf("read the jobs of run %d, a rerun", id)
			}
			json.NewEncoder(w).Encode(map[string]any{"jobs": jobs[id]})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPassedRun(t *testing.T) {
	ran := []map[string]string{{"name": "changes", "conclusion": "success"},
		{"name": "go test (1/4)", "conclusion": "success"}, {"name": "ci", "conclusion": "success"}}
	skipped := []map[string]string{{"name": "changes", "conclusion": "success"},
		{"name": "go test (${{ matrix.leg }}/${{ strategy.job-total }})", "conclusion": "skipped"},
		{"name": "ci", "conclusion": "success"}}
	for _, tc := range []struct {
		name string
		runs []map[string]any
		jobs map[int64][]map[string]string
		want int64
	}{
		{"no run", nil, nil, 0},
		{"a scheduled run passed", []map[string]any{{"id": 7, "event": "schedule"}}, map[int64][]map[string]string{7: ran}, 7},
		{"a dispatched run passed", []map[string]any{{"id": 8, "event": "workflow_dispatch"}}, map[int64][]map[string]string{8: ran}, 8},
		// A dry run never skips itself, and counts as a complete run for the runs after it.
		{"a dry run passed", []map[string]any{{"id": 8, "event": "workflow_dispatch", "display_title": "ci (dry run)"}},
			map[int64][]map[string]string{8: ran}, 8},
		{"a run that skipped", []map[string]any{{"id": 7, "event": "schedule"}}, map[int64][]map[string]string{7: skipped}, 0},
		{"a pull request's run", []map[string]any{{"id": 7, "event": "pull_request"}}, map[int64][]map[string]string{7: ran}, 0},
		{"this run", []map[string]any{{"id": 99, "event": "schedule"}}, map[int64][]map[string]string{99: ran}, 0},
		// A red run whose failed jobs were rerun to green concludes success from its last attempt.
		{"a rerun run never vouches", []map[string]any{{"id": 7, "event": "schedule", "run_attempt": 2}},
			map[int64][]map[string]string{7: ran}, 0},
		{"a rerun, then a first attempt that ran", []map[string]any{{"id": 7, "event": "workflow_dispatch", "run_attempt": 3},
			{"id": 5, "event": "schedule"}}, map[int64][]map[string]string{7: ran, 5: ran}, 5},
		{"a skipped run, then one that ran", []map[string]any{{"id": 7, "event": "schedule"}, {"id": 5, "event": "workflow_dispatch"}},
			map[int64][]map[string]string{7: skipped, 5: ran}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeRuns(t, tc.runs, tc.jobs)
			got, err := passedRun(srv.Client(), srv.URL, "o/r", "tok", "ci.yml", "abc", 99)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("run %d, want %d", got, tc.want)
			}
		})
	}
	srv := fakeRuns(t, nil, nil)
	if _, err := passedRun(srv.Client(), srv.URL, "o/r", "wrong", "ci.yml", "abc", 99); err == nil {
		t.Error("a refused request gave no error")
	}
}
