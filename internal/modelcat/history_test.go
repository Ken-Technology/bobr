// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// historyRun writes data as the demo source's file, moves the clock a minute and runs the source.
func historyRun(t *testing.T, e *dbEnv, data []byte, opts RunOptions) core.CatalogRun {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(time.Minute)
	rr, err := e.s.Run(context.Background(), "demo", "", opts)
	if err != nil {
		t.Fatal(err)
	}
	return rr.Run
}

// historyLine is a change as "<subject> <field> <before> <after>", the values compact; a created row's after is
// left out, as it holds the whole row.
func historyLine(t *testing.T, c core.CatalogChange) string {
	t.Helper()
	compact := func(raw json.RawMessage) string {
		var buf bytes.Buffer
		if err := json.Compact(&buf, raw); err != nil {
			t.Fatalf("%v: %s", err, raw)
		}
		return buf.String()
	}
	if c.Field == "*" {
		return fmt.Sprintf("%s * %s", c.Subject, compact(c.Before))
	}
	return fmt.Sprintf("%s %s %s %s", c.Subject, c.Field, compact(c.Before), compact(c.After))
}

// historyLines is changes as lines.
func historyLines(t *testing.T, changes []core.CatalogChange) []string {
	t.Helper()
	lines := make([]string, 0, len(changes))
	for _, c := range changes {
		lines = append(lines, historyLine(t, c))
	}
	return lines
}

// historyOf is the stored history of one run, newest first, as lines.
func historyOf(t *testing.T, e *dbEnv, runID int64) []string {
	t.Helper()
	changes, err := e.st.History(context.Background(), core.HistoryQuery{RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.RunID != runID {
			t.Fatalf("History(RunID %d) has a row of run %d", runID, c.RunID)
		}
	}
	return historyLines(t, changes)
}

// historyRuns runs demo-v1 to demo-v4 one after another, and answers the four runs.
func historyRuns(t *testing.T, e *dbEnv) [4]core.CatalogRun {
	t.Helper()
	var runs [4]core.CatalogRun
	for i := range runs {
		runs[i] = historyRun(t, e, demoFile(t, fmt.Sprintf("demo-v%d.yaml", i+1)), RunOptions{})
		if runs[i].Status != "ok" {
			t.Fatalf("demo-v%d: run %+v, want ok", i+1, runs[i])
		}
	}
	return runs
}

func TestHistoryRecordsRuns(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	runs := historyRuns(t, e)

	// Newest first: the runner stores a run's changes sorted by subject, then field.
	want := [4][]string{
		{"offer:demo-b/swift-2 * null", "offer:demo-b/swift-1 * null", "offer:demo-a/swift-2 * null", "offer:demo-a/swift-1 * null",
			"model:acme/swift-2 * null", "model:acme/swift-1 * null"},
		{"offer:demo-b/swift-3 * null", "offer:demo-a/swift-3 * null", "model:acme/swift-3 * null"},
		{"offer:demo-b/swift-4 * null", "offer:demo-a/swift-4 * null", "model:acme/swift-4 * null"},
		// The runs share one day and demo-v4 keeps v3's source_url, so price.as_of and price.source_url do not
		// change: the price cut is the only row.
		{"offer:demo-a/swift-3 price.input 3 2.4"},
	}
	for i, run := range runs {
		if got := historyOf(t, e, run.ID); !slices.Equal(got, want[i]) {
			t.Errorf("demo-v%d run %d: history\n%q\nwant\n%q", i+1, run.ID, got, want[i])
		}
	}

	// A created row's after is the row the run wrote.
	changes, err := e.st.History(context.Background(), core.HistoryQuery{RunID: runs[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	var model core.CatalogModel
	if err := json.Unmarshal(changes[2].After, &model); err != nil || model.ID != "acme/swift-3" || model.Family != "acme/swift" ||
		model.ReleaseDate != "2026-11-20" || model.FirstSeenRun != runs[1].ID {
		t.Errorf("model:acme/swift-3 after %s (%v), want the created row", changes[2].After, err)
	}
	var offer core.Offer
	if err := json.Unmarshal(changes[1].After, &offer); err != nil || offer.Provider != "demo-a" || offer.ProviderModel != "swift-3" ||
		offer.ModelID != "acme/swift-3" || offer.Price.Input != 3 || offer.Price.Output != 12 {
		t.Errorf("offer:demo-a/swift-3 after %s (%v), want the created row", changes[1].After, err)
	}
}

func TestHistoryQuietAndDryRun(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	v2 := demoFile(t, "demo-v2.yaml")
	if run := historyRun(t, e, v2, RunOptions{}); run.Status != "ok" || len(historyOf(t, e, run.ID)) != 9 {
		t.Fatalf("demo-v2 on an empty catalog: run %+v, history %q, want ok with 9 rows", run, historyOf(t, e, run.ID))
	}
	before := e.count(t, "catalog_history", "")

	// The same bytes again: the source answers not modified.
	if run := historyRun(t, e, v2, RunOptions{}); run.Status != "not_modified" || len(historyOf(t, e, run.ID)) != 0 {
		t.Errorf("demo-v2 again: run %+v, history %q, want not_modified with none", run, historyOf(t, e, run.ID))
	}
	// The same facts in other bytes: the runner diffs and writes, and nothing changed.
	again := append(slices.Clone(v2), []byte("# the same facts again\n")...)
	if run := historyRun(t, e, again, RunOptions{}); run.Status != "ok" || len(historyOf(t, e, run.ID)) != 0 {
		t.Errorf("demo-v2 with a new comment: run %+v, history %q, want ok with none", run, historyOf(t, e, run.ID))
	}
	// A dry run sees the changes and records none.
	run := historyRun(t, e, demoFile(t, "demo-v4.yaml"), RunOptions{DryRun: true})
	if run.Status != "dry_run" || run.Counts["models_created"] != 1 || len(historyOf(t, e, run.ID)) != 0 {
		t.Errorf("dry run of demo-v4: run %+v, history %q, want dry_run with none", run, historyOf(t, e, run.ID))
	}
	if after := e.count(t, "catalog_history", ""); after != before {
		t.Errorf("%d history rows after the quiet and dry runs, want the %d of the first run", after, before)
	}
}

// historyFailingStore is the store with a history write that always fails.
type historyFailingStore struct {
	core.Store
}

func (historyFailingStore) AddHistory(context.Context, int64, []core.CatalogChange) error {
	return errors.New("the history table is not writable")
}

// A history write that fails is logged at warning, and the run still ends ok with its batch written.
func TestHistoryWriteFailureKeepsRun(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	var logs bytes.Buffer
	e.s.store = historyFailingStore{Store: e.st}
	e.s.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	run := historyRun(t, e, demoFile(t, "demo-v1.yaml"), RunOptions{})
	if run.Status != "ok" || run.Error != "" {
		t.Fatalf("run %+v, want ok", run)
	}
	if n := e.count(t, "catalog_models", ""); n != 2 {
		t.Errorf("%d models written, want 2", n)
	}
	if n := e.count(t, "catalog_history", ""); n != 0 {
		t.Errorf("%d history rows, want none", n)
	}
	if out := logs.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "catalog history not recorded") ||
		!strings.Contains(out, "the history table is not writable") {
		t.Errorf("log %q, want one warning naming the failure", out)
	}
}

// The batch is written before the history: a caller that has gone by then does not lose the run's history.
func TestHistoryCallerGone(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	run, err := e.st.StartRun(context.Background(), "demo", "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	diff := core.CatalogDiff{Changes: []core.CatalogChange{{Subject: "offer:demo-a/swift-3", Field: "price.input",
		Before: json.RawMessage("3"), After: json.RawMessage("2.4")}}}
	if err := e.s.recordHistory(gone, run, diff); err != nil {
		t.Fatalf("history with the caller gone: %v", err)
	}
	if got, want := historyOf(t, e, run.ID), []string{"offer:demo-a/swift-3 price.input 3 2.4"}; !slices.Equal(got, want) {
		t.Errorf("history with the caller gone: %q, want %q", got, want)
	}
}

// Diff's limit defaults to 50, and a run's detail shows its last 5,000 changes.
func TestDiffLimits(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	run, err := e.st.StartRun(ctx, "demo", "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	const n = diffRunLimit + 1
	changes := make([]core.CatalogChange, n)
	for i := range changes {
		changes[i] = core.CatalogChange{Subject: fmt.Sprintf("offer:demo-a/m-%04d", i), Field: "*", After: json.RawMessage("{}")}
	}
	if err := e.st.AddHistory(ctx, run.ID, changes); err != nil {
		t.Fatal(err)
	}
	newest := changes[n-1].Subject

	for _, c := range []struct{ limit, want int }{{0, 50}, {500, 500}} {
		diff, err := e.s.Diff(ctx, "0", c.limit)
		if err != nil || len(diff.Changes) != c.want || diff.Changes[0].Subject != newest {
			t.Errorf("Diff limit %d: %d changes %v, want the newest %d", c.limit, len(diff.Changes), err, c.want)
		}
	}
	detail, err := e.s.GetRunDetail(ctx, "demo", run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := detail.Diff.Changes; len(got) != diffRunLimit || got[0].Subject != newest || got[len(got)-1].Subject != changes[1].Subject {
		t.Errorf("a run of %d changes shows %d, want its last %d", n, len(got), diffRunLimit)
	}
}

func TestDiffSince(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	runs := historyRuns(t, e)
	ctx := context.Background()
	v4 := "offer:demo-a/swift-3 price.input 3 2.4"
	v3 := []string{"offer:demo-b/swift-4 * null", "offer:demo-a/swift-4 * null", "model:acme/swift-4 * null"}

	diff, err := e.s.Diff(ctx, strconv.FormatInt(runs[2].ID, 10), 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := historyLines(t, diff.Changes); !slices.Equal(got, []string{v4}) || diff.Changes[0].RunID != runs[3].ID {
		t.Errorf("since the v3 run: %q, want only the v4 run's %q", got, v4)
	}
	if diff.Missing != nil || diff.Conflicts != nil {
		t.Errorf("since the v3 run: missing %q, conflicts %+v, want none", diff.Missing, diff.Conflicts)
	}

	since := runs[1].StartedAt.Add(time.Second).Format(time.RFC3339)
	diff, err = e.s.Diff(ctx, since, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := historyLines(t, diff.Changes), append([]string{v4}, v3...); !slices.Equal(got, want) {
		t.Errorf("since %s: %q, want the v4 and v3 rows %q", since, got, want)
	}

	diff, err = e.s.Diff(ctx, since, 1)
	if err != nil || len(diff.Changes) != 1 || historyLine(t, diff.Changes[0]) != v4 {
		t.Errorf("limit 1: %+v %v, want the newest row", diff.Changes, err)
	}

	diff, err = e.s.Diff(ctx, strconv.FormatInt(runs[3].ID, 10), 0)
	if err != nil || diff.Changes == nil || len(diff.Changes) != 0 {
		t.Errorf("since the last run: %#v %v, want an empty list", diff.Changes, err)
	}
	if b, _ := json.Marshal(diff); string(b) != `{"changes":[]}` {
		t.Errorf("an empty diff marshals to %s", b)
	}

	for _, c := range []struct {
		since string
		limit int
		want  string
	}{
		{"yesterday", 0, "since must be a run id or an RFC 3339 time"},
		{"2026-11-20", 0, "since must be a run id or an RFC 3339 time"},
		{"-1", 0, "since must be a run id or an RFC 3339 time"},
		{"99999999999999999999", 0, "since must be a run id or an RFC 3339 time"},
		{"", 0, "since is required: a run id or an RFC 3339 time"},
		{"1", 501, "limit must be a whole number from 1 to 500"},
		{"1", -1, "limit must be a whole number from 1 to 500"},
	} {
		if _, err := e.s.Diff(ctx, c.since, c.limit); !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("Diff(%q, %d): %v, want ErrInvalid %q", c.since, c.limit, err, c.want)
		}
	}
}

func TestRunDetailOtherProject(t *testing.T) {
	withSteps(t)
	e := newDBEnv(t, config.Config{})
	createProject(t, e.st, "other")
	ctx := context.Background()

	rr, err := e.s.Run(ctx, "vendors", "other", RunOptions{})
	if err != nil || rr.Run.Project != "other" {
		t.Fatalf("vendors run for other: %+v %v", rr.Run, err)
	}
	want := fmt.Sprintf("catalog run %d does not exist", rr.Run.ID)
	if _, err := e.s.GetRunDetail(ctx, "demo", rr.Run.ID); !errors.Is(err, core.ErrNotFound) || err.Error() != want {
		t.Errorf("other's run read by demo: %v, want ErrNotFound %q", err, want)
	}
	detail, err := e.s.GetRunDetail(ctx, "other", rr.Run.ID)
	if err != nil || detail.Run.ID != rr.Run.ID || detail.Diff.Changes == nil || len(detail.Diff.Changes) != 0 {
		t.Fatalf("other's run read by other: %+v %v, want the run and no changes", detail, err)
	}
	b, err := json.Marshal(detail)
	if err != nil || !strings.Contains(string(b), `"diff":{"changes":[]}`) || !strings.Contains(string(b), `"run":{"id":`) {
		t.Errorf("a run detail with no changes marshals to %s", b)
	}

	server := historyRun(t, e, demoFile(t, "demo-v1.yaml"), RunOptions{})
	for _, project := range []string{"demo", "other"} {
		detail, err := e.s.GetRunDetail(ctx, project, server.ID)
		if err != nil || detail.Run.ID != server.ID || detail.Run.Project != "" || len(detail.Diff.Changes) != 6 {
			t.Errorf("server run read by %s: %+v %v, want the run and its 6 changes", project, detail.Run, err)
		}
	}

	missing := server.ID + 100
	want = fmt.Sprintf("catalog run %d does not exist", missing)
	if _, err := e.s.GetRunDetail(ctx, "demo", missing); !errors.Is(err, core.ErrNotFound) || err.Error() != want {
		t.Errorf("a run that does not exist: %v, want ErrNotFound %q", err, want)
	}
}
