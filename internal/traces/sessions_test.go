// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// TestParseSessionWhere: the session filter takes user, env (environment), tag and cost; an unknown key's error
// lists the keys; only cost compares.
func TestParseSessionWhere(t *testing.T) {
	got, err := traces.ParseSessionWhere("user:user-7 env:staging tag:vip cost:>0.5")
	want := []core.Filter{
		{Key: "user", Op: core.FilterEq, Values: []string{"user-7"}},
		{Key: "environment", Op: core.FilterEq, Values: []string{"staging"}},
		{Key: "tag", Op: core.FilterEq, Values: []string{"vip"}},
		{Key: "cost", Op: core.FilterGt, Values: []string{"0.5"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v, want %+v", got, err, want)
	}
	for q, msg := range map[string]string{
		"status:error": "unknown key status; the keys are cost, env, environment, tag, user",
		"user:>1":      "only cost takes >, >=, < and <=",
		"session:a":    "unknown key session",
	} {
		_, err := traces.ParseSessionWhere(q)
		if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), msg) {
			t.Errorf("%q: %v, want an ErrInvalid starting %q", q, err, msg)
		}
	}
}

// TestSessionWhereSQL: each key's SQL, numbered after the parameters already in args; env and tag look into the
// session's traces in t, and a negation wraps the whole EXISTS.
func TestSessionWhereSQL(t *testing.T) {
	for _, c := range []struct {
		q, sql string
		arg    any
	}{
		{"tag:vip", "EXISTS (SELECT 1 FROM t WHERE t.session_id = s.session_id AND t.tags && $2::text[])", []string{"vip"}},
		{"tag:v*", `EXISTS (SELECT 1 FROM t, unnest(t.tags) AS v(x) WHERE t.session_id = s.session_id AND (v.x LIKE $2 ESCAPE '\'))`, "v%"},
		{"-env:staging", "NOT (EXISTS (SELECT 1 FROM t WHERE t.session_id = s.session_id AND " +
			"CASE WHEN t.environment = '' THEN 'default' ELSE t.environment END = ANY($2)))", []string{"staging"}},
		{"cost:>0.5", "s.cost_usd > $2::text::numeric", "0.5"},
		{"-user:u1", "NOT (s.user_id = ANY($2))", []string{"u1"}},
	} {
		args := []any{"demo"}
		f, err := traces.ParseSessionWhere(c.q)
		if err != nil {
			t.Fatalf("%q: %v", c.q, err)
		}
		sql, err := traces.SessionWhereSQL(f, &args)
		if err != nil || sql != c.sql || len(args) != 2 || !reflect.DeepEqual(args[1], c.arg) {
			t.Errorf("%q: %s %v %v\nwant %s [demo %v]", c.q, sql, args, err, c.sql, c.arg)
		}
	}
	args := []any{"demo"}
	if sql, err := traces.SessionWhereSQL(nil, &args); sql != "TRUE" || err != nil || len(args) != 1 {
		t.Errorf("no filter: %s %v %v", sql, args, err)
	}
	_, err := traces.SessionWhereSQL([]core.Filter{{Key: "status", Op: core.FilterEq, Values: []string{"error"}}}, &args)
	if !errors.Is(err, core.ErrInvalid) {
		t.Errorf("an unknown key: %v, want ErrInvalid", err)
	}
}
