// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// evalSumSlack is how far a distribution's sum may be from 1. The small extra absorbs float rounding, so a
// sum of exactly 0.98 passes.
const evalSumSlack = 0.02 + 1e-9

// CheckEvalRequest checks a caller's request. Its error is safe to answer with: it names fields and
// indexes, never an id or any text the caller sent.
func CheckEvalRequest(req *EvalRequest) error {
	if len(req.Items) < 1 || len(req.Items) > MaxEvalItems {
		return errors.New("items must hold 1 to 100 items")
	}
	if len(req.Questions) < 1 || len(req.Questions) > MaxEvalQuestions {
		return errors.New("questions must hold 1 to 32 questions")
	}
	if n := len(req.Items) * len(req.Questions); n > MaxEvalPairs {
		return fmt.Errorf("items times questions must be at most 1000, got %d", n)
	}
	items := make(map[string]bool, len(req.Items))
	for i, it := range req.Items {
		if !evalIDOK(it.ID) {
			return fmt.Errorf("items[%d].id must be 1 to 128 characters, with no control characters", i)
		}
		if items[it.ID] {
			return fmt.Errorf("items[%d].id repeats an earlier item's id", i)
		}
		items[it.ID] = true
		has := 0
		for _, set := range []bool{it.Text != "", !evalJSONAbsent(it.JSON), len(it.Parts) > 0} {
			if set {
				has++
			}
		}
		if has != 1 {
			return fmt.Errorf("items[%d] must have exactly one of text, json and parts", i)
		}
		for _, p := range it.Parts {
			if p.Type != PartText && p.Type != PartImage {
				return fmt.Errorf("items[%d].parts may hold text and image parts only", i)
			}
		}
	}
	questions := make(map[string]bool, len(req.Questions))
	for i, q := range req.Questions {
		if !evalIDOK(q.ID) {
			return fmt.Errorf("questions[%d].id must be 1 to 128 characters, with no control characters", i)
		}
		if questions[q.ID] {
			return fmt.Errorf("questions[%d].id repeats an earlier question's id", i)
		}
		questions[q.ID] = true
		if q.Kind != EvalBoolean && q.Kind != EvalChoice && q.Kind != EvalScore {
			return fmt.Errorf("questions[%d].kind must be boolean, choice or score", i)
		}
		if strings.TrimSpace(q.Instructions) == "" {
			return fmt.Errorf("questions[%d].instructions is required", i)
		}
		if q.Kind == EvalChoice && !evalLabelsOK(q.Options) {
			return fmt.Errorf("questions[%d].options must hold 2 to 32 distinct, non-empty options", i)
		}
		if q.Kind == EvalScore && !evalLabelsOK(q.Levels) {
			return fmt.Errorf("questions[%d].levels must hold 2 to 32 distinct, non-empty levels", i)
		}
		if q.Kind != EvalChoice && len(q.Options) > 0 {
			return fmt.Errorf("questions[%d].options is only for a choice question", i)
		}
		if q.Kind != EvalScore && len(q.Levels) > 0 {
			return fmt.Errorf("questions[%d].levels is only for a score question", i)
		}
	}
	if !evalJSONAbsent(req.Extra) {
		if b := bytes.TrimSpace(req.Extra); len(b) == 0 || b[0] != '{' || !json.Valid(b) {
			return errors.New("extra must be a JSON object")
		}
	}
	return nil
}

// evalIDOK reports whether id is 1 to MaxEvalIDLen characters of UTF-8 with no control character. The verdict
// store turns NUL and bytes that are not UTF-8 into U+FFFD, so two ids it would store as one never both pass.
func evalIDOK(id string) bool {
	n := utf8.RuneCountInString(id)
	return n >= 1 && n <= MaxEvalIDLen && utf8.ValidString(id) && !strings.ContainsFunc(id, unicode.IsControl)
}

// evalLabelsOK reports whether labels holds 2 to MaxEvalOptions distinct, non-empty strings.
func evalLabelsOK(labels []string) bool {
	if len(labels) < 2 || len(labels) > MaxEvalOptions {
		return false
	}
	seen := make(map[string]bool, len(labels))
	for _, l := range labels {
		if l == "" || seen[l] {
			return false
		}
		seen[l] = true
	}
	return true
}

// evalJSONAbsent reports whether raw is unset or JSON null.
func evalJSONAbsent(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) == 0 || string(b) == "null"
}

// CheckEval checks a vendor's answer against the request. Any error means the attempt is bad_output.
// Its message names items and questions by their 1-based place in the request, never by id.
func CheckEval(req *EvalRequest, resp *EvalResponse) error {
	items := make(map[string]int, len(req.Items))
	for i, it := range req.Items {
		items[it.ID] = i
	}
	questions := make(map[string]int, len(req.Questions))
	for i, q := range req.Questions {
		questions[q.ID] = i
	}
	seen := make([]bool, len(req.Items)*len(req.Questions))
	for _, v := range resp.Verdicts {
		i, ok := items[v.Item]
		if !ok {
			return errors.New("an answer names an item the request does not have")
		}
		for _, a := range v.Answers {
			j, ok := questions[a.Question]
			if !ok {
				return errors.New("an answer names a question the request does not have")
			}
			at := fmt.Sprintf("item %d question %d", i+1, j+1)
			if seen[i*len(req.Questions)+j] {
				return errors.New(at + " is answered twice")
			}
			seen[i*len(req.Questions)+j] = true
			if err := checkEvalAnswer(req, &req.Questions[j], &a); err != nil {
				return fmt.Errorf("%s%s", at, err.Error())
			}
		}
	}
	for i := range req.Items {
		for j := range req.Questions {
			if !seen[i*len(req.Questions)+j] {
				return fmt.Errorf("item %d question %d has no answer", i+1, j+1)
			}
		}
	}
	return nil
}

// checkEvalAnswer checks one answer against its question. Its error text follows "item <n> question <m>":
// it starts with ": " or a space.
func checkEvalAnswer(req *EvalRequest, q *EvalQuestion, a *EvalAnswer) error {
	if a.Kind != q.Kind {
		return fmt.Errorf(": kind is %s, want %s", evalCut(a.Kind, 32), q.Kind)
	}
	if a.Abstained {
		if !req.AllowAbstain {
			return errors.New(" abstained, which the request does not allow")
		}
		return nil
	}
	for _, f := range []struct {
		name string
		p    *float64
	}{{"probability", a.Probability}, {"confidence", a.Confidence}, {"score", a.Score}} {
		if f.p != nil && !evalFinite(*f.p) {
			return fmt.Errorf(": %s is not a finite number", f.name)
		}
	}
	for _, p := range a.Probabilities {
		if !evalFinite(p) {
			return errors.New(": probabilities holds a number that is not finite")
		}
	}
	switch q.Kind {
	case EvalBoolean:
		if a.Boolean == nil {
			return errors.New(": boolean is required")
		}
		if a.Probability != nil {
			p := *a.Probability
			if p < 0 || p > 1 {
				return errors.New(": probability must be within 0 and 1")
			}
			if *a.Boolean != (p >= 0.5) {
				return fmt.Errorf(": boolean %t disagrees with probability %s", *a.Boolean, strconv.FormatFloat(p, 'g', -1, 64))
			}
		}
	case EvalChoice:
		if !slices.Contains(q.Options, a.Choice) {
			return errors.New(": choice is not one of the options")
		}
		if err := checkEvalDistribution(a.Probabilities, q.Options, "an option"); err != nil {
			return err
		}
		if a.Confidence != nil && (*a.Confidence < 0 || *a.Confidence > 1) {
			return errors.New(": confidence must be within 0 and 1")
		}
	case EvalScore:
		if a.Score == nil {
			return errors.New(": score is required")
		}
		if top := float64(len(q.Levels) - 1); *a.Score < 0 || *a.Score > top {
			return fmt.Errorf(": score %s is outside 0 to %d", strconv.FormatFloat(*a.Score, 'g', -1, 64), len(q.Levels)-1)
		}
		if a.Level != "" && !slices.Contains(q.Levels, a.Level) {
			return errors.New(": level is not one of the levels")
		}
		if err := checkEvalDistribution(a.Probabilities, q.Levels, "a level"); err != nil {
			return err
		}
	}
	return nil
}

// checkEvalDistribution checks probabilities, when set: only keys from labels, each within 0 and 1, and a sum
// within 0.02 of 1. what names a label in the message.
func checkEvalDistribution(probs map[string]float64, labels []string, what string) error {
	if len(probs) == 0 {
		return nil
	}
	sum := 0.0
	for k, p := range probs {
		if !slices.Contains(labels, k) {
			return fmt.Errorf(": probabilities has a key that is not %s", what)
		}
		if p < 0 || p > 1 {
			return errors.New(": probabilities must be within 0 and 1")
		}
		sum += p
	}
	if math.Abs(sum-1) > evalSumSlack {
		return fmt.Errorf(": probabilities sum to %s, want 1 within 0.02", strconv.FormatFloat(sum, 'g', 4, 64))
	}
	return nil
}

func evalFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// evalCut is s without control characters, cut to its first n runes.
func evalCut(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if n == 0 {
			break
		}
		if !unicode.IsControl(r) {
			b.WriteRune(r)
			n--
		}
	}
	return b.String()
}

// EvalVerdictRows is one VerdictRow per answer of resp, with ItemID, QuestionID, Kind, the values and
// Source set. The writer fills the call's fields, CreatedAt and ExpiresAt. No text and no reason.
// ItemID, QuestionID and ValueText are the caller's ids, options and levels as sent. They may hold any
// character, U+0000 included, which Postgres text refuses: a writer must escape it, so no row is lost.
func EvalVerdictRows(req *EvalRequest, resp *EvalResponse) []VerdictRow {
	type pair struct{ item, question string }
	answers := map[pair]*EvalAnswer{}
	for _, v := range resp.Verdicts {
		for k := range v.Answers {
			p := pair{v.Item, v.Answers[k].Question}
			if _, dup := answers[p]; !dup {
				answers[p] = &v.Answers[k]
			}
		}
	}
	source := resp.ProbabilitySource
	if source == "" {
		source = ProbabilityVendor
	}
	rows := make([]VerdictRow, 0, len(answers))
	for _, it := range req.Items {
		for _, q := range req.Questions {
			a := answers[pair{it.ID, q.ID}]
			if a == nil {
				continue
			}
			row := VerdictRow{ItemID: it.ID, QuestionID: q.ID, Kind: q.Kind, Source: source}
			if a.Abstained {
				row.Abstained = true
				rows = append(rows, row)
				continue
			}
			switch q.Kind {
			case EvalBoolean:
				if a.Boolean != nil {
					row.ValueNum = evalFloat(0)
					if *a.Boolean {
						row.ValueNum = evalFloat(1)
					}
				}
				row.Probability = evalCopyFloat(a.Probability)
			case EvalChoice:
				row.ValueText = a.Choice
				row.Confidence = evalCopyFloat(a.Confidence)
				if p, ok := a.Probabilities[a.Choice]; ok {
					row.Probability = evalFloat(p)
				}
			case EvalScore:
				row.ValueNum = evalCopyFloat(a.Score)
				row.ValueText = a.Level
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func evalFloat(f float64) *float64 { return &f }

func evalCopyFloat(p *float64) *float64 {
	if p == nil {
		return nil
	}
	return evalFloat(*p)
}
