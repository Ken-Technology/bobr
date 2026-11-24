// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// startSlice is the slice on two fake vendors plus model draft-a at fake-a, model draft-b at fake-b, operation
// support.draft (default on draft-a at 100, concise on draft-b at 0) and the draft experiment draft-concise.
func startSlice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	put(t, srv, "model", "draft-a", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-small"}]}]}`)
	put(t, srv, "model", "draft-b", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"b-small"}]}]}`)
	put(t, srv, "operation", "support.draft", `{"group":"support","type":"chat","variants":[`+
		`{"name":"default","weight":100,"settings":{"model":"draft-a"}},{"name":"concise","weight":0,"settings":{"model":"draft-b","max_tokens":256}}]}`)
	put(t, srv, "experiment", "draft-concise", abDraft)
	return srv
}

// abPost posts an A/B write with a reason and returns the status and decoded body.
func abPost(t *testing.T, srv *servertest.Server, path, body string, header ...string) (int, map[string]any) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", path, body, append([]string{core.HeaderReason, "test"}, header...)...)
	return resp.StatusCode, decode(t, raw)
}

// wantPrefix checks an error answer's status, code and the start of its message.
func wantPrefix(t *testing.T, status int, v map[string]any, wantStatus int, code, prefix string) {
	t.Helper()
	msg, _ := at(v, "error", "message").(string)
	if status != wantStatus || at(v, "error", "code") != code || !strings.HasPrefix(msg, prefix) {
		t.Fatalf("got %d %v, want %d %s starting %q", status, v, wantStatus, code, prefix)
	}
}

func lastChange(t *testing.T, srv *servertest.Server) int64 {
	t.Helper()
	id, err := srv.Store.LastChangeID(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// experimentDetail reads GET /admin/v1/experiments/{name}.
func experimentDetail(t *testing.T, srv *servertest.Server, name string) core.ExperimentDetail {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments/"+name, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get experiment %s: %d %s", name, resp.StatusCode, body)
	}
	var d core.ExperimentDetail
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// abWrite is the ABWriteResult body.
type abWrite struct {
	Objects []core.Object `json:"objects"`
	Changes []core.Change `json:"changes"`
}

func abWriteOf(t *testing.T, v map[string]any) abWrite {
	t.Helper()
	raw, _ := json.Marshal(v)
	var w abWrite
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestStartExperiment(t *testing.T) {
	srv := startSlice(t)
	status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":90,"concise":10}}`,
		core.HeaderReason, "canary")
	if status != http.StatusOK {
		t.Fatalf("start: %d %v", status, v)
	}
	w := abWriteOf(t, v)
	if len(w.Changes) != 2 || len(w.Objects) != 2 || w.Changes[0].Kind != core.KindOperation || w.Changes[1].Kind != core.KindExperiment ||
		w.Changes[0].Reason != "canary" || w.Changes[1].Reason != "canary" || w.Changes[0].ID == 0 {
		t.Fatalf("start wrote %+v, want the operation's change then the experiment's, both with reason canary", w.Changes)
	}

	d := experimentDetail(t, srv, "draft-concise")
	if d.Spec.State != core.ExperimentRunning || d.Spec.StartedAt == nil || d.Spec.Unit != "" || len(d.Phases) != 1 ||
		d.Phases[0].Weights["default"] != 90 || d.Phases[0].Weights["concise"] != 10 || d.Events == nil {
		t.Fatalf("after the start: %+v", d)
	}

	status, v = abPost(t, srv, "/admin/v1/experiments/draft-concise/start", "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "running: experiment draft-concise is already running")

	// A unit draws its arm salted by the experiment; its row names the experiment.
	vs := []core.Variant{{Name: "default", Weight: 90}, {Name: "concise", Weight: 10}}
	units := map[string]string{} // the first unit drawn into each arm
	for i := 1; len(units) < 2; i++ {
		u := fmt.Sprintf("u%04d", i)
		if arm := registry.PickVariant("draft-concise", vs, u).Name; units[arm] == "" {
			units[arm] = u
		}
	}
	for arm, u := range units {
		resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.draft", core.HeaderUnit, u)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVariant) != arm {
			t.Fatalf("unit %s: %d %s, variant %q, want %s", u, resp.StatusCode, body, resp.Header.Get(core.HeaderVariant), arm)
		}
		if row := oneRow(t, srv, resp); row.Experiment != "draft-concise" || row.VariantForced || row.Variant != arm {
			t.Fatalf("unit %s row = %+v, want experiment draft-concise, variant %s, not forced", u, row, arm)
		}
	}

	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.draft", core.HeaderUnit, units["default"], core.HeaderVariant, "concise")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("named variant: %d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.Experiment != "" || !row.VariantForced || row.Variant != "concise" {
		t.Fatalf("named variant row = %+v, want no experiment, forced concise", row)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/resolve?operation=support.draft&unit=u0001", "")
	want := registry.PickVariant("draft-concise", vs, "u0001").Name
	if r := decode(t, body); resp.StatusCode != http.StatusOK || r["variant"] != want || r["experiment"] != "draft-concise" {
		t.Fatalf("resolve u0001: %d %s, want variant %s and experiment draft-concise", resp.StatusCode, body, want)
	}
	// The fallback config an SDK caches runs the control and enters no test.
	resp, body = srv.Do(t, "GET", "/admin/v1/resolve?operation=support.draft&unit=u0001&fallback=true", "")
	if r := decode(t, body); resp.StatusCode != http.StatusOK || r["variant"] != "default" || r["experiment"] != nil {
		t.Fatalf("resolve fallback: %d %s, want variant default and no experiment", resp.StatusCode, body)
	}
}

func TestStartRefusals(t *testing.T) {
	srv := startSlice(t)
	keys := rolesKeys(t, srv)
	start := "/admin/v1/experiments/draft-concise/start"
	before := lastChange(t, srv)

	status, v := abPost(t, srv, start, `{"weights":{"nope":10}}`)
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "operation support.draft has no variant nope")
	status, v = abPost(t, srv, start, `{"weights":{"concise":-1}}`)
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "the weight of concise must be 0 or more")
	status, v = abPost(t, srv, start, `{"weights":{"default":0,"concise":100}}`)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "control: variant default of operation support.draft has weight 0")
	status, v = abPost(t, srv, start, `{}`, "Authorization", "Bearer "+keys[core.RoleRead])
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")

	status, v = abPost(t, srv, start+"?dry_run=true", `{"weights":{"default":90,"concise":10}}`)
	if w := abWriteOf(t, v); status != http.StatusOK || len(w.Changes) != 2 || w.Changes[0].ID != 0 || w.Changes[1].ID != 0 {
		t.Fatalf("dry run: %d %v, want two changes with id 0", status, v)
	}
	if after := lastChange(t, srv); after != before {
		t.Fatalf("the refusals and the dry run wrote changes %d to %d", before, after)
	}
	if d := experimentDetail(t, srv, "draft-concise"); d.Spec.State != "" || len(d.Phases) != 0 {
		t.Fatalf("after the dry run: %+v, want the draft unchanged", d)
	}

	put(t, srv, "experiment", "old-test", `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"state":"concluded",`+
		`"started_at":"2026-11-02T09:00:00Z","ended_at":"2026-11-09T09:00:00Z","end_reason":"concluded","shipped":"default"}`)
	status, v = abPost(t, srv, "/admin/v1/experiments/old-test/start", "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "concluded: experiment old-test is concluded; create a new one to test again")

	// A second experiment on a running operation.
	if status, v = abPost(t, srv, start, `{"weights":{"default":90,"concise":10}}`, "Authorization", "Bearer "+keys[core.RoleChange]); status != http.StatusOK {
		t.Fatalf("start with a change key: %d %v", status, v)
	}
	put(t, srv, "experiment", "other-test", abDraft)
	status, v = abPost(t, srv, "/admin/v1/experiments/other-test/start", "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "running: experiment draft-concise already runs on operation support.draft")

	// max_running 1, with one running on another operation.
	put(t, srv, "operation", "support.other", `{"group":"support","type":"chat","settings":{"model":"draft-a"}}`)
	put(t, srv, "experiment", "third-test", `{"operation":"support.other","primary":{"metric":"cost_per_call"}}`)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project", `{"patch":{"ab":{"max_running":1}}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set max_running: %d %s", resp.StatusCode, body)
	}
	status, v = abPost(t, srv, "/admin/v1/experiments/third-test/start", "")
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "max_running: project demo already runs 1 experiments, the most its settings allow")

	status, v = abPost(t, srv, "/admin/v1/experiments/nope/start", "")
	wantPrefix(t, status, v, http.StatusNotFound, "not_found", "")
}

func TestRampStartsPhase(t *testing.T) {
	srv := startSlice(t)
	if status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":90,"concise":10}}`); status != http.StatusOK {
		t.Fatalf("start: %d %v", status, v)
	}
	status, v := abPost(t, srv, "/admin/v1/experiments/draft-concise/ramp", `{"weights":{"default":50,"concise":50}}`)
	w := abWriteOf(t, v)
	if status != http.StatusOK || len(w.Changes) != 1 || w.Changes[0].Kind != core.KindOperation || w.Changes[0].Name != "support.draft" {
		t.Fatalf("ramp: %d %v, want one change of operation support.draft", status, v)
	}
	d := experimentDetail(t, srv, "draft-concise")
	if len(d.Phases) != 2 || !d.Phases[1].Start.Equal(w.Changes[0].CreatedAt) || d.Phases[1].ChangeID != w.Changes[0].ID ||
		d.Phases[1].Weights["concise"] != 50 || d.Phases[0].End == nil || !d.Phases[0].End.Equal(w.Changes[0].CreatedAt) {
		t.Fatalf("after the ramp: phases %+v, want phase 2 at change %d", d.Phases, w.Changes[0].ID)
	}

	// The same weights again change nothing.
	status, v = abPost(t, srv, "/admin/v1/experiments/draft-concise/ramp", `{"weights":{"concise":50}}`)
	if w := abWriteOf(t, v); status != http.StatusOK || len(w.Changes) != 0 || w.Objects == nil {
		t.Fatalf("ramp to the same weights: %d %v, want no change", status, v)
	}

	for _, body := range []string{"", `{}`, `{"weights":{}}`} {
		status, v = abPost(t, srv, "/admin/v1/experiments/draft-concise/ramp", body)
		wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "weights is required")
	}
	status, v = abPost(t, srv, "/admin/v1/experiments/draft-concise/ramp", `{"weights":{"nope":1}}`)
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "operation support.draft has no variant nope")

	put(t, srv, "experiment", "other-test", abDraft)
	status, v = abPost(t, srv, "/admin/v1/experiments/other-test/ramp", `{"weights":{"default":50}}`)
	wantPrefix(t, status, v, http.StatusConflict, "conflict", "not_running: experiment other-test is draft")
}

func TestGetExperimentMissing(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments/nope", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")

	// A draft answers empty lists, not null.
	srv = startSlice(t)
	resp, body = srv.Do(t, "GET", "/admin/v1/experiments/draft-concise", "")
	if s := string(body); resp.StatusCode != http.StatusOK || !strings.Contains(s, `"phases":[]`) || !strings.Contains(s, `"events":[]`) {
		t.Fatalf("draft: %d %s, want empty phases and events", resp.StatusCode, body)
	}
}

// TestDemoFileApplies: examples/ab/demo.yaml applies to a project that has group support.
func TestDemoFileApplies(t *testing.T) {
	data, err := os.ReadFile("../../examples/ab/demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The change webhook goes to a port where nothing listens, so the test posts to no fake another run started.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := l.Addr().String()
	_ = l.Close()
	if !strings.Contains(string(data), "127.0.0.1:9903") {
		t.Fatal("demo.yaml does not send the change webhook to 127.0.0.1:9903")
	}
	path := filepath.Join(t.TempDir(), "demo.yaml")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "127.0.0.1:9903", dead)), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := servertest.Start(t)
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "apply", path)

	resp, body := srv.Do(t, "GET", "/admin/v1/objects/operation/support.draft", "")
	var op struct {
		Spec core.OperationSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &op); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("operation support.draft: %d %s", resp.StatusCode, body)
	}
	weights := map[string]int{}
	for _, v := range op.Spec.Variants {
		weights[v.Name] = v.Weight
	}
	if len(weights) != 2 || weights["default"] != 100 || weights["concise"] != 0 {
		t.Fatalf("support.draft variants %+v, want default 100 and concise 0", op.Spec.Variants)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/objects/settings/project", "")
	var settings struct {
		Spec core.SettingsSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &settings); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	if ab := settings.Spec.AB; ab == nil || ab.ReportEverySeconds != 10 || len(ab.Notify) != 1 || ab.Notify[0] != "ops" {
		t.Fatalf("settings ab = %+v, want report_every_seconds 10 and notify [ops]", settings.Spec.AB)
	}
}
