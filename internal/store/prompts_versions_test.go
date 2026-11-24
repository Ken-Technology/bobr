// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestGetObjectVersions: the change rows that wrote the versions asked for, of one project and kind, sorted by
// name and version; a delete, a version never written and a repeat come back once or not at all.
func TestGetObjectVersions(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	put := func(project, spec string, del bool) {
		t.Helper()
		if _, _, err := st.Put(ctx, core.PutObject{Project: project, Kind: core.KindPrompt, Name: "p", Spec: json.RawMessage(spec),
			Delete: del, Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	put("demo", `{"type":"text","text":"one"}`, false)
	put("demo", `{"type":"text","text":"two"}`, false)
	put("demo", "", true)
	put("demo", `{"type":"text","text":"four"}`, false)
	put("other", `{"type":"text","text":"other one"}`, false)

	got, err := st.GetObjectVersions(ctx, "demo", core.KindPrompt, []core.ObjectVersionRef{
		{Name: "p", Version: 4}, {Name: "p", Version: 1}, {Name: "p", Version: 3}, {Name: "p", Version: 9}, {Name: "q", Version: 1}, {Name: "p", Version: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d changes, want 2: %+v", len(got), got)
	}
	for i, want := range []struct {
		version int64
		spec    string
	}{{1, `{"type":"text","text":"one"}`}, {4, `{"type":"text","text":"four"}`}} {
		c := got[i]
		if c.Project != "demo" || c.Kind != core.KindPrompt || c.Name != "p" || c.Version != want.version || !sameJSON(t, c.After, want.spec) {
			t.Errorf("change %d: got %s %s %s v%d %s, want demo prompt p v%d %s", i, c.Project, c.Kind, c.Name, c.Version, c.After,
				want.version, want.spec)
		}
	}

	got, err = st.GetObjectVersions(ctx, "demo", core.KindPrompt, nil)
	if err != nil || got != nil {
		t.Fatalf("no refs: got %+v, %v; want nil, nil", got, err)
	}
	got, err = st.GetObjectVersions(ctx, "demo", core.KindPromptLabels, []core.ObjectVersionRef{{Name: "p", Version: 1}})
	if err != nil || len(got) != 0 {
		t.Fatalf("another kind: got %+v, %v; want none", got, err)
	}
}
