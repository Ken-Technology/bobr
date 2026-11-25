// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"
)

func TestBudgetCheckBuild(t *testing.T) {
	check := mustFind(t, "budget", "check")
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"op": "support.reply"}, "operation=support.reply"},
		{Values{"op": "support.reply", "tenant": "t-new"}, "operation=support.reply&tenant=t-new"},
		{Values{"op": "support.reply", "tenant": "t-new", "entity": "e-1"}, "entity=e-1&operation=support.reply&tenant=t-new"},
	} {
		req, err := check.Build(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if req.Method != "GET" || req.Path != "/admin/v1/budget-check" || req.Query.Encode() != c.want || req.Body != nil {
			t.Errorf("Build(%v) = %s %s?%s, want GET /admin/v1/budget-check?%s", c.v, req.Method, req.Path, req.Query.Encode(), c.want)
		}
	}
}

func TestPrintBudgetCheck(t *testing.T) {
	var b bytes.Buffer
	body := `{"operation":"support.reply","tenant":"t-new","would_admit":true,"switch_to":"small-1","budgets":[` +
		`{"budget":"cap","bucket":"tenant=t-new","metric":"usd","spent":0.000022,"limit":0.000001,"remaining":0,"hard":true,"mode":"enforce","would_admit":false},` +
		`{"budget":"watch","bucket":"","metric":"calls","spent":1,"limit":5,"remaining":4,"hard":false,"mode":"observe","would_admit":true}]}`
	if err := printBudgetCheck(&b, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	want := [][]string{
		{"would", "admit:", "yes"},
		{"switch", "to:", "small-1"},
		{"BUDGET", "BUCKET", "SPENT", "LIMIT", "REMAINING", "HARD", "MODE", "ADMIT"},
		{"cap", "tenant=t-new", "0.000022", "0.000001", "0", "yes", "enforce", "no"},
		{"watch", "(all)", "1", "5", "4", "no", "observe", "yes"},
	}
	if len(lines) != len(want) {
		t.Fatalf("printed %q, want %d lines", b.String(), len(want))
	}
	for i, w := range want {
		if got := strings.Fields(lines[i]); strings.Join(got, " ") != strings.Join(w, " ") {
			t.Errorf("line %d: %q, want %q", i, lines[i], strings.Join(w, " "))
		}
	}

	b.Reset()
	if err := printBudgetCheck(&b, []byte(`{"operation":"support.reply","would_admit":false,"budgets":[]}`)); err != nil {
		t.Fatal(err)
	}
	if b.String() != "would admit: no\nno budget applies\n" {
		t.Errorf("with no budget printed %q", b.String())
	}
}
