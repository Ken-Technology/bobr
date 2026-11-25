// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// pushAnswer is the answer of POST /admin/v1/prompts/push.
type pushAnswer struct {
	Results []struct {
		Name        string   `json:"name"`
		Status      string   `json:"status"`
		Version     int64    `json:"version"`
		BaseVersion int64    `json:"base_version"`
		Labels      []string `json:"labels"`
		Diff        string   `json:"diff"`
	} `json:"results"`
	Changes []core.Change `json:"changes"`
}

// summary is "name status vN [labels]" per result, joined by ", ".
func (a pushAnswer) summary() string {
	var parts []string
	for _, r := range a.Results {
		s := fmt.Sprintf("%s %s v%d", r.Name, r.Status, r.Version)
		if len(r.Labels) > 0 {
			s += " " + strings.Join(r.Labels, ",")
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

// pushPost posts body to the push route with a reason; query is "" or "?dry_run=true".
func pushPost(t *testing.T, srv *servertest.Server, query, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/admin/v1/prompts/push"+query, body, append([]string{core.HeaderReason, "push test"}, header...)...)
}

// pushOK posts body and wants 200 and the summary want.
func pushOK(t *testing.T, srv *servertest.Server, query, body, want string, header ...string) pushAnswer {
	t.Helper()
	resp, got := pushPost(t, srv, query, body, header...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("push: %d %s", resp.StatusCode, got)
	}
	var a pushAnswer
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if s := a.summary(); s != want {
		t.Fatalf("push results:\n got %s\nwant %s\n%s", s, want, got)
	}
	return a
}

// pushChangeCount is how many change rows project demo has.
func pushChangeCount(t *testing.T, srv *servertest.Server) int {
	t.Helper()
	return len(guardChanges(t, srv))
}

// pushLabels is the labels of prompt name, {} when it has none.
func pushLabels(t *testing.T, srv *servertest.Server, name string) string {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/prompt_labels/"+strings.ReplaceAll(name, "/", "%2F"), "")
	if resp.StatusCode == http.StatusNotFound {
		return "{}"
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("labels of %s: %d %s", name, resp.StatusCode, body)
	}
	var obj core.Object
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatal(err)
	}
	var spec core.PromptLabelsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(spec.Labels)
	return string(out)
}

// pushExists reports whether prompt name is live.
func pushExists(t *testing.T, srv *servertest.Server, name string) bool {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/prompt/"+strings.ReplaceAll(name, "/", "%2F"), "")
	switch resp.StatusCode {
	case http.StatusOK:
		return true
	case http.StatusNotFound:
		return false
	}
	t.Fatalf("get %s: %d %s", name, resp.StatusCode, body)
	return false
}

const pushTwo = `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A {{x}}"},"labels":["production"]},` +
	`{"name":"app/b","spec":{"type":"text","text":"B"}}]}`

func TestPushCreatesAndLabels(t *testing.T) {
	srv := servertest.Start(t)
	before := pushChangeCount(t, srv)
	a := pushOK(t, srv, "", pushTwo, "app/a created v1 production, app/b created v1")
	if pushLabels(t, srv, "app/a") != `{"production":1}` || pushLabels(t, srv, "app/b") != "{}" || !pushExists(t, srv, "app/b") {
		t.Fatalf("labels: %s %s", pushLabels(t, srv, "app/a"), pushLabels(t, srv, "app/b"))
	}
	if len(a.Changes) != 3 || pushChangeCount(t, srv) != before+3 {
		t.Fatalf("%d changes in the answer, %d new rows; want 3", len(a.Changes), pushChangeCount(t, srv)-before)
	}
	got, _ := changesPage(t, srv, "limit=3")
	for _, c := range got {
		if c.Reason != "push test" || c.ID == 0 {
			t.Fatalf("change %+v: want the reason push test", c)
		}
	}
	var kinds []string
	for _, c := range got {
		kinds = append(kinds, string(c.Kind)+" "+c.Name)
	}
	if strings.Join(kinds, ", ") != "prompt app/b, prompt_labels app/a, prompt app/a" {
		t.Fatalf("the newest changes: %v", kinds)
	}
}

func TestPushUnchangedAndUpdated(t *testing.T) {
	srv := servertest.Start(t)
	pushOK(t, srv, "", pushTwo, "app/a created v1 production, app/b created v1")
	before := pushChangeCount(t, srv)
	a := pushOK(t, srv, "", pushTwo, "app/a unchanged v1, app/b unchanged v1")
	if len(a.Changes) != 0 || pushChangeCount(t, srv) != before {
		t.Fatalf("an unchanged push wrote: %+v", a.Changes)
	}

	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A2 {{x}}"},"base_version":1}]}`, "app/a updated v2")
	if pushLabels(t, srv, "app/a") != `{"production":1}` {
		t.Fatalf("a push with no labels moved one: %s", pushLabels(t, srv, "app/a"))
	}
	// The same content with a label: the prompt is unchanged at v2 and the label moves there.
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A2 {{x}}"},"base_version":2,"labels":["production"]}]}`,
		"app/a unchanged v2 production")
	if pushLabels(t, srv, "app/a") != `{"production":2}` {
		t.Fatalf("labels: %s", pushLabels(t, srv, "app/a"))
	}
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A3 {{x}}"},"labels":["production","staging"]}]}`,
		"app/a updated v3 production,staging")
	if pushLabels(t, srv, "app/a") != `{"production":3,"staging":3}` {
		t.Fatalf("labels: %s", pushLabels(t, srv, "app/a"))
	}
}

// pushAtV2 makes app/a v1 and v2 and returns the server.
func pushAtV2(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"one\ntwo\n"}}]}`, "app/a created v1")
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"one\nTWO\n"}}]}`, "app/a updated v2")
	return srv
}

const pushStale = `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"one\nthree\n"},"base_version":1},` +
	`{"name":"app/c","spec":{"type":"text","text":"C"}}]}`

func TestPushConflict(t *testing.T) {
	srv := pushAtV2(t)
	before := pushChangeCount(t, srv)
	resp, body := pushPost(t, srv, "", pushStale)
	wantError(t, resp, body, http.StatusConflict, "conflict",
		"prompt app/a: the file was pulled at v1 and bobr has v2; pull, merge and push again, or push with --force (admin)")
	if pushExists(t, srv, "app/c") || pushChangeCount(t, srv) != before {
		t.Fatal("a conflicting push wrote")
	}
	// A dry run sees the same conflict.
	resp, body = pushPost(t, srv, "?dry_run=true", pushStale)
	wantError(t, resp, body, http.StatusConflict, "conflict", "")
	// The same content as bobr's newest is no conflict, whatever the base.
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"one\nTWO\n"},"base_version":1}]}`, "app/a unchanged v2")

	pushOK(t, srv, "", strings.Replace(pushStale, `"base_version":1`, `"base_version":2`, 1), "app/a updated v3, app/c created v1")
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"four"}}]}`, "app/a updated v4")
}

func TestPushForce(t *testing.T) {
	srv := pushAtV2(t)
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	forced := strings.Replace(pushStale, `{"prompts"`, `{"force":true,"prompts"`, 1)
	resp, body := pushPost(t, srv, "", forced, "Authorization", "Bearer "+changeKey)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "force needs an admin key")
	// Even with no conflict to force.
	resp, body = pushPost(t, srv, "", `{"force":true,"prompts":[{"name":"app/z","spec":{"type":"text","text":"Z"}}]}`,
		"Authorization", "Bearer "+changeKey)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if pushExists(t, srv, "app/z") {
		t.Fatal("a refused force wrote")
	}
	pushOK(t, srv, "", forced, "app/a updated v3, app/c created v1")
}

// TestPushIncludeByLabel: one push of a prompt and of another that includes it by the label the same push sets
// is written whole, as a dry run and for real. The plan holds the prompts without the push's label moves, so it
// must not run the guard's include rule on that state. While the store refuses every include (includes are not
// built), the test skips.
func TestPushIncludeByLabel(t *testing.T) {
	srv := servertest.Start(t)
	body := `{"prompts":[{"name":"copy/reply","spec":{"type":"text","text":"Hello. {{> copy/tone}}"},"labels":["production"]},` +
		`{"name":"copy/tone","spec":{"type":"text","text":"Be kind."},"labels":["production"]}]}`
	if resp, got := pushPost(t, srv, "?dry_run=true", body); resp.StatusCode == http.StatusBadRequest &&
		strings.Contains(string(got), "includes are not built yet") {
		t.Skip("includes are not built yet, so no push may hold one")
	}
	const want = "copy/reply created v1 production, copy/tone created v1 production"
	pushOK(t, srv, "?dry_run=true", body, want)
	pushOK(t, srv, "", body, want)
	if got := pushLabels(t, srv, "copy/tone"); got != `{"production":1}` {
		t.Fatalf("copy/tone labels %s, want production on v1", got)
	}
}

// TestPushProtectedLabel: a push by a change key that moves a protected label runs the guard's promotion checks
// through this route. v2 needs a variable v1 does not declare, so moving production to it is refused, and nothing
// is written. While no promotion check is built (prompts.DefaultChecks is empty), the test skips.
func TestPushProtectedLabel(t *testing.T) {
	if len(prompts.DefaultChecks()) == 0 {
		t.Skip("no promotion check is built yet")
	}
	srv := servertest.Start(t)
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A {{x}}"},"labels":["production"]}]}`,
		"app/a created v1 production")
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	before := pushChangeCount(t, srv)
	for _, query := range []string{"?dry_run=true", ""} {
		resp, body := pushPost(t, srv, query, `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A {{x}} {{y}}"},`+
			`"base_version":1,"labels":["production"]}]}`, "Authorization", "Bearer "+changeKey)
		wantError(t, resp, body, http.StatusConflict, "check_failed", "")
	}
	if pushChangeCount(t, srv) != before || pushLabels(t, srv, "app/a") != `{"production":1}` {
		t.Fatal("a refused push wrote")
	}
}

func TestPushDryRun(t *testing.T) {
	srv := servertest.Start(t)
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"Hello {{x}}\nBye\n"}},`+
		`{"name":"app/b","spec":{"type":"text","text":"B"}},{"name":"app/c","spec":{"type":"text","text":"C"}}]}`,
		"app/a created v1, app/b created v1, app/c created v1")
	before := pushChangeCount(t, srv)
	a := pushOK(t, srv, "?dry_run=true", `{"prune_prefix":"app/","prompts":[`+
		`{"name":"app/a","spec":{"type":"text","text":"Hello {{x}}\nSee you\n"},"base_version":1,"labels":["staging"]},`+
		`{"name":"app/b","spec":{"type":"text","text":"B"}},{"name":"app/n","spec":{"type":"text","text":"New"}}]}`,
		"app/a updated v2 staging, app/b unchanged v1, app/n created v1, app/c deleted v0")
	if pushChangeCount(t, srv) != before || pushExists(t, srv, "app/n") || !pushExists(t, srv, "app/c") || pushLabels(t, srv, "app/a") != "{}" {
		t.Fatal("a dry run wrote")
	}
	for _, c := range a.Changes {
		if c.ID != 0 {
			t.Fatalf("a dry run change has id %d", c.ID)
		}
	}
	if len(a.Changes) != 4 { // app/a, its labels, app/n, app/c
		t.Fatalf("%d changes, want 4: %+v", len(a.Changes), a.Changes)
	}
	diff := a.Results[0].Diff
	for _, want := range []string{"--- app/a v1\n", "+++ app/a (pushed)\n", "-Bye\n", "+See you\n", " ---\n"} {
		if !strings.Contains(diff, want) {
			t.Errorf("the diff of app/a has no %q:\n%s", want, diff)
		}
	}
	if a.Results[1].Diff != "" {
		t.Errorf("an unchanged prompt has a diff:\n%s", a.Results[1].Diff)
	}
	if d := a.Results[2].Diff; !strings.Contains(d, "--- app/n (none)\n") || !strings.Contains(d, "+New") {
		t.Errorf("the diff of a new prompt:\n%s", d)
	}
	if d := a.Results[3].Diff; !strings.Contains(d, "-C") {
		t.Errorf("the diff of a delete:\n%s", d)
	}
}

func TestPushPrune(t *testing.T) {
	srv := servertest.Start(t)
	pushOK(t, srv, "", `{"prompts":[{"name":"app/a","spec":{"type":"text","text":"A"}},`+
		`{"name":"app/b","spec":{"type":"text","text":"B"},"labels":["staging"]},{"name":"other/z","spec":{"type":"text","text":"Z"}}]}`,
		"app/a created v1, app/b created v1 staging, other/z created v1")
	a := pushOK(t, srv, "", `{"prune_prefix":"app/","prompts":[{"name":"app/a","spec":{"type":"text","text":"A"}}]}`,
		"app/a unchanged v1, app/b deleted v0")
	if pushExists(t, srv, "app/b") || pushLabels(t, srv, "app/b") != "{}" || !pushExists(t, srv, "other/z") || len(a.Changes) != 2 {
		t.Fatalf("after the prune: %+v", a)
	}

	resp, body := pushPost(t, srv, "", `{"prune_prefix":"app","prompts":[{"name":"app/a","spec":{"type":"text","text":"A"}}]}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")

	// A prompt in use is not pruned, and nothing else is written.
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	pushOK(t, srv, "", `{"prompts":[{"name":"app/b","spec":{"type":"text","text":"B"},"labels":["production"]}]}`, "app/b created v3 production")
	srv.MustCLI(t, "prompt", "bind", "support.reply", "app/b@production", "--reason", "use it")
	before := pushChangeCount(t, srv)
	resp, body = pushPost(t, srv, "", `{"prune_prefix":"app/","prompts":[{"name":"app/a","spec":{"type":"text","text":"A changed"}}]}`)
	if resp.StatusCode != http.StatusConflict && resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("pruning a prompt in use: %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "app/b") {
		t.Fatalf("the refusal does not name app/b: %s", body)
	}
	if !pushExists(t, srv, "app/b") || pushChangeCount(t, srv) != before {
		t.Fatal("a refused prune wrote")
	}
}

func TestPushErrors(t *testing.T) {
	srv := servertest.Start(t)
	readKey, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "POST", "/admin/v1/prompts/push", pushTwo)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", core.HeaderReason+" is required")

	for _, c := range []struct{ body, message string }{
		{`{"prompts":[{"name":"App/A","spec":{"type":"text","text":"x"}}]}`, `prompt name "App/A" must be`},
		{`{"prompts":[{"name":"a","spec":{"type":"text","text":"x"}},{"name":"a","spec":{"type":"text","text":"y"}}]}`, "prompt a is pushed twice"},
		{`{"prompts":[{"name":"a","spec":{"type":"chat"}}]}`, "prompt a: "},
		{`{"prompts":[{"name":"a"}]}`, "prompt a: spec is required"},
		{`{"prompts":[{"name":"a","spec":{"type":"text","text":"x"},"labels":["latest"]}]}`, `prompt a: "latest" is not a label`},
		{`{"prompts":[]}`, "nothing to push"},
		{`{}`, "nothing to push"},
		{`{"prompts":[{"name":"a","spec":{"type":"text","text":"x"}}],"extra":1}`, "the body is not the JSON"},
	} {
		resp, body := pushPost(t, srv, "", c.body)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
		if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, c.message) {
			t.Errorf("%s: message %q, want it to start with %q", c.body, msg, c.message)
		}
	}
	resp, body = pushPost(t, srv, "", pushTwo, "Authorization", "Bearer "+readKey)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if pushExists(t, srv, "app/a") {
		t.Fatal("a refused push wrote")
	}
}

// TestPushActorRole checks that every put of a push, the plan's dry run included, reaches the store with the
// caller's role, so the guard sees who writes.
func TestPushActorRole(t *testing.T) {
	rec := &promptPutRecorder{}
	srv := servertest.Start(t, func(p *api.Parts) { rec.Store, p.Store = p.Store, rec })
	changeKey, _ := rolesNewKey(t, srv, "agent", core.RoleChange)
	pushOK(t, srv, "", `{"prompts":[{"name":"app/b","spec":{"type":"text","text":"B"}}]}`, "app/b created v1")
	rec.take()
	pushOK(t, srv, "", strings.Replace(pushTwo, `"B"`, `"B2"`, 1), "app/a created v1 production, app/b updated v2",
		"Authorization", "Bearer "+changeKey)
	puts := rec.take()
	if len(puts) != 5 { // the plan's two prompt puts, then the batch: two prompts and one labels object
		t.Fatalf("%d puts reached the store, want 5", len(puts))
	}
	for _, p := range puts {
		if p.ActorRole != core.RoleChange || p.Reason != "push test" || p.Actor != "agent" || p.ExpectedVersion == nil {
			t.Errorf("%s %s reached the store with role %q, reason %q, actor %q, expected version %v", p.Kind, p.Name, p.ActorRole,
				p.Reason, p.Actor, p.ExpectedVersion)
		}
	}
}
