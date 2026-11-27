// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

// evalTestRequest is items c1 and c2 and questions b2b (boolean), size (choice of small, mid, large) and
// intent (score of low, medium, high).
func evalTestRequest() *EvalRequest {
	return &EvalRequest{
		Items: []EvalItem{
			{ID: "c1", Text: "Acme sells payroll software to mid-size firms."},
			{ID: "c2", JSON: json.RawMessage(`{"name":"Bob's Bakery","founded":1998}`)},
		},
		Questions: []EvalQuestion{
			{ID: "b2b", Kind: EvalBoolean, Instructions: "Does the company sell to businesses?"},
			{ID: "size", Kind: EvalChoice, Instructions: "Company size", Options: []string{"small", "mid", "large"}},
			{ID: "intent", Kind: EvalScore, Instructions: "Buying intent", Levels: []string{"low", "medium", "high"}, Criteria: "high means an open project"},
		},
	}
}

func evalF(f float64) *float64 { return &f }
func evalB(b bool) *bool       { return &b }

// evalTestResponse answers evalTestRequest as the fake vendor does by default.
func evalTestResponse() *EvalResponse {
	answers := func() []EvalAnswer {
		return []EvalAnswer{
			{Question: "b2b", Kind: EvalBoolean, Boolean: evalB(true), Probability: evalF(0.9), Reason: "secret reason"},
			{Question: "size", Kind: EvalChoice, Choice: "small", Probabilities: map[string]float64{"small": 0.7, "mid": 0.15, "large": 0.15}, Confidence: evalF(0.7)},
			{Question: "intent", Kind: EvalScore, Score: evalF(1), Level: "medium", Probabilities: map[string]float64{"low": 0.2, "medium": 0.6, "high": 0.2}},
		}
	}
	return &EvalResponse{Verdicts: []EvalVerdict{{Item: "c1", Answers: answers()}, {Item: "c2", Answers: answers()}}}
}

func TestEvalRequestLimits(t *testing.T) {
	items := func(n int) []EvalItem {
		out := make([]EvalItem, n)
		for i := range out {
			out[i] = EvalItem{ID: fmt.Sprintf("item-%d", i), Text: "x"}
		}
		return out
	}
	questions := func(n int) []EvalQuestion {
		out := make([]EvalQuestion, n)
		for i := range out {
			out[i] = EvalQuestion{ID: fmt.Sprintf("q-%d", i), Kind: EvalBoolean, Instructions: "Is it?"}
		}
		return out
	}
	long := strings.Repeat("é", 129)
	for _, tc := range []struct {
		name string
		edit func(r *EvalRequest)
		want string // "" passes
	}{
		{"valid", func(r *EvalRequest) {}, ""},
		{"100 items and 10 questions", func(r *EvalRequest) { r.Items, r.Questions = items(100), questions(10) }, ""},
		{"128 characters", func(r *EvalRequest) { r.Items[0].ID = strings.Repeat("é", 128) }, ""},
		{"null json", func(r *EvalRequest) { r.Items[0].JSON = json.RawMessage("null") }, ""},
		{"null extra", func(r *EvalRequest) { r.Extra = json.RawMessage("null") }, ""},
		{"no items", func(r *EvalRequest) { r.Items = nil }, "items must hold 1 to 100 items"},
		{"101 items", func(r *EvalRequest) { r.Items = items(101) }, "items must hold 1 to 100 items"},
		{"no questions", func(r *EvalRequest) { r.Questions = nil }, "questions must hold 1 to 32 questions"},
		{"33 questions", func(r *EvalRequest) { r.Questions = questions(33) }, "questions must hold 1 to 32 questions"},
		{"1040 pairs", func(r *EvalRequest) { r.Items, r.Questions = items(40), questions(26) },
			"items times questions must be at most 1000, got 1040"},
		{"empty item id", func(r *EvalRequest) { r.Items[1].ID = "" }, "items[1].id must be 1 to 128 characters, with no control characters"},
		{"long item id", func(r *EvalRequest) { r.Items[1].ID = long }, "items[1].id must be 1 to 128 characters, with no control characters"},
		{"NUL in an item id", func(r *EvalRequest) { r.Items[1].ID = "x\x00" },
			"items[1].id must be 1 to 128 characters, with no control characters"},
		{"item id not UTF-8", func(r *EvalRequest) { r.Items[1].ID = "x\xff" },
			"items[1].id must be 1 to 128 characters, with no control characters"},
		{"U+FFFD in an item id", func(r *EvalRequest) { r.Items[1].ID = "x\uFFFD" }, ""},
		{"repeated item id", func(r *EvalRequest) { r.Items[1].ID = "c1" }, "items[1].id repeats an earlier item's id"},
		{"no content", func(r *EvalRequest) { r.Items[0].Text = "" }, "items[0] must have exactly one of text, json and parts"},
		{"null json only", func(r *EvalRequest) { r.Items[1].JSON = json.RawMessage(" null ") },
			"items[1] must have exactly one of text, json and parts"},
		{"two contents", func(r *EvalRequest) { r.Items[0].JSON = json.RawMessage(`{"a":1}`) },
			"items[0] must have exactly one of text, json and parts"},
		{"document part", func(r *EvalRequest) {
			r.Items[0].Text, r.Items[0].Parts = "", []ContentPart{{Type: PartText, Text: "x"}, {Type: PartDocument, DocumentURL: "https://example.com/a.pdf"}}
		}, "items[0].parts may hold text and image parts only"},
		{"empty question id", func(r *EvalRequest) { r.Questions[2].ID = "" }, "questions[2].id must be 1 to 128 characters, with no control characters"},
		{"long question id", func(r *EvalRequest) { r.Questions[2].ID = long }, "questions[2].id must be 1 to 128 characters, with no control characters"},
		{"tab in a question id", func(r *EvalRequest) { r.Questions[2].ID = "tab\tq" },
			"questions[2].id must be 1 to 128 characters, with no control characters"},
		{"C1 control in a question id", func(r *EvalRequest) { r.Questions[2].ID = "q\u0085" },
			"questions[2].id must be 1 to 128 characters, with no control characters"},
		{"repeated question id", func(r *EvalRequest) { r.Questions[2].ID = "b2b" }, "questions[2].id repeats an earlier question's id"},
		{"unknown kind", func(r *EvalRequest) { r.Questions[0].Kind = "rating" }, "questions[0].kind must be boolean, choice or score"},
		{"no instructions", func(r *EvalRequest) { r.Questions[0].Instructions = " " }, "questions[0].instructions is required"},
		{"one option", func(r *EvalRequest) { r.Questions[1].Options = []string{"small"} },
			"questions[1].options must hold 2 to 32 distinct, non-empty options"},
		{"repeated option", func(r *EvalRequest) { r.Questions[1].Options = []string{"small", "small"} },
			"questions[1].options must hold 2 to 32 distinct, non-empty options"},
		{"empty option", func(r *EvalRequest) { r.Questions[1].Options = []string{"small", ""} },
			"questions[1].options must hold 2 to 32 distinct, non-empty options"},
		{"33 options", func(r *EvalRequest) {
			r.Questions[1].Options = nil
			for i := range 33 {
				r.Questions[1].Options = append(r.Questions[1].Options, fmt.Sprint(i))
			}
		}, "questions[1].options must hold 2 to 32 distinct, non-empty options"},
		{"one level", func(r *EvalRequest) { r.Questions[2].Levels = []string{"low"} },
			"questions[2].levels must hold 2 to 32 distinct, non-empty levels"},
		{"options on a boolean", func(r *EvalRequest) { r.Questions[0].Options = []string{"yes", "no"} },
			"questions[0].options is only for a choice question"},
		{"levels on a choice", func(r *EvalRequest) { r.Questions[1].Levels = []string{"low", "high"} },
			"questions[1].levels is only for a score question"},
		{"extra array", func(r *EvalRequest) { r.Extra = json.RawMessage(`[1]`) }, "extra must be a JSON object"},
		{"extra string", func(r *EvalRequest) { r.Extra = json.RawMessage(`"x"`) }, "extra must be a JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := evalTestRequest()
			tc.edit(r)
			err := CheckEvalRequest(r)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("err %v, want none", err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Fatalf("err %v, want %q", err, tc.want)
			case err != nil && (strings.Contains(err.Error(), "c1") || strings.Contains(err.Error(), "b2b") ||
				strings.Contains(err.Error(), "é") || strings.Contains(err.Error(), "small")):
				t.Fatalf("the message holds the caller's text: %v", err)
			}
		})
	}
}

func TestEvalCheck(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(req *EvalRequest, resp *EvalResponse)
		want  string // "" passes
		allow bool
	}{
		{"valid", func(*EvalRequest, *EvalResponse) {}, "", false},
		{"missing pair", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[1].Answers = r.Verdicts[1].Answers[:2] },
			"item 2 question 3 has no answer", false},
		{"missing item", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts = r.Verdicts[1:] }, "item 1 question 1 has no answer", false},
		{"repeat", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers = append(r.Verdicts[0].Answers, r.Verdicts[0].Answers[1])
		}, "item 1 question 2 is answered twice", false},
		{"repeated verdict", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[1].Item = "c1" }, "item 1 question 1 is answered twice", false},
		{"unknown item", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Item = "c9" },
			"an answer names an item the request does not have", false},
		{"unknown question", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[0].Question = "q9" },
			"an answer names a question the request does not have", false},
		{"kind mismatch", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[1].Kind = EvalBoolean },
			"item 1 question 2: kind is boolean, want choice", false},
		{"long kind", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[1].Kind = strings.Repeat("k", 40) + "\n" },
			"item 1 question 2: kind is " + strings.Repeat("k", 32) + ", want choice", false},
		{"choice outside the options", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[1].Answers[1].Choice = "huge" },
			"item 2 question 2: choice is not one of the options", false},
		{"choice probabilities with another key", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[1].Probabilities = map[string]float64{"small": 0.7, "huge": 0.3}
		}, "item 1 question 2: probabilities has a key that is not an option", false},
		{"confidence above 1", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[1].Confidence = evalF(1.2) },
			"item 1 question 2: confidence must be within 0 and 1", false},
		{"score -0.1", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[2].Score = evalF(-0.1) },
			"item 1 question 3: score -0.1 is outside 0 to 2", false},
		{"score 2.1", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[2].Score = evalF(2.1) },
			"item 1 question 3: score 2.1 is outside 0 to 2", false},
		{"score 2", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[2].Score = evalF(2) }, "", false},
		{"no score", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[2].Score = nil },
			"item 1 question 3: score is required", false},
		{"level outside the levels", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[2].Level = "max" },
			"item 1 question 3: level is not one of the levels", false},
		{"score probabilities with another key", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[2].Probabilities = map[string]float64{"low": 0.5, "max": 0.5}
		}, "item 1 question 3: probabilities has a key that is not a level", false},
		{"sum 0.98", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[1].Probabilities = map[string]float64{"small": 0.5, "mid": 0.48}
		}, "", false},
		{"sum 1.02", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[2].Probabilities = map[string]float64{"low": 0.5, "medium": 0.52}
		}, "", false},
		{"sum 0.97", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[1].Probabilities = map[string]float64{"small": 0.5, "mid": 0.47}
		}, "item 1 question 2: probabilities sum to 0.97, want 1 within 0.02", false},
		{"probability above 1 in a distribution", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[1].Probabilities = map[string]float64{"small": 1.5, "mid": -0.5}
		}, "item 1 question 2: probabilities must be within 0 and 1", false},
		{"boolean true at 0.5", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[0].Probability = evalF(0.5) }, "", false},
		{"boolean true at 0.49", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[0].Probability = evalF(0.49) },
			"item 1 question 1: boolean true disagrees with probability 0.49", false},
		{"boolean false at 0.5", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[0].Boolean, r.Verdicts[0].Answers[0].Probability = evalB(false), evalF(0.5)
		}, "item 1 question 1: boolean false disagrees with probability 0.5", false},
		{"boolean without probability", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[0].Probability = nil }, "", false},
		{"no boolean", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[0].Boolean = nil },
			"item 1 question 1: boolean is required", false},
		{"probability above 1", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[0].Probability = evalF(1.1) },
			"item 1 question 1: probability must be within 0 and 1", false},
		{"NaN", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[0].Probability = evalF(math.NaN()) },
			"item 1 question 1: probability is not a finite number", false},
		{"infinite score", func(_ *EvalRequest, r *EvalResponse) { r.Verdicts[0].Answers[2].Score = evalF(math.Inf(1)) },
			"item 1 question 3: score is not a finite number", false},
		{"NaN in a distribution", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[1].Probabilities = map[string]float64{"small": math.NaN()}
		}, "item 1 question 2: probabilities holds a number that is not finite", false},
		{"abstained, not allowed", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[0] = EvalAnswer{Question: "b2b", Kind: EvalBoolean, Abstained: true}
		}, "item 1 question 1 abstained, which the request does not allow", false},
		{"abstained, allowed", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[0] = EvalAnswer{Question: "b2b", Kind: EvalBoolean, Abstained: true}
		}, "", true},
		{"abstained with the wrong kind", func(_ *EvalRequest, r *EvalResponse) {
			r.Verdicts[0].Answers[0] = EvalAnswer{Question: "b2b", Kind: EvalScore, Abstained: true}
		}, "item 1 question 1: kind is score, want boolean", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, resp := evalTestRequest(), evalTestResponse()
			req.AllowAbstain = tc.allow
			tc.edit(req, resp)
			err := CheckEval(req, resp)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("err %v, want none", err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Fatalf("err %v, want %q", err, tc.want)
			case err != nil && (strings.Contains(err.Error(), "c1") || strings.Contains(err.Error(), "b2b")):
				t.Fatalf("the message names an id: %v", err)
			}
		})
	}
}

func TestEvalVerdictRows(t *testing.T) {
	req, resp := evalTestRequest(), evalTestResponse()
	resp.Verdicts[1].Answers[0] = EvalAnswer{Question: "b2b", Kind: EvalBoolean, Abstained: true, Reason: "no idea"}
	resp.Verdicts[1].Answers[1].Choice, resp.Verdicts[1].Answers[1].Probabilities = "mid", nil
	// The answers out of order: the rows come in request order.
	resp.Verdicts[0].Answers[0], resp.Verdicts[0].Answers[2] = resp.Verdicts[0].Answers[2], resp.Verdicts[0].Answers[0]
	resp.Verdicts[0], resp.Verdicts[1] = resp.Verdicts[1], resp.Verdicts[0]

	rows := EvalVerdictRows(req, resp)
	if len(rows) != 6 {
		t.Fatalf("%d rows, want 6: %+v", len(rows), rows)
	}
	num := func(p *float64) string {
		if p == nil {
			return "-"
		}
		return fmt.Sprint(*p)
	}
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprintf("%s/%s %s %q num=%s p=%s c=%s abstained=%t %s", r.ItemID, r.QuestionID, r.Kind,
			r.ValueText, num(r.ValueNum), num(r.Probability), num(r.Confidence), r.Abstained, r.Source))
	}
	want := []string{
		`c1/b2b boolean "" num=1 p=0.9 c=- abstained=false vendor`,
		`c1/size choice "small" num=- p=0.7 c=0.7 abstained=false vendor`,
		`c1/intent score "medium" num=1 p=- c=- abstained=false vendor`,
		`c2/b2b boolean "" num=- p=- c=- abstained=true vendor`,
		`c2/size choice "mid" num=- p=- c=0.7 abstained=false vendor`,
		`c2/intent score "medium" num=1 p=- c=- abstained=false vendor`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "reason") || strings.Contains(string(b), "no idea") || strings.Contains(string(b), "Acme") {
		t.Fatalf("the rows hold text: %s", b)
	}

	resp.Verdicts[0].Answers[0] = EvalAnswer{Question: "b2b", Kind: EvalBoolean, Boolean: evalB(false), Probability: evalF(0.2)}
	resp.ProbabilitySource = ProbabilityStated
	rows = EvalVerdictRows(req, resp)
	if r := rows[3]; r.Source != ProbabilityStated || r.ValueNum == nil || *r.ValueNum != 0 || *r.Probability != 0.2 {
		t.Fatalf("stated row %+v", r)
	}
}
