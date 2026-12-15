// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBudgetMatchesCaller(t *testing.T) {
	spec := countSpec(t, `{"match":{"caller":["ci-bot","ops@acme.example"]},"exclude":{"tenant":["t-acme"]},"limit":5}`)
	row := CallRow{Trusted: true, Vendor: "fake-a", Model: "small-1", Group: "support", Operation: "support.reply", Caller: "ci-bot"}
	if !spec.MatchesRow(row) {
		t.Fatal("a row of caller ci-bot does not match a budget on ci-bot")
	}
	row.Caller = "nightly-job"
	if spec.MatchesRow(row) {
		t.Fatal("a row of caller nightly-job matches a budget on ci-bot")
	}
	scope := CallScope{Project: "demo", Group: "support", Operation: "support.reply", Model: "small-1", Caller: "ops@acme.example"}
	if !spec.MatchesCall(scope, "fake-a", "") {
		t.Fatal("a call of a person named in match.caller does not match")
	}
	scope.Tenant = "t-acme"
	if spec.MatchesCall(scope, "fake-a", "") {
		t.Fatal("exclude.tenant did not take the call out")
	}
	ex := countSpec(t, `{"exclude":{"caller":["ci-bot"]},"limit":5}`)
	if ex.MatchesCall(CallScope{Caller: "ci-bot"}, "fake-a", "") || !ex.MatchesCall(CallScope{Caller: "other"}, "fake-a", "") {
		t.Fatal("exclude.caller does not take out its caller alone")
	}

	// The hash: a caller changes it, its order does not, and no caller keeps the old one.
	a := countSpec(t, `{"limit":5,"match":{"caller":["a","b"]}}`).CountHash()
	if b := countSpec(t, `{"limit":5,"match":{"caller":["b","a"]}}`).CountHash(); a != b {
		t.Error("caller order changed the hash")
	}
	if a == countSpec(t, `{"limit":5}`).CountHash() {
		t.Error("a caller kept the hash of a budget on everything")
	}
}

func TestBudgetCallerValidated(t *testing.T) {
	long := strings.Repeat("a", 129)
	for _, c := range []struct{ spec, want string }{
		{`{"limit":1,"match":{"caller":["` + long + `"]}}`, `match.caller: "` + long + `" must be at most 128 printable characters with no comma`},
		{`{"limit":1,"exclude":{"caller":["a,b"]}}`, `exclude.caller: "a,b" must be at most 128 printable characters with no comma`},
	} {
		if _, err := DecodeSpec(KindBudget, json.RawMessage(c.spec)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want it to hold %q", c.spec, err, c.want)
		}
	}
	if _, err := DecodeSpec(KindBudget, json.RawMessage(`{"limit":1,"match":{"caller":["ops@acme.example","ci_bot.2"]}}`)); err != nil {
		t.Errorf("a key name and an email are callers: %v", err)
	}
}

// TestBudgetCallerNotADimension holds what the caller field leaves alone: a budget cannot split by caller, and
// a budget that names no caller counts the rows and calls of every caller, the empty one included.
func TestBudgetCallerNotADimension(t *testing.T) {
	if _, err := DecodeSpec(KindBudget, json.RawMessage(`{"limit":1,"split_by":["caller"]}`)); err == nil {
		t.Error("split_by caller is accepted")
	}
	spec := countSpec(t, `{"match":{"tenant":["t-acme"]},"limit":5}`)
	for _, caller := range []string{"", "ci-bot", "ops@acme.example"} {
		row := CallRow{Trusted: true, Vendor: "fake-a", Model: "small-1", Group: "support", Operation: "support.reply", Tenant: "t-acme", Caller: caller}
		if !spec.MatchesRow(row) {
			t.Errorf("a budget on tenant t-acme does not count a row of caller %q", caller)
		}
		if !spec.MatchesCall(CallScope{Group: "support", Operation: "support.reply", Model: "small-1", Tenant: "t-acme", Caller: caller}, "fake-a", "") {
			t.Errorf("a budget on tenant t-acme does not match a call of caller %q", caller)
		}
		if b, ok := spec.BucketOfRow(row); !ok || b != "" {
			t.Errorf("caller %q: bucket %q %v, want the one bucket", caller, b, ok)
		}
	}
}
