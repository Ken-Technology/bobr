// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestParseWhereWithKeys: the grammar reads any key set: aliases, numeric and bool keys, a prefix key that keeps
// its case, and messages built from the set.
func TestParseWhereWithKeys(t *testing.T) {
	keys := Keys{Names: []string{"a", "b", "n"}, Aliases: map[string]string{"x": "a"}, Numeric: []string{"n"},
		Bool: []string{"b"}, Prefix: "m."}
	for in, want := range map[string][]core.Filter{
		"x:1":             {{Key: "a", Op: core.FilterEq, Values: []string{"1"}}},
		"n:>2":            {{Key: "n", Op: core.FilterGt, Values: []string{"2"}}},
		"n:2.5":           {{Key: "n", Op: core.FilterEq, Values: []string{"2.5"}}},
		"b:true -m.Key:v": {{Key: "b", Op: core.FilterEq, Values: []string{"true"}}, {Key: "m.Key", Op: core.FilterEq, Values: []string{"v"}, Negate: true}},
		"m.plan:p*":       {{Key: "m.plan", Op: core.FilterPrefix, Values: []string{"p"}}},
	} {
		got, err := ParseWhereWith(in, keys)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v %v, want %+v", in, got, err, want)
		}
	}
	for in, want := range map[string]string{
		"a:>2":    "only n takes >, >=, < and <=",
		"m.x:>2":  "only n takes >, >=, < and <=",
		"b:maybe": "b takes true or false",
		"n:abc":   "n takes a number",
		"m.:v":    "unknown key m.; the keys are a, b, m.<key>, n, x",
		"zz:1":    "unknown key zz; the keys are a, b, m.<key>, n, x",
		"a:":      "a needs a value",
		"a:p*,q":  "a mixes exact and prefix values",
	} {
		_, err := ParseWhereWith(in, keys)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != want {
			t.Errorf("%q: %v, want an ErrInvalid %q", in, err, want)
		}
	}

	// The comparison message follows the numeric keys: two read "a and b", none "no key".
	two := keys
	two.Numeric = []string{"n", "a"}
	if _, err := ParseWhereWith("b:>1", two); err == nil || err.Error() != "only n and a take >, >=, < and <=" {
		t.Errorf("two numeric keys: %v", err)
	}
	none := keys
	none.Numeric, none.Prefix = nil, ""
	if _, err := ParseWhereWith("n:>1", none); err == nil || err.Error() != "no key takes >, >=, < or <=" {
		t.Errorf("no numeric key: %v", err)
	}
	// Without a prefix, "m.x" is an unknown key and the list names no prefix key.
	if _, err := ParseWhereWith("m.x:1", none); err == nil || err.Error() != "unknown key m.x; the keys are a, b, n, x" {
		t.Errorf("no prefix: %v", err)
	}
}

// TestParseWhereUnchanged: every vector of testdata/where.json, and every message, reads the same through
// ParseWhere as task 11's parser read it: the calls key set is the catalog's dimensions and aliases.
func TestParseWhereUnchanged(t *testing.T) {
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
	for _, v := range vectors {
		got, err := ParseWhere(v.In)
		with, errWith := ParseWhereWith(v.In, callKeys)
		if !reflect.DeepEqual(got, with) || (err == nil) != (errWith == nil) || err != nil && err.Error() != errWith.Error() {
			t.Errorf("%q: ParseWhere %+v %v, ParseWhereWith %+v %v", v.In, got, err, with, errWith)
		}
		if v.Error != "" {
			if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), v.Error) {
				t.Errorf("%q: %v, want an ErrInvalid starting %q", v.In, err, v.Error)
			}
		} else if err != nil || !reflect.DeepEqual(got, v.Out) {
			t.Errorf("%q: %+v %v, want %+v", v.In, got, err, v.Out)
		}
	}

	// The unknown key's list is every dimension and alias, sorted, and nothing else.
	var list []string
	for _, d := range core.Dimensions {
		list = append(list, d.Name)
	}
	for a := range core.FilterAliases {
		list = append(list, a)
	}
	slices.Sort(list)
	if _, err := ParseWhere("nope:1"); err == nil || err.Error() != "unknown key nope; the keys are "+strings.Join(list, ", ") {
		t.Errorf("nope:1: %v", err)
	}
	if _, err := ParseWhere("operation:>1"); err == nil || err.Error() != "only cost, latency, ttft, tokens, attempt and tier take >, >=, < and <=" {
		t.Errorf("operation:>1: %v", err)
	}
	if _, err := ParseWhere("latency:>1.5"); err == nil || err.Error() != "latency takes a whole number" {
		t.Errorf("latency:>1.5: %v", err)
	}
}

// TestColumnFilterSQL: one filter over one column expression, its parameters numbered after the ones already in
// the list.
func TestColumnFilterSQL(t *testing.T) {
	for _, c := range []struct {
		name, typ string
		f         core.Filter
		sql       string
		arg       any
	}{
		{"text eq", "text", core.Filter{Key: "k", Op: core.FilterEq, Values: []string{"a", "b"}}, "col = ANY($3)", []string{"a", "b"}},
		{"text prefix", "text", core.Filter{Key: "k", Op: core.FilterPrefix, Values: []string{"a_b"}}, `(col LIKE $3 ESCAPE '\')`, `a\_b%`},
		{"numeric gte", "numeric", core.Filter{Key: "k", Op: core.FilterGte, Values: []string{"0.5"}}, "col >= $3::text::numeric", "0.5"},
		{"numeric eq", "numeric", core.Filter{Key: "k", Op: core.FilterEq, Values: []string{"1", "2.5"}}, "col = ANY($3::text[]::numeric[])", []string{"1", "2.5"}},
		{"bigint lt", "bigint", core.Filter{Key: "k", Op: core.FilterLt, Values: []string{"7"}}, "col < $3::bigint", int64(7)},
		{"boolean eq", "boolean", core.Filter{Key: "k", Op: core.FilterEq, Values: []string{"true"}}, "col = ANY($3)", []bool{true}},
		{"negated", "text", core.Filter{Key: "k", Op: core.FilterEq, Values: []string{"a"}, Negate: true}, "NOT (col = ANY($3))", []string{"a"}},
	} {
		args := []any{"demo", 7}
		sql, err := ColumnFilterSQL("col", c.typ, c.f, &args)
		if err != nil || sql != c.sql || !reflect.DeepEqual(args, []any{"demo", 7, c.arg}) {
			t.Errorf("%s: %q %v %#v, want %q with %#v", c.name, sql, err, args, c.sql, c.arg)
		}
	}
	for _, c := range []struct {
		typ  string
		f    core.Filter
		want string
	}{
		{"numeric", core.Filter{Key: "cost", Op: core.FilterGt, Values: []string{"abc"}}, "cost takes a number"},
		{"boolean", core.Filter{Key: "sensitive", Op: core.FilterEq, Values: []string{"maybe"}}, "sensitive takes true or false"},
		{"numeric", core.Filter{Key: "cost", Op: core.FilterPrefix, Values: []string{"1"}}, "cost takes no prefix"},
		{"text", core.Filter{Key: "tool", Op: core.FilterGt, Values: []string{"1"}}, "tool takes no >, >=, < or <="},
		{"text", core.Filter{Key: "tool", Op: core.FilterEq}, "tool needs a value"},
	} {
		var args []any
		if _, err := ColumnFilterSQL("col", c.typ, c.f, &args); !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%+v: %v, want an ErrInvalid %q", c.f, err, c.want)
		}
	}
}
