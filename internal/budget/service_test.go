// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// fakeStore is a core.Store whose budget calls a test sets; any other call panics on the nil interface.
type fakeStore struct {
	core.Store
	err  error // DropLeases and LeaveNode answer it
	hook func([]core.CallRow)
}

func (f *fakeStore) SetCountHook(hook func([]core.CallRow))            { f.hook = hook }
func (f *fakeStore) DropLeases(ctx context.Context, node string) error { return f.err }
func (f *fakeStore) LeaveNode(ctx context.Context, node string) error  { return f.err }

type fakeRouter struct{ core.Router }

type fakeResolver struct{ core.Resolver }

func TestPassThrough(t *testing.T) {
	s := New(Options{})
	router, resolver := &fakeRouter{}, &fakeResolver{}
	if got := s.Router(router); got != router {
		t.Errorf("Router(inner) = %v, want inner", got)
	}
	if got := s.Resolver(resolver); got != resolver {
		t.Errorf("Resolver(inner) = %v, want inner", got)
	}
	if a := s.Admitter().Admit(context.Background(), core.AdmitInput{}); a.Refused != nil || a.Budget != nil || a.Settle != nil {
		t.Errorf("Admit = %+v, want the zero Admission", a)
	}
	if jobs := s.Jobs(); len(jobs) != 0 {
		t.Errorf("Jobs() with no store = %v, want none", jobs)
	}
	s.Close(context.Background()) // no store: does nothing
	s.Fire(core.BudgetAlert{})    // the default alerter drops it

	// With a store, New sets its count hook, and Close logs nothing at Warn while the store's methods are not built.
	var logs bytes.Buffer
	st := &fakeStore{err: store.ErrNotBuilt}
	s = New(Options{Store: st, Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})), Node: "n1"})
	if st.hook == nil {
		t.Error("New left the store's count hook unset")
	}
	st.hook(nil) // the hook counts nothing yet
	s.Close(context.Background())
	if logs.Len() > 0 {
		t.Errorf("Close logged with ErrNotBuilt:\n%s", logs.String())
	}
	st.err = errors.New("connection refused")
	s.Close(context.Background())
	if out := logs.String(); !strings.Contains(out, "budget: drop leases") || !strings.Contains(out, "budget: leave node") {
		t.Errorf("Close with a store error logged:\n%s", out)
	}
}

func TestRegister(t *testing.T) {
	old := jobDefs
	t.Cleanup(func() { jobDefs = old })
	jobDefs = nil
	ran := false
	register("zz-test", 5*time.Second, true, func(ctx context.Context, s *Service, a *api.API) error { ran = true; return nil })
	register("aa-test", time.Minute, false, func(ctx context.Context, s *Service, a *api.API) error { panic("boom") })

	jobs := New(Options{Store: &fakeStore{}}).Jobs()
	if len(jobs) != 2 || jobs[0].Name != "budget.aa-test" || jobs[1].Name != "budget.zz-test" {
		t.Fatalf("jobs %+v, want budget.aa-test then budget.zz-test", jobs)
	}
	if j := jobs[1]; j.Every != 5*time.Second || !j.PerProcess {
		t.Errorf("budget.zz-test: every %v, per process %v; want 5s, true", j.Every, j.PerProcess)
	}
	if j := jobs[0]; j.Every != time.Minute || j.PerProcess {
		t.Errorf("budget.aa-test: every %v, per process %v; want 1m, false", j.Every, j.PerProcess)
	}
	if err := jobs[1].Run(context.Background(), nil); err != nil || !ran {
		t.Errorf("budget.zz-test: %v, ran %v", err, ran)
	}
	err := jobs[0].Run(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "job budget.aa-test panicked: boom") {
		t.Errorf("a panicking job answered %v", err)
	}
}

func TestNewNodeID(t *testing.T) {
	a, b := NewNodeID(), NewNodeID()
	hex16 := regexp.MustCompile(`^[0-9a-f]{16}$`)
	if !hex16.MatchString(a) || !hex16.MatchString(b) {
		t.Errorf("node ids %q and %q, want 16 hex characters each", a, b)
	}
	if a == b {
		t.Errorf("two node ids are both %q", a)
	}
}
