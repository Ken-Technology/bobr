// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// TestEvalShowPrintsTested: bobr eval show prints what the run tested - the data, each side, each check and the bar.
func TestEvalShowPrintsTested(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	body := `{"id":"r1","kind":"run","suite":"smoke","status":"done","spent_usd":0,"cap_usd":1,"tested":{
		"operation":"support.reply","dataset":"gold","dataset_as_of":"2026-12-10T09:00:00Z","split":"dev","cases":33,
		"dataset_cases":120,"repeats":1,"item_pass":0.5,
		"gate":{"split":"holdout","max_drop":0.02,"min":0.8,"min_n":20,"max_grader_errors":0.1,"max_errors":0.1},
		"checks":[
			{"name":"good","type":"regex","kind":"code","says":"the answer matches \"^GOOD\"","required":true,"sufficient":false,"counts":true},
			{"name":"helpful","type":"judge","kind":"judge","says":"judge helpful asks: Does the reply answer the question?",
				"required":false,"sufficient":false,"judge":"helpful","judge_version":2,"judge_status":"advisory","judge_models":["large-1"],"counts":false},
			{"name":"versus","type":"pairwise","kind":"judge","says":"judge versus compares the answer with the baseline's",
				"required":false,"sufficient":false,"judge":"versus","judge_version":1,"judge_status":"gate","counts":false}],
		"sides":[
			{"candidate":"stable","role":"baseline","kind":"stable","ran":{"source":"gateway","variant":"default","model":"small-1",
				"model_version":3,"thinking":"low","thinking_sent":"low","prompt":"support-reply","prompt_version":4,"max_tokens":400}},
			{"candidate":"variant:deep","role":"candidate","kind":"variant","ran":{"source":"gateway","variant":"deep","model":"large-1",
				"thinking":"high","thinking_sent":"medium","prompt":"support-reply","prompt_version":5,"prompt_label":"beta",
				"temperature":0.2,"vendors":["fake-a","fake-b"]}},
			{"candidate":"recorded","role":"candidate","kind":"recorded","ran":{"source":"recorded"}},
			{"candidate":"model:large-2","role":"candidate","kind":"settings","ran":{"source":"gateway","error":"model large-2 does not exist"}},
			{"candidate":"model:large-1","role":"candidate","kind":"settings"}]}}`
	var out bytes.Buffer
	if err := show.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "tested: operation support.reply, dataset gold, 33 of 120 cases, split dev, as of 2026-12-10, 1 repeat\n" +
		"sides:\n" +
		"  baseline stable: variant default, small-1 v3, thinking low, prompt support-reply v4, max tokens 400\n" +
		"  candidate variant:deep: variant deep, large-1, thinking high (sent medium), prompt support-reply v5 (label beta), temperature 0.2, vendors fake-a then fake-b\n" +
		"  candidate recorded: the answers recorded on each case\n" +
		"  candidate model:large-2: could not be resolved at start: model large-2 does not exist\n" +
		"  candidate model:large-1: not recorded\n" +
		"checks:\n" +
		"  good (code, required): the answer matches \"^GOOD\"\n" +
		"  helpful (judge helpful v2 on large-1, advisory: shown, not counted): judge helpful asks: Does the reply answer the question?\n" +
		"  versus (judge versus v1, shown, never counted): judge versus compares the answer with the baseline's\n" +
		"bar: a case passes at 0.500; the gate reads split holdout, at least 20 cases, a drop of at most 0.020, min 0.800, at most 10% grader errors and 10% errors\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("eval show printed\n%s\nwant it to hold\n%s", out.String(), want)
	}
	if !strings.HasPrefix(out.String(), "run r1  kind run  suite smoke  status done\n") {
		t.Errorf("eval show does not start with the run's line:\n%s", out.String())
	}
}

// TestEvalShowWithoutTested: a run answer with no tested prints no tested lines.
func TestEvalShowWithoutTested(t *testing.T) {
	show, _, _ := catalog.Find([]string{"eval", "show"})
	var out bytes.Buffer
	if err := show.Print(&out, []byte(`{"id":"r1","kind":"run","status":"done","spent_usd":0,"cap_usd":1}`)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "tested:") || strings.Contains(out.String(), "bar:") {
		t.Errorf("eval show printed tested lines with no tested:\n%s", out.String())
	}
}

// TestEvalShowSaysAGateThatAllowsNoDrop: a gate with max_drop 0 reads "no drop allowed" on the bar line.
func TestEvalShowSaysAGateThatAllowsNoDrop(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	body := `{"id":"r1","kind":"run","suite":"smoke","status":"done","spent_usd":0,"cap_usd":1,"tested":{
		"operation":"support.reply","dataset":"gold","split":"holdout","cases":20,"dataset_cases":20,"repeats":1,"item_pass":0.5,
		"gate":{"split":"holdout","max_drop":0,"min_n":20},"checks":[],"sides":[]}}`
	var out bytes.Buffer
	if err := show.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if want := "the gate reads split holdout, at least 20 cases, no drop allowed\n"; !strings.Contains(out.String(), want) {
		t.Errorf("eval show printed\n%s\nwant it to hold %q", out.String(), want)
	}
}

// TestEvalShowSaysALevelIsNotSent: a side whose model has no thinking control asked a level and was sent none; its
// line says so.
func TestEvalShowSaysALevelIsNotSent(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	body := `{"id":"r1","kind":"run","suite":"smoke","status":"done","spent_usd":0,"cap_usd":1,"tested":{
		"operation":"support.reply","dataset":"gold","split":"dev","cases":3,"repeats":1,"checks":[],
		"sides":[{"candidate":"stable","role":"baseline","kind":"stable","ran":{"source":"gateway","variant":"default","model":"small-2","thinking":"low"}}]}}`
	var out bytes.Buffer
	if err := show.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if want := "  baseline stable: variant default, small-2, thinking low (not sent)\n"; !strings.Contains(out.String(), want) {
		t.Errorf("no line %q in:\n%s", want, out.String())
	}
}

// TestEvalShowWordsEachThinkingLine: a side's thinking reads as asked, with what was sent when it differs, "not
// sent" when nothing was, and only the level sent for a side that asked none. Asking none of a model with no
// thinking control is what its calls get anyway, so that line says nothing more, as the Operations list does.
func TestEvalShowWordsEachThinkingLine(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	for _, c := range []struct{ ran, want string }{
		{`"thinking":"low","thinking_sent":"low"`, "small-2, thinking low\n"},
		{`"thinking":"max","thinking_sent":"high"`, "small-2, thinking max (sent high)\n"},
		{`"thinking":"low"`, "small-2, thinking low (not sent)\n"},
		{`"thinking":"none"`, "small-2, thinking none\n"},
		{`"thinking_sent":"low"`, "small-2, thinking sent low\n"},
		{`"max_tokens":400`, "small-2, max tokens 400\n"},
	} {
		body := `{"id":"r1","kind":"run","suite":"smoke","status":"done","spent_usd":0,"cap_usd":1,"tested":{
			"operation":"support.reply","dataset":"gold","split":"dev","cases":3,"repeats":1,"checks":[],
			"sides":[{"candidate":"stable","role":"baseline","kind":"stable","ran":{"source":"gateway","variant":"default","model":"small-2",` + c.ran + `}}]}}`
		var out bytes.Buffer
		if err := show.Print(&out, []byte(body)); err != nil {
			t.Fatal(err)
		}
		if want := "  baseline stable: variant default, " + c.want; !strings.Contains(out.String(), want) {
			t.Errorf("ran {%s}: no line %q in:\n%s", c.ran, want, out.String())
		}
	}
}
