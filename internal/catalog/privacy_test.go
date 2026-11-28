// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"regexp"
	"testing"
)

const privacyReport = `{"requirements":[{"scope":"operation support.private","need":"zdr","met_by":["fake-z"]},` +
	`{"scope":"variant support.private/b","need":"zdr, region=eu","met_by":[]}],` +
	`"unmet":[{"override":"","operation":"support.private/b","need":"zdr, region=eu","reasons":["fake-a (zdr: not declared)"]},` +
	`{"override":"eu-tenant","operation":"support.mixed","need":"region=eu",` +
	`"reasons":["fake-a (region: none declared)","fake-r (region: us is not in eu)"]}]}`

func TestPrivacyCheckCommand(t *testing.T) {
	c := mustFind(t, "privacy", "check")
	if c.Write || c.CLIOnly || ToolName(c) != "privacy_check" {
		t.Fatalf("privacy check: write %v, CLI only %v, tool %s", c.Write, c.CLIOnly, ToolName(c))
	}
	req, err := c.Prepare(Values{"op": "x", "tenant": "t"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/privacy/check" || req.Body != nil ||
		req.Query.Get("operation") != "x" || req.Query.Get("tenant") != "t" || len(req.Query) != 2 {
		t.Fatalf("privacy check --op x --tenant t: %+v", req)
	}
	if req, err = c.Prepare(Values{}); err != nil || len(req.Query) != 0 {
		t.Fatalf("privacy check: %+v %v", req, err)
	}

	for body, want := range map[string]int{
		privacyReport:                                                     exitCheckFailed,
		`{"requirements":[],"unmet":[]}`:                                  0,
		`{"requirements":[],"unmet":[],"skipped":[]}`:                     0,
		`{"requirements":[],"unmet":[],"skipped":["override eu-tenant"]}`: exitCheckFailed, // a requirement the check cannot see
		`{"requirements":[{"scope":"operation support.private","need":"zdr","met_by":["fake-z"]}],"unmet":[]}`: 0,
		`{"ok":true}`:         exitUndecided, // a body that is no report: the CLI cannot read it, so the check never passes on it
		`{"requirements":[]}`: exitUndecided,
		`{"unmet":null}`:      exitUndecided,
		`not json`:            exitUndecided,
		``:                    exitUndecided,
	} {
		if got := c.Exit([]byte(body)); got != want {
			t.Errorf("Exit(%s) = %d, want %d", body, got, want)
		}
	}
	if exitCheckFailed != 7 {
		t.Fatalf("exitCheckFailed = %d, want 7 (cli.ExitCheckFailed)", exitCheckFailed)
	}

	var out bytes.Buffer
	if err := c.Print(&out, []byte(privacyReport)); err != nil {
		t.Fatal(err)
	}
	want := "operation support.private: zdr, met by fake-z\n" +
		"variant support.private/b: zdr, region=eu, met by no vendor\n" +
		"operation: support.private/b needs zdr, region=eu; no vendor meets it: fake-a (zdr: not declared)\n" +
		"eu-tenant: support.mixed needs region=eu; no vendor meets it: fake-a (region: none declared); fake-r (region: us is not in eu)\n" +
		"2 requirements, 2 unmet\n"
	if out.String() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want)
	}

	out.Reset()
	skipped := `{"requirements":[{"scope":"operation support.private","need":"zdr","met_by":["fake-z"]}],"unmet":[],` +
		`"skipped":["settings project","override eu-tenant"]}`
	if err := c.Print(&out, []byte(skipped)); err != nil {
		t.Fatal(err)
	}
	want = "operation support.private: zdr, met by fake-z\n" +
		"settings project: stored in a form this server cannot read; its privacy requirement is not checked\n" +
		"override eu-tenant: stored in a form this server cannot read; its privacy requirement is not checked\n" +
		"1 requirements, 0 unmet, 2 skipped\n"
	if out.String() != want {
		t.Errorf("printed with skipped objects:\n%s\nwant:\n%s", out.String(), want)
	}
}

// TestOverrideAddProjectWide: override add with neither --op nor --group builds a spec that names neither, and
// the list prints "project" as its target.
func TestOverrideAddProjectWide(t *testing.T) {
	req, err := mustFind(t, "override", "add").Prepare(Values{"name": "n", "tenant": "t", "privacy": "region=eu"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	if want := `{"expected_version":0,"spec":{"tenant":"t","settings":{"privacy":{"regions":["eu"]}}}}`; string(body) != want {
		t.Fatalf("override add body:\n got %s\nwant %s", body, want)
	}
	if req.Method != "PUT" || req.Path != "/admin/v1/objects/override/n" {
		t.Fatalf("override add: %s %s", req.Method, req.Path)
	}

	var out bytes.Buffer
	list := `[{"project":"demo","kind":"override","name":"n","version":1,"spec":{"tenant":"t","settings":{"max_tokens":5}}},` +
		`{"project":"demo","kind":"override","name":"g","version":1,"spec":{"entity":"e","group":"support","settings":{}}}]`
	if err := mustFind(t, "override", "list").Print(&out, []byte(list)); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !regexp.MustCompile(`(?m)^n +t +project +\{"max_tokens":5\}$`).MatchString(got) ||
		!regexp.MustCompile(`(?m)^g +e +group support +\{\}$`).MatchString(got) {
		t.Errorf("override list:\n%s", got)
	}
}
