// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestQuotaCommands(t *testing.T) {
	c, _, ok := Find([]string{"quota", "set"})
	if !ok || !c.Write || c.CLIOnly {
		t.Fatalf("quota set: found %v, write %v, cli only %v", ok, c.Write, c.CLIOnly)
	}
	req, err := c.Prepare(Values{"caller": []string{"ci-bot", "nightly-job"}, "limit-usd": 50.0, "at-limit": "switch",
		"switch-to": "small-1", "alert-at": 0.5})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(req.Body)
	want := `{"alert_at":0.5,"at_limit":"switch","callers":["ci-bot","nightly-job"],"limit_usd":50,"switch_to":"small-1","window":"month"}`
	// With no --note, the write sends no X-Bobr-Reason: its changes have no note.
	if _, noted := req.Header["X-Bobr-Reason"]; req.Method != "PUT" || req.Path != "/admin/v1/quotas" || string(got) != want || noted {
		t.Fatalf("request %s %s %s %v, want body %s and no note", req.Method, req.Path, got, req.Header, want)
	}
	req, err = c.Prepare(Values{"tenant": []string{"t-acme"}, "limit-usd": 9.0, "window": "day", "at-limit": "block"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = json.Marshal(req.Body)
	if want := `{"at_limit":"block","limit_usd":9,"tenants":["t-acme"],"window":"day"}`; string(got) != want {
		t.Fatalf("tenant body %s, want %s", got, want)
	}
	if _, err := c.Prepare(Values{"limit-usd": 1.0, "at-limit": "block"}); err == nil || !strings.Contains(err.Error(), "--caller or --tenant") {
		t.Fatalf("no names: %v", err)
	}

	for _, p := range []struct{ name, body, want string }{
		{"a set",
			`{"change_set":{"id":7,"title":"Set quota for 2 callers","size":2},"quotas":[` +
				`{"budget":"quota.caller.ci-bot","caller":"ci-bot","limit_usd":50,"window":"month","alert_at":0.5,"at_limit":"block","spent_usd":12.5,"share":0.25}],` +
				`"changes":[{"id":41},{"id":42}]}`,
			"quota.caller.ci-bot: caller ci-bot, 50 usd a month, block at the limit; spent 12.5 so far (25%)\nchange set 7: Set quota for 2 callers\n"},
		{"a dry run",
			`{"change_set":null,"quotas":[` +
				`{"budget":"quota.tenant.t-acme","tenant":"t-acme","limit_usd":4,"window":"day","alert_at":0.8,"at_limit":"switch","switch_to":"small-1","spent_usd":1,"share":0.25}],` +
				`"changes":[{"id":0}]}`,
			"quota.tenant.t-acme: tenant t-acme, 4 usd a day, switch to small-1 at the limit; spent 1 so far (25%)\ndry run: nothing was written\n"},
		{"nothing", `{"change_set":null,"quotas":[],"changes":[]}`, "nothing changed\n"},
	} {
		var out bytes.Buffer
		if err := c.Print(&out, []byte(p.body)); err != nil {
			t.Fatal(err)
		}
		if out.String() != p.want {
			t.Errorf("%s: printed %q, want %q", p.name, out.String(), p.want)
		}
	}

	l, _, ok := Find([]string{"quota", "list"})
	if !ok || l.Write {
		t.Fatalf("quota list: %v %v", ok, l.Write)
	}
	var out bytes.Buffer
	if err := l.Print(&out, []byte(`{"quotas":[{"budget":"quota.caller.ci-bot","caller":"ci-bot","limit_usd":50,"window":"month",`+
		`"alert_at":0.8,"at_limit":"block","spent_usd":12.5,"share":0.25}]}`)); err != nil {
		t.Fatal(err)
	}
	if want := "BUDGET               FOR            LIMIT_USD  WINDOW  AT_LIMIT  SPENT_USD  USED\n" +
		"quota.caller.ci-bot  caller ci-bot  50         month   block     12.5       25%\n"; out.String() != want {
		t.Errorf("list printed %q, want %q", out.String(), want)
	}
}
