// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// sameJSON reports whether two JSON texts decode to equal values.
func sameJSON(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("not JSON: %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(g, w)
}

func adminKey(project string) core.APIKey {
	return core.APIKey{ID: core.NewID(), Project: project, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + project}
}

func TestCreateProjectBootstrap(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)

	type result struct {
		name string
		ch   *core.Change
		err  error
	}
	results := make([]result, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, name := range []string{"one", "two"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ch, err := st.CreateProject(ctx, name, adminKey(name), "hash-"+name, true)
			results[i] = result{name, ch, err}
		}()
	}
	close(start)
	wg.Wait()

	var winner result
	wins := 0
	for _, r := range results {
		switch {
		case r.err == nil:
			wins++
			winner = r
		case !errors.Is(r.err, core.ErrExists):
			t.Fatalf("%s: want nil or ErrExists, got %v", r.name, r.err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d first projects created, want 1: %+v", wins, results)
	}
	projects, err := st.ListProjects(ctx)
	if err != nil || len(projects) != 1 || projects[0] != winner.name {
		t.Fatalf("projects: %v %v", projects, err)
	}
	ch := winner.ch
	if ch.Kind != core.KindKey || ch.Name != "admin" || ch.Version != 1 || ch.Actor != "bootstrap" ||
		ch.ActorKind != "bootstrap" || ch.Reason != "project created" || ch.Before != nil || ch.ID == 0 ||
		ch.Project != winner.name || ch.CreatedAt.IsZero() {
		t.Fatalf("bootstrap change: %+v", ch)
	}
	if !sameJSON(t, ch.After, `{"name":"admin","role":"admin"}`) {
		t.Fatalf("bootstrap change after: %s", ch.After)
	}
	key, err := st.FindKey(ctx, "hash-"+winner.name)
	if err != nil || key.Project != winner.name || key.Name != "admin" || key.Role != core.RoleAdmin || key.RevokedAt != nil {
		t.Fatalf("find key: %+v %v", key, err)
	}

	if _, err := st.CreateProject(ctx, "three", adminKey("three"), "hash-three", false); err != nil {
		t.Fatalf("second project: %v", err)
	}
	if _, err := st.CreateProject(ctx, "three", adminKey("three"), "hash-three-again", false); !errors.Is(err, core.ErrExists) {
		t.Fatalf("taken name: want ErrExists, got %v", err)
	}
	if _, err := st.CreateProject(ctx, "Bad Name", adminKey("Bad Name"), "hash-bad", false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("bad name: want ErrInvalid, got %v", err)
	}
	reader := adminKey("four")
	reader.Role = core.RoleRead
	if _, err := st.CreateProject(ctx, "four", reader, "hash-four", false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("read key: want ErrInvalid, got %v", err)
	}
	if _, err := st.CreateProject(ctx, "four", adminKey("five"), "hash-four", false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("key of another project: want ErrInvalid, got %v", err)
	}
	noName := adminKey("four")
	noName.Name = ""
	if _, err := st.CreateProject(ctx, "four", noName, "hash-four", false); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("key with no name: want ErrInvalid, got %v", err)
	}
	projects, _ = st.ListProjects(ctx)
	want := []string{winner.name, "three"}
	slices.Sort(want)
	if !slices.Equal(projects, want) {
		t.Fatalf("projects %v, want %v", projects, want)
	}
	if _, err := st.CreateProject(ctx, "six", adminKey("six"), "hash-six", true); !errors.Is(err, core.ErrExists) {
		t.Fatalf("onlyIfFirst with projects: want ErrExists, got %v", err)
	}
}
