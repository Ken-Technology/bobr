// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// thinkingStore is project demo with vendor fake-a, model small-1 (low and high), model small-2 (no thinking
// control), group support, operation support.reply (small-1, its own low) and operation support.plain (small-1,
// no level of its own).
func thinkingStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"]},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`},
		{core.KindModel, "small-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-2"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"}}`},
		{core.KindOperation, "support.plain", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
	} {
		if _, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: o.kind, Name: o.name,
			Spec: json.RawMessage(o.spec), Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	return st
}

func putSpec(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Actor: "admin", ActorKind: "key"}
}

// TestThinkingRefused: a level the setting's own model lacks is refused, dry run or not, naming the model's levels.
func TestThinkingRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		put  core.PutObject
		want string
	}{
		{"operation level", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}`),
			"operation support.reply asks for thinking max, but model small-1 has only low and high"},
		{"operation model keeps a level the new model lacks", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-2","thinking":"low"}}`),
			"operation support.reply asks for thinking low, but model small-2 has no thinking control: leave the level unset"},
		{"new operation", putSpec(core.KindOperation, "support.new", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"medium"}}`),
			"operation support.new asks for thinking medium, but model small-1 has only low and high"},
		{"variant level", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"},`+
			`"variants":[{"name":"default","weight":100},{"name":"b","weight":0,"settings":{"thinking":"max"}}]}`),
			"operation support.reply variant b asks for thinking max, but model small-1 has only low and high"},
		{"variant sets both", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"},`+
			`"variants":[{"name":"default","weight":100},{"name":"b","weight":0,"settings":{"model":"small-2","thinking":"high"}}]}`),
			"operation support.reply variant b asks for thinking high, but model small-2 has no thinking control: leave the level unset"},
		{"override sets both", putSpec(core.KindOverride, "t0", `{"tenant":"t0","operation":"support.reply","settings":{"model":"small-2","thinking":"low"}}`),
			"override t0 asks for thinking low, but model small-2 has no thinking control: leave the level unset"},
		{"every refused setting, in order", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"},`+
			`"variants":[{"name":"default","weight":100},{"name":"c","weight":0,"settings":{"thinking":"max"}},{"name":"b","weight":0,"settings":{"thinking":"medium"}}]}`),
			"operation support.reply variant b asks for thinking medium, but model small-1 has only low and high; " +
				"operation support.reply variant c asks for thinking max, but model small-1 has only low and high"},
		{"variants that take the operation's level", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"},`+
			`"variants":[{"name":"default","weight":100},{"name":"concise","weight":0}]}`),
			"operation support.reply asks for thinking max, but model small-1 has only low and high"},
		{"some variants take it", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"},`+
			`"variants":[{"name":"default","weight":100},{"name":"b","weight":0},{"name":"c","weight":0,"settings":{"model":"small-2"}}]}`),
			"operation support.reply (variants b and default) asks for thinking max, but model small-1 has only low and high"},
		{"variants that ask apart", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"},`+
			`"variants":[{"name":"default","weight":100},{"name":"b","weight":0},{"name":"c","weight":0,"settings":{"thinking":"medium"}}]}`),
			"operation support.reply (variants b and default) asks for thinking max, but model small-1 has only low and high; " +
				"operation support.reply variant c asks for thinking medium, but model small-1 has only low and high"},
	} {
		for _, dry := range []bool{true, false} {
			st := thinkingStore(t)
			in := c.put
			in.DryRun = dry
			_, _, err := st.Put(context.Background(), in)
			if !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
				t.Errorf("%s (dry run %v): got %v, want invalid %q", c.name, dry, err, c.want)
			}
			if _, err := st.GetObject(context.Background(), "demo", core.KindOperation, "support.new"); !errors.Is(err, core.ErrNotFound) {
				t.Errorf("%s (dry run %v): a refused write created support.new: %v", c.name, dry, err)
			}
			if obj, err := st.GetObject(context.Background(), "demo", core.KindOperation, "support.reply"); err != nil || obj.Version != 1 {
				t.Errorf("%s (dry run %v): a refused write changed support.reply: %+v, %v", c.name, dry, obj, err)
			}
		}
	}
}

// TestThinkingWarned: a write that leaves some other setting asking for a level its model lacks saves, and its
// answer warns with what is sent.
func TestThinkingWarned(t *testing.T) {
	for _, c := range []struct {
		name string
		put  core.PutObject
		want string
	}{
		{"group level", putSpec(core.KindGroup, "support", `{"settings":{"thinking":"max"}}`),
			"operation support.plain takes thinking max from group support, but model small-1 has only low and high: it is sent high"},
		{"project defaults", putSpec(core.KindSettings, "project", `{"defaults":{"thinking":"medium"}}`),
			"operation support.plain takes thinking medium from the project defaults, but model small-1 has only low and high: it is sent high"},
		{"model narrowed", putSpec(core.KindModel, "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["high"]},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`),
			"operation support.reply asks for thinking low, but model small-1 has only high: it is sent high"},
		{"override sets only its model", putSpec(core.KindOverride, "t0", `{"tenant":"t0","operation":"support.reply","settings":{"model":"small-2"}}`),
			"override t0 takes thinking low from operation support.reply, but model small-2 has no thinking control: no level is sent"},
		{"override sets only its level", putSpec(core.KindOverride, "t0", `{"tenant":"t0","operation":"support.reply","settings":{"thinking":"max"}}`),
			"override t0 asks for thinking max, but model small-1 has only low and high: it is sent high"},
		{"variant sets only its model", putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"},`+
			`"variants":[{"name":"default","weight":100},{"name":"b","weight":0,"settings":{"model":"small-2"}}]}`),
			"operation support.reply variant b asks for thinking low, but model small-2 has no thinking control: no level is sent"},
	} {
		for _, dry := range []bool{true, false} {
			st := thinkingStore(t)
			in := c.put
			in.DryRun = dry
			var warnings []core.CheckResult
			if _, _, err := st.Put(core.CollectWarnings(context.Background(), &warnings), in); err != nil {
				t.Errorf("%s (dry run %v): %v", c.name, dry, err)
				continue
			}
			want := core.CheckResult{Name: "thinking_level", OK: false, Message: c.want, Advisory: true}
			if len(warnings) != 1 || warnings[0] != want {
				t.Errorf("%s (dry run %v): warnings %+v, want %+v", c.name, dry, warnings, want)
			}
		}
	}
}

// TestThinkingNotRefused: what a level check must let through without a word.
func TestThinkingNotRefused(t *testing.T) {
	ctx := context.Background()
	st := thinkingStore(t)
	var warnings []core.CheckResult
	wctx := core.CollectWarnings(ctx, &warnings)

	// Switching to a model with no thinking control while clearing the level; then none, which it meets as it is.
	for _, spec := range []string{
		`{"group":"support","type":"chat","settings":{"model":"small-2"}}`,
		`{"group":"support","type":"chat","settings":{"model":"small-2","thinking":"none"}}`,
		`{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"high"}}`,
	} {
		if _, _, err := st.Put(wctx, putSpec(core.KindOperation, "support.reply", spec)); err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings %+v, want none", warnings)
	}

	// A revert and a write bobr makes itself are never refused: they are warned.
	_, ch, err := st.Put(ctx, putSpec(core.KindOperation, "support.plain", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"}}`))
	if err != nil {
		t.Fatal(err)
	}
	revert := putSpec(core.KindOperation, "support.plain", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}`)
	revert.RevertOf = &ch.ID
	if _, _, err := st.Put(wctx, revert); err != nil {
		t.Fatalf("revert: %v", err)
	}
	system := putSpec(core.KindOperation, "support.sys", `{"group":"support","type":"chat","settings":{"model":"small-2","thinking":"low"}}`)
	system.Actor, system.ActorKind = "catalog", "system"
	if _, _, err := st.Put(wctx, system); err != nil {
		t.Fatalf("system write: %v", err)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings %+v, want one for the revert and one for the system write", warnings)
	}
}

// TestThinkingStoredMismatchIsKnown: a level its model lacks, already stored, blocks no later write of its object
// and is never warned about again, not even when the write adds variants that run it (Key holds no variant).
func TestThinkingStoredMismatchIsKnown(t *testing.T) {
	ctx := context.Background()
	st := thinkingStore(t)
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = '{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}'
		WHERE project = 'demo' AND kind = 'operation' AND name = 'support.reply'`); err != nil {
		t.Fatal(err)
	}
	var warnings []core.CheckResult
	wctx := core.CollectWarnings(ctx, &warnings)
	for _, spec := range []string{
		`{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max","max_tokens":300}}`,
		`{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max","max_tokens":300},` +
			`"variants":[{"name":"default","weight":100},{"name":"b","weight":0,"settings":{"max_tokens":900}}]}`,
		`{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max","max_tokens":300},` +
			`"variants":[{"name":"default","weight":50},{"name":"b2","weight":50,"settings":{"max_tokens":900}}]}`,
	} {
		for _, dry := range []bool{true, false} {
			in := putSpec(core.KindOperation, "support.reply", spec)
			in.DryRun = dry
			if _, _, err := st.Put(wctx, in); err != nil {
				t.Fatalf("dry run %v: %s: %v", dry, spec, err)
			}
		}
	}
	// A group write that leaves the stored mismatch as it is.
	if _, _, err := st.Put(wctx, putSpec(core.KindGroup, "support", `{"settings":{"max_tokens":900}}`)); err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings %+v, want none", warnings)
	}
	// A level the object asks for anew is refused even beside the stored one.
	_, _, err := st.Put(ctx, putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"},`+
		`"variants":[{"name":"default","weight":100},{"name":"b","weight":0,"settings":{"thinking":"medium"}}]}`))
	if want := "operation support.reply variant b asks for thinking medium, but model small-1 has only low and high"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("a new level beside a stored one: got %v, want invalid %q", err, want)
	}
}

// TestThinkingBatch: one refused put refuses the whole batch, and nothing is written; a batch that only warns
// answers each warning once.
func TestThinkingBatch(t *testing.T) {
	ctx := context.Background()
	st := thinkingStore(t)
	stored, err := st.GetObject(ctx, "demo", core.KindGroup, "support")
	if err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		puts := []core.PutObject{
			putSpec(core.KindGroup, "support", `{"settings":{"max_tokens":900}}`),
			putSpec(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}`),
		}
		for i := range puts {
			puts[i].DryRun = dry
		}
		_, _, err = st.PutMany(ctx, puts)
		if want := "operation support.reply asks for thinking max, but model small-1 has only low and high"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
			t.Fatalf("batch (dry run %v): got %v, want invalid %q", dry, err, want)
		}
	}
	g, err := st.GetObject(ctx, "demo", core.KindGroup, "support")
	if err != nil {
		t.Fatal(err)
	}
	if string(g.Spec) != string(stored.Spec) || g.Version != stored.Version {
		t.Fatalf("group written by a refused batch: v%d %s", g.Version, g.Spec)
	}

	var warnings []core.CheckResult
	if _, _, err := st.PutMany(core.CollectWarnings(ctx, &warnings), []core.PutObject{
		putSpec(core.KindGroup, "support", `{"settings":{"thinking":"max"}}`),
		putSpec(core.KindOperation, "support.other", `{"group":"support","type":"chat","settings":{"model":"small-2"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	want := []core.CheckResult{
		{Name: "thinking_level", Message: "operation support.other takes thinking max from group support, but model small-2 has no thinking control: no level is sent", Advisory: true},
		{Name: "thinking_level", Message: "operation support.plain takes thinking max from group support, but model small-1 has only low and high: it is sent high", Advisory: true},
	}
	if len(warnings) != len(want) || warnings[0] != want[0] || warnings[1] != want[1] {
		t.Fatalf("batch warnings %+v, want %+v", warnings, want)
	}
}

// TestThinkingRenameCarriesMismatch: a rename moves an object with its stored mismatch, so the mismatch under the new
// name is known: renaming the operation, or the model its references follow, saves without a word. A rename that also
// asks for a new level the model lacks is still refused.
func TestThinkingRenameCarriesMismatch(t *testing.T) {
	ctx := context.Background()
	st := thinkingStore(t)
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = '{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}'
		WHERE project = 'demo' AND kind = 'operation' AND name = 'support.reply'`); err != nil {
		t.Fatal(err)
	}
	rename := func(kind core.Kind, from, to, spec string) core.PutObject {
		p := putSpec(kind, to, spec)
		p.RenameFrom = from
		return p
	}
	var warnings []core.CheckResult
	wctx := core.CollectWarnings(ctx, &warnings)

	// The operation, alone (Put) and in a batch (PutMany), dry run first.
	for _, dry := range []bool{true, false} {
		in := rename(core.KindOperation, "support.reply", "support.answer", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}`)
		in.DryRun = dry
		if _, _, err := st.Put(wctx, in); err != nil {
			t.Fatalf("rename support.reply (dry run %v): %v", dry, err)
		}
	}
	if _, _, err := st.PutMany(wctx, []core.PutObject{
		rename(core.KindOperation, "support.answer", "support.respond", `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}`),
	}); err != nil {
		t.Fatalf("rename support.answer: %v", err)
	}

	// The model, with each operation that names it moved to the new name in the same batch.
	if _, _, err := st.PutMany(wctx, []core.PutObject{
		rename(core.KindModel, "small-1", "small-9", `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"]},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`),
		putSpec(core.KindOperation, "support.respond", `{"group":"support","type":"chat","settings":{"model":"small-9","thinking":"max"}}`),
		putSpec(core.KindOperation, "support.plain", `{"group":"support","type":"chat","settings":{"model":"small-9"}}`),
	}); err != nil {
		t.Fatalf("rename small-1: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings %+v, want none", warnings)
	}

	// A rename that asks for a level anew is refused like any other write.
	_, _, err := st.Put(ctx, rename(core.KindOperation, "support.respond", "support.reply",
		`{"group":"support","type":"chat","settings":{"model":"small-9","thinking":"medium"}}`))
	if want := "operation support.reply asks for thinking medium, but model small-9 has only low and high"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("a rename with a new level: got %v, want invalid %q", err, want)
	}
}

// TestThinkingFamily: an operation that names a family has the family's current model as its own: a level that model
// lacks is refused, naming the family. A family that moves reaches every operation that names it, so its write is
// warned, not refused.
func TestThinkingFamily(t *testing.T) {
	ctx := context.Background()
	st := thinkingStore(t)
	if _, _, err := st.Put(ctx, putSpec(core.KindFamily, "small", `{"catalog_family":"acme/small","current":"small-1"}`)); err != nil {
		t.Fatal(err)
	}
	_, _, err := st.Put(ctx, putSpec(core.KindOperation, "support.fam", `{"group":"support","type":"chat","settings":{"model":"small","thinking":"max"}}`))
	if want := "operation support.fam asks for thinking max, but family small (now model small-1) has only low and high"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("a level the family's model lacks: got %v, want invalid %q", err, want)
	}
	if _, _, err := st.Put(ctx, putSpec(core.KindOperation, "support.fam", `{"group":"support","type":"chat","settings":{"model":"small","thinking":"high"}}`)); err != nil {
		t.Fatal(err)
	}
	var warnings []core.CheckResult
	if _, _, err := st.Put(core.CollectWarnings(ctx, &warnings), putSpec(core.KindFamily, "small", `{"catalog_family":"acme/small","current":"small-2"}`)); err != nil {
		t.Fatalf("the family moves: %v", err)
	}
	want := core.CheckResult{Name: "thinking_level", Advisory: true,
		Message: "operation support.fam asks for thinking high, but family small (now model small-2) has no thinking control: no level is sent"}
	if len(warnings) != 1 || warnings[0] != want {
		t.Fatalf("family move warnings %+v, want %+v", warnings, want)
	}
}

// TestThinkingOtherWritesUnchanged: beside a stored mismatch, a write of a kind the level rules do not read, and a
// delete of the object that holds the mismatch, save as they always did, without a word.
func TestThinkingOtherWritesUnchanged(t *testing.T) {
	ctx := context.Background()
	st := thinkingStore(t)
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = '{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"max"}}'
		WHERE project = 'demo' AND kind = 'operation' AND name = 'support.reply'`); err != nil {
		t.Fatal(err)
	}
	var warnings []core.CheckResult
	wctx := core.CollectWarnings(ctx, &warnings)
	if _, _, err := st.Put(wctx, putSpec(core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)); err != nil {
		t.Fatalf("vendor: %v", err)
	}
	del := putSpec(core.KindOperation, "support.reply", "")
	del.Spec, del.Delete = nil, true
	if _, _, err := st.Put(wctx, del); err != nil {
		t.Fatalf("delete support.reply: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings %+v, want none", warnings)
	}
}

// TestThinkingWarnedPerVariant: a write that leaves the variants of an operation taking a level their model lacks
// warns once per variant, as before: only a refusal says once what several variants ask (thinking.Refusals).
func TestThinkingWarnedPerVariant(t *testing.T) {
	ctx := context.Background()
	st := thinkingStore(t)
	if _, _, err := st.Put(ctx, putSpec(core.KindOperation, "support.multi", `{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[{"name":"default","weight":100},{"name":"concise","weight":0}]}`)); err != nil {
		t.Fatal(err)
	}
	var warnings []core.CheckResult
	if _, _, err := st.Put(core.CollectWarnings(ctx, &warnings), putSpec(core.KindGroup, "support", `{"settings":{"thinking":"max"}}`)); err != nil {
		t.Fatal(err)
	}
	const has = " takes thinking max from group support, but model small-1 has only low and high: it is sent high"
	want := []string{"operation support.multi variant concise" + has, "operation support.multi variant default" + has, "operation support.plain" + has}
	var got []string
	for _, w := range warnings {
		got = append(got, w.Message)
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("warnings %q, want %q", got, want)
	}
}
