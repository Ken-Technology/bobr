// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestParseWhereVectors: every vector in testdata/where.json parses to its expected filters, or fails with its
// expected error.
func TestParseWhereVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/where.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		In    string        `json:"in"`
		Out   []core.Filter `json:"out"`
		Error string        `json:"error"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 20 {
		t.Fatalf("%d vectors, want the whole file", len(vectors))
	}
	for _, v := range vectors {
		got, err := ParseWhere(v.In)
		if v.Error != "" {
			if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), v.Error) {
				t.Errorf("%q: %v, want an ErrInvalid starting %q", v.In, err, v.Error)
			}
			continue
		}
		if err != nil || got == nil || !reflect.DeepEqual(got, v.Out) {
			t.Errorf("%q: %+v %v, want %+v", v.In, got, err, v.Out)
		}
	}
}

// TestParseWhereErrors: each malformed term fails with its message.
func TestParseWhereErrors(t *testing.T) {
	_, err := ParseWhere("nope:x")
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "unknown key nope") {
		t.Fatalf("nope:x: %v", err)
	}
	// The message lists the keys and aliases, sorted.
	for _, key := range []string{"operation", "vendor", "op", "cache", "tagged", "cost"} {
		if !strings.Contains(err.Error(), " "+key+",") && !strings.HasSuffix(err.Error(), " "+key) {
			t.Errorf("nope:x: the message lacks %s: %s", key, err)
		}
	}
	if strings.Index(err.Error(), "attempt") > strings.Index(err.Error(), "vendor") {
		t.Errorf("nope:x: the keys are not sorted: %s", err)
	}
	for in, want := range map[string]string{
		"vendor:>3":           "only cost, latency, ttft, tokens, attempt and tier take >, >=, < and <=",
		"cost:abc":            "cost takes a number",
		"cost:>":              "cost takes a number",
		"cost:1e5":            "cost takes a number",
		"latency:>2.5":        "latency takes a whole number",
		"tier:1*":             "tier takes a number",
		"operation:":          "operation needs a value",
		"vendor:a,,b":         "vendor needs a value",
		`tenant:"open`:        "unclosed quote",
		"vendor:a*,b":         "vendor mixes exact and prefix values",
		"stream:yes":          "stream takes true or false",
		"trusted:t*":          "trusted takes true or false",
		"operation":           "operation is not key:value",
		`"op x":y`:            `"op x":y is not key:value`,
		"op:a vendor:b nope:": "unknown key nope",
		"tenant:a\x00b":       "a filter holds a NUL byte or text that is not UTF-8",
		"tenant:\xff":         "a filter holds a NUL byte or text that is not UTF-8",
	} {
		_, err := ParseWhere(in)
		if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: %v, want an ErrInvalid starting %q", in, err, want)
		}
	}

	// A number longer than any cost the ledger holds is refused before Postgres, which overflows on thousands of
	// digits.
	if _, err := ParseWhere("cost:>0." + strings.Repeat("1", 40)); !errors.Is(err, core.ErrInvalid) || err.Error() != "cost takes a number" {
		t.Errorf("a 42-character cost: %v", err)
	}

	// Quotes: spaces and commas inside, escapes, a quoted star taken as written, and an empty quoted value.
	got, err := ParseWhere(`tenant:"acme, \"big\" corp",b -error:"" operation:"faq*"  entity:x\y`)
	want := []core.Filter{
		{Key: "tenant", Op: core.FilterEq, Values: []string{`acme, "big" corp`, "b"}},
		{Key: "error_kind", Op: core.FilterEq, Values: []string{""}, Negate: true},
		{Key: "operation", Op: core.FilterEq, Values: []string{"faq*"}},
		{Key: "entity", Op: core.FilterEq, Values: []string{`x\y`}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("quotes: %+v %v\nwant %+v", got, err, want)
	}
	if got, err := ParseWhere(" \t "); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("blank: %+v %v, want no filters", got, err)
	}
}

// TestWhereSQL: the SQL text and the parameters of each op, numbered after the parameters already in the list.
func TestWhereSQL(t *testing.T) {
	for _, c := range []struct {
		where, alias, sql string
		args              []any
	}{
		{"vendor:fake-a,fake-b", "r", "r.vendor = ANY($3)", []any{[]string{"fake-a", "fake-b"}}},
		{"operation:support_x.*,faq%*", "r", `(r.operation LIKE $3 ESCAPE '\' OR r.operation LIKE $4 ESCAPE '\')`,
			[]any{`support\_x.%`, `faq\%%`}},
		{"cost:>0.01", "r", "r.cost_usd > $3::text::numeric", []any{"0.01"}},
		{"-status:ok", "r", "NOT (r.status = ANY($3))", []any{[]string{"ok"}}},
		{"tagged:true", "r", "r.run <> ''", nil},
		{"-tagged:false", "", "NOT (run = '')", nil},
		{"prompt:faq@3", "r", "(CASE WHEN r.prompt_name = '' THEN '' ELSE r.prompt_name || '@' || r.prompt_version::text END) = ANY($3)",
			[]any{[]string{"faq@3"}}},
		{"model_version:3", "r", "r.model_version = ANY($3::bigint[])", []any{[]int64{3}}},
		{"tokens:>=100", "r", "(r.input_tokens + r.cache_read_tokens + r.cache_write_tokens + r.cache_write_long_tokens + " +
			"r.reasoning_tokens + r.output_tokens) >= $3::bigint", []any{int64(100)}},
		{"tier:0,1 stream:true", "r", "r.tier = ANY($3::bigint[]) AND r.stream = ANY($4)", []any{[]int64{0, 1}, []bool{true}}},
		{"latency:<250 call_id:abc", "", "latency_ms < $3::bigint AND call_id::text = ANY($4)", []any{int64(250), []string{"abc"}}},
		{"cost:0.000000001,123456789.123456789", "", "cost_usd = ANY($3::text[]::numeric[])",
			[]any{[]string{"0.000000001", "123456789.123456789"}}},
		{"", "r", "TRUE", nil},
	} {
		filters, err := ParseWhere(c.where)
		if err != nil {
			t.Fatalf("%q: %v", c.where, err)
		}
		args := []any{"demo", 7}
		sql, err := WhereSQL(c.alias, filters, &args)
		if err != nil || sql != c.sql {
			t.Errorf("%q: %q %v\nwant %q", c.where, sql, err, c.sql)
		}
		if want := append([]any{"demo", 7}, c.args...); !reflect.DeepEqual(args, want) {
			t.Errorf("%q: args %#v, want %#v", c.where, args, want)
		}
	}

	// Without an alias, the prompt filter reads the prompt dimension's own expression, so prompt:"" finds the rows
	// a by prompt breakdown shows under "".
	prompt, _ := core.DimensionByName("prompt")
	var args []any
	if sql, err := WhereSQL("", []core.Filter{{Key: "prompt", Op: core.FilterEq, Values: []string{""}}}, &args); err != nil ||
		sql != "("+prompt.Column+") = ANY($1)" {
		t.Errorf("prompt:\"\": %q %v, want the dimension's column %q", sql, err, prompt.Column)
	}

	// model_version is a bigint column: a value that is not a whole number, or a prefix, is refused before any SQL
	// runs.
	for where, want := range map[string]string{
		"model_version:abc": "model_version takes a whole number",
		"model_version:1*":  "model_version takes no prefix",
	} {
		filters, err := ParseWhere(where)
		if err != nil {
			t.Fatalf("%q: %v", where, err)
		}
		var args []any
		if _, err := WhereSQL("r", filters, &args); !errors.Is(err, core.ErrInvalid) || err.Error() != want {
			t.Errorf("%q: %v, want an ErrInvalid %q", where, err, want)
		}
	}

	// Every key of the catalog has a column: a filter on each builds.
	for _, d := range core.Dimensions {
		value := "x"
		switch d.Name {
		case "stream", "trusted", "tagged":
			value = "true"
		case "cost", "latency", "ttft", "tokens", "attempt", "tier", "model_version":
			value = "1"
		}
		filters, err := ParseWhere(d.Name + ":" + value)
		if err != nil {
			t.Fatalf("%s: %v", d.Name, err)
		}
		var args []any
		if _, err := WhereSQL("r", filters, &args); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
	}
}

// TestWhereNoCallerText: a where value reaches the statements only as a parameter, at both grains and in both
// windows of a compare, and every statement uses each of its parameters once.
func TestWhereNoCallerText(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	where := `tenant:"x'; DROP TABLE calls; --" operation:support.* -cost:>0.5`
	for _, grain := range []string{core.GrainAttempts, core.GrainCalls} {
		f := &queueRunner{answers: [][][]any{{}, {{0.0}}, {}, {{0.0}}}}
		q := core.QuerySpec{Grain: grain, Measures: []string{"calls"}, By: []string{"operation"}, Interval: "hour", Where: where,
			Compare: "previous", Order: "delta:calls"}
		res, err := Run(context.Background(), "demo", q, now, f.run)
		if err != nil {
			t.Fatalf("%s: %v", grain, err)
		}
		if len(res.Filters) != 3 || len(f.sql) != 4 {
			t.Fatalf("%s: filters %+v, %d statements", grain, res.Filters, len(f.sql))
		}
		for i, sql := range f.sql {
			if strings.Contains(sql, "DROP") || strings.Contains(sql, "x'") || strings.Contains(sql, "support.") {
				t.Errorf("%s: statement %d holds caller text:\n%s", grain, i, sql)
			}
			if strings.Count(sql, "$") != len(f.args[i]) {
				t.Errorf("%s: statement %d has %d placeholders for %d parameters:\n%s", grain, i, strings.Count(sql, "$"), len(f.args[i]), sql)
			}
		}
	}
}
