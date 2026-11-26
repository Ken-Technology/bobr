// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// The rule engine. Each attribute family (the attributes one kind of instrumentation writes) is a table of
// data: whether a span is a model call, and which attributes hold each row field, in order. The engine asks
// the families by rank. The idea of a rule table per family, as data, comes from Opik's GenAIMappingRules
// (Apache-2.0, see NOTICE).

// Verdict is what one family says about one span.
type Verdict int

const (
	NotMine   Verdict = iota // the family does not know this span
	ModelCall                // a leaf model call: it becomes a row
	NotModel                 // an agent, tool, chain or retrieval span: skipped_not_model
	OuterSpan                // a wrapper around a model call span: skipped_outer_span
)

// Field is a row field a family fills.
type Field string

const (
	FieldOperation     Field = "operation"
	FieldGroup         Field = "group"
	FieldModel         Field = "model"    // the vendor's model id as the app saw it
	FieldProvider      Field = "provider" // the vendor as the instrumentation names it
	FieldInput         Field = "input_tokens"
	FieldCacheRead     Field = "cache_read_tokens"
	FieldCacheWrite    Field = "cache_write_tokens"
	FieldReasoning     Field = "reasoning_tokens"
	FieldOutput        Field = "output_tokens"
	FieldCost          Field = "cost_usd" // a reported cost; it goes in usage.vendor_cost_usd
	FieldFinishReason  Field = "finish_reason"
	FieldErrorType     Field = "error_type"
	FieldTenant        Field = "tenant"
	FieldEntity        Field = "entity"
	FieldUnit          Field = "unit"
	FieldSession       Field = "session"
	FieldPromptName    Field = "prompt_name"
	FieldPromptVersion Field = "prompt_version"
)

// TextShape is how a family writes messages on a span. Task 10 reads them.
type TextShape int

const (
	TextJSON    TextShape = iota // a JSON array of messages, or an object with "messages"
	TextIndexed                  // one attribute per message part: <Attr>.<i>.<RoleKey> and <Attr>.<i>.<ContentKey>
	TextPlain                    // the whole value is one text
)

// TextSource is one place a family writes messages.
type TextSource struct {
	Attr                string // the attribute, or the prefix for TextIndexed
	Side                string // "input", "output" or "system"
	Shape               TextShape
	RoleKey, ContentKey string // TextIndexed only
}

// Family is one attribute family's rule table.
type Family struct {
	Name string
	// Rank is the family's place in spec 3.5 step 3: bobr 0, gen_ai 1, gen_ai_legacy 2, langfuse 3,
	// ai 4, llm 5, traceloop 6. A lower rank wins a field both families fill.
	Rank int
	// Classify says whether the span is a model call. Nil means the family only fills fields.
	Classify func(s *Span) Verdict
	// OpWord is the word of {service.name}.{word} when no operation attribute is set; nil or "" means none.
	OpWord func(s *Span) string
	// Fields lists, per row field, the attributes to read in order. "attr#key" reads key from the JSON
	// object held in attr ("langfuse.observation.usage_details#input").
	Fields map[Field][]string
	// InputHasCache reports whether this family's input count includes the cache read and write tokens.
	InputHasCache func(s *Span) bool
	// OutputHasReasoning reports whether this family's output count includes the reasoning tokens.
	OutputHasReasoning func(s *Span) bool
	Text               []TextSource
}

// registered holds the families by Rank. Families register from init(), so it is only read afterwards.
var registered []*Family

// Register adds a family. Families call it from init(). It panics on a second family with the same
// Name or Rank, or a Rank below 0.
func Register(f Family) {
	if f.Rank < 0 {
		panic(fmt.Sprintf("otlp: family %q has rank %d, below 0", f.Name, f.Rank))
	}
	for _, g := range registered {
		if g.Name == f.Name || g.Rank == f.Rank {
			panic(fmt.Sprintf("otlp: family %q (rank %d) repeats family %q (rank %d)", f.Name, f.Rank, g.Name, g.Rank))
		}
	}
	registered = append(registered, &f)
	slices.SortFunc(registered, func(a, b *Family) int { return a.Rank - b.Rank })
}

// families returns the registered families by Rank.
func families() []*Family { return registered }

// mapped is one span the engine maps to a row.
type mapped struct {
	span   *Span
	family *Family           // the family whose Classify said ModelCall
	values map[Field]string  // the first value present for each field, over every family by Rank
	from   map[Field]*Family // the family that gave each value
}

// classify asks the families by Rank; the first answer that is not NotMine decides.
// No family knows the span: NotModel.
func classify(s *Span) (Verdict, *Family) {
	for _, f := range families() {
		if f.Classify == nil {
			continue
		}
		if v := f.Classify(s); v != NotMine {
			return v, f
		}
	}
	return NotModel, nil
}

// mapSpan reads every field over every family by Rank: for each field, the first family with an
// attribute present that is not "" gives the value.
func mapSpan(s *Span, f *Family) *mapped {
	m := &mapped{span: s, family: f, values: map[Field]string{}, from: map[Field]*Family{}}
	for _, fam := range families() {
		for field, attrs := range fam.Fields {
			if _, done := m.values[field]; done {
				continue
			}
			for _, attr := range attrs {
				v := read(s.Attrs, attr)
				if field == FieldFinishReason {
					v = firstOfArray(v)
				}
				if v != "" {
					m.values[field], m.from[field] = v, fam
					break
				}
			}
		}
	}
	return m
}

// read is one attribute's value: attrs[attr], or for "attr#key" the value of key in the JSON object held
// in attr (a string as is, any other JSON value as its JSON text, null as ""). "" when absent.
func read(attrs Attrs, attr string) string {
	name, key, sub := strings.Cut(attr, "#")
	v := attrs[name]
	if !sub || v == "" {
		return v
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(v), &obj) != nil {
		return ""
	}
	return jsonText(obj[key])
}

// jsonText is a JSON value as text: a string as is, null or no value as "", any other value as its JSON.
func jsonText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if raw == nil || string(raw) == "null" {
		return ""
	}
	return string(raw)
}

// firstOfArray reads a JSON array of strings as its first element ("" for an empty array); any other
// value stays as it is.
func firstOfArray(v string) string {
	if !strings.HasPrefix(v, "[") {
		return v
	}
	var list []string
	if json.Unmarshal([]byte(v), &list) != nil {
		return v
	}
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

func (m *mapped) str(f Field) string { return m.values[f] }

// int is the value as a whole number; a decimal value is cut; not a number is 0.
func (m *mapped) int(f Field) int64 {
	v := strings.TrimSpace(m.values[f])
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n
	}
	x, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(x) || x >= math.MaxInt64 || x <= math.MinInt64 {
		return 0
	}
	return int64(x)
}

// float is the value as a number; false when absent or not a finite number.
func (m *mapped) float(f Field) (float64, bool) {
	x, err := strconv.ParseFloat(strings.TrimSpace(m.values[f]), 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, false
	}
	return x, true
}
