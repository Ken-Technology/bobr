// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// allGroups asks every v2 field group.
func allGroups() map[string]bool {
	g := map[string]bool{}
	for _, k := range V2Groups {
		g[k] = true
	}
	return g
}

func TestV2Of(t *testing.T) {
	l := loadedT()
	obs := Observations(l, "demo")
	s3 := obs[2]
	basic := V2Of(s3, l.Sum, map[string]bool{"core": true, "basic": true}, nil, "demo")
	checkShape(t, "ObservationV2", basic)
	for _, k := range []string{"input", "usageDetails", "traceName", "metadata", "createdAt"} {
		if _, ok := basic[k]; ok {
			t.Errorf("core,basic holds %s: %v", k, basic)
		}
	}
	if basic["id"] != tS3 || basic["projectId"] != "demo" || basic["type"] != "TOOL" || basic["isRootObservation"] != false ||
		*basic["userId"].(*string) != "user-7" || *basic["sessionId"].(*string) != "sess-42" || basic["modelId"] != nil {
		t.Errorf("S3 core,basic: %v", basic)
	}

	s3.Input, s3.Output = json.RawMessage(`{"order_id":"1234"}`), json.RawMessage(`"shipped"`)
	full := V2Of(s3, l.Sum, allGroups(), nil, "demo")
	checkShape(t, "ObservationV2", full)
	if full["input"] != `{"order_id":"1234"}` || full["output"] != "shipped" || full["updatedAt"] != "2026-01-01T00:00:01.050Z" ||
		full["createdAt"] != "2026-01-01T00:00:00.950Z" || *full["traceName"].(*string) != "invoke_agent support-bot" ||
		!reflect.DeepEqual(full["tags"], []string{"beta", "vip"}) || *full["release"].(*string) != "1.4.0" {
		t.Errorf("S3 with every group: %v", full)
	}
	node := obs[6]
	node.Input = CallSide([]byte(`{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`))
	nv := V2Of(node, l.Sum, allGroups(), nil, "demo")
	checkShape(t, "ObservationV2", nv)
	if nv["input"] != `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}` || nv["output"] != nil ||
		*nv["totalCost"].(*float64) != 0.00042 || *nv["promptName"].(*string) != "support-reply" || *nv["model"].(*string) != "small-1-b" {
		t.Errorf("the node: %v", nv)
	}

	long := strings.Repeat("é", 250)
	s3.Metadata["note"] = long
	cut := V2Of(s3, l.Sum, allGroups(), nil, "demo")["metadata"].(map[string]any)
	whole := V2Of(s3, l.Sum, allGroups(), map[string]bool{"note": true}, "demo")["metadata"].(map[string]any)
	if cut["note"] != strings.Repeat("é", 200) || whole["note"] != long || cut["gen_ai.operation.name"] != "execute_tool lookup_order" {
		t.Errorf("metadata: %d and %d characters", len([]rune(cut["note"].(string))), len([]rune(whole["note"].(string))))
	}

	l.Spans[2].Sensitive = true
	secret := ObservationFromSpan(l, l.Spans[2], "demo")
	sv := V2Of(secret, l.Sum, allGroups(), nil, "demo")
	checkShape(t, "ObservationV2", sv)
	if _, ok := sv["metadata"]; ok || sv["statusMessage"] != (*string)(nil) {
		t.Errorf("a sensitive span: %v", sv)
	}
	status := "refund not allowed"
	s3.StatusMessage = &status
	l.Sum.Sensitive = true
	tv := V2Of(s3, l.Sum, allGroups(), nil, "demo")
	if _, ok := tv["metadata"]; ok || tv["statusMessage"] != (*string)(nil) || tv["input"] != nil || tv["output"] != nil {
		t.Errorf("a sensitive trace: %v", tv)
	}
}

func TestParseV2Fields(t *testing.T) {
	if g, err := ParseV2Fields(""); err != nil || !reflect.DeepEqual(g, map[string]bool{"core": true, "basic": true}) {
		t.Errorf(`"": %v %v`, g, err)
	}
	if g, err := ParseV2Fields("core, io"); err != nil || !reflect.DeepEqual(g, map[string]bool{"core": true, "io": true}) {
		t.Errorf("core,io: %v %v", g, err)
	}
	if g, err := ParseV2Fields("io,"); err != nil || !reflect.DeepEqual(g, map[string]bool{"io": true}) {
		t.Errorf("io, (an empty item): %v %v", g, err)
	}
	if _, err := ParseV2Fields("all"); err == nil ||
		err.Error() != "fields takes core, basic, time, io, metadata, model, usage, prompt, metrics and trace_context" {
		t.Errorf("all: %v", err)
	}
}

func TestCursors(t *testing.T) {
	oc := ObsCursor{List: "eyJ0IjoxfQ", Trace: 3, Obs: 7}
	var o ObsCursor
	if err := DecodeCursor(EncodeCursor(oc), &o); err != nil || o != oc {
		t.Errorf("ObsCursor: %+v %v", o, err)
	}
	if strings.ContainsAny(EncodeCursor(oc), "=+/") {
		t.Errorf("%s is not base64url without padding", EncodeCursor(oc))
	}
	sc := ScoreCursor{At: "2026-01-01T00:00:05.123456789Z", ID: "s-1"}
	var s ScoreCursor
	if err := DecodeCursor(EncodeCursor(sc), &s); err != nil || s != sc {
		t.Errorf("ScoreCursor: %+v %v", s, err)
	}
	for _, bad := range []string{"!!", base64.RawURLEncoding.EncodeToString([]byte("[]")), base64.URLEncoding.EncodeToString([]byte(`{"t":1}`)), ""} {
		if err := DecodeCursor(bad, &o); err == nil || err.Error() != "cursor is not one this list gave" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestScoreV2AndV3(t *testing.T) {
	l := loadedT()
	helpful, limits := l.Scores[0], l.Scores[1]
	limits.RunID = "0190a000-0000-7000-8000-0000000000f1"
	tr := &l.Sum
	every := map[string]bool{"details": true, "subject": true, "annotation": true}

	v2, ok := ScoreV2Of(l, helpful, tr, true)
	checkShape(t, "GetScoresResponseData", v2)
	if !ok || v2["dataType"] != "CATEGORICAL" || v2["source"] != "API" || *v2["observationId"].(*string) != tS1 || v2["value"] != 0.9 ||
		v2["stringValue"] != "good" || *v2["traceId"].(*string) != tTrace || v2["datasetRunId"] != (*string)(nil) ||
		!reflect.DeepEqual(v2["trace"], map[string]any{"userId": "user-7", "tags": []string{"beta", "vip"}, "environment": "staging", "sessionId": "sess-42"}) {
		t.Errorf("helpfulness v2: %v", v2)
	}
	v3, _ := ScoreV3Of(l, helpful, tr, every, "demo")
	checkShape(t, "ScoreV3", v3)
	if v3["value"] != "good" || v3["projectId"] != "demo" || *v3["comment"].(*string) != "clear answer" ||
		!reflect.DeepEqual(v3["subject"], map[string]any{"kind": "observation", "id": tS1, "traceId": tTrace}) {
		t.Errorf("helpfulness v3: %v", v3)
	}

	lv2, _ := ScoreV2Of(l, limits, tr, false)
	checkShape(t, "GetScoresResponseData", lv2)
	if _, has := lv2["trace"]; has || lv2["dataType"] != "NUMERIC" || lv2["source"] != "EVAL" || lv2["value"] != 0.0 ||
		*lv2["datasetRunId"].(*string) != limits.RunID {
		t.Errorf("trace_limits v2: %v", lv2)
	}
	lv3, _ := ScoreV3Of(l, limits, tr, every, "demo")
	checkShape(t, "ScoreV3", lv3)
	if lv3["value"] != 0.0 || lv3["dataType"] != "NUMERIC" || !reflect.DeepEqual(lv3["subject"], map[string]any{"kind": "trace", "id": tTrace}) {
		t.Errorf("trace_limits v3: %v", lv3)
	}
	core3, _ := ScoreV3Of(l, helpful, tr, nil, "demo")
	checkShape(t, "ScoreV3", core3)
	for _, k := range []string{"subject", "comment", "authorUserId", "metadata", "queueId"} {
		if _, has := core3[k]; has {
			t.Errorf("no groups: %s in %v", k, core3)
		}
	}

	// A run score on a call: through the trace it is on the node; read by its run (no trace), on the experiment.
	run := core.Score{ID: "s-9", CallID: tCall, RunID: limits.RunID, Name: "exact", Source: core.ScoreSourceCode, State: core.StateScored,
		Value: fnum(1), CreatedAt: t0}
	if got := Subject(l, run); !reflect.DeepEqual(got, map[string]any{"kind": "observation", "id": tNode, "traceId": tTrace}) {
		t.Errorf("a call score through its trace: %v", got)
	}
	rv3, _ := ScoreV3Of(nil, run, nil, every, "demo")
	checkShape(t, "ScoreV3", rv3)
	rv2, _ := ScoreV2Of(nil, run, nil, true)
	checkShape(t, "GetScoresResponseData", rv2)
	if !reflect.DeepEqual(rv3["subject"], map[string]any{"kind": "experiment", "id": limits.RunID}) || rv3["environment"] != "default" ||
		rv2["traceId"] != (*string)(nil) || rv2["observationId"] != (*string)(nil) {
		t.Errorf("a run score with no trace: v3 %v, v2 %v", rv3, rv2)
	}
	sess := core.Score{ID: "s-8", SessionID: "sess-42", Name: "q", Source: core.ScoreSourceHuman, Labeler: "ana", State: core.StateScored,
		Value: fnum(4), CreatedAt: t0}
	if sv, _ := ScoreV3Of(nil, sess, nil, every, "demo"); !reflect.DeepEqual(sv["subject"], map[string]any{"kind": "session", "id": "sess-42"}) ||
		*sv["authorUserId"].(*string) != "ana" || sv["source"] != "ANNOTATION" {
		t.Errorf("a session score: %v", sv)
	}
	for _, s := range l.Scores[3:] {
		if _, ok := ScoreV2Of(l, s, tr, true); ok {
			t.Errorf("%s %s kept in v2", s.Name, s.State)
		}
		if _, ok := ScoreV3Of(l, s, tr, every, "demo"); ok {
			t.Errorf("%s %s kept in v3", s.Name, s.State)
		}
	}
	// A score on a trace with no summary yet (read by its session or run) answers no comment: the trace may be sensitive.
	unknown := helpful
	unknown.SpanID = ""
	if v, _ := ScoreV3Of(nil, unknown, nil, every, "demo"); v["comment"] != (*string)(nil) {
		t.Errorf("a score on a trace with no summary: comment %v", v["comment"])
	}
	if v, _ := ScoreV2Of(nil, unknown, nil, true); v["comment"] != (*string)(nil) || *v["traceId"].(*string) != tTrace {
		t.Errorf("a score on a trace with no summary in v2: %v", v)
	}
	l.Sum.Sensitive = true
	if v, _ := ScoreV3Of(l, helpful, &l.Sum, every, "demo"); v["comment"] != (*string)(nil) {
		t.Errorf("a sensitive trace's score: comment %v", v["comment"])
	}
	if v, _ := ScoreV2Of(l, helpful, &l.Sum, true); v["comment"] != (*string)(nil) {
		t.Errorf("a sensitive trace's score in v2: comment %v", v["comment"])
	}
}

func TestParseConditions(t *testing.T) {
	ok := `[{"type":"datetime","column":"startTime","operator":">","value":"2026-01-01T00:00:00Z"},
		{"type":"datetime","column":"startTime","operator":">=","value":"2026-01-01T00:00:00.5Z"},
		{"type":"datetime","column":"startTime","operator":"<","value":"2026-01-02T00:00:00Z"},
		{"type":"datetime","column":"startTime","operator":"<=","value":"2026-01-02T00:00:00Z"},
		{"type":"string","column":"name","operator":"=","value":"chat"},{"type":"string","column":"type","operator":"=","value":"TOOL"},
		{"type":"string","column":"level","operator":"=","value":"ERROR"},{"type":"string","column":"traceId","operator":"=","value":"t"},
		{"type":"string","column":"userId","operator":"=","value":"u"},{"type":"string","column":"sessionId","operator":"=","value":"s"},
		{"type":"string","column":"environment","operator":"=","value":"staging"},
		{"type":"stringObject","column":"metadata","key":"k","operator":"=","value":"v"},
		{"type":"string","column":"input","operator":"matches","value":"quokka"},
		{"type":"string","column":"output","operator":"matches","value":"shipped"}]`
	list, err := ParseConditions(ok)
	if err != nil || len(list) != 14 || !list[1].At.Equal(ms(500)) || list[11].Key != "k" {
		t.Fatalf("every column: %d %v", len(list), err)
	}
	name := `{"type":"string","column":"name","operator":"=","value":"chat"}`
	if list, err := ParseConditions("[" + strings.TrimSuffix(strings.Repeat(name+",", 50), ",") + "]"); err != nil || len(list) != 50 {
		t.Errorf("50 conditions: %d %v", len(list), err)
	}
	for in, want := range map[string]string{
		"[" + strings.TrimSuffix(strings.Repeat(name+",", 51), ",") + "]": "filter takes at most 50 conditions",
		`[{"type":"number","column":"latency","operator":">","value":1}]`: "filter column latency is not supported: use startTime, name, " +
			"type, level, traceId, userId, sessionId, environment, metadata, input or output",
		`[{"type":"string","column":"name","operator":"contains","value":"c"}]`:    "filter column name takes =",
		`[{"type":"string","column":"input","operator":"=","value":"c"}]`:          "filter column input takes matches",
		`[{"type":"datetime","column":"startTime","operator":"=","value":"x"}]`:    "filter column startTime takes >, >=, <, <=",
		`[{"type":"datetime","column":"startTime","operator":">","value":1}]`:      "filter column startTime needs a date-time value",
		`[{"type":"datetime","column":"startTime","operator":">","value":"no"}]`:   "filter column startTime needs a date-time value",
		`[{"type":"string","column":"name","operator":"=","value":2}]`:             "filter column name needs a string value",
		`[{"type":"stringObject","column":"metadata","operator":"=","value":"v"}]`: "filter column metadata needs a key",
		`{}`:     "filter must be a JSON list of conditions",
		`[1]`:    "filter must be a JSON list of conditions",
		`null`:   "filter must be a JSON list of conditions",
		`[{"a"}`: "filter must be a JSON list of conditions",
	} {
		if _, err := ParseConditions(in); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}

	// Holds, over $T: the text conditions find a span by its id, a span by its row's call and the node by its call.
	l := loadedT()
	obs := Observations(l, "demo")
	matches := []core.TraceTextMatch{{SpanID: tS3, Side: core.TextSideOutput}, {CallID: strings.ToUpper(tS2Row), Side: core.TextSideInput},
		{CallID: tCall, Side: core.TextSideInput}}
	at := func(o Observation) time.Time {
		start, _ := time.Parse(time.RFC3339Nano, o.StartTime)
		return start
	}
	out, in := Condition{Column: "output"}, Condition{Column: "input"}
	for i, want := range []struct{ out, in bool }{{false, false}, {false, true}, {true, false}, {false, false}, {false, false}, {false, false}, {false, true}} {
		if o := obs[i]; out.Holds(l, o, at(o), matches) != want.out || in.Holds(l, o, at(o), matches) != want.in {
			t.Errorf("%s: output %v, input %v, want %+v", o.ID, out.Holds(l, o, at(o), matches), in.Holds(l, o, at(o), matches), want)
		}
	}
	if c := (Condition{Column: "startTime", Operator: ">=", At: ms(1300)}); c.Holds(l, obs[3], at(obs[3]), nil) || !c.Holds(l, obs[4], at(obs[4]), nil) {
		t.Error("startTime >=")
	}
	meta := Condition{Column: "metadata", Key: "bobr.cache_status", Value: "miss"}
	if !meta.Holds(l, obs[6], at(obs[6]), nil) || meta.Holds(l, obs[5], at(obs[5]), nil) {
		t.Error("metadata =")
	}
	if typ := (Condition{Column: "type", Value: "tool"}); !typ.Holds(l, obs[2], at(obs[2]), nil) || typ.Holds(l, obs[1], at(obs[1]), nil) {
		t.Error("type =")
	}
	l.Sum.Sensitive = true
	if meta.Holds(l, obs[6], at(obs[6]), nil) {
		t.Error("metadata = on a sensitive trace")
	}
}
