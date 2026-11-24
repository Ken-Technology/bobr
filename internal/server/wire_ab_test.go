// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"reflect"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/changehook"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestWireAB: Wire runs the A/B report job, and the experiment state guard is the store wrapper right inside
// changehook.Wrap (prompts' guard, when there is one, sits inside it). The resolver wrapper, assign.Wrap,
// answers its own resolver until task 02 fills it, so nothing here can tell it is there.
func TestWireAB(t *testing.T) {
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(p.Jobs, func(j api.Job) bool { return j.Name == "ab.report" }) {
		t.Error("Parts.Jobs has no job ab.report")
	}
	hook, ok := p.Store.(*changehook.Store)
	if !ok {
		t.Fatalf("Parts.Store is %T, want *changehook.Store", p.Store)
	}
	if got, want := reflect.TypeOf(hook.Store), reflect.TypeOf(ab.Guard(nil)); got != want {
		t.Errorf("the store inside changehook.Wrap is %v, want the experiment state guard %v", got, want)
	}
}
