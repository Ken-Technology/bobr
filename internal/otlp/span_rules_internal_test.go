// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The span rules on spans built by hand. The tests through the ingester and Postgres are in span_rules_test.go.

const ruleTrace = "5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b5b"

// rulesStore answers SensitiveSpans and SpanCounts from maps and counts the calls; the rest is not built.
type rulesStore struct {
	core.Store
	sensitive       map[[2]string]bool
	counts          map[string]int
	sensCalls       int
	countCalls      int
	keys, countsFor []string
}

func (s *rulesStore) SensitiveSpans(_ context.Context, _ string, keys [][2]string) (map[[2]string]bool, error) {
	s.sensCalls++
	out := map[[2]string]bool{}
	for _, k := range keys {
		s.keys = append(s.keys, k[0]+"/"+k[1])
		if s.sensitive[k] {
			out[k] = true
		}
	}
	return out, nil
}

func (s *rulesStore) SpanCounts(_ context.Context, _ string, ids []string) (map[string]int, error) {
	s.countCalls++
	s.countsFor = append(s.countsFor, ids...)
	return s.counts, nil
}

// rspan is a span of ruleTrace with its own attributes as key, value pairs.
func rspan(id, parent string, kv ...string) *spanIn {
	own := Attrs{}
	for i := 0; i+1 < len(kv); i += 2 {
		own[kv[i]] = kv[i+1]
	}
	return &spanIn{span: &Span{TraceID: ruleTrace, SpanID: id, ParentID: parent}, own: own, resource: Attrs{}}
}

// withRow gives s a model call's row of operation op and tenant tenant.
func withRow(s *spanIn, op, tenant string) *spanIn {
	s.row = &core.CallRow{Operation: op, Tenant: tenant}
	return s
}

// decide runs spanSensitivity on list and answers each span's sensitivity.
func decide(t *testing.T, st *rulesStore, snap *core.Snapshot, list ...*spanIn) []bool {
	t.Helper()
	in := &Ingester{st: st, o: Options{InsertTimeout: time.Second}}
	if err := in.spanSensitivity(context.Background(), "demo", snap, list); err != nil {
		t.Fatal(err)
	}
	out := make([]bool, len(list))
	for i, s := range list {
		out[i] = s.sensitive
	}
	return out
}

// one is the sensitivity of a single span with no parent.
func one(t *testing.T, snap *core.Snapshot, s *spanIn) bool {
	t.Helper()
	return decide(t, &rulesStore{}, snap, s)[0]
}

var needZDR = &core.PrivacyNeed{ZDR: true}

// Rule 1: the operation is registered sensitive: the row's operation, else bobr.operation, else ai.telemetry.functionId.
func TestSensitiveByOperation(t *testing.T) {
	snap := &core.Snapshot{Project: "demo", Operations: map[string]core.OperationSpec{
		"support.secret": {Group: "support", Sensitive: true},
		"support-secret": {Group: "support", Sensitive: true},
		"support.reply":  {Group: "support"},
	}}
	resource := rspan("0000000000000004", "")
	resource.resource = Attrs{"bobr.operation": "support.secret"}
	for _, c := range []struct {
		name string
		s    *spanIn
		want bool
	}{
		{"bobr.operation", rspan("0000000000000001", "", "bobr.operation", "support.secret"), true},
		{"ai.telemetry.functionId", rspan("0000000000000002", "", "ai.telemetry.functionId", "support.secret"), true},
		{"bobr.operation over functionId", rspan("0000000000000003", "", "bobr.operation", "support.reply",
			"ai.telemetry.functionId", "support.secret"), false},
		{"the resource's bobr.operation", resource, true},
		{"the row's operation", withRow(rspan("0000000000000005", "", "bobr.operation", "support.reply"), "support.secret", ""), true},
		{"the row's operation over the attribute", withRow(rspan("0000000000000006", "", "bobr.operation", "support.secret"), "support.reply", ""), false},
		{"a plain operation", rspan("0000000000000007", "", "bobr.operation", "support.reply"), false},
		{"no operation", rspan("0000000000000008", ""), false},
		// The name a row takes from the same attributes (nameOf): what the registry and the dashboard show.
		{"functionId as a row names it", rspan("0000000000000009", "", "ai.telemetry.functionId", "Support Secret"), true},
		{"bobr.operation as a row names it", rspan("000000000000000a", "", "bobr.operation", "Support.SECRET"), true},
		{"a bobr.operation no name keeps", rspan("000000000000000b", "", "bobr.operation", "---",
			"ai.telemetry.functionId", "support.secret"), true},
	} {
		if got := one(t, snap, c.s); got != c.want {
			t.Errorf("%s: sensitive %v, want %v", c.name, got, c.want)
		}
	}

	// The project's operation_attributes name the operation, as they do a row's, the attr#key form included;
	// bobr.operation and ai.telemetry.functionId are then not read.
	snap.Settings.Observability = &core.ObservabilitySettings{
		Ingest: core.IngestSettings{OperationAttributes: []string{"app.flow", "app.meta#flow"}}}
	resource = rspan("0000000000000014", "")
	resource.resource = Attrs{"app.flow": "Support Secret"}
	for _, c := range []struct {
		name string
		s    *spanIn
		want bool
	}{
		{"the first attribute", rspan("0000000000000011", "", "app.flow", "support.secret"), true},
		{"attr#key", rspan("0000000000000012", "", "app.meta", `{"flow":"Support Secret"}`), true},
		{"the first attribute over the second", rspan("0000000000000013", "", "app.flow", "support.reply",
			"app.meta", `{"flow":"support.secret"}`), false},
		{"the resource's attribute", resource, true},
		{"bobr.operation is not read", rspan("0000000000000015", "", "bobr.operation", "support.secret"), false},
	} {
		if got := one(t, snap, c.s); got != c.want {
			t.Errorf("operation_attributes, %s: sensitive %v, want %v", c.name, got, c.want)
		}
	}
}

// Fail closed as a row does (resolve's sensitiveOperation): a snapshot that is not the project's, or one that
// skipped the span's operation or any group, override or settings object, makes the span sensitive; so does a
// row the engine already made sensitive.
func TestSensitiveUndecidable(t *testing.T) {
	plain := func() *spanIn { return rspan("0000000000000001", "", "bobr.operation", "support.reply") }
	ops := map[string]core.OperationSpec{"support.reply": {Group: "support"}}
	if one(t, &core.Snapshot{Project: "demo", Operations: ops}, plain()) {
		t.Fatal("a plain span of the project's snapshot is sensitive")
	}
	for _, c := range []struct {
		name string
		snap *core.Snapshot
	}{
		{"another project's snapshot", &core.Snapshot{Project: "other", Operations: ops}},
		{"the empty snapshot of a failed registry read", &core.Snapshot{}},
		{"a skipped operation", &core.Snapshot{Project: "demo", SkippedNames: map[core.Kind][]string{core.KindOperation: {"support.reply"}}}},
		{"a skipped group", &core.Snapshot{Project: "demo", Operations: ops, SkippedNames: map[core.Kind][]string{core.KindGroup: {"vault"}}}},
		{"a skipped override", &core.Snapshot{Project: "demo", Operations: ops, SkippedNames: map[core.Kind][]string{core.KindOverride: {"t-secret"}}}},
		{"skipped settings", &core.Snapshot{Project: "demo", Operations: ops, SkippedNames: map[core.Kind][]string{core.KindSettings: {"project"}}}},
	} {
		if !one(t, c.snap, plain()) {
			t.Errorf("%s: a span is not sensitive", c.name)
		}
	}
	if !one(t, &core.Snapshot{Project: "demo", Operations: ops, SkippedNames: map[core.Kind][]string{core.KindOperation: {"support.secret"}}},
		rspan("0000000000000002", "", "ai.telemetry.functionId", "Support.Secret")) {
		t.Error("a span of a skipped operation, named as a row names it, is not sensitive")
	}
	row := withRow(rspan("0000000000000003", ""), "support.reply", "")
	row.row.Sensitive = true
	if !one(t, &core.Snapshot{Project: "demo", Operations: ops}, row) {
		t.Error("a model-call span whose row is sensitive is not")
	}
}

// Rule 2: the settings merged for the operation (the project defaults for none) require zdr.
func TestSensitiveByZDR(t *testing.T) {
	defaults := &core.Snapshot{Project: "demo", Settings: core.SettingsSpec{Defaults: core.Settings{Privacy: needZDR}},
		Operations: map[string]core.OperationSpec{"support.reply": {Group: "support"}}}
	if !one(t, defaults, rspan("0000000000000001", "")) {
		t.Error("project defaults with zdr: a span with no operation is not sensitive")
	}
	if !one(t, defaults, rspan("0000000000000002", "", "bobr.operation", "support.reply")) {
		t.Error("project defaults with zdr: a span of a registered operation is not sensitive")
	}

	snap := &core.Snapshot{
		Project:  "demo",
		Settings: core.SettingsSpec{Defaults: core.Settings{Privacy: &core.PrivacyNeed{NoTraining: true}}},
		Groups: map[string]core.GroupSpec{
			"vault":   {Settings: core.Settings{Privacy: needZDR}},
			"support": {Settings: core.Settings{Model: "small-1"}},
		},
		Operations: map[string]core.OperationSpec{
			"vault.read":      {Group: "vault"},
			"support.reply":   {Group: "support"},
			"support.private": {Group: "support", Settings: core.Settings{Privacy: needZDR}},
		},
	}
	for _, c := range []struct {
		op   string
		want bool
	}{
		{"vault.read", true},      // its group requires zdr
		{"support.reply", false},  // another group; no_training alone is not zdr
		{"support.private", true}, // the operation's own zdr
		{"vault.unknown", false},  // unregistered: the project defaults only
		{"", false},               // no operation: the project defaults
	} {
		if got := one(t, snap, rspan("0000000000000003", "", "bobr.operation", c.op)); got != c.want {
			t.Errorf("operation %q: sensitive %v, want %v", c.op, got, c.want)
		}
	}
	if !one(t, snap, withRow(rspan("0000000000000004", ""), "vault.read", "")) {
		t.Error("a model-call span whose row's operation is in a zdr group is not sensitive")
	}
}

// Rule 3: an override for the span's tenant requires zdr, whatever operation or group it names.
func TestSensitiveByTenantOverride(t *testing.T) {
	snap := &core.Snapshot{
		Project:    "demo",
		Operations: map[string]core.OperationSpec{"support.reply": {Group: "support"}},
		Overrides: []core.OverrideSpec{
			{Tenant: "t-secret", Operation: "other.op", Settings: core.Settings{Privacy: needZDR}},
			{Tenant: "t-plain", Settings: core.Settings{Privacy: &core.PrivacyNeed{NoTraining: true}}},
			{Entity: "e-1", Settings: core.Settings{Privacy: needZDR}}, // no tenant: matches no span
		},
	}
	for _, c := range []struct {
		name string
		s    *spanIn
		want bool
	}{
		{"bobr.tenant", rspan("0000000000000001", "", "bobr.tenant", "t-secret", "bobr.operation", "support.reply"), true},
		{"the row's tenant", withRow(rspan("0000000000000002", ""), "support.reply", "t-secret"), true},
		{"the row's tenant over bobr.tenant", withRow(rspan("0000000000000003", "", "bobr.tenant", "t-secret"), "support.reply", "t-plain"), false},
		{"traceloop customer_id", rspan("0000000000000004", "", "traceloop.association.properties.customer_id", "t-secret"), true},
		{"a tenant with no zdr", rspan("0000000000000005", "", "bobr.tenant", "t-plain"), false},
		{"no tenant", rspan("0000000000000006", ""), false},
		{"an empty tenant", withRow(rspan("0000000000000007", ""), "support.reply", ""), false},
	} {
		if got := one(t, snap, c.s); got != c.want {
			t.Errorf("%s: sensitive %v, want %v", c.name, got, c.want)
		}
	}
}

// Rule 4: bobr.sensitive with the value true.
func TestSensitiveFlag(t *testing.T) {
	snap := &core.Snapshot{Project: "demo"}
	for v, want := range map[string]bool{"true": true, "false": false, "yes": false, "": false} {
		if got := one(t, snap, rspan("0000000000000001", "", "bobr.sensitive", v)); got != want {
			t.Errorf("bobr.sensitive %q: sensitive %v, want %v", v, got, want)
		}
	}
}

// Rule 5: a sensitive parent makes its children sensitive at any depth, in any request order; never upward.
func TestSensitiveParents(t *testing.T) {
	snap := &core.Snapshot{Project: "demo"}
	st := &rulesStore{}
	// Children before their parents in the request.
	got := decide(t, st, snap,
		rspan("0000000000000003", "0000000000000002"),
		rspan("0000000000000002", "0000000000000001"),
		rspan("0000000000000001", "", "bobr.sensitive", "true"))
	if fmt.Sprint(got) != "[true true true]" {
		t.Errorf("a sensitive root's chain: %v, want all sensitive", got)
	}
	got = decide(t, st, snap,
		rspan("0000000000000001", ""),
		rspan("0000000000000002", "0000000000000001", "bobr.sensitive", "true"),
		rspan("0000000000000003", "0000000000000001"),
		rspan("0000000000000004", "0000000000000002"))
	if fmt.Sprint(got) != "[false true false true]" {
		t.Errorf("a sensitive child: %v, want its parent and sibling plain, its child sensitive", got)
	}
	if st.sensCalls != 0 {
		t.Errorf("%d SensitiveSpans calls for spans whose parents are all in the request", st.sensCalls)
	}

	// A parent cycle ends: a plain cycle stays plain, and a cycle with a sensitive member is sensitive whole.
	got = decide(t, st, snap,
		rspan("0000000000000001", "0000000000000002"),
		rspan("0000000000000002", "0000000000000001"),
		rspan("0000000000000003", "0000000000000003"),
		rspan("0000000000000004", "0000000000000002"))
	if fmt.Sprint(got) != "[false false false false]" {
		t.Errorf("plain cycles: %v", got)
	}
	got = decide(t, st, snap,
		rspan("0000000000000001", "0000000000000003"),
		rspan("0000000000000002", "0000000000000001", "bobr.sensitive", "true"),
		rspan("0000000000000003", "0000000000000002"),
		rspan("0000000000000004", "0000000000000003"))
	if fmt.Sprint(got) != "[true true true true]" {
		t.Errorf("a cycle with a sensitive member: %v", got)
	}

	// 10,000 spans in one chain, the deepest first, finish without a deep stack.
	const n = 10000
	chain := make([]*spanIn, n)
	for i := range n {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf("%016x", i)
		}
		chain[n-1-i] = rspan(fmt.Sprintf("%016x", i+1), parent)
	}
	chain[n-1].own["bobr.sensitive"] = "true" // the root
	for i, sens := range decide(t, st, snap, chain...) {
		if !sens {
			t.Fatalf("span %d of the chain is not sensitive", i)
		}
	}
}

// A parent not in the request is read once for the request: a stored sensitive parent makes its subtree sensitive.
func TestSensitiveStoredParentKeys(t *testing.T) {
	st := &rulesStore{sensitive: map[[2]string]bool{{ruleTrace, "00000000000000aa"}: true}}
	got := decide(t, st, &core.Snapshot{Project: "demo"},
		rspan("0000000000000001", "00000000000000aa"),
		rspan("0000000000000002", "0000000000000001"),
		rspan("0000000000000003", "00000000000000aa"),
		rspan("0000000000000004", "00000000000000bb"),
		rspan("0000000000000005", "00000000000000cc", "bobr.sensitive", "true"),
		rspan("0000000000000006", ""))
	if fmt.Sprint(got) != "[true true true false true false]" {
		t.Errorf("sensitivity %v", got)
	}
	// One call, each parent once; 00..cc is not read: its child is sensitive by itself.
	if st.sensCalls != 1 || fmt.Sprint(st.keys) != "["+ruleTrace+"/00000000000000aa "+ruleTrace+"/00000000000000bb]" {
		t.Errorf("%d calls for keys %v", st.sensCalls, st.keys)
	}
}

// A sensitive span keeps no attributes, trace metadata or event attributes, and keeps everything else, event
// names and times included. TestAgentSecret proves it end to end once task 42 maps the attributes.
func TestStripSensitive(t *testing.T) {
	at := spanStart()
	rec := core.SpanRecord{TraceID: ruleTrace, SpanID: "0000000000000001", Name: "execute_tool lookup_secret",
		Operation: "support.secret", SessionID: "sess-secret", Tenant: "t-secret", Tags: []string{"vip"},
		Attributes: map[string]string{"lookup.hint": "7731"}, TraceMetadata: map[string]string{"note": "7731"},
		Events: []core.SpanEvent{{Name: "exception", At: at, Attributes: map[string]string{"exception.message": "code 7731"}}}}
	want := rec
	want.Attributes, want.TraceMetadata, want.Events = nil, nil, []core.SpanEvent{{Name: "exception", At: at}}
	stripSensitive(&rec)
	if !reflect.DeepEqual(rec, want) {
		t.Fatalf("kept %+v\nwant %+v", rec, want)
	}
}

// failStore fails SensitiveSpans and SpanCounts.
type failStore struct{ core.Store }

func (failStore) SensitiveSpans(context.Context, string, [][2]string) (map[[2]string]bool, error) {
	return nil, fmt.Errorf("the database is down")
}

func (failStore) SpanCounts(context.Context, string, []string) (map[string]int, error) {
	return nil, fmt.Errorf("the database is down")
}

// A failed read is the answer: the engine answers 503 and writes nothing.
func TestSensitiveReadError(t *testing.T) {
	in := &Ingester{st: failStore{}, o: Options{InsertTimeout: time.Second}}
	if err := in.spanSensitivity(context.Background(), "demo", &core.Snapshot{Project: "demo"}, []*spanIn{rspan("0000000000000001", "00000000000000aa")}); err == nil {
		t.Fatal("no error")
	}
	if err := in.filterSpans(context.Background(), "demo", core.EffectiveTraces(nil), spanStart(), []*spanIn{timed("0000000000000001", 0, 1)}, map[string]int64{}); err == nil {
		t.Fatal("filterSpans: no error")
	}
}

func spanStart() time.Time { return time.Unix(0, 1767225600000000000).UTC() }

// timed is a span of trace ruleTrace from start to end minutes after spanStart.
func timed(id string, start, end time.Duration) *spanIn {
	s := rspan(id, "")
	s.span.Start, s.span.End = spanStart().Add(start*time.Minute), spanStart().Add(end*time.Minute)
	return s
}

// filter runs filterSpans at now and answers which spans it kept and its counts.
func filter(t *testing.T, st *rulesStore, ts core.TraceSettings, now time.Time, list ...*spanIn) (string, map[string]int64) {
	t.Helper()
	counts := map[string]int64{}
	in := &Ingester{st: st, o: Options{InsertTimeout: time.Second}}
	if err := in.filterSpans(context.Background(), "demo", ts, now, list, counts); err != nil {
		t.Fatal(err)
	}
	kept := ""
	for _, s := range list {
		if !s.drop {
			kept += s.span.SpanID[15:]
		}
	}
	return kept, counts
}

// The window: a span that ended before now - keep_days, or starts more than an hour ahead, is dropped.
func TestFilterWindow(t *testing.T) {
	ts := core.EffectiveTraces(&core.ObservabilitySettings{Traces: &core.TraceSettings{KeepDays: 1}})
	now := spanStart().Add(24 * time.Hour)
	kept, counts := filter(t, &rulesStore{}, ts, now,
		timed("0000000000000001", -10, -1),            // ended a minute before the day back
		timed("0000000000000002", -10, 1),             // ended a minute inside it
		timed("0000000000000003", 24*60+59, 24*60+70), // starts 59 minutes ahead
		timed("0000000000000004", 24*60+61, 24*60+70)) // starts 61 minutes ahead
	if kept != "23" || counts[core.OutcomeSpanDroppedTime] != 2 || len(counts) != 1 {
		t.Fatalf("kept %s, counts %v", kept, counts)
	}
}

// The limit: per trace, in request order, the spans past max - stored are dropped; one SpanCounts read.
func TestFilterLimit(t *testing.T) {
	const other = "6c6c6c6c6c6c6c6c6c6c6c6c6c6c6c6c"
	st := &rulesStore{counts: map[string]int{ruleTrace: 3}}
	ts := core.EffectiveTraces(&core.ObservabilitySettings{Traces: &core.TraceSettings{MaxSpansPerTrace: 5}})
	list := []*spanIn{timed("0000000000000001", 0, 1), timed("0000000000000002", 0, 1), timed("0000000000000003", 0, 1),
		timed("0000000000000004", 0, 1), timed("0000000000000005", 0, 1), timed("0000000000000006", 0, 1)}
	for _, s := range list[3:] {
		s.span.TraceID = other
	}
	list[5].span.End = spanStart().Add(-100 * 24 * time.Hour) // dropped by the window first, counted once
	kept, counts := filter(t, st, ts, spanStart().Add(10*time.Minute), list...)
	if kept != "1245" || counts[core.OutcomeSpanDroppedLimit] != 1 || counts[core.OutcomeSpanDroppedTime] != 1 || len(counts) != 2 {
		t.Fatalf("kept %s, counts %v", kept, counts)
	}
	if st.countCalls != 1 || fmt.Sprint(st.countsFor) != "["+ruleTrace+" "+other+"]" {
		t.Fatalf("%d SpanCounts calls for %v", st.countCalls, st.countsFor)
	}

	// A trace already at its limit keeps nothing; a request with nothing left reads nothing.
	st = &rulesStore{counts: map[string]int{ruleTrace: 7}}
	if kept, counts := filter(t, st, ts, spanStart(), timed("0000000000000001", 0, 1)); kept != "" || counts[core.OutcomeSpanDroppedLimit] != 1 {
		t.Fatalf("over the limit: kept %s, counts %v", kept, counts)
	}
	st = &rulesStore{}
	if _, counts := filter(t, st, ts, spanStart().Add(1000*24*time.Hour), timed("0000000000000001", 0, 1)); st.countCalls != 0 || counts[core.OutcomeSpanDroppedTime] != 1 {
		t.Fatalf("all dropped: %d calls, counts %v", st.countCalls, counts)
	}
}

// Sampling comes first: every span of a trace it drops counts span_dropped_sampled, and nothing is read.
func TestFilterSampling(t *testing.T) {
	zero := 0.0
	st := &rulesStore{}
	old := timed("0000000000000002", -1000*24*60, -1000*24*60+1) // would fail the window too
	kept, counts := filter(t, st, core.TraceSettings{KeepDays: 90, Sample: &zero, MaxSpansPerTrace: 10000}, spanStart(),
		timed("0000000000000001", 0, 1), old)
	if kept != "" || counts[core.OutcomeSpanDroppedSampled] != 2 || len(counts) != 1 || st.countCalls != 0 {
		t.Fatalf("kept %s, counts %v, %d reads", kept, counts, st.countCalls)
	}
}

// sampleValue is the exporter's hash; SampleKeeps keeps a trace below the rate, all at 1 and none at 0.
func TestSampleKeeps(t *testing.T) {
	for id, want := range map[string]float64{
		"0af7651916cd43dd8448eb211c80319c": 0.085807140969267,
		"7c1d2e3f405162738495a6b7c8d9eaf1": 0.749600952968881,
	} {
		if got := sampleValue(id); math.Abs(got-want) > 1e-15 {
			t.Errorf("sampleValue(%s) = %.17g, want %.15f", id, got, want)
		}
		if !SampleKeeps(id, 1) || SampleKeeps(id, 0) || !SampleKeeps(id, 1.5) || SampleKeeps(id, -1) {
			t.Errorf("%s: rate 1 or above keeps it and 0 or below drops it", id)
		}
		if !SampleKeeps(id, want+1e-9) || SampleKeeps(id, want-1e-9) {
			t.Errorf("%s: kept exactly below a rate above its value", id)
		}
	}
	kept := 0
	b := make([]byte, 16)
	for range 10000 {
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		k := SampleKeeps(id, 0.25)
		if k {
			kept++
		}
		if SampleKeeps(id, 0.25) != k {
			t.Fatalf("%s: two answers", id)
		}
	}
	if kept < 2300 || kept > 2700 {
		t.Fatalf("rate 0.25 kept %d of 10,000", kept)
	}
}
