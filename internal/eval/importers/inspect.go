// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The inspect importer reads an Inspect AI log, as JSON (one log or a list of logs) or as a .eval zip.
// The field names, the zip layout and the value conversion follow Inspect AI's log/_log.py,
// log/_recorders/eval.py and scorer/_metric.py (MIT, see NOTICE). It keeps outputs and scores only.

func init() { Register("inspect", inspect{}) }

type inspect struct{}

// The limits on a .eval zip, counted on the bytes really read and never on the sizes the zip claims.
// Variables so a test can lower them.
var (
	inspectMaxEntries          = 10_000
	inspectMaxEntryBytes int64 = 64 << 20
	inspectMaxTotalBytes int64 = 256 << 20
)

type inspectLog struct {
	Eval    *inspectEval      `json:"eval"`
	Samples []json.RawMessage `json:"samples"`
}

type inspectEval struct {
	Task  string `json:"task"`
	Model string `json:"model"`
}

type inspectSample struct {
	ID     json.RawMessage `json:"id"`
	Epoch  int             `json:"epoch"`
	Output *struct {
		Completion string `json:"completion"`
		Choices    []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	} `json:"output"`
	// Scores is decoded entry by entry: a decode error of the whole map would name the scorer.
	Scores    map[string]json.RawMessage `json:"scores"`
	Error     json.RawMessage            `json:"error"`
	TotalTime float64                    `json:"total_time"`
}

type inspectScoreEntry struct {
	Value       json.RawMessage `json:"value"`
	Explanation string          `json:"explanation"`
}

func (inspect) Read(ctx context.Context, in Input) (*Batch, error) {
	if in.Map != nil {
		return nil, errors.New("the inspect format takes no map")
	}
	if bytes.HasPrefix(in.File, []byte("PK\x03\x04")) {
		run, err := inspectZip(ctx, in.File)
		if err != nil {
			return nil, err
		}
		return &Batch{Runs: []Run{run}}, nil
	}
	file := inspectNullNonFinite(in.File)
	switch extFirst(file) {
	case '{':
		run, err := inspectJSONLog(file)
		if err != nil {
			return nil, err
		}
		return &Batch{Runs: []Run{run}}, nil
	case '[':
		var logs []json.RawMessage
		if json.Unmarshal(file, &logs) != nil {
			return nil, errors.New("not an Inspect log")
		}
		if len(logs) == 0 {
			return nil, errors.New("the list holds no log")
		}
		batch := &Batch{}
		for i, raw := range logs {
			run, err := inspectJSONLog(raw)
			if err != nil {
				return nil, fmt.Errorf("log %d: %w", i, err)
			}
			batch.Runs = append(batch.Runs, run)
		}
		return batch, nil
	}
	return nil, errors.New("not an Inspect log")
}

func inspectJSONLog(raw []byte) (Run, error) {
	var l inspectLog
	if err := json.Unmarshal(raw, &l); err != nil {
		return Run{}, extDecodeErr(err, "not an Inspect log")
	}
	run, err := inspectNewRun(l.Eval)
	if err != nil {
		return Run{}, err
	}
	cases := map[string]bool{}
	for i, s := range l.Samples {
		if err := inspectAdd(&run, cases, s); err != nil {
			return Run{}, fmt.Errorf("samples[%d]: %w", i, err)
		}
	}
	return run, nil
}

func inspectNewRun(e *inspectEval) (Run, error) {
	switch {
	case e == nil:
		return Run{}, errors.New("eval: missing")
	case e.Model == "":
		return Run{}, errors.New("eval.model: missing")
	}
	return Run{Name: e.Task, Candidates: []string{e.Model}}, nil
}

// inspectZip reads a .eval zip: header.json (or _journal/start.json when the log was not finished)
// and every samples/*.json entry. No other entry is read.
func inspectZip(ctx context.Context, file []byte) (Run, error) {
	zr, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return Run{}, errors.New("not an Inspect log")
	}
	if len(zr.File) > inspectMaxEntries {
		return Run{}, fmt.Errorf("past the limit of %d entries", inspectMaxEntries)
	}
	var total int64
	read := func(f *zip.File) ([]byte, error) {
		rc, err := f.Open()
		if err != nil {
			return nil, errors.New(f.Name + ": not a valid zip entry")
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, min(inspectMaxEntryBytes, inspectMaxTotalBytes-total)+1))
		total += int64(len(data))
		switch {
		case int64(len(data)) > inspectMaxEntryBytes:
			return nil, fmt.Errorf("%s: past the limit of %s per entry", f.Name, inspectSize(inspectMaxEntryBytes))
		case total > inspectMaxTotalBytes:
			return nil, fmt.Errorf("past the limit of %s in all", inspectSize(inspectMaxTotalBytes))
		case err != nil:
			return nil, errors.New(f.Name + ": not a valid zip entry")
		}
		return inspectNullNonFinite(data), nil
	}

	var header, start *zip.File
	var samples []*zip.File
	for _, f := range zr.File {
		switch {
		case f.Name == "header.json":
			header = f
		case f.Name == "_journal/start.json":
			start = f
		case strings.HasPrefix(f.Name, "samples/") && strings.HasSuffix(f.Name, ".json"):
			samples = append(samples, f)
		}
	}
	if header == nil {
		header = start
	}
	if header == nil {
		return Run{}, errors.New("header.json: missing")
	}
	data, err := read(header)
	if err != nil {
		return Run{}, err
	}
	var l struct {
		Eval *inspectEval `json:"eval"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return Run{}, fmt.Errorf("%s: %w", header.Name, extDecodeErr(err, "not an Inspect header"))
	}
	run, err := inspectNewRun(l.Eval)
	if err != nil {
		return Run{}, fmt.Errorf("%s: %w", header.Name, err)
	}
	cases := map[string]bool{}
	for _, f := range samples {
		if err := ctx.Err(); err != nil {
			return Run{}, err
		}
		data, err := read(f)
		if err != nil {
			return Run{}, err
		}
		if err := inspectAdd(&run, cases, data); err != nil {
			return Run{}, fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return run, nil
}

// inspectSize writes a limit in MiB when it is whole, else in bytes.
func inspectSize(n int64) string {
	if n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

// inspectAdd reads one sample into run.
func inspectAdd(run *Run, cases map[string]bool, raw []byte) error {
	var s inspectSample
	if err := json.Unmarshal(raw, &s); err != nil {
		return extDecodeErr(err, "not a sample")
	}
	caseID := inspectID(s.ID)
	if caseID == "" {
		return errors.New("id: missing")
	}
	if !(s.TotalTime >= 0 && s.TotalTime*1000 <= extMaxLatencyMS) {
		return errors.New("total_time: out of range")
	}
	if !cases[caseID] {
		cases[caseID] = true
		run.Cases = append(run.Cases, core.Case{ID: caseID})
	}
	res := core.EvalResult{CaseID: caseID, Candidate: run.Candidates[0], Repeat: max(s.Epoch-1, 0), Status: core.ResultOK,
		LatencyMS: int64(math.Round(s.TotalTime * 1000)), Output: extText(inspectOutput(s))}
	if extPresent(s.Error) {
		res.Status, res.ErrorKind = core.ResultError, extErrorKind
		run.Results = append(run.Results, res)
		return nil
	}
	var sum float64
	n := 0
	for _, scorer := range slices.Sorted(maps.Keys(s.Scores)) {
		var sc *inspectScoreEntry
		if json.Unmarshal(s.Scores[scorer], &sc) != nil {
			return errors.New("scores: wrong type")
		}
		if sc == nil {
			continue
		}
		for _, score := range inspectScores(scorer, sc.Value) {
			score.Reason = sc.Explanation
			if score.Value != nil {
				sum += *score.Value
				n++
			}
			res.Scores = append(res.Scores, score)
		}
	}
	res.State = core.StateUnscored
	if n > 0 {
		mean := sum / float64(n)
		res.Score, res.State = &mean, core.StateScored
	}
	run.Results = append(run.Results, res)
	return nil
}

// inspectID answers a sample id: a string as is, a number as its decimal text, "" for anything else.
func inspectID(raw json.RawMessage) string {
	var id string
	if json.Unmarshal(raw, &id) == nil {
		return id
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// inspectOutput answers the text parts of the first choice's message joined by new lines, as Inspect's
// ChatMessage.text does, else the completion.
func inspectOutput(s inspectSample) string {
	if s.Output == nil {
		return ""
	}
	if len(s.Output.Choices) > 0 {
		content := s.Output.Choices[0].Message.Content
		var text string
		if json.Unmarshal(content, &text) == nil && text != "" {
			return text
		}
		var parts []struct{ Type, Text string }
		if json.Unmarshal(content, &parts) == nil {
			var texts []string
			for _, p := range parts {
				if p.Type == "text" {
					texts = append(texts, p.Text)
				}
			}
			if len(texts) > 0 {
				return strings.Join(texts, "\n")
			}
		}
	}
	return s.Output.Completion
}

// inspectScores answers the scores of one scorer: one for a single value, one per key of a map
// (<scorer>.<key>, keys sorted) and one per item of a list (<scorer>.<i>).
func inspectScores(scorer string, raw json.RawMessage) []core.Score {
	var m map[string]json.RawMessage
	if extFirst(raw) == '{' && json.Unmarshal(raw, &m) == nil {
		scores := make([]core.Score, 0, len(m))
		for _, k := range slices.Sorted(maps.Keys(m)) {
			scores = append(scores, inspectScore(scorer+"."+k, scorer, m[k]))
		}
		return scores
	}
	var list []json.RawMessage
	if extFirst(raw) == '[' && json.Unmarshal(raw, &list) == nil {
		scores := make([]core.Score, 0, len(list))
		for i, v := range list {
			scores = append(scores, inspectScore(scorer+"."+strconv.Itoa(i), scorer, v))
		}
		return scores
	}
	return []core.Score{inspectScore(scorer, scorer, raw)}
}

// inspectScore converts one value. A string also goes in Choice when it is at most 64 characters; a
// value that does not convert gives an unscored score.
func inspectScore(name, scorer string, raw json.RawMessage) core.Score {
	s := core.Score{Name: name, Source: core.ScoreSourceImported, Judge: "imported:inspect:" + scorer, State: core.StateUnscored}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return s
	}
	if str, ok := v.(string); ok && utf8.RuneCountInString(str) <= 64 {
		s.Choice = str
	}
	if f, ok := inspectFloat(v); ok {
		s.Value, s.State = &f, core.StateScored
	}
	return s
}

// inspectFloat converts a value as Inspect's value_to_float does with its defaults, except that a value
// it cannot convert answers false where Inspect answers 0.
func inspectFloat(v any) (float64, bool) {
	switch v := v.(type) {
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	case float64:
		return v, true
	case string:
		switch v {
		case "C":
			return 1, true
		case "P":
			return 0.5, true
		case "I", "N":
			return 0, true
		}
		switch strings.ToLower(v) {
		case "yes", "true":
			return 1, true
		case "no", "false":
			return 0, true
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil && !math.IsInf(f, 0) && !math.IsNaN(f)
	}
	return 0, false
}

// inspectNullNonFinite turns the bare NaN, Infinity and -Infinity that Inspect writes for a non-finite
// number (its unscored value is NaN) into null outside strings, so encoding/json reads the log.
func inspectNullNonFinite(b []byte) []byte {
	if !bytes.Contains(b, []byte("NaN")) && !bytes.Contains(b, []byte("Infinity")) {
		return b
	}
	out := make([]byte, 0, len(b)+16)
	inString := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case inString && c == '\\' && i+1 < len(b):
			out = append(out, c, b[i+1])
			i++
			continue
		case inString:
			inString = c != '"'
		case c == '"':
			inString = true
		default:
			if n := inspectNonFinite(b[i:]); n > 0 {
				out = append(out, "null"...)
				i += n - 1
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// inspectNonFinite answers the length of the NaN, Infinity or -Infinity b starts with, else 0.
func inspectNonFinite(b []byte) int {
	for _, tok := range []string{"NaN", "Infinity", "-Infinity"} {
		if bytes.HasPrefix(b, []byte(tok)) {
			return len(tok)
		}
	}
	return 0
}
