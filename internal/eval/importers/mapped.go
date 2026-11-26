// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The json format: any JSON results file, read with a mapping YAML that names where each field of a result
// is. Errors name an item's index and a path of the mapping, never a value from the file.

func init() { Register("json", mappedImporter{}) }

type mappedImporter struct{}

// mapping is the mapping YAML. Every path is dotted, from an item (items: from the root); a segment of
// digits indexes an array.
type mapping struct {
	Run            string        `yaml:"run"`             // the run's name; "" means json
	Items          string        `yaml:"items"`           // the list of items; "" means the root is the list
	CaseID         string        `yaml:"case_id"`         // required
	Candidate      string        `yaml:"candidate"`       // a path, or
	CandidateValue string        `yaml:"candidate_value"` // one name for every item; both "" mean imported
	Output         string        `yaml:"output"`          // required
	Repeat         string        `yaml:"repeat"`
	CostUSD        string        `yaml:"cost_usd"`
	LatencyMS      string        `yaml:"latency_ms"`
	Score          string        `yaml:"score"` // "" means the mean of the item's scores
	Scores         []mappedScore `yaml:"scores"`
}

// mappedScore is one score of each item: Value is a path to a number, Pass a path to a boolean.
type mappedScore struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
	Pass  string `yaml:"pass"`
}

// readMapping decodes and checks the mapping YAML.
func readMapping(raw []byte) (*mapping, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("the json format needs a mapping file: pass it with --map")
	}
	var m mapping
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("the mapping: %w", err)
	}
	switch {
	case m.CaseID == "":
		return nil, errors.New("the mapping needs case_id, the path of each item's case id")
	case m.Output == "":
		return nil, errors.New("the mapping needs output, the path of each item's output")
	case m.Candidate != "" && m.CandidateValue != "":
		return nil, errors.New("the mapping sets candidate and candidate_value; set one of them")
	}
	seen := map[string]bool{}
	for i, s := range m.Scores {
		switch {
		case s.Name == "":
			return nil, fmt.Errorf("the mapping: score %d has no name", i)
		case seen[s.Name]:
			return nil, fmt.Errorf("the mapping: score %s appears twice", s.Name)
		case (s.Value == "") == (s.Pass == ""):
			return nil, fmt.Errorf("the mapping: score %s needs exactly one of value and pass", s.Name)
		}
		seen[s.Name] = true
	}
	if m.Run == "" {
		m.Run = "json"
	}
	return &m, nil
}

func (mappedImporter) Read(_ context.Context, in Input) (*Batch, error) {
	m, err := readMapping(in.Map)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(in.File))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, errors.New("the file is not JSON")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file holds more than one JSON value")
	}
	list, ok := lookup(root, m.Items)
	items, isList := list.([]any)
	if !ok || !isList {
		return nil, fmt.Errorf("items path %s is not a list in the file", pathName(m.Items))
	}
	run := Run{Name: m.Run}
	seenCase, seenCandidate := map[string]bool{}, map[string]bool{}
	for i, item := range items {
		res, err := m.result(i, item)
		if err != nil {
			return nil, err
		}
		if !seenCase[res.CaseID] {
			seenCase[res.CaseID] = true
			run.Cases = append(run.Cases, core.Case{ID: res.CaseID})
		}
		if !seenCandidate[res.Candidate] {
			seenCandidate[res.Candidate] = true
			run.Candidates = append(run.Candidates, res.Candidate)
		}
		run.Results = append(run.Results, res)
	}
	return &Batch{Runs: []Run{run}}, nil
}

// result reads item i.
func (m *mapping) result(i int, item any) (core.EvalResult, error) {
	missing := func(field, path string) error {
		return fmt.Errorf("item %d: %s path %s is missing", i, field, path)
	}
	notA := func(field, path, what string) error {
		return fmt.Errorf("item %d: %s path %s is not %s", i, field, path, what)
	}
	res := core.EvalResult{Status: core.ResultOK, Candidate: m.CandidateValue}
	v, ok := lookup(item, m.CaseID)
	if !ok {
		return res, missing("case_id", m.CaseID)
	}
	if res.CaseID, ok = idText(v); !ok || res.CaseID == "" {
		return res, notA("case_id", m.CaseID, "a string or a number")
	}
	if m.Candidate != "" {
		if v, ok = lookup(item, m.Candidate); !ok {
			return res, missing("candidate", m.Candidate)
		}
		if res.Candidate, ok = idText(v); !ok || res.Candidate == "" {
			return res, notA("candidate", m.Candidate, "a string or a number")
		}
	}
	if res.Candidate == "" {
		res.Candidate = "imported"
	}
	if v, ok = lookup(item, m.Output); !ok {
		return res, missing("output", m.Output)
	}
	text, isString := v.(string)
	if !isString {
		b, err := json.Marshal(v)
		if err != nil {
			return res, notA("output", m.Output, "JSON")
		}
		text = string(b)
	}
	res.Output = &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}}
	if v, ok = lookup(item, m.Repeat); ok && m.Repeat != "" {
		n, isNum := number(v)
		if !isNum || n < 0 || n != math.Trunc(n) || n > math.MaxInt32 {
			return res, notA("repeat", m.Repeat, "a whole number")
		}
		res.Repeat = int(n)
	}
	if v, ok = lookup(item, m.CostUSD); ok && m.CostUSD != "" {
		if res.CostUSD, ok = number(v); !ok || res.CostUSD < 0 {
			return res, notA("cost_usd", m.CostUSD, "a number of 0 or more")
		}
	}
	if v, ok = lookup(item, m.LatencyMS); ok && m.LatencyMS != "" {
		ms, isNum := number(v)
		if !isNum || ms < 0 || ms > math.MaxInt64/2 {
			return res, notA("latency_ms", m.LatencyMS, "a number of 0 or more")
		}
		res.LatencyMS = int64(math.Round(ms))
	}
	var total float64
	for _, s := range m.Scores {
		var value float64
		if s.Value != "" {
			v, ok = lookup(item, s.Value)
			if value, ok = scoreNumber(v, ok); !ok {
				continue // a score that does not convert is not given
			}
		} else {
			v, ok = lookup(item, s.Pass)
			pass, isBool := v.(bool)
			if !ok || !isBool {
				continue
			}
			if pass {
				value = 1
			}
		}
		total += value
		res.Scores = append(res.Scores, core.Score{
			Name: s.Name, Source: core.ScoreSourceImported, Judge: "imported:json:" + s.Name, State: core.StateScored, Value: &value,
		})
	}
	switch {
	case m.Score != "":
		v, ok = lookup(item, m.Score)
		if score, converts := scoreNumber(v, ok); converts {
			res.Score = &score
		}
	case len(res.Scores) > 0:
		mean := total / float64(len(res.Scores))
		res.Score = &mean
	}
	res.State = core.StateUnscored
	if res.Score != nil {
		res.State = core.StateScored
	}
	return res, nil
}

// lookup follows a dotted path from v. "" is v itself. A missing key, an index out of range, a segment
// into anything but an object or an array, and a JSON null are not found.
func lookup(v any, path string) (any, bool) {
	if path != "" {
		for seg := range strings.SplitSeq(path, ".") {
			switch x := v.(type) {
			case map[string]any:
				v = x[seg]
			case []any:
				i, err := strconv.Atoi(seg)
				if err != nil || i < 0 || i >= len(x) || strings.TrimLeft(seg, "0123456789") != "" {
					return nil, false
				}
				v = x[i]
			default:
				return nil, false
			}
		}
	}
	return v, v != nil
}

// pathName is a path as an error names it: "" is the root.
func pathName(path string) string {
	if path == "" {
		return `"" (the root)`
	}
	return path
}

// idText is a case id or candidate: a string, or a number as its decimal text.
func idText(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return strconv.FormatInt(n, 10), true
		}
		f, err := x.Float64()
		if err != nil {
			return "", false
		}
		return strconv.FormatFloat(f, 'f', -1, 64), true
	}
	return "", false
}

// number is a JSON number as a float64.
func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil && !math.IsInf(f, 0)
}

// scoreNumber is a score value that converts: a number, or a string holding one.
func scoreNumber(v any, found bool) (float64, bool) {
	if !found {
		return 0, false
	}
	if s, ok := v.(string); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return f, err == nil && !math.IsInf(f, 0) && !math.IsNaN(f)
	}
	return number(v)
}
