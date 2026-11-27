// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ab_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const guardRefusal = "experiment draft-concise: its state changes only through bobr ab start, stop and conclude"

// guardSlice is the slice plus operation support.draft (default 100, concise 0) and the draft experiment draft-concise.
func guardSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	guardDo(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.draft", `{"spec":{"group":"support","type":"chat",`+
		`"settings":{"model":"small-1"},"variants":[{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"max_tokens":256}}]}}`)
	guardDo(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/experiment/draft-concise",
		`{"spec":{"operation":"support.draft","primary":{"metric":"cost_per_call"}}}`)
	return srv
}

// guardDo sends one admin request with a reason and fails unless it answers status. It returns the decoded body.
func guardDo(t *testing.T, srv *servertest.Server, status int, method, path, body string) map[string]any {
	t.Helper()
	resp, raw := srv.Do(t, method, path, body, core.HeaderReason, "test")
	if resp.StatusCode != status {
		t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, raw, status)
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s %s: %v: %s", method, path, err, raw)
	}
	return v
}

// guardConflict checks a 409 answer naming the guard's refusal.
func guardConflict(t *testing.T, srv *servertest.Server, method, path, body string) {
	t.Helper()
	v := guardDo(t, srv, http.StatusConflict, method, path, body)
	if e, _ := v["error"].(map[string]any); e["code"] != "conflict" || e["message"] != guardRefusal {
		t.Fatalf("%s %s: %v, want conflict %q", method, path, v, guardRefusal)
	}
}

func guardLastChange(t *testing.T, srv *servertest.Server) int64 {
	t.Helper()
	id, err := srv.Store.LastChangeID(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func guardState(t *testing.T, srv *servertest.Server) (core.ExperimentSpec, int64) {
	t.Helper()
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindExperiment, "draft-concise")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.ExperimentSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	return spec, obj.Version
}

func guardStart(t *testing.T, srv *servertest.Server) {
	t.Helper()
	guardDo(t, srv, http.StatusOK, "POST", "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":90,"concise":10}}`)
}

// guardCLIError runs the CLI with --json and checks the exit code and the error's code and message.
func guardCLIError(t *testing.T, srv *servertest.Server, exit int, code, message string, args ...string) {
	t.Helper()
	out, stderr, got := srv.CLI(t, append(args, "--json")...)
	var v struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || got != exit || v.Error.Code != code || !strings.Contains(v.Error.Message, message) {
		t.Fatalf("bobr %s: exit %d, stdout %s, stderr %s; want exit %d, code %s, message %q", strings.Join(args, " "), got, out, stderr, exit, code, message)
	}
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStateGuard(t *testing.T) {
	t.Run("apply a draft as running", func(t *testing.T) {
		srv := guardSlice(t)
		path := writeFile(t, "kind: experiment\nname: draft-concise\nspec:\n  operation: support.draft\n  primary:\n    metric: cost_per_call\n"+
			"  state: running\n  started_at: \"2026-11-24T10:00:00Z\"\n")
		before := guardLastChange(t, srv)
		guardCLIError(t, srv, 5, "conflict", guardRefusal, "apply", path)
		guardCLIError(t, srv, 5, "conflict", guardRefusal, "apply", path, "--dry-run")
		if after := guardLastChange(t, srv); after != before {
			t.Fatalf("the refused apply wrote changes %d to %d", before, after)
		}
		if spec, _ := guardState(t, srv); spec.State != "" {
			t.Fatalf("state %q, want the draft unchanged", spec.State)
		}
	})

	t.Run("set the state", func(t *testing.T) {
		srv := guardSlice(t)
		guardCLIError(t, srv, 5, "conflict", guardRefusal, "set", "experiment", "draft-concise", "--reason", "test",
			"--patch", `{"state": "running"}`)
		guardCLIError(t, srv, 5, "conflict", guardRefusal, "set", "experiment", "draft-concise", "--reason", "test",
			"--patch", `{"state": "running", "started_at": "2026-11-24T10:00:00Z"}`)
		// A running experiment cannot be created either.
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/experiment/other", `{"spec":{"operation":"support.draft",`+
			`"primary":{"metric":"cost_per_call"},"state":"running","started_at":"2026-11-24T10:00:00Z"}}`, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "experiment other: its state changes only through") {
			t.Fatalf("create running: %d %s, want 409", resp.StatusCode, body)
		}
	})

	t.Run("export then apply of a running experiment", func(t *testing.T) {
		srv := guardSlice(t)
		guardStart(t, srv)
		path := writeFile(t, srv.MustCLI(t, "export"))
		before := guardLastChange(t, srv)
		if out := srv.MustCLI(t, "apply", path); out != "no changes\n" {
			t.Fatalf("apply of the export: %q, want no changes", out)
		}
		if after := guardLastChange(t, srv); after != before {
			t.Fatalf("apply of the export wrote changes %d to %d", before, after)
		}
	})

	t.Run("a concluded experiment applies to an empty project", func(t *testing.T) {
		src := servertest.Start(t)
		ctx := context.Background()
		for _, o := range []struct {
			kind       core.Kind
			name, spec string
		}{
			{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
			{core.KindModel, "small-1", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-small"}]}]}`},
			{core.KindGroup, "support", `{}`},
			{core.KindOperation, "support.draft", `{"group":"support","type":"chat","settings":{"model":"small-1"},` +
				`"variants":[{"name":"default","weight":0},{"name":"concise","weight":100}]}`},
			{core.KindExperiment, "draft-concise", `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"concluded",` +
				`"started_at":"2026-11-02T09:00:00Z","ended_at":"2026-11-09T09:00:00Z","end_reason":"concluded","shipped":"concise"}`},
		} {
			if _, _, err := src.Store.Put(ctx, core.PutObject{Project: "demo", Kind: o.kind, Name: o.name, Spec: json.RawMessage(o.spec),
				Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
				t.Fatalf("put %s %s: %v", o.kind, o.name, err)
			}
		}
		path := writeFile(t, src.MustCLI(t, "export"))
		dst := servertest.Start(t)
		dst.MustCLI(t, "apply", path)
		if spec, _ := guardState(t, dst); spec.State != core.ExperimentConcluded {
			t.Fatalf("state %q, want concluded", spec.State)
		}
	})

	t.Run("delete a running experiment", func(t *testing.T) {
		srv := guardSlice(t)
		guardStart(t, srv)
		guardConflict(t, srv, "DELETE", "/admin/v1/objects/experiment/draft-concise", "")
	})

	t.Run("patch a running experiment's metrics", func(t *testing.T) {
		srv := guardSlice(t)
		guardStart(t, srv)
		guardDo(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/experiment/draft-concise", `{"patch":{"metrics":["latency_ms"]}}`)
		if spec, _ := guardState(t, srv); spec.State != core.ExperimentRunning || len(spec.Metrics) != 1 {
			t.Fatalf("after the patch: %+v, want running with metric latency_ms", spec)
		}
	})

	t.Run("change what a running experiment tests", func(t *testing.T) {
		srv := guardSlice(t)
		guardDo(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/operation/support.other", `{"spec":{"group":"support","type":"chat",`+
			`"settings":{"model":"small-1"},"variants":[{"name":"default","weight":100},{"name":"concise","weight":0}]}}`)
		// A draft's fields change freely.
		guardDo(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/experiment/draft-concise", `{"patch":{"unit":"tenant"}}`)
		guardDo(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/experiment/draft-concise", `{"patch":{"unit":null}}`)
		guardStart(t, srv)
		stored, version := guardState(t, srv)
		before := guardLastChange(t, srv)
		for _, c := range []struct{ field, patch string }{
			{"operation", `{"operation":"support.other"}`},
			{"control", `{"control":"concise"}`},
			{"unit", `{"unit":"tenant"}`},
			{"unit", `{"unit":"call"}`},
			{"started_at", `{"started_at":"2026-11-24T10:00:00Z"}`},
		} {
			want := "experiment draft-concise: its " + c.field + " cannot change while it runs; stop it and create a new experiment to test that"
			for _, path := range []string{"/admin/v1/objects/experiment/draft-concise", "/admin/v1/objects/experiment/draft-concise?dry_run=true"} {
				v := guardDo(t, srv, http.StatusConflict, "PATCH", path, `{"patch":`+c.patch+`}`)
				if e, _ := v["error"].(map[string]any); e["code"] != "conflict" || e["message"] != want {
					t.Fatalf("patch %s: %v, want conflict %q", c.patch, v, want)
				}
			}
		}
		// The CLI and apply meet the same rule.
		guardCLIError(t, srv, 5, "conflict", "its unit cannot change while it runs", "set", "experiment", "draft-concise", "--reason", "test",
			"--patch", `{"unit": "entity"}`)
		if after := guardLastChange(t, srv); after != before {
			t.Fatalf("the refused writes wrote changes %d to %d", before, after)
		}
		if spec, v := guardState(t, srv); v != version || spec.Operation != stored.Operation || spec.Unit != "" || spec.Control != "" ||
			!spec.StartedAt.Equal(*stored.StartedAt) {
			t.Fatalf("after the refusals: %+v at version %d, want %+v at version %d", spec, v, stored, version)
		}
		// Writing the defaults out, or the same started_at, changes nothing it tests.
		guardDo(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/experiment/draft-concise",
			`{"patch":{"control":"default","unit":"unit","metrics":["latency_ms"]}}`)
	})

	t.Run("a spec with no state the guard can read", func(t *testing.T) {
		srv := guardSlice(t)
		for _, state := range []string{`"paused"`, `5`} {
			v := guardDo(t, srv, http.StatusBadRequest, "PATCH", "/admin/v1/objects/experiment/draft-concise", `{"patch":{"state":`+state+`}}`)
			if e, _ := v["error"].(map[string]any); e["code"] != "invalid" || strings.Contains(e["message"].(string), "its state changes only") {
				t.Fatalf("state %s: %v, want the store's invalid answer", state, v)
			}
		}
		if spec, version := guardState(t, srv); spec.State != "" || version != 1 {
			t.Fatalf("after the refusals: state %q version %d, want the draft unchanged", spec.State, version)
		}
	})

	t.Run("revert the start", func(t *testing.T) {
		srv := guardSlice(t)
		guardStart(t, srv)
		changes, err := srv.Store.ListChanges(context.Background(), "demo", core.KindExperiment, "draft-concise", 0, 1)
		if err != nil || len(changes) != 1 {
			t.Fatalf("changes %v %v", changes, err)
		}
		guardConflict(t, srv, "POST", "/admin/v1/changes/"+jsonNumber(changes[0].ID)+"/revert", "")
		guardConflict(t, srv, "POST", "/admin/v1/objects/experiment/draft-concise/revert", "")
		if spec, _ := guardState(t, srv); spec.State != core.ExperimentRunning {
			t.Fatalf("state %q after the refused reverts, want running", spec.State)
		}
	})

	t.Run("a write that races a start", func(t *testing.T) {
		srv := guardSlice(t)
		// The guard reads version 1; the start lands right after the read and writes version 2.
		race := &racer{Store: srv.Store, t: t}
		guarded := ab.Guard(race)
		_, _, err := guarded.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindExperiment, Name: "draft-concise",
			Spec:   json.RawMessage(`{"operation":"support.draft","primary":{"metric":"cost_per_call"},"metrics":["latency_ms"]}`),
			Reason: "test", Actor: "admin", ActorKind: "key"})
		if !errors.Is(err, core.ErrVersionConflict) {
			t.Fatalf("the racing write: %v, want a version conflict", err)
		}
		if spec, version := guardState(t, srv); spec.State != core.ExperimentRunning || version != 2 {
			t.Fatalf("after the race: state %q version %d, want running at version 2", spec.State, version)
		}
	})

	t.Run("a create that races a create and a start", func(t *testing.T) {
		srv := guardSlice(t)
		// The guard finds no experiment draft-other; another write creates and starts it right after that read.
		race := &createRacer{Store: srv.Store, t: t}
		guarded := ab.Guard(race)
		_, _, err := guarded.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindExperiment, Name: "draft-other",
			Spec:   json.RawMessage(`{"operation":"support.draft","primary":{"metric":"cost_per_call"}}`),
			Reason: "test", Actor: "admin", ActorKind: "key"})
		if !errors.Is(err, core.ErrVersionConflict) {
			t.Fatalf("the racing create: %v, want a version conflict", err)
		}
		obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindExperiment, "draft-other")
		if err != nil {
			t.Fatal(err)
		}
		var spec core.ExperimentSpec
		if err := json.Unmarshal(obj.Spec, &spec); err != nil || spec.State != core.ExperimentRunning || obj.Version != 1 {
			t.Fatalf("after the race: %s at version %d, want the running experiment at version 1", obj.Spec, obj.Version)
		}
	})
}

// createRacer is a store whose first GetObject of a missing experiment creates it running right after the read,
// as a create and a start that land between the guard's read and its write would.
type createRacer struct {
	core.Store
	t    *testing.T
	done bool
}

func (r *createRacer) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := r.Store.GetObject(ctx, project, kind, name)
	if !errors.Is(err, core.ErrNotFound) || kind != core.KindExperiment || r.done {
		return obj, err
	}
	r.done = true
	if _, _, err := r.Store.Put(ctx, core.PutObject{Project: project, Kind: kind, Name: name, Spec: json.RawMessage(
		`{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"running","started_at":"2026-11-24T10:00:00Z"}`),
		Reason: "start", Actor: "admin", ActorKind: "key"}); err != nil {
		r.t.Fatalf("the racing create: %v", err)
	}
	return obj, err
}

// racer is a store whose first GetObject of an experiment starts it right after reading it, as a start that
// lands between the guard's read and its write would.
type racer struct {
	core.Store
	t    *testing.T
	done bool
}

func (r *racer) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := r.Store.GetObject(ctx, project, kind, name)
	if err != nil || kind != core.KindExperiment || r.done {
		return obj, err
	}
	r.done = true
	if _, _, err := r.Store.Put(ctx, core.PutObject{Project: project, Kind: kind, Name: name, Spec: json.RawMessage(
		`{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"running","started_at":"2026-11-24T10:00:00Z"}`),
		Reason: "start", Actor: "admin", ActorKind: "key", ExpectedVersion: &obj.Version}); err != nil {
		r.t.Fatalf("the racing start: %v", err)
	}
	return obj, nil
}

func jsonNumber(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
