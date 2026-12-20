// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func budgetOf(t *testing.T, spec string) BudgetSpec {
	t.Helper()
	var s BudgetSpec
	if err := json.Unmarshal([]byte(spec), &s); err != nil {
		t.Fatal(err)
	}
	return s.Defaults()
}

func TestBudgetFormerNames(t *testing.T) {
	s := budgetOf(t, `{"match":{"model":["small-2"]},"split_by":["operation"],"former_names":{"model":{"small-1":"small-2"},"operation":{"support.reply":"support.answer"}},"limit":10}`)
	old := CallRow{Trusted: true, Model: "small-1", Operation: "support.reply", Vendor: "fake-a", StartedAt: time.Now()}
	if !s.MatchesRow(old) {
		t.Fatal("a row under the former model name does not count")
	}
	if b, ok := s.BucketOfRow(old); !ok || b != "operation=support.answer" {
		t.Fatalf("bucket of an old row = %q %v, want operation=support.answer", b, ok)
	}
	if !s.MatchesCall(CallScope{Model: "small-2", Operation: "support.answer"}, "fake-a", "") {
		t.Fatal("a call under the current names does not count")
	}
	if b, ok := s.BucketOf(CallScope{Model: "small-1", Operation: "support.reply"}, "fake-a"); !ok || b != "operation=support.answer" {
		t.Fatalf("bucket of a call under the former names = %q %v, want operation=support.answer", b, ok)
	}
	if s.MatchesRow(CallRow{Trusted: true, Model: "large-1", Operation: "support.reply", Vendor: "fake-a", StartedAt: time.Now()}) {
		t.Fatal("another model counts")
	}
	// An exclude and an exempt entry follow the former name too.
	ex := budgetOf(t, `{"exclude":{"model":["small-2"]},"former_names":{"model":{"small-1":"small-2"}},"limit":10}`)
	if ex.MatchesRow(old) {
		t.Fatal("an excluded model's former name still counts")
	}
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	exempt := budgetOf(t, `{"exempt":[{"models":["small-2"],"until":"`+until+`"}],"former_names":{"model":{"small-1":"small-2"}},"limit":10}`)
	if exempt.MatchesRow(old) || !exempt.ExemptAt("small-1", time.Now()) {
		t.Fatal("an exempt model's former name still counts")
	}
	// A name listed in match that is itself a former name selects nothing: its rows count as the current name.
	stale := budgetOf(t, `{"match":{"model":["small-1"]},"former_names":{"model":{"small-1":"small-2"}},"limit":10}`)
	if stale.MatchesRow(old) {
		t.Fatal("a row under a former name counts as that name, not the current one")
	}
	// Vendor and group follow too; the tenant never changes.
	vg := budgetOf(t, `{"match":{"vendor":["fake-b"],"group":["support"]},"split_by":["vendor","tenant"],"former_names":{"vendor":{"fake-a":"fake-b"},"group":{"help":"support"}},"limit":10}`)
	row := CallRow{Trusted: true, Vendor: "fake-a", Group: "help", Tenant: "t-1", Model: "small-1", StartedAt: time.Now()}
	if !vg.MatchesRow(row) {
		t.Fatal("a row under a former vendor and group does not count")
	}
	if b, ok := vg.BucketOfRow(row); !ok || b != "tenant=t-1,vendor=fake-b" {
		t.Fatalf("bucket = %q %v, want tenant=t-1,vendor=fake-b", b, ok)
	}
}

func TestBudgetFormerNamesHash(t *testing.T) {
	plain := budgetOf(t, `{"match":{"model":["small-2"]},"limit":10}`)
	withFormer := budgetOf(t, `{"match":{"model":["small-2"]},"former_names":{"model":{"small-1":"small-2"}},"limit":10}`)
	empty := budgetOf(t, `{"match":{"model":["small-2"]},"former_names":{},"limit":10}`)
	emptyField := budgetOf(t, `{"match":{"model":["small-2"]},"former_names":{"model":{}},"limit":10}`)
	if plain.CountHash() == withFormer.CountHash() {
		t.Fatal("former names do not change the count definition")
	}
	if plain.CountHash() != empty.CountHash() || plain.CountHash() != emptyField.CountHash() {
		t.Fatal("an empty former_names changed the hash")
	}
	// Entries hash the same in any order, and another entry changes the hash.
	a := budgetOf(t, `{"limit":1,"former_names":{"model":{"small-1":"small-3","small-2":"small-3"},"operation":{"support.reply":"support.answer"}}}`)
	b := budgetOf(t, `{"limit":1,"former_names":{"operation":{"support.reply":"support.answer"},"model":{"small-2":"small-3","small-1":"small-3"}}}`)
	c := budgetOf(t, `{"limit":1,"former_names":{"model":{"small-1":"small-3"},"operation":{"support.reply":"support.answer"}}}`)
	if a.CountHash() != b.CountHash() {
		t.Fatal("the order of the entries changed the hash")
	}
	if a.CountHash() == c.CountHash() {
		t.Fatal("one entry fewer kept the hash")
	}
	// The pinned hashes of specs with no former names live in TestCountHash (budget_count_test.go): they keep
	// passing unchanged.
}

func TestBudgetFormerNamesValidate(t *testing.T) {
	for spec, msg := range map[string]string{
		`{"limit":1,"former_names":{"tenant":{"a":"b"}}}`:                                `former_names may only hold vendor, model, group, operation and caller, not "tenant"`,
		`{"limit":1,"former_names":{"model":{"small-1":"small-1"}}}`:                     "former_names.model: small-1 cannot be its own former name",
		`{"limit":1,"former_names":{"model":{"Bad Name":"small-1"}}}`:                    "former_names.model",
		`{"limit":1,"former_names":{"operation":{"support.reply":"a b"}}}`:               "former_names.operation",
		`{"limit":1,"former_names":{"model":{"small-1":"small-2","small-2":"small-3"}}}`: "former_names.model: small-2 is a current name",
	} {
		_, err := DecodeSpec(KindBudget, json.RawMessage(spec))
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v, want %q", spec, err, msg)
		}
	}
	var b strings.Builder
	b.WriteString(`{"limit":1,"former_names":{"model":{`)
	for i := range 1001 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"old-%d":"small-1"`, i)
	}
	b.WriteString(`}}}`)
	if _, err := DecodeSpec(KindBudget, json.RawMessage(b.String())); err == nil || !strings.Contains(err.Error(), "former_names holds at most 1000 names") {
		t.Errorf("1001 former names: %v", err)
	}
	if _, err := DecodeSpec(KindBudget, json.RawMessage(`{"limit":1,"match":{"model":["small-2"]},"former_names":{"model":{"small-1":"small-2"},"vendor":{"fake-a":"fake-b"}}}`)); err != nil {
		t.Errorf("a valid former_names: %v", err)
	}
}

func TestBudgetAddFormerName(t *testing.T) {
	s := budgetOf(t, `{"match":{"model":["small-2"]},"limit":10}`)
	if !s.Counts("model", "small-2") || s.Counts("model", "large-1") || s.Counts("operation", "support.reply") {
		t.Fatal("Counts")
	}
	if split := budgetOf(t, `{"split_by":["operation"],"limit":10}`); !split.Counts("operation", "anything") {
		t.Fatal("a split by operation counts every operation")
	}
	if ex := budgetOf(t, `{"exclude":{"group":["support"]},"exempt":[{"models":["embed-1"],"until":"2026-12-21T00:00:00Z"}],"limit":10}`); !ex.Counts("group", "support") || !ex.Counts("model", "embed-1") || ex.Counts("vendor", "fake-a") {
		t.Fatal("Counts reads exclude and exempt")
	}
	if tenant := budgetOf(t, `{"match":{"tenant":["t-1"]},"split_by":["tenant"],"limit":10}`); tenant.Counts("tenant", "t-1") {
		t.Fatal("the tenant is no field a rename changes")
	}
	s.AddFormerName("model", "small-1", "small-2")
	s.AddFormerName("model", "small-2", "small-3") // renamed again: small-1 and small-2 lead to small-3
	if s.FormerNames["model"]["small-1"] != "small-3" || s.FormerNames["model"]["small-2"] != "small-3" {
		t.Fatalf("chain: %v", s.FormerNames)
	}
	s.AddFormerName("model", "small-3", "small-1") // renamed back: small-1 is live again
	if _, ok := s.FormerNames["model"]["small-1"]; ok || s.FormerNames["model"]["small-3"] != "small-1" || s.FormerNames["model"]["small-2"] != "small-1" {
		t.Fatalf("back: %v", s.FormerNames)
	}
	if _, err := DecodeSpec(KindBudget, mustJSON(t, s)); err != nil {
		t.Fatalf("a spec AddFormerName wrote does not validate: %v", err)
	}
	s.AddFormerName("model", "small-1", "small-1") // no rename
	if len(s.FormerNames["model"]) != 2 {
		t.Fatalf("a rename to the same name changed the former names: %v", s.FormerNames)
	}
}

func TestExpandFormerNames(t *testing.T) {
	f := FormerNames{KindOperation: {"support.reply": "support.answer", "support.old": "support.answer"}}
	if got := strings.Join(ExpandFormerNames(f, KindOperation, "support.answer"), ","); got != "support.answer,support.old,support.reply" {
		t.Fatalf("ExpandFormerNames = %s", got)
	}
	if got := ExpandFormerNames(nil, KindOperation, "support.answer"); len(got) != 1 || got[0] != "support.answer" {
		t.Fatalf("with no former names = %v", got)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBudgetFormerNamesCaller(t *testing.T) {
	raw := `{"limit":5,"match":{"caller":["ci-runner"]},"former_names":{"caller":{"ci-bot":"ci-runner"}}}`
	if _, err := DecodeSpec(KindBudget, json.RawMessage(raw)); err != nil {
		t.Fatalf("a caller former name is refused: %v", err)
	}
	s := budgetOf(t, raw)
	if !s.Counts("caller", "ci-runner") || s.Counts("caller", "nightly-job") {
		t.Fatal("Counts(caller) is wrong")
	}
	if ex := budgetOf(t, `{"limit":5,"exclude":{"caller":["ci-bot"]}}`); !ex.Counts("caller", "ci-bot") {
		t.Fatal("Counts(caller) does not read exclude")
	}
	if !s.MatchesRow(CallRow{Trusted: true, Caller: "ci-bot"}) {
		t.Fatal("a row of the former caller does not count")
	}
	if !s.MatchesCall(CallScope{Caller: "ci-bot"}, "fake-a", "") {
		t.Fatal("a call under the former caller name does not count")
	}
	if s.MatchesRow(CallRow{Trusted: true, Caller: "nightly-job"}) {
		t.Fatal("another caller counts")
	}
	// A caller name need not be an object name: an email or a name with a space is a caller.
	if _, err := DecodeSpec(KindBudget, json.RawMessage(`{"limit":5,"former_names":{"caller":{"Ops Bot":"ops@acme.example"}}}`)); err != nil {
		t.Fatalf("a caller former name that is no object name is refused: %v", err)
	}
	s.AddFormerName("caller", "ci-runner", "ci-main")
	if got := s.FormerNames["caller"]; got["ci-bot"] != "ci-main" || got["ci-runner"] != "ci-main" {
		t.Fatalf("former names after a second rename: %v", got)
	}
	for spec, msg := range map[string]string{
		`{"limit":5,"former_names":{"caller":{"a,b":"c"}}}`: `former_names.caller: "a,b" is not a valid caller name`,
		`{"limit":5,"former_names":{"caller":{"":"c"}}}`:    `former_names.caller: "" is not a valid caller name`,
		`{"limit":5,"former_names":{"caller":{"a":"b,c"}}}`: `former_names.caller: "b,c" is not a valid caller name`,
	} {
		if _, err := DecodeSpec(KindBudget, json.RawMessage(spec)); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v, want %q", spec, err, msg)
		}
	}
}
