// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The promptfoo importer reads the file `promptfoo eval -o results.json` writes, version 2 or 3. The
// field names follow promptfoo's src/types (MIT, see NOTICE). It keeps outputs and scores only: a
// test's description and vars never become a case.

func init() { Register("promptfoo", promptfoo{}) }

type promptfoo struct{}

// extErrorKind is the error kind of a result that failed in the tool it came from.
const extErrorKind = "imported_error"

type pfFile struct {
	EvalID  string          `json:"evalId"`
	Results json.RawMessage `json:"results"`
}

type pfResult struct {
	PromptIdx int             `json:"promptIdx"`
	TestIdx   *int            `json:"testIdx"`
	Provider  json.RawMessage `json:"provider"`
	Response  *struct {
		Output json.RawMessage `json:"output"`
		Cost   *float64        `json:"cost"`
	} `json:"response"`
	Error         json.RawMessage `json:"error"`
	FailureReason int             `json:"failureReason"`
	Score         *float64        `json:"score"`
	LatencyMs     float64         `json:"latencyMs"`
	Cost          *float64        `json:"cost"`
	GradingResult *pfGrade        `json:"gradingResult"`
}

type pfGrade struct {
	Pass             bool      `json:"pass"`
	Score            *float64  `json:"score"`
	Reason           string    `json:"reason"`
	ComponentResults []pfGrade `json:"componentResults"`
	Assertion        *struct {
		Type   string `json:"type"`
		Metric string `json:"metric"`
	} `json:"assertion"`
}

// pfFailureError is promptfoo's ResultFailureReason.ERROR.
const pfFailureError = 2

func (promptfoo) Read(_ context.Context, in Input) (*Batch, error) {
	if in.Map != nil {
		return nil, errors.New("the promptfoo format takes no map")
	}
	var f pfFile
	if err := json.Unmarshal(in.File, &f); err != nil {
		return nil, extDecodeErr(err, "not a promptfoo results file")
	}
	list, place := f.Results, "results"
	switch extFirst(list) {
	case 0:
		return nil, errors.New("results: missing")
	case '{':
		var summary struct {
			Results json.RawMessage `json:"results"`
		}
		if err := json.Unmarshal(list, &summary); err != nil || extFirst(summary.Results) != '[' {
			return nil, errors.New("results.results: not a list")
		}
		list, place = summary.Results, "results.results"
	case '[':
	default:
		return nil, errors.New("results: not a list or an object")
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(list, &raws); err != nil {
		return nil, errors.New(place + ": not a list")
	}
	rs := make([]pfResult, len(raws))
	prompts := map[int]bool{}
	for i, raw := range raws {
		if err := json.Unmarshal(raw, &rs[i]); err != nil {
			return nil, fmt.Errorf("result %d: %w", i, extDecodeErr(err, "not a promptfoo result"))
		}
		prompts[rs[i].PromptIdx] = true
	}

	run := Run{Name: f.EvalID}
	if run.Name == "" {
		run.Name = "promptfoo"
	}
	seen := map[string]bool{}
	repeats := map[[2]string]int{}
	for i, r := range rs {
		if r.TestIdx == nil {
			return nil, fmt.Errorf("result %d: testIdx: missing", i)
		}
		cand := pfProvider(r.Provider)
		if cand == "" {
			return nil, fmt.Errorf("result %d: provider: missing", i)
		}
		if len(prompts) > 1 {
			cand += "#" + strconv.Itoa(r.PromptIdx)
		}
		caseID := "test-" + strconv.Itoa(*r.TestIdx)
		if !seen["c\x00"+cand] {
			seen["c\x00"+cand] = true
			run.Candidates = append(run.Candidates, cand)
		}
		if !seen["t\x00"+caseID] {
			seen["t\x00"+caseID] = true
			run.Cases = append(run.Cases, core.Case{ID: caseID})
		}
		key := [2]string{caseID, cand}
		res := core.EvalResult{CaseID: caseID, Candidate: cand, Repeat: repeats[key], Status: core.ResultOK,
			LatencyMS: int64(math.Round(r.LatencyMs))}
		repeats[key]++
		if r.Response != nil {
			res.Output = extJSONOutput(r.Response.Output)
			if r.Response.Cost != nil {
				res.CostUSD = *r.Response.Cost
			}
		}
		if r.Cost != nil {
			res.CostUSD = *r.Cost
		}
		if r.FailureReason == pfFailureError || extPresent(r.Error) && res.Output == nil {
			res.Status, res.ErrorKind = core.ResultError, extErrorKind
			run.Results = append(run.Results, res)
			continue
		}
		res.Score = r.Score
		if res.Score == nil && r.GradingResult != nil {
			res.Score = r.GradingResult.Score
		}
		res.State = core.StateScored
		if res.Score == nil {
			res.State = core.StateUnscored
		}
		res.Scores = pfScores(r.GradingResult)
		run.Results = append(run.Results, res)
	}
	return &Batch{Runs: []Run{run}}, nil
}

// pfProvider answers a result's provider: its label, else its id, or the provider itself when it is a
// string. "" when it has none.
func pfProvider(raw json.RawMessage) string {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return name
	}
	var p struct{ ID, Label string }
	if json.Unmarshal(raw, &p) != nil || p.Label == "" {
		return p.ID
	}
	return p.Label
}

// pfScores answers one score per component of g, or one named grade when g has none.
func pfScores(g *pfGrade) []core.Score {
	if g == nil {
		return nil
	}
	if len(g.ComponentResults) == 0 {
		return []core.Score{pfScore("grade", "grade", *g)}
	}
	scores := make([]core.Score, 0, len(g.ComponentResults))
	named := map[string]int{}
	for _, c := range g.ComponentResults {
		typ, name := "assertion", ""
		if c.Assertion != nil && c.Assertion.Type != "" {
			typ = c.Assertion.Type
		}
		if c.Assertion != nil {
			name = c.Assertion.Metric
		}
		if name == "" {
			name = typ
		}
		if named[name]++; named[name] > 1 {
			name += "#" + strconv.Itoa(named[name])
		}
		scores = append(scores, pfScore(name, typ, c))
	}
	return scores
}

func pfScore(name, typ string, g pfGrade) core.Score {
	s := core.Score{Name: name, Source: core.ScoreSourceImported, Judge: "imported:promptfoo:" + typ,
		State: core.StateScored, Choice: "fail", Value: g.Score, Reason: g.Reason}
	if g.Pass {
		s.Choice = "pass"
	}
	if g.Score == nil {
		s.State = core.StateUnscored
	}
	return s
}

// extJSONOutput answers raw as an output: a string as its text, any other value as its JSON text, nil
// for none, null or "".
func extJSONOutput(raw json.RawMessage) *core.Response {
	if !extPresent(raw) {
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var b bytes.Buffer
		if json.Compact(&b, raw) != nil {
			return nil
		}
		text = b.String()
	}
	return extText(text)
}

// extText answers text as an output with one text part, nil for "".
func extText(text string) *core.Response {
	if text == "" {
		return nil
	}
	return &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}}
}

// extPresent tells whether raw holds a value other than null and "".
func extPresent(raw json.RawMessage) bool {
	s := string(bytes.TrimSpace(raw))
	return s != "" && s != "null" && s != `""`
}

// extFirst answers the first byte of raw past white space, 0 when raw is empty.
func extFirst(raw []byte) byte {
	if raw = bytes.TrimSpace(raw); len(raw) == 0 {
		return 0
	}
	return raw[0]
}

// extDecodeErr names where a decode failed: the field of a wrong type, else whole. It never repeats a
// value of the file, as encoding/json's own messages can.
func extDecodeErr(err error, whole string) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) && te.Field != "" {
		return errors.New(te.Field + ": wrong type")
	}
	return errors.New(whole)
}
