// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// putLabelsOnCall is putLabels with every example's output from the ledger call callID.
func (ce *calEnv) putLabelsOnCall(t *testing.T, callID string) {
	t.Helper()
	ctx := context.Background()
	st, project := ce.Srv.Store, ce.Srv.Project
	audit := core.Audit{Reason: "label helpful", Actor: "ana@example.com", ActorKind: "user"}
	if _, _, err := st.CreateDataset(ctx, project, core.Dataset{Name: core.LabelsDataset("helpful"), Kind: core.DatasetLabels,
		Rubric: "helpful"}, audit, false); err != nil {
		t.Fatal(err)
	}
	var examples []core.Case
	for _, id := range calDevIDs(t) {
		n := strings.TrimPrefix(id, "c")
		c := evaltest.Case("x-"+id, "[q"+n+"] question "+n)
		c.Recorded = &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: calReply(id)}}}
		c.Expected, _ = json.Marshal([]core.CaseLabel{{Labeler: "ana@example.com", Choices: map[string]string{"helpful": calPeople(id)},
			At: time.Now().UTC()}})
		c.Meta.SourceCase, c.Meta.CallID = id, callID
		examples = append(examples, c)
	}
	if _, _, err := st.PutCases(ctx, ce.Keys(), project, core.LabelsDataset("helpful"), examples, audit, false); err != nil {
		t.Fatal(err)
	}
}

// TestCalibrateSameFamily: the calibration's bias same_family is true when the judge's model is of the family of
// the call the labelled outputs came from, and false when it is of another.
func TestCalibrateSameFamily(t *testing.T) {
	for _, c := range []struct {
		judgeFamily string
		want        bool
	}{{"acme", true}, {"other", false}} {
		t.Run("judge family "+c.judgeFamily, func(t *testing.T) {
			ce := newCalEnv(t, 10)
			route := func(m string) []core.Tier {
				return []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: m}}}}
			}
			ce.Put(t, core.KindModel, "small-1", core.ModelSpec{Family: "acme", Types: []core.OperationType{core.TypeChat},
				Price: core.Price{Input: 1, Output: 2}, Route: route("small-1")})
			ce.Put(t, core.KindModel, "judge-1", core.ModelSpec{Family: c.judgeFamily, Types: []core.OperationType{core.TypeChat},
				Capabilities: core.Capabilities{JSONSchema: true}, Price: core.Price{Input: 3, Output: 6}, Route: route("judge-1")})
			call := ce.Calls(t, 1, "support.reply")[0]
			ce.Srv.Settle(t)
			ce.putLabelsOnCall(t, call)
			got := ce.calibrated(t).Calibration.Metrics.Bias.SameFamily
			if got == nil || *got != c.want {
				t.Fatalf("same_family %v, want %v", got, c.want)
			}
		})
	}
}

// TestCurrentStatus: currentStatus answers the judge's version, its latest calibration and the status that
// calibration reads as now: gate as calibrated, uncalibrated once the judge's model changes; a missing judge is
// not found.
func TestCurrentStatus(t *testing.T) {
	ctx := context.Background()
	ce := newCalEnv(t, 10)
	svc := ce.Srv.Parts.Evals.(*eval.Service)
	project := ce.Srv.Project
	if _, cal, status, _, err := eval.CurrentStatusForTest(ctx, svc, project, "helpful"); err != nil || cal != nil || status != core.JudgeUncalibrated {
		t.Fatalf("before a calibration: %v %s %v, want none and uncalibrated", cal, status, err)
	}
	ce.putLabels(t)
	made := ce.calibrated(t)
	version, cal, status, reason, err := eval.CurrentStatusForTest(ctx, svc, project, "helpful")
	if err != nil || version != made.Version || cal == nil || cal.ID != made.Calibration.ID || status != core.JudgeGate || reason != "" {
		t.Fatalf("after: version %d, calibration %+v, %s %q, %v; want version %d, the new calibration and gate",
			version, cal, status, reason, err, made.Version)
	}
	ce.Model(t, "judge-1", 4, 8, core.Capabilities{JSONSchema: true})
	if _, cal, status, _, err := eval.CurrentStatusForTest(ctx, svc, project, "helpful"); err != nil || cal == nil ||
		cal.ID != made.Calibration.ID || status != core.JudgeUncalibrated {
		t.Fatalf("after a model change: %+v %s %v, want the same calibration, uncalibrated", cal, status, err)
	}
	if _, _, _, _, err := eval.CurrentStatusForTest(ctx, svc, project, "nobody"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a missing judge: %v, want not found", err)
	}
}
