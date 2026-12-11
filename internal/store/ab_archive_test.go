// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func abArchiveAt(day int) time.Time { return time.Date(2025, 3, day, 9, 0, 0, 0, time.UTC) }

func abArchiveExperiment(name, externalID, title string) core.ABArchiveExperiment {
	return core.ABArchiveExperiment{Name: name, Title: title, Status: "concluded", OriginAt: abArchiveAt(1), ExternalID: externalID,
		Arms: []core.ABArchiveArm{{Name: "control", Control: true}, {Name: "short"}}, Line: 1}
}

// An import upserts experiments by external_id, inserts readouts and assignments once, writes 1,000 rows per
// transaction, keeps the children of a renamed experiment, and a dry run writes nothing.
func TestImportABArchive(t *testing.T) {
	ctx := context.Background()
	st := outcomeStore(t, "p1", "p2")
	in := core.ABArchiveImport{
		Experiments: []core.ABArchiveExperiment{abArchiveExperiment("subject/short", "exp-1", "Short subjects")},
		Readouts: []core.ABArchiveReadout{{Experiment: "subject/short", At: abArchiveAt(2),
			Payload: json.RawMessage(`{"reply_rate":0.04}`), ExternalID: "ro-1"}},
	}
	for i := range 2500 {
		in.Assignments = append(in.Assignments, core.ABArchiveAssignment{Experiment: "subject/short", UnitKey: fmt.Sprintf("u%04d", i),
			Arm: []string{"control", "short"}[i%2], At: abArchiveAt(2), ExternalID: fmt.Sprintf("as-%d", i)})
	}
	want := func(got core.ABArchiveResult, err error, exp core.ABArchiveExperimentCounts, readouts, assignments core.ABArchiveRowCounts) {
		t.Helper()
		if err != nil || got.Experiments != exp || got.Readouts != readouts || got.Assignments != assignments {
			t.Fatalf("got %+v, %v; want experiments %+v, readouts %+v, assignments %+v", got, err, exp, readouts, assignments)
		}
	}
	fresh := core.ABArchiveExperimentCounts{Inserted: 1}

	got, err := st.ImportABArchive(ctx, "p1", "importer", in, true)
	want(got, err, fresh, core.ABArchiveRowCounts{Inserted: 1}, core.ABArchiveRowCounts{Inserted: 2500})
	if names, err := st.ArchivedExperimentNames(ctx, "p1", []string{"subject/short"}); err != nil || len(names) != 0 {
		t.Fatalf("after a dry run the archive holds %v (%v)", names, err)
	}

	got, err = st.ImportABArchive(ctx, "p1", "importer", in, false)
	want(got, err, fresh, core.ABArchiveRowCounts{Inserted: 1}, core.ABArchiveRowCounts{Inserted: 2500})
	got, err = st.ImportABArchive(ctx, "p1", "importer", in, false)
	want(got, err, core.ABArchiveExperimentCounts{Unchanged: 1}, core.ABArchiveRowCounts{Skipped: 1}, core.ABArchiveRowCounts{Skipped: 2500})

	in.Experiments[0].Name, in.Experiments[0].Title = "subject/shorter", "Shorter subjects"
	got, err = st.ImportABArchive(ctx, "p1", "importer", core.ABArchiveImport{Experiments: in.Experiments}, false)
	want(got, err, core.ABArchiveExperimentCounts{Updated: 1}, core.ABArchiveRowCounts{}, core.ABArchiveRowCounts{})
	if len(got.Renamed) != 1 || got.Renamed["subject/short"] != "subject/shorter" {
		t.Fatalf("the rename answers renamed %v, want subject/short to subject/shorter", got.Renamed)
	}
	var readouts, assignments int
	if err := st.Pool().QueryRow(ctx, `SELECT
		(SELECT count(*) FROM ab_archive_readouts WHERE project = 'p1' AND experiment = 'subject/shorter'),
		(SELECT count(*) FROM ab_archive_assignments WHERE project = 'p1' AND experiment = 'subject/shorter')`).
		Scan(&readouts, &assignments); err != nil || readouts != 1 || assignments != 2500 {
		t.Fatalf("after the rename: %d readouts, %d assignments (%v); want 1 and 2500", readouts, assignments, err)
	}

	clash := abArchiveExperiment("subject/shorter", "exp-2", "Another")
	clash.Line = 7
	_, err = st.ImportABArchive(ctx, "p1", "importer", core.ABArchiveImport{Experiments: []core.ABArchiveExperiment{clash}}, false)
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), `line 7: experiment subject/shorter is archived with external_id "exp-1"`) {
		t.Fatalf("a name held under another external_id: %v", err)
	}
	if names, err := st.ArchivedExperimentNames(ctx, "p2", []string{"subject/shorter"}); err != nil || len(names) != 0 {
		t.Fatalf("project p2 sees %v (%v)", names, err)
	}

	// A readout naming an experiment by the name an experiment line of the same import renames it from is refused
	// before anything is written, on a dry run too.
	rename := abArchiveExperiment("subject/shortest", "exp-1", "Shorter subjects")
	rename.Line = 3
	stale := core.ABArchiveImport{Experiments: []core.ABArchiveExperiment{rename}, Readouts: []core.ABArchiveReadout{
		{Experiment: "subject/shorter", At: abArchiveAt(3), Payload: json.RawMessage(`{}`), ExternalID: "ro-2"}}}
	for _, dryRun := range []bool{true, false} {
		_, err = st.ImportABArchive(ctx, "p1", "importer", stale, dryRun)
		if !errors.Is(err, core.ErrInvalid) ||
			!strings.HasPrefix(err.Error(), "line 3: this line renames experiment subject/shorter to subject/shortest") {
			t.Fatalf("a readout naming a renamed experiment's old name (dry run %v): %v", dryRun, err)
		}
	}
	if names, err := st.ArchivedExperimentNames(ctx, "p1", []string{"subject/shorter"}); err != nil || len(names) != 1 {
		t.Fatalf("after the refused rename the archive holds %v (%v), want subject/shorter", names, err)
	}
}
