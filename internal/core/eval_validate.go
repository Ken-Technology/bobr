// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// MaxCapUSD is the largest test spend cap in USD: a suite's cap_usd, a run's and each cap of the tests settings.
// The counters hold amounts below 1e9.
const MaxCapUSD = 1_000_000

// MaxOutputDays is the largest tests.output_days and tests.imported_output_days, 100 years, which keeps every expiry a
// database time. 0 means the default: 90 days for generated outputs, forever for imported ones.
const MaxOutputDays = 36_500

// The checks of the evals specs, in field order. A zero value a field documents as its default passes: each check
// applies to the value with its default filled. A message quotes names and numbers only, never text such as a
// question, a template or a pattern.

func (s *RubricSpec) validate(p *problems) {
	if len(s.Criteria) == 0 {
		p.add("criteria", "needs at least one criterion")
	}
	names := keys(s.Criteria, func(c Criterion) string { return c.Name })
	for i, c := range s.Criteria {
		field := fmt.Sprintf("criteria[%d]", i)
		uniqueName(p, field+".name", names, i)
		if len(c.Choices) < 2 {
			p.add(field+".choices", "needs at least 2 choices, got %d", len(c.Choices))
		}
		choices := keys(c.Choices, func(ch Choice) string { return ch.Key })
		for j, ch := range c.Choices {
			uniqueName(p, fmt.Sprintf("%s.choices[%d].key", field, j), choices, j)
			inRange(p, fmt.Sprintf("%s.choices[%d].score", field, j), ch.Score, 0, 1)
		}
		atLeastZero(p, field+".weight", c.Weight)
	}
	codes := keys(s.Codes, func(c Code) string { return c.Key })
	for i := range s.Codes {
		uniqueName(p, fmt.Sprintf("codes[%d].key", i), codes, i)
	}
	atLeastZero(p, "calibration.min_labels", float64(s.Calibration.MinLabels))
	if s.Calibration.MinKappa != nil {
		inRange(p, "calibration.min_kappa", *s.Calibration.MinKappa, -1, 1)
	}
	inRange(p, "calibration.double_label_share", s.Calibration.DoubleLabelShare, 0, 1)
	ValidateEvalSubject(p, s)
}

func (s *JudgeSpec) validate(p *problems) {
	validName(p, "rubric", s.Rubric)
	if s.Kind != JudgeClassify && s.Kind != JudgePairwise {
		p.add("kind", "must be classify or pairwise, got %q", s.Kind)
	}
	set := 0
	for _, on := range []bool{s.Model != "", s.Runner != "", len(s.Panel) > 0} {
		if on {
			set++
		}
	}
	if set != 1 {
		p.add("model", "must set exactly one of model, runner and panel")
	}
	if s.Model != "" {
		validName(p, "model", s.Model)
	}
	if s.Runner != "" && !validRunner(s.Runner) {
		p.add("runner", "must be two parts split by one '/', each 1 to 64 characters of a-z, 0-9, '.', '_' and '-', such as claude/sonnet, got %q", s.Runner)
	}
	if len(s.Panel) > 0 && (len(s.Panel) < 2 || len(s.Panel) > 5) {
		p.add("panel", "needs 2 to 5 models, got %d", len(s.Panel))
	}
	for i := range s.Panel {
		uniqueName(p, fmt.Sprintf("panel[%d]", i), s.Panel, i)
	}
	if s.Thinking != ThinkingUnset && !onLadder(s.Thinking) {
		p.add("thinking", "unknown thinking level %q", s.Thinking)
	}
	atLeastZero(p, "max_tokens", float64(s.MaxTokens))
	if s.Temperature != nil {
		inRange(p, "temperature", *s.Temperature, 0, 2)
	}
}

func (s *SuiteSpec) validate(p *problems) {
	// ValidateEvalSubject requires the operation of a call suite; a trace or session suite needs no dataset.
	if s.Operation != "" {
		validName(p, "operation", s.Operation)
	}
	if s.Dataset != "" || s.Subject == "" || s.Subject == SubjectCall {
		validName(p, "dataset", s.Dataset)
	}
	if len(s.Scorers) == 0 {
		p.add("scorers", "needs at least one scorer")
	}
	names := keys(s.Scorers, func(sc ScorerSpec) string { return sc.Name })
	for i := range s.Scorers {
		field := fmt.Sprintf("scorers[%d]", i)
		uniqueName(p, field+".name", names, i)
		s.Scorers[i].validate(p, field)
	}
	inRange(p, "item_pass", s.ItemPass, 0, 1)
	inRange(p, "repeats", float64(s.Repeats), 0, 10)
	inRange(p, "cap_usd", s.CapUSD, 0, MaxCapUSD)

	g := &s.Gate
	switch g.Split {
	case "", SplitDev, SplitHoldout, SplitAll:
	default:
		p.add("gate.split", "must be dev, holdout or all, got %q", g.Split)
	}
	inRange(p, "gate.max_drop", g.MaxDrop, 0, 1)
	for _, f := range []struct {
		field string
		v     *float64
	}{{"gate.min", g.Min}, {"gate.max_grader_errors", g.MaxGraderErrors}, {"gate.max_errors", g.MaxErrors}} {
		if f.v != nil {
			inRange(p, f.field, *f.v, 0, 1)
		}
	}
	atLeastZero(p, "gate.min_n", float64(g.MinN))
	atLeastZero(p, "gate.max_cost_usd", g.MaxCostUSD)
	atLeastZero(p, "gate.max_latency_ms", float64(g.MaxLatencyMS))
	atLeastZero(p, "gate.sample", float64(g.Sample))

	if o := s.Online; o != nil {
		if o.Share <= 0 || o.Share > 1 {
			p.add("online.share", "must be more than 0 and at most 1, got %g", o.Share)
		}
		if every, err := time.ParseDuration(o.Every); err != nil {
			p.add("online.every", "must be a duration such as 1h, got %q", o.Every)
		} else if every < time.Minute {
			p.add("online.every", "must be at least 1m, got %s", o.Every)
		}
		atLeastZero(p, "online.label_per_day", float64(o.LabelPerDay))
	}
	for i, name := range s.Promotes {
		field := fmt.Sprintf("promotes[%d]", i)
		if name == "" {
			p.add(field, "must not be empty")
		} else if slices.Contains(s.Promotes[:i], name) {
			p.add(field, "%q appears twice", name)
		}
	}
	inRange(p, "floor", s.Floor, 0, 1)
	ValidateEvalSubject(p, s)
}

// scorerType is one scorer type with the fields of its own it needs and those it may set.
type scorerType struct {
	name       string
	needs, may []string
}

// scorerTypes are the thirteen scorer types, in the order of their constants. A scorer that sets a field its type
// does not read is refused, so a typo in a type is caught when the suite is written. The trace types read none of
// these fields: ValidateEvalSubject checks their tools, match and limits.
var scorerTypes = []scorerType{
	{ScorerRegex, []string{"pattern"}, nil},
	{ScorerExact, nil, []string{"value"}},
	{ScorerContains, nil, []string{"value"}},
	{ScorerJSONValid, nil, nil},
	{ScorerJSONSchema, []string{"schema"}, nil},
	{ScorerJSONFields, nil, []string{"fields"}},
	{ScorerNumeric, nil, []string{"min", "max"}},
	{ScorerLength, nil, []string{"min", "max"}},
	{ScorerJudge, []string{"judge"}, nil},
	{ScorerPairwise, []string{"judge"}, nil},
	{ScorerTraceTools, nil, nil},
	{ScorerTraceLoops, nil, nil},
	{ScorerTraceLimits, nil, nil},
}

// readers names the scorer types that read field as a message says it: "a regex scorer", "an exact or contains
// scorer".
func readers(field string) string {
	var names []string
	for _, t := range scorerTypes {
		if slices.Contains(t.needs, field) || slices.Contains(t.may, field) {
			names = append(names, t.name)
		}
	}
	article := "a"
	if strings.IndexByte("aeiou", names[0][0]) >= 0 {
		article = "an"
	}
	return article + " " + strings.Join(names, " or ") + " scorer"
}

// validate checks one scorer after its name: its type, its weight and the fields of its type.
func (sc *ScorerSpec) validate(p *problems, field string) {
	i := slices.IndexFunc(scorerTypes, func(t scorerType) bool { return t.name == sc.Type })
	if i < 0 {
		p.add(field+".type", "must be one of %s, got %q", strings.Join(keys(scorerTypes, func(t scorerType) string { return t.name }), ", "), sc.Type)
	}
	atLeastZero(p, field+".weight", sc.Weight)
	if i < 0 {
		return
	}
	t := scorerTypes[i]
	for _, f := range []struct {
		name string
		set  bool
	}{
		{"pattern", sc.Pattern != ""}, {"value", sc.Value != ""}, {"schema", len(sc.Schema) > 0}, {"fields", len(sc.Fields) > 0},
		{"min", sc.Min != nil}, {"max", sc.Max != nil}, {"judge", sc.Judge != ""},
	} {
		switch {
		case f.set && !slices.Contains(t.needs, f.name) && !slices.Contains(t.may, f.name):
			p.add(field+"."+f.name, "only %s reads %s", readers(f.name), f.name)
		case !f.set && slices.Contains(t.needs, f.name):
			p.add(field+"."+f.name, "is required")
		}
	}

	switch sc.Type {
	case ScorerRegex:
		if _, err := regexp.Compile(sc.Pattern); sc.Pattern != "" && err != nil {
			p.add(field+".pattern", "does not compile") // the pattern and the error may quote case text
		}
	case ScorerJSONSchema:
		if len(sc.Schema) > 0 && !bytes.HasPrefix(bytes.TrimSpace(sc.Schema), []byte("{")) {
			p.add(field+".schema", "must be a JSON object")
		}
	case ScorerJSONFields:
		for j, f := range sc.Fields {
			if f == "" {
				p.add(fmt.Sprintf("%s.fields[%d]", field, j), "must not be empty")
			}
		}
	case ScorerLength:
		if sc.Min != nil {
			atLeastZero(p, field+".min", *sc.Min)
		}
		if sc.Max != nil {
			atLeastZero(p, field+".max", *sc.Max)
		}
	case ScorerJudge, ScorerPairwise:
		if sc.Judge != "" {
			validName(p, field+".judge", sc.Judge)
		}
	}
	if sc.Min != nil && sc.Max != nil && *sc.Min > *sc.Max && slices.Contains(t.may, "min") {
		p.add(field+".min", "must be at most max %g, got %g", *sc.Max, *sc.Min)
	}
}

// uniqueName checks names[i]: it is required, a ValidName, and no earlier name of names repeats it.
func uniqueName(p *problems, field string, names []string, i int) {
	switch n := names[i]; {
	case n == "":
		p.add(field, "is required")
	case !ValidName(n):
		p.add(field, "must be 1 to 128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit, got %q", n)
	case slices.Contains(names[:i], n):
		p.add(field, "%q appears twice", n)
	}
}

// validName checks name: it is required and a ValidName.
func validName(p *problems, field, name string) { uniqueName(p, field, []string{name}, 0) }

// inRange adds a problem when v is outside [lo, hi].
func inRange(p *problems, field string, v, lo, hi float64) {
	if v < lo || v > hi {
		p.add(field, "must be between %g and %g, got %g", lo, hi, v)
	}
}

// atLeastZero adds a problem when v is below 0.
func atLeastZero(p *problems, field string, v float64) {
	if v < 0 {
		p.add(field, "must be 0 or more, got %g", v)
	}
}

// keys answers key of each element of s.
func keys[T any](s []T, key func(T) string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = key(v)
	}
	return out
}

// validRunner reports whether s is a subscription runner such as claude/sonnet: two parts split by one '/', each 1
// to 64 characters of [a-z0-9._-].
func validRunner(s string) bool {
	tool, model, ok := strings.Cut(s, "/")
	return ok && runnerPart(tool) && runnerPart(model)
}

func runnerPart(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
