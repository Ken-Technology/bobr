// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The bobr format: what bobr eval export writes, one JSON object per line or the same objects as one JSON
// array. The first object is the run line, then case lines and result lines. Errors name a line number
// (an element number in the array form) and a field, never a value from the file.

func init() { Register("bobr", bobrImporter{}) }

type bobrImporter struct{}

// exportLine is one line of an export.
type exportLine struct {
	Type   string           `json:"type"`
	Run    *core.EvalRun    `json:"run"`
	Case   *core.Case       `json:"case"`
	Result *core.EvalResult `json:"result"`
}

func (bobrImporter) Read(_ context.Context, in Input) (*Batch, error) {
	lines, err := exportElements(in.File)
	if err != nil {
		return nil, err
	}
	var run *Run
	for i, raw := range lines {
		n := i + 1
		if raw == nil {
			continue // a blank line
		}
		var l exportLine
		if err := json.Unmarshal(raw, &l); err != nil {
			return nil, lineError(n, err)
		}
		if run == nil && l.Type != "run" {
			return nil, fmt.Errorf("line %d: the first line must be the run line", n)
		}
		switch l.Type {
		case "run":
			if run != nil {
				return nil, fmt.Errorf("line %d: a second run line; an export holds one run", n)
			}
			if l.Run == nil {
				return nil, fmt.Errorf("line %d: field run is missing", n)
			}
			run = &Run{Name: l.Run.ID}
			for _, c := range l.Run.Candidates {
				run.Candidates = append(run.Candidates, c.Raw)
			}
		case "case":
			if l.Case == nil {
				return nil, fmt.Errorf("line %d: field case is missing", n)
			}
			run.Cases = append(run.Cases, *l.Case)
		case "result":
			res, err := exportResult(n, l.Result)
			if err != nil {
				return nil, err
			}
			run.Results = append(run.Results, res)
		default:
			return nil, fmt.Errorf("line %d: field type must be run, case or result", n)
		}
	}
	if run == nil {
		return nil, errors.New("the file has no run line: export a run with bobr eval export")
	}
	return &Batch{Runs: []Run{*run}}, nil
}

// exportElements splits an export into its lines, or the elements of its JSON array. A blank line is nil.
func exportElements(file []byte) ([]json.RawMessage, error) {
	if trimmed := bytes.TrimSpace(file); len(trimmed) > 0 && trimmed[0] == '[' {
		var elems []json.RawMessage
		if err := json.Unmarshal(trimmed, &elems); err != nil {
			return nil, errors.New("the file is not a JSON array of export lines")
		}
		return elems, nil
	}
	var lines []json.RawMessage
	for line := range bytes.SplitSeq(file, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			line = nil
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// exportResult is a result line as an imported result: its ids into the other instance (gen_call_id,
// reused_from, the result's own id) are dropped, and each score's judge becomes imported:bobr:<judge or name>.
func exportResult(n int, r *core.EvalResult) (core.EvalResult, error) {
	switch {
	case r == nil:
		return core.EvalResult{}, fmt.Errorf("line %d: field result is missing", n)
	case r.CaseID == "":
		return core.EvalResult{}, fmt.Errorf("line %d: field result.case_id is empty", n)
	case r.Candidate == "":
		return core.EvalResult{}, fmt.Errorf("line %d: field result.candidate is empty", n)
	}
	out := core.EvalResult{
		CaseID: r.CaseID, Candidate: r.Candidate, Repeat: r.Repeat, Status: r.Status, ErrorKind: r.ErrorKind, Score: r.Score,
		State: r.State, DecidedBy: r.DecidedBy, CostUSD: r.CostUSD, LatencyMS: r.LatencyMS, Output: r.Output,
	}
	for _, sc := range r.Scores {
		judge := sc.Judge
		if judge == "" {
			judge = sc.Name
		}
		out.Scores = append(out.Scores, core.Score{
			Name: sc.Name, Criterion: sc.Criterion, Source: core.ScoreSourceImported, Judge: "imported:bobr:" + judge,
			State: sc.State, Choice: sc.Choice, Codes: sc.Codes, Value: sc.Value, Reason: sc.Reason,
		})
	}
	return out, nil
}

// fieldPath is a JSON field path safe to name in an error: lowercase words, digits and dots.
var fieldPath = regexp.MustCompile(`^[a-z0-9_.]{1,64}$`)

// lineError names a line that does not decode, and the field when it is one of the format's own.
func lineError(n int, err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if field := ownField(reflect.TypeFor[exportLine](), typeErr.Field); fieldPath.MatchString(field) {
			return fmt.Errorf("line %d: field %s has the wrong type", n, field)
		}
	}
	return fmt.Errorf("line %d is not a JSON object of the export", n)
}

// ownField answers the part of a decode error's field path that names fields of t: it ends at the first map,
// whose keys are the file's own text, and before any name t does not hold.
func ownField(t reflect.Type, path string) string {
	var kept []string
	for name := range strings.SplitSeq(path, ".") {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			break
		}
		i := slices.IndexFunc(reflect.VisibleFields(t), func(f reflect.StructField) bool {
			tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			return f.IsExported() && !f.Anonymous && tag != "-" && cmp.Or(tag, f.Name) == name
		})
		if i < 0 {
			break
		}
		kept = append(kept, name)
		t = reflect.VisibleFields(t)[i].Type
	}
	return strings.Join(kept, ".")
}
