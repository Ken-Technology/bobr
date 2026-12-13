// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// A complete run is a run of the workflow whose event is one of these.
var completeEvents = map[string]bool{"schedule": true, "workflow_dispatch": true}

func runPassed(args []string, w io.Writer) error {
	fs := flag.NewFlagSet("passed", flag.ContinueOnError)
	workflow := fs.String("workflow", "ci.yml", "the workflow file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	self, _ := strconv.ParseInt(os.Getenv("GITHUB_RUN_ID"), 10, 64)
	run, err := passedRun(http.DefaultClient, os.Getenv("GITHUB_API_URL"), os.Getenv("GITHUB_REPOSITORY"),
		os.Getenv("GITHUB_TOKEN"), *workflow, os.Getenv("GITHUB_SHA"), self)
	// The notes go to stderr, which the runner reads for workflow commands too: stdout is for $GITHUB_OUTPUT.
	switch {
	case err != nil:
		// Running every job again is safe; skipping on a wrong answer is not.
		fmt.Fprintf(os.Stderr, "::warning::Could not tell whether this commit already passed a complete run, so every job runs: %v\n", err)
	case run != 0:
		fmt.Fprintf(os.Stderr, "::notice::Run %d already passed every job on this commit, so this run skips them.\n", run)
	}
	passed := err == nil && run != 0
	_, err = fmt.Fprintf(w, "passed=%t\n", passed)
	return err
}

// passedRun returns the id of a complete run of the workflow, other than self, that passed on the commit,
// or 0. A run that skipped its jobs, because the commit had already passed, concludes success too: a run
// counts only when its go test jobs ran and passed. A rerun never counts: a run whose run_attempt is not
// 1 concludes from its last attempt, so a red run made green by rerunning its failed jobs would vouch for
// a flaky commit.
func passedRun(c *http.Client, api, repo, token, workflow, sha string, self int64) (int64, error) {
	if api == "" || repo == "" || sha == "" {
		return 0, fmt.Errorf("GITHUB_API_URL, GITHUB_REPOSITORY and GITHUB_SHA must be set")
	}
	var runs struct {
		Runs []struct {
			ID         int64  `json:"id"`
			Event      string `json:"event"`
			RunAttempt int    `json:"run_attempt"`
			JobsURL    string `json:"jobs_url"`
		} `json:"workflow_runs"`
	}
	q := url.Values{"head_sha": {sha}, "status": {"success"}, "per_page": {"100"}}
	u := fmt.Sprintf("%s/repos/%s/actions/workflows/%s/runs?%s", api, repo, url.PathEscape(workflow), q.Encode())
	if err := getJSON(c, u, token, &runs); err != nil {
		return 0, err
	}
	for _, r := range runs.Runs {
		if r.ID == self || !completeEvents[r.Event] || r.RunAttempt != 1 {
			continue
		}
		var jobs struct {
			Jobs []struct {
				Name       string `json:"name"`
				Conclusion string `json:"conclusion"`
			} `json:"jobs"`
		}
		if err := getJSON(c, r.JobsURL+"?filter=latest&per_page=100", token, &jobs); err != nil {
			return 0, err
		}
		for _, j := range jobs.Jobs {
			if strings.HasPrefix(j.Name, "go test (") && j.Conclusion == "success" {
				return r.ID, nil
			}
		}
	}
	return 0, nil
}

func getJSON(c *http.Client, u, token string, v any) error {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	c2 := *c
	c2.Timeout = 30 * time.Second
	resp, err := c2.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("GET %s: %s: %s", u, resp.Status, b)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}
