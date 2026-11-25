// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestAdminProjectRule(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	createProject(t, e.st, "other")
	if got, err := e.s.AdminProject(ctx); err != nil || got != "demo" {
		t.Fatalf("AdminProject = %q %v, want the oldest project, demo", got, err)
	}

	// A catalog_source object in another project is never read.
	e.put(t, "other", "theirs", `{"kind":"file","location":"demo.yaml"}`)
	e.put(t, "other", "openrouter", `{"kind":"openrouter","enabled":true}`)
	if _, _, err := e.s.sourceSpec(ctx, "theirs"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a source of another project: %v, want ErrNotFound", err)
	}
	if spec, _, err := e.s.sourceSpec(ctx, "openrouter"); err != nil || *spec.Enabled {
		t.Errorf("openrouter set on in another project: %+v %v, want it still off", spec, err)
	}
	infos, err := e.s.Sources(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, in := range infos {
		names = append(names, in.Name)
	}
	if want := []string{"seed", "modelsdev", "litellm", "openrouter", "vercel", "vendors", "demo"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("Sources = %v, want %v", names, want)
	}
	if d := infos[6]; d.Kind != "file" || d.Location != "demo.yaml" || !d.Enabled || d.BuiltIn || d.Version != 1 || d.Skipped != "" || d.EverySeconds != 21600 {
		t.Errorf("demo = %+v", d)
	}
	if o := infos[3]; o.Skipped != "disabled" || o.Enabled || !o.BuiltIn || o.Location != "https://openrouter.ai/api/v1/models" {
		t.Errorf("openrouter = %+v", o)
	}
	if m := infos[1]; m.Skipped != "" {
		t.Errorf("modelsdev = %+v, want it to run", m)
	}
	if v := infos[5]; v.State.Name != "vendors:demo" || v.Skipped != "" {
		t.Errorf("vendors = %+v", v)
	}

	e.s.cfg.CatalogAdminProject = "other"
	if got, err := e.s.AdminProject(ctx); err != nil || got != "other" {
		t.Fatalf("with BOBR_CATALOG_ADMIN_PROJECT=other: %q %v", got, err)
	}
	if spec, _, err := e.s.sourceSpec(ctx, "openrouter"); err != nil || !*spec.Enabled {
		t.Errorf("openrouter in the admin project other: %+v %v, want on", spec, err)
	}
	e.s.cfg.CatalogAdminProject = "nope"
	if _, err := e.s.AdminProject(ctx); !errors.Is(err, core.ErrNotFound) || err.Error() != "BOBR_CATALOG_ADMIN_PROJECT names nope, which does not exist" {
		t.Errorf("a missing admin project: %v", err)
	}

	e.s.cfg.CatalogAdminProject, e.s.cfg.CatalogOffline = "", true
	infos, _ = e.s.Sources(ctx, "demo")
	if infos[1].Skipped != "offline" || infos[0].Skipped != "not built yet" {
		t.Errorf("offline: modelsdev %q, seed %q", infos[1].Skipped, infos[0].Skipped)
	}
}

// A mirror URL may keep a token in its query: only the catalog admin project sees it whole.
func TestSourcesHideMirrorSecrets(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	createProject(t, e.st, "other")
	mirror := "https://mirror.example.com/api.json?token=abc"
	e.put(t, "demo", "modelsdev", `{"kind":"modelsdev","location":"`+mirror+`"}`)
	for _, c := range []struct{ project, want string }{
		{"demo", mirror},
		{"other", "https://mirror.example.com/api.json"},
	} {
		infos, err := e.s.Sources(ctx, c.project)
		if err != nil {
			t.Fatal(err)
		}
		if got := infos[1].Location; got != c.want {
			t.Errorf("modelsdev seen from %s: %q, want %q", c.project, got, c.want)
		}
		if got := infos[6].Location; got != "demo.yaml" {
			t.Errorf("demo seen from %s: %q, want demo.yaml", c.project, got)
		}
	}
}

func TestMergeSource(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	on, off, every := true, false, 7200
	spec := func(raw json.RawMessage, err error) core.CatalogSourceSpec {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var s core.CatalogSourceSpec
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	got := spec(e.s.MergeSource(ctx, "openrouter", SourcePatch{Enabled: &on}))
	if got.Kind != "openrouter" || got.Location != "https://openrouter.ai/api/v1/models" || got.Enabled == nil || !*got.Enabled {
		t.Errorf("enabled on openrouter: %+v", got)
	}
	got = spec(e.s.MergeSource(ctx, "demo", SourcePatch{Enabled: &off, EverySeconds: &every}))
	if got.Kind != "file" || got.Location != "demo.yaml" || *got.Enabled || got.EverySeconds != 7200 {
		t.Errorf("a patch over the stored file source: %+v", got)
	}
	file, modelsdev, bad := "file", "modelsdev", "../x.yaml"
	if _, err := e.s.MergeSource(ctx, "modelsdev", SourcePatch{Kind: &file}); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "catalog source modelsdev is built in, with kind modelsdev" {
		t.Errorf("kind file on modelsdev: %v", err)
	}
	if _, err := e.s.MergeSource(ctx, "mirror", SourcePatch{Kind: &modelsdev}); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "a catalog source that is not built in has kind file" {
		t.Errorf("a new name with kind modelsdev: %v", err)
	}
	if _, err := e.s.MergeSource(ctx, "demo", SourcePatch{Kind: &modelsdev}); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "a catalog source that is not built in has kind file" {
		t.Errorf("kind modelsdev on the stored file source demo: %v", err)
	}
	if _, err := e.s.MergeSource(ctx, "mine", SourcePatch{Kind: &file, Location: &bad}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a file source leaving the folder: %v", err)
	}
	got = spec(e.s.MergeSource(ctx, "mine", SourcePatch{Kind: &file, Location: &[]string{"mine.yaml"}[0]}))
	if got.Kind != "file" || got.Location != "mine.yaml" || got.Enabled != nil {
		t.Errorf("a new file source: %+v", got)
	}
}
