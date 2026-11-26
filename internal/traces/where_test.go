// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// TestTraceWhereVectors: every vector of testdata/where.json parses to its filters, or fails with a message that
// starts with its error.
func TestTraceWhereVectors(t *testing.T) {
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
		got, err := traces.ParseWhere(v.In)
		if v.Error != "" {
			if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), v.Error) {
				t.Errorf("%q: %v, want an ErrInvalid starting %q", v.In, err, v.Error)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, v.Out) {
			t.Errorf("%q: %+v %v, want %+v", v.In, got, err, v.Out)
		}
	}

	// An unknown key lists the trace keys, the env alias and meta.<key>; metadata keys keep their case.
	_, err = traces.ParseWhere("colour:red")
	for _, k := range []string{"tool", "env", "environment", "meta.<key>", "sensitive", "trace_id"} {
		if err == nil || !strings.Contains(err.Error(), " "+k+",") && !strings.HasSuffix(err.Error(), " "+k) {
			t.Errorf("colour:red: %v, want the list to name %s", err, k)
		}
	}
	if got, err := traces.ParseWhere("meta.Plan:Pro"); err != nil || got[0].Key != "meta.Plan" || got[0].Values[0] != "Pro" {
		t.Errorf("meta.Plan:Pro: %+v %v", got, err)
	}
}

// TestTraceWhereSQL: the SQL and the parameters of each trace key, numbered after the parameters already in the
// list, and no value in the SQL text.
func TestTraceWhereSQL(t *testing.T) {
	tokens := "(t.input_tokens + t.cache_read_tokens + t.cache_write_tokens + t.reasoning_tokens + t.output_tokens)"
	for _, c := range []struct {
		where, sql string
		args       []any
	}{
		{"user:user-7", "t.user_id = ANY($3)", []any{[]string{"user-7"}}},
		{"name:invoke*", `(t.name LIKE $3 ESCAPE '\')`, []any{"invoke%"}},
		{"env:default", "CASE WHEN t.environment = '' THEN 'default' ELSE t.environment END = ANY($3)", []any{[]string{"default"}}},
		{"tool:refund,lookup_order", "t.tools && $3::text[]", []any{[]string{"refund", "lookup_order"}}},
		{"failed:refund step:chat", "t.failed_steps && $3::text[] AND t.names && $4::text[]", []any{[]string{"refund"}, []string{"chat"}}},
		{"step:execute_tool*", `EXISTS (SELECT 1 FROM unnest(t.names) AS v(x) WHERE (v.x LIKE $3 ESCAPE '\'))`, []any{`execute\_tool%`}},
		{"-tag:vip", "NOT (t.tags && $3::text[])", []any{[]string{"vip"}}},
		{"meta.plan:pro", "(t.metadata @> $3::jsonb)", []any{`{"plan":"pro"}`}},
		{"meta.plan:pro,team", "(t.metadata @> $3::jsonb OR t.metadata @> $4::jsonb)", []any{`{"plan":"pro"}`, `{"plan":"team"}`}},
		{"meta.plan:p*", `(coalesce(t.metadata ->> $3::text, '') LIKE $4 ESCAPE '\')`, []any{"plan", "p%"}},
		{"type:tool", "EXISTS (SELECT 1 FROM spans s WHERE s.project = t.project AND s.trace_id = t.trace_id AND s.type = ANY($3))",
			[]any{[]string{"tool"}}},
		{"-type:tool", "NOT (EXISTS (SELECT 1 FROM spans s WHERE s.project = t.project AND s.trace_id = t.trace_id AND s.type = ANY($3)))",
			[]any{[]string{"tool"}}},
		{"sensitive:true", "t.sensitive = ANY($3)", []any{[]bool{true}}},
		{"cost:>0", "t.cost_usd > $3::text::numeric", []any{"0"}},
		{"duration:>=1000 steps:<10 calls:2,3", "t.duration_ms >= $3::text::numeric AND t.spans < $4::text::numeric AND " +
			"t.calls = ANY($5::text[]::numeric[])", []any{"1000", "10", []string{"2", "3"}}},
		{"tokens:>100", tokens + " > $3::text::numeric", []any{"100"}},
		{"status:error trace_id:0af7651916cd43dd8448eb211c80319c", "t.status = ANY($3) AND t.trace_id = ANY($4)",
			[]any{[]string{"error"}, []string{"0af7651916cd43dd8448eb211c80319c"}}},
		{"", "TRUE", nil},
	} {
		filters, err := traces.ParseWhere(c.where)
		if err != nil {
			t.Fatalf("%q: %v", c.where, err)
		}
		args := []any{"demo", 7}
		sql, err := traces.WhereSQL("t", filters, &args)
		if err != nil || sql != c.sql {
			t.Errorf("%q: %q %v\nwant %q", c.where, sql, err, c.sql)
		}
		if want := append([]any{"demo", 7}, c.args...); !reflect.DeepEqual(args, want) {
			t.Errorf("%q: args %#v, want %#v", c.where, args, want)
		}
	}

	// Every text key, scalar, list, meta and type, in eq and prefix, holds a hostile value only as a parameter.
	for _, key := range []string{"name", "user", "session", "tenant", "env", "release", "tag", "operation", "model", "tool",
		"agent", "step", "failed", "type", "trace_id", "status", "meta.plan"} {
		for _, value := range []string{`"x'); DROP TABLE traces; --"`, `"x'); DROP TABLE traces; --"*`} {
			filters, err := traces.ParseWhere(key + ":" + value)
			if err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			var args []any
			sql, err := traces.WhereSQL("t", filters, &args)
			if err != nil || strings.Contains(sql, "DROP") || strings.Count(sql, "$") != len(args) {
				t.Errorf("%s:%s: %q %v with %d args", key, value, sql, err, len(args))
			}
		}
	}

	for _, c := range []struct {
		alias string
		f     core.Filter
		want  string
	}{
		{"", core.Filter{Key: "tool", Op: core.FilterEq, Values: []string{"x"}}, "the trace filter needs a table alias"},
		{"s", core.Filter{Key: "tool", Op: core.FilterEq, Values: []string{"x"}}, "the trace filter needs a table alias"},
		{"t", core.Filter{Key: "colour", Op: core.FilterEq, Values: []string{"x"}}, "unknown key colour"},
		{"t", core.Filter{Key: "meta.", Op: core.FilterEq, Values: []string{"x"}}, "unknown key meta."},
		{"t", core.Filter{Key: "tool", Op: core.FilterGt, Values: []string{"1"}}, "tool takes no >, >=, < or <="},
		{"t", core.Filter{Key: "tool", Op: core.FilterEq}, "tool needs a value"},
		{"t", core.Filter{Key: "cost", Op: core.FilterGt, Values: []string{"abc"}}, "cost takes a number"},
		{"t", core.Filter{Key: "meta.plan", Op: core.FilterLt, Values: []string{"1"}}, "meta.plan takes no >, >=, < or <="},
	} {
		var args []any
		if _, err := traces.WhereSQL(c.alias, []core.Filter{c.f}, &args); !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%q %+v: %v, want an ErrInvalid starting %q", c.alias, c.f, err, c.want)
		}
	}
}
