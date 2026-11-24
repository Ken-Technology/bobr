// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"
)

func TestExperimentSpecDefaults(t *testing.T) {
	got := ExperimentSpec{Operation: "op1", Primary: MetricRef{Metric: "cost_per_call"}}.WithDefaults()
	if got.Control != "default" || got.Unit != UnitUnit || got.Alpha != 0.05 || got.Mode != ExperimentModeSequential ||
		got.AutoStop == nil || !*got.AutoStop || got.OutcomeWindowSeconds != 604800 || got.State != ExperimentDraft ||
		got.MDE != 0 || got.PlannedUnits != 0 {
		t.Errorf("defaults: %+v", got)
	}
	off := false
	set := ExperimentSpec{Operation: "op1", Control: "concise", Unit: UnitTenant, Alpha: 0.01, Mode: ExperimentModeFixed,
		AutoStop: &off, OutcomeWindowSeconds: 3600, State: ExperimentRunning, MDE: 0.1, PlannedUnits: 500}
	if got := set.WithDefaults(); got.Control != "concise" || got.Unit != UnitTenant || got.Alpha != 0.01 ||
		got.Mode != ExperimentModeFixed || *got.AutoStop || got.OutcomeWindowSeconds != 3600 ||
		got.State != ExperimentRunning || got.MDE != 0.1 || got.PlannedUnits != 500 {
		t.Errorf("set fields changed: %+v", got)
	}
}

func TestExperimentSpecValidation(t *testing.T) {
	const at = `"2026-11-02T09:00:00Z"`
	bad := []struct{ name, spec, field string }{
		{"missing operation", `{"primary":{"metric":"cost_per_call"}}`, "operation:"},
		{"bad unit", `{"operation":"op1","unit":"user","primary":{"metric":"cost_per_call"}}`, "unit:"},
		{"bad state", `{"operation":"op1","state":"paused","primary":{"metric":"cost_per_call"}}`, "state:"},
		{"bad mode", `{"operation":"op1","mode":"bayes","primary":{"metric":"cost_per_call"}}`, "mode:"},
		{"unknown metric", `{"operation":"op1","primary":{"metric":"cost"}}`, "primary.metric:"},
		{"descriptive primary", `{"operation":"op1","primary":{"metric":"latency_p95"}}`, "primary.metric:"},
		{"descriptive guardrail", `{"operation":"op1","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"calls_per_unit","max_worse":1}]}`, "guardrails[0].metric:"},
		{"max_worse 0", `{"operation":"op1","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0}]}`, "guardrails[0].max_worse:"},
		{"alpha 0.3", `{"operation":"op1","primary":{"metric":"cost_per_call"},"alpha":0.3}`, "alpha:"},
		{"mde 1", `{"operation":"op1","primary":{"metric":"cost_per_call"},"mde":1}`, "mde:"},
		{"planned_units -1", `{"operation":"op1","primary":{"metric":"cost_per_call"},"planned_units":-1}`, "planned_units:"},
		{"window 30", `{"operation":"op1","primary":{"metric":"cost_per_call"},"outcome_window_seconds":30}`, "outcome_window_seconds:"},
		{"window over a year", `{"operation":"op1","primary":{"metric":"cost_per_call"},"outcome_window_seconds":31536001}`, "outcome_window_seconds:"},
		{"window that overflows a duration", `{"operation":"op1","primary":{"metric":"cost_per_call"},"outcome_window_seconds":9223372036854775807}`, "outcome_window_seconds:"},
		{"running without started_at", `{"operation":"op1","primary":{"metric":"cost_per_call"},"state":"running"}`, "started_at:"},
		{"draft with started_at", `{"operation":"op1","primary":{"metric":"cost_per_call"},"started_at":` + at + `}`, "started_at:"},
		{"stopped without ended_at", `{"operation":"op1","primary":{"metric":"cost_per_call"},"state":"stopped","started_at":` + at + `}`, "ended_at:"},
		{"shipped on a running one", `{"operation":"op1","primary":{"metric":"cost_per_call"},"state":"running","started_at":` + at + `,"shipped":"concise"}`, "shipped:"},
		{"end_reason with a newline", `{"operation":"op1","primary":{"metric":"cost_per_call"},"end_reason":"stopped\nby ci"}`, "end_reason:"},
		{"unknown field", `{"operation":"op1","primary":{"metric":"cost_per_call"},"owner":"x"}`, `"owner"`},
	}
	for _, tc := range bad {
		_, err := DecodeSpec(KindExperiment, json.RawMessage(tc.spec))
		switch {
		case err == nil:
			t.Errorf("%s: accepted", tc.name)
		case !strings.Contains(err.Error(), tc.field):
			t.Errorf("%s: %v, want it to name %s", tc.name, err, tc.field)
		case strings.Contains(err.Error(), "; "):
			t.Errorf("%s: %v, want only the one problem", tc.name, err)
		}
	}

	good := []struct{ name, spec string }{
		{"a short draft", `{"operation":"op1","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}]}`},
		{"a window of a year", `{"operation":"op1","primary":{"metric":"cost_per_call"},"outcome_window_seconds":31536000}`},
		{"a running one", `{"operation":"op1","primary":{"metric":"outcome:reply","better":"higher"},"state":"running","started_at":` + at + `}`},
		{"a concluded one", `{"operation":"op1","primary":{"metric":"cost_per_call"},"state":"concluded","started_at":` + at +
			`,"ended_at":"2026-11-09T09:00:00Z","end_reason":"concluded","shipped":"concise"}`},
	}
	for _, tc := range good {
		if _, err := DecodeSpec(KindExperiment, json.RawMessage(tc.spec)); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestValidMetricName(t *testing.T) {
	for _, name := range []string{"cost_per_call", "outcome:reply", "outcome_value:deal", "score:thumbs"} {
		if !ValidMetricName(name) {
			t.Errorf("%q is refused", name)
		}
	}
	for _, name := range []string{"outcome:", "outcome:Bad Name", "cost", "score:"} {
		if ValidMetricName(name) {
			t.Errorf("%q is accepted", name)
		}
	}
	for _, name := range DescriptiveMetricNames {
		if !ValidMetricName(name) {
			t.Errorf("descriptive metric %q is not a call metric", name)
		}
	}
}

func TestRunningExperiment(t *testing.T) {
	at := func(hour int) *time.Time {
		v := time.Date(2026, 11, 2, hour, 0, 0, 0, time.UTC)
		return &v
	}
	running := func(op string, started *time.Time) ExperimentSpec {
		return ExperimentSpec{Operation: op, Primary: MetricRef{Metric: "cost_per_call"}, State: ExperimentRunning, StartedAt: started}
	}
	// A snapshot built by hand scans; one LoadSnapshot built reads the index IndexRunning made. Both answer the same.
	for _, indexed := range []bool{false, true} {
		snap := &Snapshot{Experiments: map[string]ExperimentSpec{
			"a-draft": {Operation: "op1", Primary: MetricRef{Metric: "cost_per_call"}},
			"b-late":  running("op1", at(10)),
			"c-early": running("op1", at(9)),
			"d-other": running("op2", at(8)),
		}}
		index := func() {
			if indexed {
				snap.IndexRunning()
			}
		}
		index()
		if indexed && !maps.Equal(snap.running, map[string]string{"op1": "c-early", "op2": "d-other"}) {
			t.Errorf("index %v, want op1 c-early and op2 d-other", snap.running)
		}
		if name, e := snap.RunningExperiment("op1"); name != "c-early" || e == nil || !e.StartedAt.Equal(*at(9)) {
			t.Errorf("indexed %v, op1: %q %+v, want c-early", indexed, name, e)
		}
		snap.Experiments["b-late"] = running("op1", at(9))
		index()
		if name, _ := snap.RunningExperiment("op1"); name != "b-late" {
			t.Errorf("indexed %v, op1 with equal start times: %q, want b-late, the first name", indexed, name)
		}
		if name, e := snap.RunningExperiment("op3"); name != "" || e != nil {
			t.Errorf("indexed %v, op3: %q %+v, want none", indexed, name, e)
		}
		empty := &Snapshot{}
		if indexed {
			empty.IndexRunning()
		}
		if name, e := empty.RunningExperiment("op1"); name != "" || e != nil {
			t.Errorf("indexed %v, a snapshot with no experiments: %q %+v", indexed, name, e)
		}
	}
}

func TestABSettings(t *testing.T) {
	for _, s := range []*ABSettings{nil, {}} {
		if s.ReportEvery() != 300*time.Second || s.RunningLimit() != 50 || s.ReplayCap() != 2 {
			t.Errorf("%+v: %v %d %v, want 300s 50 2", s, s.ReportEvery(), s.RunningLimit(), s.ReplayCap())
		}
	}
	s := &ABSettings{ReportEverySeconds: 20, MaxRunning: 3, ReplayCapUSD: 0.5}
	if s.ReportEvery() != 20*time.Second || s.RunningLimit() != 3 || s.ReplayCap() != 0.5 {
		t.Errorf("%+v: %v %d %v, want 20s 3 0.5", s, s.ReportEvery(), s.RunningLimit(), s.ReplayCap())
	}
	if _, err := DecodeSpec(KindSettings, json.RawMessage(`{"ab":{"report_every_seconds":20,"max_running":3,"notify":["ops-alerts"],"replay_cap_usd":0.5}}`)); err != nil {
		t.Errorf("good A/B settings: %v", err)
	}
	if _, err := DecodeSpec(KindSettings, json.RawMessage(`{"ab":{"report_every_seconds":86400}}`)); err != nil {
		t.Errorf("a report every day: %v", err)
	}
	for ab, field := range map[string]string{
		`{"report_every_seconds":5}`: "ab.report_every_seconds:",
		// Above a day, and so large that ReportEvery would overflow to a negative duration.
		`{"report_every_seconds":86401}`:               "ab.report_every_seconds:",
		`{"report_every_seconds":9223372036854775807}`: "ab.report_every_seconds:",
		`{"max_running":-1}`:                           "ab.max_running:",
		`{"replay_cap_usd":-1}`:                        "ab.replay_cap_usd:",
		`{"notify":["Bad Name"]}`:                      "ab.notify[0]:",
	} {
		_, err := DecodeSpec(KindSettings, json.RawMessage(`{"ab":`+ab+`}`))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("ab %s: %v, want it to name %s", ab, err, field)
		}
	}
}

func TestNeedsAdminExperiment(t *testing.T) {
	spec := json.RawMessage(`{"operation":"op1","primary":{"metric":"cost_per_call"}}`)
	if NeedsAdmin(KindExperiment, nil, spec) {
		t.Error("an experiment write needs admin; a change key may write one")
	}
}
