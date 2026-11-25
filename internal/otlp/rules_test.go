// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"testing"
	"time"
)

// testSpan is a span with ids, a 1,200 ms duration and attrs.
func testSpan(attrs Attrs) *Span {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return &Span{TraceID: "5b8efff798038103d269b633813fc60c", SpanID: "eee19b7ec3c1b174",
		Start: start, End: start.Add(1200 * time.Millisecond), Attrs: attrs}
}

// The families answer by rank: gen_ai's model operations are model calls, its other operations are not,
// bobr's rank 0 wins over gen_ai, and a span no family knows is not a model call.
func TestClassifyFamilies(t *testing.T) {
	for _, c := range []struct {
		name   string
		attrs  Attrs
		want   Verdict
		family string
	}{
		{"chat", Attrs{"gen_ai.operation.name": "chat"}, ModelCall, "gen_ai"},
		{"embeddings", Attrs{"gen_ai.operation.name": "embeddings"}, ModelCall, "gen_ai"},
		{"text_completion", Attrs{"gen_ai.operation.name": "text_completion"}, ModelCall, "gen_ai"},
		{"generate_content", Attrs{"gen_ai.operation.name": "generate_content"}, ModelCall, "gen_ai"},
		{"invoke_agent", Attrs{"gen_ai.operation.name": "invoke_agent"}, NotModel, "gen_ai"},
		{"execute_tool", Attrs{"gen_ai.operation.name": "execute_tool"}, NotModel, "gen_ai"},
		{"bobr over gen_ai", Attrs{"bobr.operation": "support.reply", "bobr.usage.output_tokens": "5",
			"gen_ai.operation.name": "invoke_agent"}, ModelCall, "bobr"},
		{"bobr without usage", Attrs{"bobr.operation": "support.reply"}, NotModel, "bobr"},
		{"nothing known", Attrs{"http.method": "GET"}, NotModel, ""},
	} {
		v, f := classify(testSpan(c.attrs))
		name := ""
		if f != nil {
			name = f.Name
		}
		if v != c.want || name != c.family {
			t.Errorf("%s: %v from %q, want %v from %q", c.name, v, name, c.want, c.family)
		}
	}
}

// A second family with a name or a rank already taken, or a rank below 0, panics.
func TestRegisterRefusesDuplicates(t *testing.T) {
	before := len(families())
	for name, f := range map[string]Family{
		"name taken":   {Name: "gen_ai", Rank: 40},
		"rank taken":   {Name: "other", Rank: 1},
		"rank below 0": {Name: "neg", Rank: -1},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			Register(f)
		}()
	}
	if len(families()) != before {
		t.Fatalf("a refused family was registered")
	}
	fs := families()
	if fs[0].Name != "bobr" || fs[1].Name != "gen_ai" {
		t.Fatalf("families by rank: %s, %s", fs[0].Name, fs[1].Name)
	}
}

// Each field takes the first value present over the families by rank; "attr#key" reads a JSON object; a
// JSON array reads as its first element for the finish reason.
func TestMapSpan(t *testing.T) {
	s := testSpan(Attrs{
		"bobr.model":                     "",
		"gen_ai.request.model":           "small-1",
		"gen_ai.response.model":          "small-1-2026",
		"gen_ai.response.finish_reasons": `["length","stop"]`,
		"bobr.tenant":                    "acme",
		"gen_ai.usage.input_tokens":      "12.9",
		"gen_ai.usage.output_tokens":     "lots",
		"gen_ai.usage.cost":              "NaN",
	})
	m := mapSpan(s, nil)
	if m.str(FieldModel) != "small-1-2026" || m.from[FieldModel].Name != "gen_ai" {
		t.Errorf("model %q from %v: the empty bobr.model is absent, and the response model comes first", m.str(FieldModel), m.from[FieldModel])
	}
	if m.str(FieldFinishReason) != "length" || m.str(FieldTenant) != "acme" {
		t.Errorf("finish %q tenant %q", m.str(FieldFinishReason), m.str(FieldTenant))
	}
	if m.int(FieldInput) != 12 || m.int(FieldOutput) != 0 {
		t.Errorf("input %d output %d: a decimal is cut, not a number is 0", m.int(FieldInput), m.int(FieldOutput))
	}
	if _, ok := m.float(FieldCost); ok {
		t.Error("NaN cost read as a number")
	}
	a := Attrs{"usage": `{"input":12,"model":"m-1","none":null,"nested":{"a":1}}`}
	for attr, want := range map[string]string{
		"usage#input": "12", "usage#model": "m-1", "usage#none": "", "usage#nested": `{"a":1}`, "usage#missing": "",
		"usage": a["usage"], "absent#input": "",
	} {
		if got := read(a, attr); got != want {
			t.Errorf("read %s = %q, want %q", attr, got, want)
		}
	}
	if got := read(Attrs{"x": "not json"}, "x#k"); got != "" {
		t.Errorf("read of a value that is not JSON: %q", got)
	}
}

// The minute limit is a fixed window per project: past the limit it refuses with the time to the next minute.
func TestMinuteLimit(t *testing.T) {
	var l minuteLimit
	now := time.Date(2026, 1, 1, 10, 0, 20, 0, time.UTC)
	if ok, _ := l.take("demo", 3, 5, now); !ok {
		t.Fatal("first 3 refused")
	}
	ok, wait := l.take("demo", 3, 5, now.Add(10*time.Second))
	if ok || wait < time.Second || wait > time.Minute || wait != 30*time.Second {
		t.Fatalf("next 3: %v, wait %v; want refused, 30s to the minute", ok, wait)
	}
	if ok, _ := l.take("other", 5, 5, now); !ok {
		t.Fatal("another project shares the window's count")
	}
	if ok, _ := l.take("demo", 2, 5, now); !ok {
		t.Fatal("2 more, to exactly 5, refused")
	}
	if ok, wait := l.take("demo", 1, 5, now.Add(39*time.Second+900*time.Millisecond)); ok || wait != time.Second {
		t.Fatalf("100 ms before the minute: %v %v, want refused with 1s", ok, wait)
	}
	if ok, _ := l.take("demo", 3, 5, now.Add(time.Minute)); !ok {
		t.Fatal("the next minute refused 3")
	}
}
