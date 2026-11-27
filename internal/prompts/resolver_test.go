// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"maps"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// fixedResolver answers a copy of res, or err.
type fixedResolver struct {
	res core.Resolved
	err error
}

func (f fixedResolver) Resolve(context.Context, *core.Snapshot, core.ResolveInput) (*core.Resolved, error) {
	if f.err != nil {
		return nil, f.err
	}
	res := f.res
	return &res, nil
}

// promptSnapshot holds prompt a: version 1 at production and version 2 as the newest.
func promptSnapshot() *core.Snapshot {
	v1 := buildResolved("a", 1, core.PromptSpec{Type: "text", Text: "Hi {{name}}"}, "Hi {{name}}", nil, nil)
	v2 := buildResolved("a", 2, core.PromptSpec{Type: "text", Text: "Hello {{name}}"}, "Hello {{name}}", nil, nil)
	return &core.Snapshot{
		Project:      "demo",
		Prompts:      map[string]*core.ResolvedPrompt{"a@v1": v1, "a@production": v1, "a@v2": v2, "a@latest": v2},
		PromptLatest: map[string]int64{"a": 2},
		PromptLabels: map[string]map[string]int64{"a": {"production": 1}},
	}
}

// innerResolved is a resolved chat call of support.reply with settings s, hashed as the registry hashes it.
func innerResolved(typ core.OperationType, s core.Settings) core.Resolved {
	res := core.Resolved{Operation: "support.reply", Group: "support", Variant: core.DefaultVariant, Type: typ, Settings: s, ModelName: "small-1"}
	res.ConfigHash = registry.ConfigHash(&res)
	return res
}

func TestResolverSetsPrompt(t *testing.T) {
	snap := promptSnapshot()
	inner := innerResolved(core.TypeChat, core.Settings{Model: "small-1", Prompt: &core.PromptRef{Name: "a", Label: "production"}})
	res, err := NewResolver(fixedResolver{res: inner}, nil).Resolve(context.Background(), snap, core.ResolveInput{Project: "demo", Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if want := snap.Prompt(core.PromptRef{Name: "a", Label: "production"}); !reflect.DeepEqual(res.Prompt, want) || res.Prompt.Label != "production" ||
		res.Prompt.Version != 1 {
		t.Fatalf("Prompt = %+v, want %+v", res.Prompt, want)
	}
	if res.Prompt == snap.Prompts["a@production"] {
		t.Fatal("Prompt is the snapshot's own entry, not a copy")
	}
	if res.ConfigHash != registry.ConfigHash(res) || res.ConfigHash == inner.ConfigHash {
		t.Fatalf("ConfigHash = %q, inner %q, of the result %q", res.ConfigHash, inner.ConfigHash, registry.ConfigHash(res))
	}
	if !maps.Equal(res.PromptLatest, snap.PromptLatest) {
		t.Fatalf("PromptLatest = %v", res.PromptLatest)
	}
	// Nothing else changes.
	rest := *res
	rest.Prompt, rest.PromptLatest, rest.ConfigHash = nil, nil, inner.ConfigHash
	if !reflect.DeepEqual(rest, inner) {
		t.Fatalf("the resolver changed more than the prompt:\n%+v\n%+v", rest, inner)
	}

	// A pinned version is served with no label.
	inner = innerResolved(core.TypeChat, core.Settings{Prompt: &core.PromptRef{Name: "a", Version: 2}})
	res, err = NewResolver(fixedResolver{res: inner}, nil).Resolve(context.Background(), snap, core.ResolveInput{})
	if err != nil || res.Prompt == nil || res.Prompt.Version != 2 || res.Prompt.Label != "" {
		t.Fatalf("pinned: %+v %v", res, err)
	}
}

func TestResolverMarksTheCallsOwnBinding(t *testing.T) {
	snap := promptSnapshot()
	// The inner resolver answers the merged settings: a@v7, which the snapshot lacks, merged from pin when it is set.
	pin := core.Settings{Prompt: &core.PromptRef{Name: "a", Version: 7}}
	for _, c := range []struct {
		name     string
		override *core.Settings
		want     bool
	}{
		{"no override", nil, false},
		{"an override with no prompt", &core.Settings{MaxTokens: 99}, false},
		{"an override that binds the prompt", &pin, true},
	} {
		inner := innerResolved(core.TypeChat, core.Settings{Model: "small-1", Prompt: &core.PromptRef{Name: "a", Version: 7}})
		res, err := NewResolver(fixedResolver{res: inner}, nil).Resolve(context.Background(), snap, core.ResolveInput{Override: c.override})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if res.PromptFromOverride != c.want || res.ConfigHash != inner.ConfigHash {
			t.Errorf("%s: PromptFromOverride %v, hash %q; want %v and the inner hash %q", c.name, res.PromptFromOverride, res.ConfigHash, c.want, inner.ConfigHash)
		}
	}
}

func TestResolverLeavesOthers(t *testing.T) {
	snap := promptSnapshot()
	bound := core.Settings{Model: "small-1", Prompt: &core.PromptRef{Name: "a"}}
	for _, c := range []struct {
		name   string
		inner  core.Resolved
		latest bool
	}{
		{"an embedding call that inherits a binding", innerResolved(core.TypeEmbedding, bound), false},
		{"a chat call with no binding", innerResolved(core.TypeChat, core.Settings{Model: "small-1"}), true},
		{"a chat call bound to a prompt the snapshot lacks", innerResolved(core.TypeChat,
			core.Settings{Model: "small-1", Prompt: &core.PromptRef{Name: "a", Label: "staging"}}), true},
	} {
		res, err := NewResolver(fixedResolver{res: c.inner}, nil).Resolve(context.Background(), snap, core.ResolveInput{})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if res.Prompt != nil || res.ConfigHash != c.inner.ConfigHash {
			t.Errorf("%s: Prompt %+v, hash %q, inner hash %q", c.name, res.Prompt, res.ConfigHash, c.inner.ConfigHash)
		}
		if c.latest != (res.PromptLatest != nil) || (c.latest && !maps.Equal(res.PromptLatest, snap.PromptLatest)) {
			t.Errorf("%s: PromptLatest = %v", c.name, res.PromptLatest)
		}
		rest := *res
		rest.PromptLatest = nil
		if !reflect.DeepEqual(rest, c.inner) {
			t.Errorf("%s: the resolver changed the config:\n%+v\n%+v", c.name, rest, c.inner)
		}
	}

	refused := core.Errorf(core.ErrInvalid, "operation support.reply sets no model")
	if res, err := NewResolver(fixedResolver{err: refused}, nil).Resolve(context.Background(), snap, core.ResolveInput{}); res != nil || err != refused {
		t.Fatalf("an inner error: %+v %v", res, err)
	}
}
