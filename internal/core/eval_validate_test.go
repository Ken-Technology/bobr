// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// validateRow is one spec and the field its one problem names; "" means the spec is valid.
type validateRow struct {
	name  string
	spec  string
	field string
}

// checkValidate decodes each row as kind and checks it answers exactly one problem on the row's field, or none.
func checkValidate(t *testing.T, kind Kind, rows []validateRow) {
	t.Helper()
	for _, r := range rows {
		_, err := DecodeSpec(kind, json.RawMessage(r.spec))
		if r.field == "" {
			if err != nil {
				t.Errorf("%s: %v, want no problem", r.name, err)
			}
			continue
		}
		got := specProblems(t, kind, err)
		if len(got) != 1 || !strings.HasPrefix(got[0], r.field+": ") {
			t.Errorf("%s: problems %q, want one on %s", r.name, got, r.field)
		}
	}
}

// specProblems splits a DecodeSpec error into its problems.
func specProblems(t *testing.T, kind Kind, err error) []string {
	t.Helper()
	prefix := "invalid " + string(kind) + " spec: "
	if err == nil || !strings.HasPrefix(err.Error(), prefix) {
		return []string{"error: " + errString(err)}
	}
	return strings.Split(strings.TrimPrefix(err.Error(), prefix), "; ")
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

// criterion is a valid criterion named name, with extra fields spliced in.
func criterion(name, extra string) string {
	return `{"name":"` + name + `","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":0}]` + extra + `}`
}

func TestRubricValidate(t *testing.T) {
	ok := criterion("helpful", "")
	checkValidate(t, KindRubric, []validateRow{
		{"every default zero", `{"criteria":[` + criterion("helpful", `,"weight":0`) + `]}`, ""},
		{"a full rubric", `{"instructions":"i","criteria":[` + ok + `,` + criterion("polite", `,"ordinal":true,"weight":2`) + `],` +
			`"codes":[{"key":"invented_fact"},{"key":"rude"}],"calibration":{"min_labels":0,"min_kappa":-1,"double_label_share":1}}`, ""},
		{"no criteria", `{"criteria":[]}`, "criteria"},
		{"criteria absent", `{}`, "criteria"},
		{"a bad criterion name", `{"criteria":[` + criterion("Bad Name", "") + `]}`, "criteria[0].name"},
		{"no criterion name", `{"criteria":[` + criterion("", "") + `]}`, "criteria[0].name"},
		{"two criteria with one name", `{"criteria":[` + ok + `,` + ok + `]}`, "criteria[1].name"},
		{"one choice", `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":1}]}]}`, "criteria[0].choices"},
		{"two choices with one key", `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":1},{"key":"yes","score":0}]}]}`,
			"criteria[0].choices[1].key"},
		{"a bad choice key", `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"Yes!","score":1},{"key":"no","score":0}]}]}`,
			"criteria[0].choices[0].key"},
		{"a score of 1.5", `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":1.5}]}]}`,
			"criteria[0].choices[1].score"},
		{"a score below 0", `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":-0.1},{"key":"no","score":0}]}]}`,
			"criteria[0].choices[0].score"},
		{"weight -1", `{"criteria":[` + criterion("helpful", `,"weight":-1`) + `]}`, "criteria[0].weight"},
		{"a code key twice", `{"criteria":[` + ok + `],"codes":[{"key":"rude"},{"key":"rude"}]}`, "codes[1].key"},
		{"a bad code key", `{"criteria":[` + ok + `],"codes":[{"key":""}]}`, "codes[0].key"},
		{"min_labels -1", `{"criteria":[` + ok + `],"calibration":{"min_labels":-1}}`, "calibration.min_labels"},
		{"min_kappa 1.5", `{"criteria":[` + ok + `],"calibration":{"min_kappa":1.5}}`, "calibration.min_kappa"},
		{"double_label_share 2", `{"criteria":[` + ok + `],"calibration":{"double_label_share":2}}`, "calibration.double_label_share"},
	})

	_, err := DecodeSpec(KindRubric, json.RawMessage(
		`{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":1.5}]}]}`))
	if want := "invalid rubric spec: criteria[0].choices[1].score: must be between 0 and 1, got 1.5"; errString(err) != want {
		t.Errorf("a score of 1.5: got %q, want %q", errString(err), want)
	}
}

func TestJudgeValidate(t *testing.T) {
	checkValidate(t, KindJudge, []validateRow{
		{"a model judge", `{"rubric":"helpful","kind":"classify","model":"judge-1","thinking":"low","max_tokens":400,"temperature":0}`, ""},
		{"a runner judge", `{"rubric":"helpful","kind":"classify","runner":"claude/sonnet"}`, ""},
		{"a panel judge", `{"rubric":"helpful","kind":"pairwise","panel":["judge-1","small-1"],"temperature":2}`, ""},
		{"a panel of 5", `{"rubric":"helpful","kind":"classify","panel":["m1","m2","m3","m4","m5"]}`, ""},
		{"no rubric", `{"kind":"classify","model":"judge-1"}`, "rubric"},
		{"a bad rubric name", `{"rubric":"Helpful","kind":"classify","model":"judge-1"}`, "rubric"},
		{"kind grade", `{"rubric":"helpful","kind":"grade","model":"judge-1"}`, "kind"},
		{"no kind", `{"rubric":"helpful","model":"judge-1"}`, "kind"},
		{"model and panel", `{"rubric":"helpful","kind":"classify","model":"judge-1","panel":["judge-1","small-1"]}`, "model"},
		{"model and runner", `{"rubric":"helpful","kind":"classify","model":"judge-1","runner":"claude/sonnet"}`, "model"},
		{"none of the three", `{"rubric":"helpful","kind":"classify"}`, "model"},
		{"a bad model name", `{"rubric":"helpful","kind":"classify","model":"Judge 1"}`, "model"},
		{"a panel of 1", `{"rubric":"helpful","kind":"classify","panel":["judge-1"]}`, "panel"},
		{"a panel of 6", `{"rubric":"helpful","kind":"classify","panel":["m1","m2","m3","m4","m5","m6"]}`, "panel"},
		{"a panel with one model twice", `{"rubric":"helpful","kind":"classify","panel":["judge-1","judge-1"]}`, "panel[1]"},
		{"a panel with a bad name", `{"rubric":"helpful","kind":"classify","panel":["judge-1",""]}`, "panel[1]"},
		{"runner claude", `{"rubric":"helpful","kind":"classify","runner":"claude"}`, "runner"},
		{"runner with two slashes", `{"rubric":"helpful","kind":"classify","runner":"claude/sonnet/4"}`, "runner"},
		{"runner with an empty part", `{"rubric":"helpful","kind":"classify","runner":"claude/"}`, "runner"},
		{"runner in capitals", `{"rubric":"helpful","kind":"classify","runner":"Claude/sonnet"}`, "runner"},
		{"thinking extreme", `{"rubric":"helpful","kind":"classify","model":"judge-1","thinking":"extreme"}`, "thinking"},
		{"max_tokens -1", `{"rubric":"helpful","kind":"classify","model":"judge-1","max_tokens":-1}`, "max_tokens"},
		{"temperature 3", `{"rubric":"helpful","kind":"classify","model":"judge-1","temperature":3}`, "temperature"},
		{"temperature below 0", `{"rubric":"helpful","kind":"classify","model":"judge-1","temperature":-0.5}`, "temperature"},
	})

	_, err := DecodeSpec(KindJudge, json.RawMessage(`{"rubric":"helpful","kind":"classify"}`))
	if want := "invalid judge spec: model: must set exactly one of model, runner and panel"; errString(err) != want {
		t.Errorf("none of the three: got %q, want %q", errString(err), want)
	}
}

// suite is a valid suite with the scorers and the extra fields spliced in.
func suite(scorers, extra string) string {
	return `{"operation":"support.reply","dataset":"support-gold","scorers":[` + scorers + `]` + extra + `}`
}

func TestSuiteValidate(t *testing.T) {
	re := `{"name":"non-empty","type":"regex","pattern":"\\S"}`
	checkValidate(t, KindSuite, []validateRow{
		{"every default zero", suite(re, `,"item_pass":0,"repeats":0,"cap_usd":0,"gate":{"min_n":0},"floor":0`), ""},
		{"every scorer type with its fields", suite(re+`,`+
			`{"name":"same","type":"exact","value":"x","required":true},{"name":"same-as-expected","type":"exact"},`+
			`{"name":"has","type":"contains","value":"x"},{"name":"json","type":"json_valid","weight":2},`+
			`{"name":"shape","type":"json_schema","schema":{"type":"object"}},{"name":"all-fields","type":"json_fields"},`+
			`{"name":"some-fields","type":"json_fields","fields":["a","b.c"]},{"name":"score","type":"numeric","min":-1,"max":5},`+
			`{"name":"open","type":"numeric","max":5},{"name":"short","type":"length","min":0,"max":10},{"name":"helpful","type":"judge","judge":"helpful"},`+
			`{"name":"vs","type":"pairwise","judge":"helpful-pair","sufficient":true}`,
			`,"item_pass":1,"repeats":10,"cap_usd":2,"gate":{"split":"dev","max_drop":1,"min":0,"min_n":5,"max_grader_errors":1,"max_errors":0,`+
				`"max_cost_usd":0.5,"max_latency_ms":2000,"sample":10,"seed":-3},"online":{"share":1,"every":"1m","label_per_day":0},`+
				`"default":true,"promotes":["support.reply","support.draft"],"floor":1`), ""},
		{"gate split all", suite(re, `,"gate":{"split":"all"}`), ""},
		{"gate split holdout", suite(re, `,"gate":{"split":"holdout"}`), ""},
		{"no operation", `{"dataset":"support-gold","scorers":[` + re + `]}`, "operation"},
		{"a bad operation name", `{"operation":"Support reply","dataset":"support-gold","scorers":[` + re + `]}`, "operation"},
		{"no dataset", `{"operation":"support.reply","scorers":[` + re + `]}`, "dataset"},
		{"no scorers", suite("", ""), "scorers"},
		{"a scorer type regexp", suite(`{"name":"non-empty","type":"regexp","pattern":"\\S"}`, ""), "scorers[0].type"},
		{"no scorer type", suite(`{"name":"non-empty"}`, ""), "scorers[0].type"},
		{"a bad scorer name", suite(`{"name":"Non Empty","type":"regex","pattern":"\\S"}`, ""), "scorers[0].name"},
		{"two scorers with one name", suite(re+`,`+re, ""), "scorers[1].name"},
		{"weight -1", suite(`{"name":"non-empty","type":"regex","pattern":"\\S","weight":-1}`, ""), "scorers[0].weight"},
		{"a regex scorer with no pattern", suite(`{"name":"non-empty","type":"regex"}`, ""), "scorers[0].pattern"},
		{"a pattern that does not compile", suite(`{"name":"non-empty","type":"regex","pattern":"("}`, ""), "scorers[0].pattern"},
		{"a json_schema scorer with schema [1]", suite(`{"name":"shape","type":"json_schema","schema":[1]}`, ""), "scorers[0].schema"},
		{"a json_schema scorer with no schema", suite(`{"name":"shape","type":"json_schema"}`, ""), "scorers[0].schema"},
		{"a json_fields scorer with an empty field", suite(`{"name":"f","type":"json_fields","fields":["a",""]}`, ""), "scorers[0].fields[1]"},
		{"a judge scorer with no judge", suite(`{"name":"helpful","type":"judge"}`, ""), "scorers[0].judge"},
		{"a pairwise scorer with a bad judge name", suite(`{"name":"vs","type":"pairwise","judge":"Helpful Pair"}`, ""), "scorers[0].judge"},
		{"pattern on an exact scorer", suite(`{"name":"same","type":"exact","pattern":"x"}`, ""), "scorers[0].pattern"},
		{"value on a regex scorer", suite(`{"name":"non-empty","type":"regex","pattern":"\\S","value":"x"}`, ""), "scorers[0].value"},
		{"schema on a json_valid scorer", suite(`{"name":"json","type":"json_valid","schema":{}}`, ""), "scorers[0].schema"},
		{"fields on a judge scorer", suite(`{"name":"helpful","type":"judge","judge":"helpful","fields":["a"]}`, ""), "scorers[0].fields"},
		{"min on a contains scorer", suite(`{"name":"has","type":"contains","min":1}`, ""), "scorers[0].min"},
		{"max on a json_fields scorer", suite(`{"name":"f","type":"json_fields","max":1}`, ""), "scorers[0].max"},
		{"judge on a numeric scorer", suite(`{"name":"n","type":"numeric","judge":"helpful"}`, ""), "scorers[0].judge"},
		{"a numeric scorer with min 5 and max 2", suite(`{"name":"n","type":"numeric","min":5,"max":2}`, ""), "scorers[0].min"},
		{"a length scorer with min 5 and max 2", suite(`{"name":"short","type":"length","min":5,"max":2}`, ""), "scorers[0].min"},
		{"a length scorer with min -1", suite(`{"name":"short","type":"length","min":-1}`, ""), "scorers[0].min"},
		{"a length scorer with max -1", suite(`{"name":"short","type":"length","max":-1}`, ""), "scorers[0].max"},
		{"item_pass 1.5", suite(re, `,"item_pass":1.5`), "item_pass"},
		{"item_pass below 0", suite(re, `,"item_pass":-0.5`), "item_pass"},
		{"repeats 11", suite(re, `,"repeats":11`), "repeats"},
		{"repeats -1", suite(re, `,"repeats":-1`), "repeats"},
		{"cap_usd -1", suite(re, `,"cap_usd":-1`), "cap_usd"},
		{"cap_usd above 1000000", suite(re, `,"cap_usd":1000001`), "cap_usd"},
		{"gate split train", suite(re, `,"gate":{"split":"train"}`), "gate.split"},
		{"gate max_drop 2", suite(re, `,"gate":{"max_drop":2}`), "gate.max_drop"},
		{"gate min 2", suite(re, `,"gate":{"min":2}`), "gate.min"},
		{"gate max_grader_errors -0.1", suite(re, `,"gate":{"max_grader_errors":-0.1}`), "gate.max_grader_errors"},
		{"gate max_errors 1.5", suite(re, `,"gate":{"max_errors":1.5}`), "gate.max_errors"},
		{"gate min_n -1", suite(re, `,"gate":{"min_n":-1}`), "gate.min_n"},
		{"gate max_cost_usd -1", suite(re, `,"gate":{"max_cost_usd":-1}`), "gate.max_cost_usd"},
		{"gate max_latency_ms -1", suite(re, `,"gate":{"max_latency_ms":-1}`), "gate.max_latency_ms"},
		{"gate sample -1", suite(re, `,"gate":{"sample":-1}`), "gate.sample"},
		{"floor 1.5", suite(re, `,"floor":1.5`), "floor"},
		{"online share 0", suite(re, `,"online":{"share":0,"every":"1h"}`), "online.share"},
		{"online share 1.5", suite(re, `,"online":{"share":1.5,"every":"1h"}`), "online.share"},
		{"online every 30s", suite(re, `,"online":{"share":0.1,"every":"30s"}`), "online.every"},
		{"online every soon", suite(re, `,"online":{"share":0.1,"every":"soon"}`), "online.every"},
		{"online label_per_day -1", suite(re, `,"online":{"share":0.1,"every":"1h","label_per_day":-1}`), "online.label_per_day"},
		{"promotes a twice", suite(re, `,"promotes":["a","a"]`), "promotes[1]"},
		{"promotes an empty name", suite(re, `,"promotes":[""]`), "promotes[0]"},
	})

	_, err := DecodeSpec(KindSuite, json.RawMessage(`{"dataset":"support-gold","scorers":[`+re+`]}`))
	if want := "invalid suite spec: operation: required on a call suite"; errString(err) != want {
		t.Errorf("no operation: got %q, want %q", errString(err), want)
	}
	_, err = DecodeSpec(KindSuite, json.RawMessage(suite(`{"name":"same","type":"exact","pattern":"x"}`, "")))
	if want := "invalid suite spec: scorers[0].pattern: only a regex scorer reads pattern"; errString(err) != want {
		t.Errorf("pattern on an exact scorer: got %q, want %q", errString(err), want)
	}
	_, err = DecodeSpec(KindSuite, json.RawMessage(suite(`{"name":"has","type":"json_valid","value":"x"}`, "")))
	if want := "invalid suite spec: scorers[0].value: only an exact or contains scorer reads value"; errString(err) != want {
		t.Errorf("value on a json_valid scorer: got %q, want %q", errString(err), want)
	}
	// A bad pattern is named, never quoted: a pattern may hold text from the cases.
	_, err = DecodeSpec(KindSuite, json.RawMessage(suite(`{"name":"non-empty","type":"regex","pattern":"secret-text("}`, "")))
	if want := "invalid suite spec: scorers[0].pattern: does not compile"; errString(err) != want {
		t.Errorf("a pattern that does not compile: got %q, want %q", errString(err), want)
	}
}

// TestEvalSpecsCollectEveryProblem: a spec with several problems answers one error naming each, in field order.
func TestEvalSpecsCollectEveryProblem(t *testing.T) {
	_, err := DecodeSpec(KindSuite, json.RawMessage(`{"dataset":"support-gold","scorers":[{"name":"n","type":"regex","pattern":"x"}],`+
		`"repeats":11,"floor":1.5}`))
	want := "invalid suite spec: repeats: must be between 0 and 10, got 11; floor: must be between 0 and 1, got 1.5; operation: required on a call suite"
	if errString(err) != want {
		t.Errorf("got %q, want %q", errString(err), want)
	}
	_, err = DecodeSpec(KindJudge, json.RawMessage(`{"kind":"grade","model":"judge-1","temperature":3}`))
	if got := specProblems(t, KindJudge, err); len(got) != 3 || !strings.HasPrefix(got[0], "rubric: ") ||
		!strings.HasPrefix(got[1], "kind: ") || !strings.HasPrefix(got[2], "temperature: ") {
		t.Errorf("a judge with three problems: got %q", got)
	}
}

// TestEvalExampleSpecsStillDecode: the contract's example specs (eval_test.go) pass the checks.
func TestEvalExampleSpecsStillDecode(t *testing.T) {
	for kind, spec := range evSpecs {
		if _, err := DecodeSpec(kind, json.RawMessage(spec)); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

// TestTraceSuiteValidate: the subject rules a suite and a rubric meet through ValidateEvalSubject (task 75).
func TestTraceSuiteValidate(t *testing.T) {
	// Every document of examples/traces/agent-evals.yaml validates.
	b, err := os.ReadFile("../../examples/traces/agent-evals.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dec, n := yaml.NewDecoder(bytes.NewReader(b)), 0
	for ; ; n++ {
		var doc struct {
			Kind string         `yaml:"kind"`
			Name string         `yaml:"name"`
			Spec map[string]any `yaml:"spec"`
		}
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		spec, err := json.Marshal(doc.Spec)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeSpec(Kind(doc.Kind), spec); err != nil {
			t.Errorf("%s %s: %v", doc.Kind, doc.Name, err)
		}
	}
	if n != 8 {
		t.Errorf("agent-evals.yaml has %d documents, want 8", n)
	}

	tr := func(scorers, extra string) string {
		return `{"subject":"trace","scorers":[` + scorers + `]` + extra + `}`
	}
	loops := `{"name":"loops","type":"trace_loops"}`
	checkValidate(t, KindSuite, []validateRow{
		{"a trace suite with no dataset", tr(loops, ""), ""},
		{"a session suite with a dataset", `{"subject":"session","dataset":"sessions","scorers":[` + loops + `]}`, ""},
		{"a trace suite with a bad dataset name", tr(loops, `,"dataset":"Agent Gold"`), "dataset"},
		{"a call suite with no dataset", `{"operation":"support.reply","scorers":[{"name":"n","type":"regex","pattern":"x"}]}`, "dataset"},
		{"a trace suite with an operation", tr(loops, `,"operation":"support.reply"`), "operation"},
		{"pattern on trace_tools", tr(`{"name":"t","type":"trace_tools","tools":["refund"],"pattern":"x"}`, ""), "scorers[0].pattern"},
		{"judge on trace_limits", tr(`{"name":"l","type":"trace_limits","limits":{"max_errors":0},"judge":"j"}`, ""), "scorers[0].judge"},
		{"a call suite with a trace_loops scorer", suite(loops, ""), "scorers[0].type"},
		{"settle 5s", tr(loops, `,"online":{"share":1,"every":"1m","settle":"5s"}`), "online.settle"},
		{"tools on a regex scorer", suite(`{"name":"n","type":"regex","pattern":"x","tools":["refund"]}`, ""), "scorers[0].tools"},
	})
	for _, c := range []struct{ spec, want string }{
		{tr(loops, `,"operation":"support.reply"`), "operation: a trace suite names no operation"},
		{tr(`{"name":"t","type":"trace_tools","tools":["refund"],"pattern":"x"}`, ""), "scorers[0].pattern: only a regex scorer reads pattern"},
		{suite(loops, ""), "scorers[0].type: trace_loops reads a trace: the suite's subject must be trace or session"},
		{tr(loops, `,"online":{"share":1,"every":"1m","settle":"5s"}`), "online.settle: must be from 10s to 24h, got 5s"},
	} {
		_, err := DecodeSpec(KindSuite, json.RawMessage(c.spec))
		if want := "invalid suite spec: " + c.want; errString(err) != want {
			t.Errorf("%s: got %q, want %q", c.spec, errString(err), want)
		}
	}
	_, err = DecodeSpec(KindRubric, json.RawMessage(`{"subject":"span","criteria":[`+criterion("helpful", "")+`]}`))
	if want := `invalid rubric spec: subject: must be call, trace or session, got "span"`; errString(err) != want {
		t.Errorf("a rubric of subject span: got %q, want %q", errString(err), want)
	}
}

// Each test spend cap of the settings is 0 to 1,000,000 USD; a larger one would not fit the counters.
// tests.output_days and tests.imported_output_days are 0 to 36,500 days, which keeps every expiry a database time.
func TestTestSettingsValidation(t *testing.T) {
	got := decodes(t, KindSettings, `{"tests":{"run_cap_usd":1000000,"daily_cap_usd":0,"playground_daily_cap_usd":5,"output_days":36500,"imported_output_days":36500}}`).(*SettingsSpec)
	if got.Tests == nil || got.Tests.RunCapUSD != 1000000 || got.Tests.PlaygroundDailyCapUSD != 5 || got.Tests.OutputDays != 36500 ||
		got.Tests.ImportedOutputDays == nil || *got.Tests.ImportedOutputDays != 36500 {
		t.Errorf("decoded %+v", got.Tests)
	}
	// imported_output_days tells absent apart from 0: absent follows output_days, 0 keeps imported outputs forever.
	for spec, want := range map[string]*int{`{"tests":{"output_days":7}}`: nil, `{"tests":{"imported_output_days":0}}`: new(0)} {
		got := decodes(t, KindSettings, spec).(*SettingsSpec)
		if d := got.Tests.ImportedOutputDays; (d == nil) != (want == nil) || (d != nil && *d != *want) {
			t.Errorf("%s: imported_output_days %v, want %v", spec, d, want)
		}
	}
	for _, c := range []struct{ tests, want string }{
		{`{"run_cap_usd":1e12}`, "tests.run_cap_usd: must be between 0 and 1000000, got 1e+12"},
		{`{"daily_cap_usd":1000000.5}`, "tests.daily_cap_usd: must be between 0 and 1000000, got 1.0000005e+06"},
		{`{"playground_daily_cap_usd":-1}`, "tests.playground_daily_cap_usd: must be between 0 and 1000000, got -1"},
		{`{"output_days":-1}`, "tests.output_days: must be from 0 to 36500, got -1"},
		{`{"output_days":36501}`, "tests.output_days: must be from 0 to 36500, got 36501"},
		{`{"output_days":200000000}`, "tests.output_days: must be from 0 to 36500, got 200000000"},
		{`{"imported_output_days":-1}`, "tests.imported_output_days: must be from 0 to 36500, got -1"},
		{`{"imported_output_days":36501}`, "tests.imported_output_days: must be from 0 to 36500, got 36501"},
	} {
		refused(t, KindSettings, `{"tests":`+c.tests+`}`, c.want)
	}
}
