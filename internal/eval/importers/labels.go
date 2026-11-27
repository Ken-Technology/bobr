// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The labels reader: people's labels from an old tool, as CSV with a header row or as NDJSON. It is not a
// format of the registry: labels are imported by their own route. Label n is the n-th label of the file,
// 1-based, after the CSV header; errors name it and a column or field, never a value from the file.

// The CSV columns a label reads; every other column is a criterion of the rubric.
var labelColumns = []string{"subject", "rubric", "labeler", "at", "codes", "dataset", "input", "output"}

// ReadLabels reads a labels file: format is csv or ndjson. A label with no at is stamped with the time
// of the read.
func ReadLabels(format string, file []byte) ([]Label, error) {
	now := time.Now().UTC()
	switch format {
	case "csv":
		return readLabelsCSV(file, now)
	case "ndjson":
		return readLabelsNDJSON(file, now)
	}
	return nil, fmt.Errorf("unknown labels format %q; want csv or ndjson", format)
}

func readLabelsCSV(file []byte, now time.Time) ([]Label, error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(file, []byte("\xef\xbb\xbf"))))
	header, err := r.Read()
	if err != nil {
		return nil, errors.New("the file has no header row: a labels CSV starts with its column names")
	}
	col := map[string]int{}
	for i, name := range header {
		name = strings.TrimSpace(name)
		if _, twice := col[name]; twice {
			return nil, fmt.Errorf("column %s appears twice", name)
		}
		col[name] = i
	}
	for _, need := range []string{"subject", "rubric", "labeler"} {
		if _, ok := col[need]; !ok {
			return nil, fmt.Errorf("the header has no %s column; a labels CSV needs subject, rubric and labeler", need)
		}
	}
	// text is a column's cell as written; cell is it trimmed.
	text := func(row []string, name string) string {
		if i, ok := col[name]; ok {
			return row[i]
		}
		return ""
	}
	cell := func(row []string, name string) string { return strings.TrimSpace(text(row, name)) }
	var labels []Label
	for n := 1; ; n++ {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return labels, nil
		}
		var parseErr *csv.ParseError
		if errors.As(err, &parseErr) {
			return nil, fmt.Errorf("label %d: %w", n, parseErr.Err)
		}
		if err != nil {
			return nil, fmt.Errorf("label %d does not read", n)
		}
		l := Label{
			Subject: cell(row, "subject"), Rubric: cell(row, "rubric"), Labeler: cell(row, "labeler"), Dataset: cell(row, "dataset"),
			Input: labelInput(text(row, "input")), Output: labelOutput(text(row, "output")),
		}
		if l.At, err = labelTime(n, cell(row, "at"), now); err != nil {
			return nil, err
		}
		for code := range strings.SplitSeq(cell(row, "codes"), ";") {
			if code = strings.TrimSpace(code); code != "" {
				l.Codes = append(l.Codes, code)
			}
		}
		for i, name := range header {
			name = strings.TrimSpace(name)
			if choice := strings.TrimSpace(row[i]); choice != "" && !slices.Contains(labelColumns, name) {
				if l.Choices == nil {
					l.Choices = map[string]string{}
				}
				l.Choices[name] = choice
			}
		}
		labels = append(labels, l)
	}
}

// labelLine is one NDJSON label.
type labelLine struct {
	Subject string            `json:"subject"`
	Rubric  string            `json:"rubric"`
	Labeler string            `json:"labeler"`
	At      string            `json:"at"`
	Choices map[string]string `json:"choices"`
	Codes   []string          `json:"codes"`
	Dataset string            `json:"dataset"`
	Input   string            `json:"input"`
	Output  string            `json:"output"`
}

func readLabelsNDJSON(file []byte, now time.Time) ([]Label, error) {
	var labels []Label
	n := 0
	for line := range bytes.SplitSeq(file, []byte("\n")) {
		if line = bytes.TrimSpace(line); len(line) == 0 {
			continue
		}
		n++
		var l labelLine
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&l); err != nil {
			var typeErr *json.UnmarshalTypeError
			switch {
			case strings.HasPrefix(err.Error(), "json: unknown field "):
				return nil, fmt.Errorf("label %d: an unknown field; a label takes %s, choices and codes", n, strings.Join(labelColumns, ", "))
			case errors.As(err, &typeErr):
				if field := ownField(reflect.TypeFor[labelLine](), typeErr.Field); fieldPath.MatchString(field) {
					return nil, fmt.Errorf("label %d: field %s has the wrong type", n, field)
				}
			}
			return nil, fmt.Errorf("label %d is not a JSON object", n)
		}
		if dec.More() {
			return nil, fmt.Errorf("label %d: a line holds one JSON object", n)
		}
		at, err := labelTime(n, strings.TrimSpace(l.At), now)
		if err != nil {
			return nil, err
		}
		labels = append(labels, Label{
			Subject: strings.TrimSpace(l.Subject), Rubric: strings.TrimSpace(l.Rubric), Labeler: strings.TrimSpace(l.Labeler),
			Dataset: strings.TrimSpace(l.Dataset), Choices: l.Choices, Codes: l.Codes, At: at,
			Input: labelInput(l.Input), Output: labelOutput(l.Output),
		})
	}
	return labels, nil
}

// labelTime reads at: RFC 3339, in UTC; "" is now.
func labelTime(n int, at string, now time.Time) (time.Time, error) {
	if at == "" {
		return now, nil
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return time.Time{}, fmt.Errorf("label %d: at is not an RFC 3339 time such as 2026-10-01T09:00:00Z", n)
	}
	return t.UTC(), nil
}

// labelInput is a request with one user message holding text; nil for "".
func labelInput(text string) *core.Request {
	if text == "" {
		return nil
	}
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: text}}}}}
}

// labelOutput is a response with one text part; nil for "".
func labelOutput(text string) *core.Response {
	if text == "" {
		return nil
	}
	return &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: text}}}
}
