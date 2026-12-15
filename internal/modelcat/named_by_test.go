// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"testing"
)

func TestNamedBy(t *testing.T) {
	e := retireEnv(t)
	refs, err := e.s.NamedBy(context.Background(), "demo", "swift-2")
	if err != nil {
		t.Fatal(err)
	}
	want := []RetiringRef{
		{Kind: "operation", Name: "support.pinned"},
		{Kind: "variant", Name: "support.reply/b"},
		{Kind: "override", Name: "pin-acme"},
		{Kind: "group", Name: "support"},
		{Kind: "settings", Name: "project"},
		{Kind: "family", Name: "swift"},
	}
	if len(refs) != len(want) {
		t.Fatalf("refs %+v, want %d", refs, len(want))
	}
	for i, r := range refs {
		if r.Kind != want[i].Kind || r.Name != want[i].Name || r.Calls != nil || r.SpendUSD != nil {
			t.Errorf("refs[%d] = %+v, want %+v", i, r, want[i])
		}
	}
	if refs, err := e.s.NamedBy(context.Background(), "demo", "nothing-names-me"); err != nil || refs == nil || len(refs) != 0 {
		t.Fatalf("unnamed model: %+v %v, want an empty list", refs, err)
	}
}
