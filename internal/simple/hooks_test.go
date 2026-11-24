// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// fakeAdmitter answers with its admission and records what it was asked and settled with.
type fakeAdmitter struct {
	name    string
	refuse  bool
	mark    *core.BudgetMark
	asked   int
	settled []float64
}

func (f *fakeAdmitter) Admit(context.Context, core.AdmitInput) core.Admission {
	f.asked++
	adm := core.Admission{Budget: f.mark, Settle: func(usd float64) { f.settled = append(f.settled, usd) }}
	if f.refuse {
		adm.Refused, adm.Settle = &core.VendorError{Kind: core.ErrBudget, Message: f.name + " is spent"}, nil
	}
	return adm
}

func TestAdmittersEmptyChainAdmits(t *testing.T) {
	adm := simple.Admitters{}.Admit(context.Background(), core.AdmitInput{})
	if adm.Refused != nil || adm.Budget != nil {
		t.Fatalf("admission = %+v", adm)
	}
	if adm.Settle != nil {
		adm.Settle(1) // a settle of an empty chain does nothing
	}
}

func TestAdmittersSettleEachOnce(t *testing.T) {
	a, b := &fakeAdmitter{name: "a"}, &fakeAdmitter{name: "b"}
	adm := simple.Admitters{a, b}.Admit(context.Background(), core.AdmitInput{})
	if adm.Refused != nil || adm.Settle == nil || a.asked != 1 || b.asked != 1 {
		t.Fatalf("admission = %+v, asked %d and %d", adm, a.asked, b.asked)
	}
	adm.Settle(0.25)
	if len(a.settled) != 1 || a.settled[0] != 0.25 || len(b.settled) != 1 || b.settled[0] != 0.25 {
		t.Fatalf("settled %v and %v", a.settled, b.settled)
	}
}

func TestAdmittersFirstRefusalWins(t *testing.T) {
	first := &fakeAdmitter{name: "first"}
	second := &fakeAdmitter{name: "second", refuse: true}
	third := &fakeAdmitter{name: "third"}
	adm := simple.Admitters{first, second, third}.Admit(context.Background(), core.AdmitInput{})
	if adm.Refused == nil || adm.Refused.Kind != core.ErrBudget || adm.Refused.Message != "second is spent" || adm.Settle != nil {
		t.Fatalf("admission = %+v", adm)
	}
	if len(first.settled) != 1 || first.settled[0] != 0 || third.asked != 0 {
		t.Fatalf("first settled %v, third asked %d times", first.settled, third.asked)
	}
}

func TestAdmittersFirstMarkWins(t *testing.T) {
	m1 := &core.BudgetMark{Action: core.BudgetOver, Budget: "m1"}
	m2 := &core.BudgetMark{Action: core.BudgetBlocked, Budget: "m2"}
	adm := simple.Admitters{&fakeAdmitter{name: "none"}, &fakeAdmitter{name: "one", mark: m1}, &fakeAdmitter{name: "two", mark: m2}}.
		Admit(context.Background(), core.AdmitInput{})
	if adm.Budget != m1 || adm.Refused != nil {
		t.Fatalf("admission = %+v", adm)
	}
	// A refusal carries the mark the chain had so far when the refusing admitter sets none.
	adm = simple.Admitters{&fakeAdmitter{name: "one", mark: m1}, &fakeAdmitter{name: "stop", refuse: true}}.
		Admit(context.Background(), core.AdmitInput{})
	if adm.Budget != m1 || adm.Refused == nil {
		t.Fatalf("refused admission = %+v", adm)
	}
}

func TestPromptsRefusesABoundPrompt(t *testing.T) {
	use, err := simple.Prompts{}.Fill(context.Background(), &core.Resolved{Operation: "support.reply"}, &core.Request{}, "p@1")
	if err != nil || use != (core.PromptUse{}) {
		t.Fatalf("no prompt bound: %+v %v", use, err)
	}
	r := &core.Resolved{Operation: "support.reply", Settings: core.Settings{Prompt: &core.PromptRef{Name: "p1"}}}
	if _, err := (simple.Prompts{}).Fill(context.Background(), r, nil, ""); !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "p1") {
		t.Fatalf("bound prompt: %v", err)
	}
}

func TestNoOpHooks(t *testing.T) {
	if l := (simple.Cache{}).Lookup(context.Background(), core.CacheQuery{}); l.Status != core.CacheOff {
		t.Fatalf("lookup = %+v", l)
	}
	h := core.RouteHints{SessionID: "s1"}
	if id, done := (simple.Planner{}).Plan(context.Background(), core.PlanInput{}, nil, &h); id != 0 || done != nil || h.SessionID != "s1" {
		t.Fatalf("plan = %d %v %+v", id, done != nil, h)
	}
	simple.Cache{}.Fill(core.CacheQuery{}, core.CacheLookup{}, nil, core.CallRow{})
	simple.Observer{}.CallEnded(core.CallEnd{})
}
