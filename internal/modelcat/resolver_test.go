// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// recordingResolver is the foundation's resolution with no store: it records each snapshot it gets and each answer.
type recordingResolver struct {
	snaps []*core.Snapshot
	last  *core.Resolved
}

func (r *recordingResolver) Resolve(_ context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	r.snaps = append(r.snaps, snap)
	res, err := registry.ResolveFrom(snap, in)
	r.last = res
	return res, err
}

// familySnapshot is a project with vendor fake-a; models swift-2 (chat, catalog acme/swift-2, version 4), swift-3
// (chat) and embed-1 (embedding); family swift on swift-2; group support; and operations support.reply (model swift)
// and support.pinned (model swift-2).
func familySnapshot() *core.Snapshot {
	route := func(model string) []core.Tier {
		return []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: model}}}}
	}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}},
		Models: map[string]core.ModelSpec{
			"swift-2": {Catalog: "acme/swift-2", Types: []core.OperationType{core.TypeChat}, Route: route("swift-2")},
			"swift-3": {Catalog: "acme/swift-3", Types: []core.OperationType{core.TypeChat}, Route: route("swift-3")},
			"embed-1": {Types: []core.OperationType{core.TypeEmbedding}, Route: route("embed-1")},
		},
		ModelVersion: map[string]int64{"swift-2": 4, "swift-3": 1, "embed-1": 2},
		Groups:       map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply":  {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift"}},
			"support.pinned": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift-2"}},
		},
		Families:      map[string]core.FamilySpec{"swift": {CatalogFamily: "acme/swift", Current: "swift-2", Follow: "latest"}},
		FamilyVersion: map[string]int64{"swift": 1},
	}
}

func TestFamilyResolverFollows(t *testing.T) {
	inner := &recordingResolver{}
	res, err := NewFamilyResolver(inner).Resolve(context.Background(), familySnapshot(), core.ResolveInput{Project: "demo", Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ModelName != "swift-2" || res.Settings.Model != "swift-2" || res.ModelVersion != 4 || res.Model.Family != "swift" ||
		res.Model.Catalog != "acme/swift-2" || !slices.Equal(res.Model.Types, []core.OperationType{core.TypeChat}) {
		t.Fatalf("resolved = %+v", res)
	}
	if res.ConfigHash == "" || res.ConfigHash != registry.ConfigHash(res) {
		t.Fatalf("config hash %q, want %q", res.ConfigHash, registry.ConfigHash(res))
	}
	if _, ok := res.Vendors["fake-a"]; !ok || len(res.Model.Route) != 1 || res.Model.Route[0].Vendors[0].VendorModel != "swift-2" {
		t.Fatalf("route %+v, vendors %+v", res.Model.Route, res.Vendors)
	}
}

func TestFamilyResolverPinned(t *testing.T) {
	snap := familySnapshot()
	in := core.ResolveInput{Project: "demo", Operation: "support.pinned"}
	res, err := NewFamilyResolver(&recordingResolver{}).Resolve(context.Background(), snap, in)
	if err != nil {
		t.Fatal(err)
	}
	want, err := registry.ResolveFrom(snap, in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res, want) || res.Model.Family != "" || res.Model.Catalog != "acme/swift-2" {
		t.Fatalf("resolved = %+v\nwant %+v", res, want)
	}
}

func TestFamilyResolverNoFamilies(t *testing.T) {
	for _, families := range []map[string]core.FamilySpec{nil, {}} {
		snap := familySnapshot()
		snap.Families = families
		snap.Operations["support.reply"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift-3"}}
		inner := &recordingResolver{}
		res, err := NewFamilyResolver(inner).Resolve(context.Background(), snap, core.ResolveInput{Project: "demo", Operation: "support.reply"})
		if err != nil {
			t.Fatal(err)
		}
		if len(inner.snaps) != 1 || inner.snaps[0] != snap || res != inner.last || res.ModelName != "swift-3" {
			t.Fatalf("inner got %v (want %p), answered %p, wrapper answered %+v", inner.snaps, snap, inner.last, res)
		}
	}
}

func TestFamilyResolverEmbedding(t *testing.T) {
	r := NewFamilyResolver(&recordingResolver{})
	snap := familySnapshot()
	_, err := r.Resolve(context.Background(), snap, core.ResolveInput{Project: "demo", Operation: "docs.embed", Type: core.TypeEmbedding, RequestedModel: "swift"})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "embedding operations name a model, not a family" {
		t.Fatalf("embedding on a family: %v", err)
	}
	// An override naming the family is refused the same way.
	snap.Operations["docs.vectors"] = core.OperationSpec{Group: "support", Type: core.TypeEmbedding, Settings: core.Settings{Model: "embed-1"}}
	_, err = r.Resolve(context.Background(), snap, core.ResolveInput{Project: "demo", Operation: "docs.vectors", Type: core.TypeEmbedding,
		Override: &core.Settings{Model: "swift"}})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "embedding operations name a model, not a family" {
		t.Fatalf("embedding with an override on a family: %v", err)
	}
	res, err := r.Resolve(context.Background(), snap, core.ResolveInput{Project: "demo", Operation: "docs.embed", Type: core.TypeEmbedding, RequestedModel: "embed-1"})
	if err != nil || res.ModelName != "embed-1" || res.Model.Family != "" {
		t.Fatalf("embedding on a model: %+v %v", res, err)
	}
}

func TestFamilyResolverModelWins(t *testing.T) {
	snap := familySnapshot()
	snap.Models["x"] = core.ModelSpec{Family: "own-line", Types: []core.OperationType{core.TypeChat}, Route: snap.Models["swift-3"].Route}
	snap.ModelVersion["x"] = 7
	snap.Families["x"] = core.FamilySpec{CatalogFamily: "acme/swift", Current: "swift-2"}
	res, err := NewFamilyResolver(&recordingResolver{}).Resolve(context.Background(), snap, core.ResolveInput{Project: "demo", RequestedModel: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ModelName != "x" || res.Settings.Model != "x" || res.ModelVersion != 7 || res.Model.Family != "own-line" {
		t.Fatalf("resolved = %+v", res)
	}
}

func TestFamilyResolverViewOnce(t *testing.T) {
	inner := &recordingResolver{}
	r := NewFamilyResolver(inner)
	snap := familySnapshot()
	in := core.ResolveInput{Project: "demo", Operation: "support.reply"}
	for range 2 {
		if _, err := r.Resolve(context.Background(), snap, in); err != nil {
			t.Fatal(err)
		}
	}
	if len(inner.snaps) != 2 || inner.snaps[0] == snap || inner.snaps[0] != inner.snaps[1] {
		t.Fatalf("one snapshot gave the inner resolver %v, the snapshot is %p", inner.snaps, snap)
	}
	if _, ok := snap.Models["swift"]; ok {
		t.Fatal("the snapshot's own models hold the family")
	}
	if _, ok := inner.snaps[0].Models["swift"]; !ok {
		t.Fatal("the view has no model named for the family")
	}

	next := familySnapshot()
	if _, err := r.Resolve(context.Background(), next, in); err != nil {
		t.Fatal(err)
	}
	if len(inner.snaps) != 3 || inner.snaps[2] == inner.snaps[0] || inner.snaps[2] == next {
		t.Fatalf("a new snapshot gave the inner resolver %v", inner.snaps)
	}
	if _, ok := next.Models["swift"]; ok {
		t.Fatal("the new snapshot's own models hold the family")
	}
}

// TestResolveFrom checks the direct callers' resolve: a family operation answers what the family resolver over
// registry.ResolveFrom answers, the same model, settings and config hash a call gets, and a model operation answers
// what registry.ResolveFrom does.
func TestResolveFrom(t *testing.T) {
	snap := familySnapshot()
	in := core.ResolveInput{Project: "demo", Operation: "support.reply"}
	if _, err := registry.ResolveFrom(snap, in); err == nil {
		t.Fatal("registry.ResolveFrom resolved a family operation: the test checks nothing")
	}
	got, err := ResolveFrom(snap, in)
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewFamilyResolver(&recordingResolver{}).Resolve(context.Background(), snap, in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) || got.ModelName != "swift-2" || got.Model.Family != "swift" {
		t.Fatalf("ResolveFrom = %+v\nwant %+v", got, want)
	}

	pinned := core.ResolveInput{Project: "demo", Operation: "support.pinned"}
	got, err = ResolveFrom(snap, pinned)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := registry.ResolveFrom(snap, pinned); !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveFrom on a model = %+v\nwant %+v", got, want)
	}
	if _, err := ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "docs.embed", Type: core.TypeEmbedding,
		RequestedModel: "swift"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("embedding on a family: %v", err)
	}
}

func TestNewFamilyResolverNil(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewFamilyResolver(nil) did not panic")
		}
	}()
	NewFamilyResolver(nil)
}

// putRecorder is a store that records each write it is given and refuses it, as when another call wrote first.
type putRecorder struct {
	core.Store
	puts []core.PutObject
}

func (p *putRecorder) Put(_ context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	p.puts = append(p.puts, in)
	return nil, nil, core.Errorf(core.ErrVersionConflict, "%s %s exists", in.Kind, in.Name)
}

// TestFamilyResolverErrors: a call whose family's current model lacks its type or a vendor of its order is refused
// naming the model and the family, as the store does; an error about anything else is the inner resolver's. Finding
// that out registers nothing.
func TestFamilyResolverErrors(t *testing.T) {
	snap := familySnapshot()
	snap.Vendors["fake-b"] = core.VendorSpec{Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}
	snap.Operations["support.rank"] = core.OperationSpec{Group: "support", Type: core.TypeRerank, Settings: core.Settings{Model: "swift"}}
	snap.Operations["support.ordered"] = core.OperationSpec{Group: "support", Type: core.TypeChat,
		Settings: core.Settings{Model: "swift", Vendors: []string{"fake-b"}}}
	snap.Operations["support.rank-pinned"] = core.OperationSpec{Group: "support", Type: core.TypeRerank, Settings: core.Settings{Model: "swift-2"}}
	st := &putRecorder{}
	r := NewFamilyResolver(registry.NewResolver(st, nil, slog.New(slog.DiscardHandler)))

	// A call that resolves registers its new operation: the recorder sees it.
	if _, err := r.Resolve(context.Background(), snap, core.ResolveInput{Project: "demo", Operation: "new.chat", RequestedModel: "swift"}); err != nil {
		t.Fatal(err)
	}
	if len(st.puts) != 1 {
		t.Fatalf("a new operation that resolved: %d writes, want 1", len(st.puts))
	}

	for _, c := range []struct {
		name string
		in   core.ResolveInput
		want string
	}{
		{"a type", core.ResolveInput{Operation: "support.rank", Type: core.TypeRerank},
			"model swift-2 (family swift) does not serve rerank calls"},
		{"a vendor order", core.ResolveInput{Operation: "support.ordered"},
			"operation support.ordered: vendors names fake-b, which is not in the route of model swift-2 (family swift)"},
		{"the call's own vendor order", core.ResolveInput{Operation: "support.reply", Override: &core.Settings{Vendors: []string{"fake-c"}}},
			"operation support.reply: vendors names fake-c, which is not in the route of model swift-2 (family swift)"},
		{"a new operation", core.ResolveInput{Operation: "new.rank", Type: core.TypeRerank, RequestedModel: "swift"},
			"model swift-2 (family swift) does not serve rerank calls"},
		{"a pinned model", core.ResolveInput{Operation: "support.rank-pinned", Type: core.TypeRerank},
			"model swift-2 does not serve rerank calls"},
		{"something else", core.ResolveInput{Operation: "support.reply", Type: core.TypeRerank},
			"operation support.reply is a chat operation, not rerank"},
	} {
		c.in.Project = "demo"
		_, err := r.Resolve(context.Background(), snap, c.in)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%s: %v, want invalid %q", c.name, err, c.want)
		}
	}
	if len(st.puts) != 1 {
		t.Errorf("refused calls wrote %d operations, want none", len(st.puts)-1)
	}
	if _, err := ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "support.rank", Type: core.TypeRerank}); err == nil ||
		err.Error() != "model swift-2 (family swift) does not serve rerank calls" {
		t.Errorf("ResolveFrom: %v", err)
	}
}
