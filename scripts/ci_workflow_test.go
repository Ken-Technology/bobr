// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package scripts

import (
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The triggers, run-name and Go jobs of ci.yml are a public contract: branch protection requires ci, a
// CI fixer reruns the workflow with dry_run and reads go test's own output in the legs' Test step, and
// whatever ships from main reads complete runs by event and head commit.
func TestCIWorkflowGoGate(t *testing.T) {
	b, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Name        string         `yaml:"name"`
		RunName     string         `yaml:"run-name"`
		On          map[string]any `yaml:"on"`
		Concurrency struct {
			Group            string `yaml:"group"`
			CancelInProgress string `yaml:"cancel-in-progress"`
		} `yaml:"concurrency"`
		Jobs map[string]struct {
			Name  string    `yaml:"name"`
			Needs yaml.Node `yaml:"needs"`
			If    string    `yaml:"if"`
			Steps []struct {
				Name string `yaml:"name"`
				ID   string `yaml:"id"`
				If   string `yaml:"if"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	if wf.Name != "ci" {
		t.Errorf("workflow name %q, want ci", wf.Name)
	}
	normalized := strings.ReplaceAll(string(b), "''", "'")
	_, hasPR := wf.On["pull_request"]
	_, hasSchedule := wf.On["schedule"]
	_, hasDispatch := wf.On["workflow_dispatch"]
	if _, hasPush := wf.On["push"]; hasPush || !hasSchedule || !hasDispatch || !hasPR {
		t.Errorf("triggers must be pull_request, schedule and workflow_dispatch, without push: %v", wf.On)
	}
	if !strings.Contains(string(b), "cron: '35 * * * *'") {
		t.Errorf("hourly cron is missing")
	}
	if !strings.Contains(normalized, "Ignored: ci ships nothing (a CI fixer's rerun sets it)") {
		t.Errorf("dry-run input description changed")
	}
	if wf.RunName != "${{ inputs.dry_run && 'ci (dry run)' || '' }}" {
		t.Errorf("run-name %q", wf.RunName)
	}
	// A pull request's new run cancels its older one; a scheduled or dispatched run is a group of its own,
	// so it never cancels, or waits for, another run.
	pr, other, ok := strings.Cut(wf.Concurrency.Group, "||")
	if !ok || !strings.Contains(pr, "github.event_name == 'pull_request'") || !strings.Contains(other, "github.run_id") {
		t.Errorf("concurrency group %q is not per run for events other than pull_request", wf.Concurrency.Group)
	}
	if wf.Concurrency.CancelInProgress != "${{ github.event_name == 'pull_request' }}" {
		t.Errorf("concurrency cancel-in-progress %q, want pull requests only", wf.Concurrency.CancelInProgress)
	}
	for id, name := range map[string]string{
		"go-lint": "go lint",
		"go-test": "go test (${{ matrix.leg }}/${{ strategy.job-total }})",
		"ci":      "ci",
	} {
		job, ok := wf.Jobs[id]
		if !ok {
			t.Errorf("job %s is missing", id)
			continue
		}
		if job.Name != name {
			t.Errorf("job %s is named %q, want %q", id, job.Name, name)
		}
	}
	aggregate := wf.Jobs["ci"]
	var needed []string
	if aggregate.Needs.Kind == yaml.ScalarNode {
		needed = []string{aggregate.Needs.Value}
	} else if err := aggregate.Needs.Decode(&needed); err != nil {
		t.Errorf("ci needs: %v", err)
	}
	for _, need := range []string{"changes", "go-lint", "go-test"} {
		if !slices.Contains(needed, need) {
			t.Errorf("ci does not need %s: %v", need, needed)
		}
	}
	if aggregate.If != "${{ !cancelled() }}" {
		t.Errorf("ci if %q", aggregate.If)
	}
	if len(aggregate.Steps) != 1 || aggregate.Steps[0].Name != "Check needed jobs" {
		t.Errorf("ci aggregate steps %v", aggregate.Steps)
	}
	// A complete run ends at once when its commit already passed one, but a dry run never does: a CI fixer
	// reruns a red commit with dry_run, and when the commit had passed before, a skip would end that rerun
	// at once and read as green. goplan passed reads earlier runs by event alone, so a dry run still counts
	// as a complete run for later skips.
	var skip, decide bool
	for _, step := range wf.Jobs["changes"].Steps {
		switch step.Name {
		case "Skip a commit that passed a complete run":
			skip = true
			if step.If != "github.event_name != 'pull_request' && !inputs.dry_run" {
				t.Errorf("the skip step runs if %q, want it on complete runs other than a dry run", step.If)
			}
			if step.ID != "passed" || !strings.Contains(step.Run, "goplan passed") {
				t.Errorf("the skip step is not goplan passed with id passed: id %q, run %q", step.ID, step.Run)
			}
		case "Which jobs this change needs":
			decide = true
			if step.If != "steps.passed.outputs.passed != 'true'" {
				t.Errorf("the changes step runs if %q, want it unless the skip step found a passed run", step.If)
			}
		}
	}
	if !skip || !decide {
		t.Errorf("the changes job lacks the skip step (%t) or the changes step (%t)", skip, decide)
	}
	var testSteps int
	for _, step := range wf.Jobs["go-test"].Steps {
		if step.Name == "Test" {
			testSteps++
		}
	}
	if testSteps != 1 {
		t.Errorf("go-test holds %d steps named Test, want 1", testSteps)
	}
	for _, required := range []string{
		"::warning title=flaky::",
		"actions: read",
		"github.event_name == 'pull_request'",
		"go times drift",
	} {
		if !strings.Contains(normalized+readGoTest(t), required) {
			t.Errorf("CI contract lacks %q", required)
		}
	}
}

func readGoTest(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("go-test.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
