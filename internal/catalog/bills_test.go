// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func billsCommand(t *testing.T, words ...string) Command {
	t.Helper()
	c, rest, ok := Find(words)
	if !ok || len(rest) != 0 {
		t.Fatalf("no command %q", strings.Join(words, " "))
	}
	return c
}

func TestBillsImportBuild(t *testing.T) {
	c := billsCommand(t, "bills", "import")
	if !c.Write || ToolName(c) != "bills_import" {
		t.Fatalf("bills import: Write %v, tool %s", c.Write, ToolName(c))
	}
	content := "vendor,day,amount_usd\nfake-a,2026-11-01,1.5\n"
	req, err := c.Prepare(Values{"file": content, "reason": "test", "dry-run": true})
	if err != nil {
		t.Fatal(err)
	}
	body, ok := req.Body.(core.BillsImport)
	if req.Method != "PUT" || req.Path != "/admin/v1/bills" || !ok || body.CSV != content ||
		req.Header[core.HeaderReason] != "test" || req.Query.Get("dry_run") != "true" {
		t.Fatalf("bills import request: %+v", req)
	}
	if req, err := c.Prepare(Values{"file": content}); err != nil || req.Header[core.HeaderReason] != "" {
		t.Fatalf("bills import without a note: %+v, %v; want it built with no note", req, err)
	}
}

func TestBillsImportPrint(t *testing.T) {
	c := billsCommand(t, "bills", "import")
	for body, want := range map[string]string{
		`{"imported":3,"change":{"id":12,"kind":"bills"}}`: "imported 3 bills (change 12)\n",
		`{"imported":3,"change":{"id":0,"kind":"bills"}}`:  "would import 3 bills\ndry run: nothing was written\n",
		`{"imported":0}`: "no changes\n",
	} {
		var out bytes.Buffer
		if err := c.Print(&out, []byte(body)); err != nil || out.String() != want {
			t.Errorf("print %s = %q, %v; want %q", body, out.String(), err, want)
		}
	}
}

func TestBillsReconcileBuild(t *testing.T) {
	c := billsCommand(t, "bills", "reconcile")
	req, err := c.Prepare(Values{"since": "2026-11-01", "until": "2026-11-20", "vendor": "fake-a", "tolerance": 0.1})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/bills/reconcile" || req.Query.Get("since") != "2026-11-01" ||
		req.Query.Get("until") != "2026-11-20" || req.Query.Get("vendor") != "fake-a" || req.Query.Get("tolerance") != "0.1" {
		t.Fatalf("bills reconcile request: %+v", req)
	}
	// The default tolerance is sent; no date is sent when none is given.
	if req, err = c.Prepare(Values{}); err != nil || req.Query.Get("tolerance") != "0.05" || req.Query.Has("since") || req.Query.Has("until") {
		t.Fatalf("bills reconcile with no flags: %v %+v", err, req)
	}
	for _, flag := range []string{"since", "until"} {
		if _, err := c.Prepare(Values{flag: "11/20/2026"}); err == nil || !strings.Contains(err.Error(), "--"+flag) {
			t.Errorf("--%s 11/20/2026: %v, want an error naming --%s", flag, err, flag)
		}
	}
}

func TestBillsReconcilePrint(t *testing.T) {
	c := billsCommand(t, "bills", "reconcile")
	body := `{"rows":[
		{"vendor":"fake-a","day":"2026-11-01","ledger_trusted_usd":1,"ledger_usd":1,"billed_usd":1,"diff":0,"diff_pct":0,"flag":false},
		{"vendor":"fake-a","day":"2026-11-02","ledger_trusted_usd":3,"ledger_usd":3,"diff":0,"diff_pct":0,"flag":false},
		{"vendor":"fake-c","day":"2026-11-01","ledger_trusted_usd":2,"ledger_usd":2.5,"billed_usd":2.75,"diff":0.25,"diff_pct":0.0909,"flag":true}],
		"tolerance":0.07}`
	var out bytes.Buffer
	if err := c.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 5 || strings.Join(strings.Fields(lines[0]), " ") != "VENDOR DAY LEDGER (TRUSTED) LEDGER BILLED DIFF DIFF % FLAG" ||
		strings.Join(strings.Fields(lines[1]), " ") != "fake-a 2026-11-01 1.000000 1.000000 1.000000 0.000000 0.00%" ||
		strings.Join(strings.Fields(lines[2]), " ") != "fake-a 2026-11-02 3.000000 3.000000 - - -" ||
		strings.Join(strings.Fields(lines[3]), " ") != "fake-c 2026-11-01 2.000000 2.500000 2.750000 0.250000 9.09% !" ||
		lines[4] != "1 of 2 days differ by more than 7%" {
		t.Fatalf("print:\n%s", out.String())
	}
	out.Reset()
	if err := c.Print(&out, []byte(`{"rows":[]}`)); err != nil || out.String() != "no ledger rows and no bills in this period\n" {
		t.Fatalf("print with no rows: %q %v", out.String(), err)
	}
}
