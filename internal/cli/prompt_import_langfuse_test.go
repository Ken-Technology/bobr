// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakelangfuse"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// importStart boots bobr and a fake Langfuse, with the fake's secret key in the CLI's environment.
func importStart(t *testing.T, opts ...fakelangfuse.Option) (*servertest.Server, *fakelangfuse.Server) {
	t.Helper()
	s := servertest.Start(t)
	lf := fakelangfuse.Start(t, opts...)
	s.Env["LANGFUSE_SECRET_KEY"] = lf.SecretKey
	return s, lf
}

// importNoIncludes is the default fixture with the dependency tag taken out of the chat prompt, so the
// import needs no include.
func importNoIncludes(t *testing.T) fakelangfuse.Fixture {
	t.Helper()
	f := fakelangfuse.DefaultFixture()
	for i, p := range f.Prompts {
		if p.Name != "onboarding/chat" {
			continue
		}
		var msgs []langfuse.ChatMessage
		if err := json.Unmarshal(p.Versions[0].Prompt, &msgs); err != nil {
			t.Fatal(err)
		}
		msgs[0].Content = "You help new users of {{product}}."
		raw, _ := json.Marshal(msgs)
		f.Prompts[i].Versions[0].Prompt = raw
	}
	return f
}

func importArgs(lf *fakelangfuse.Server, more ...string) []string {
	return append([]string{"prompt", "import", "langfuse", "--url", lf.URL, "--public-key", "pk-test"}, more...)
}

// importChanges is every change row of kind (all kinds when "") and name (all names when ""), newest first.
func importChanges(t *testing.T, s *servertest.Server, kind core.Kind, name string) []core.Change {
	t.Helper()
	q := url.Values{"limit": {"500"}}
	if kind != "" {
		q.Set("kind", string(kind))
	}
	if name != "" {
		q.Set("name", name)
	}
	resp, body := s.Do(t, "GET", "/admin/v1/changes?"+q.Encode(), "")
	var page struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &page); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("changes: %d %s", resp.StatusCode, body)
	}
	return page.Changes
}

// importObject reads one object; found is false on 404.
func importObject(t *testing.T, s *servertest.Server, kind core.Kind, name string) (obj core.Object, found bool) {
	t.Helper()
	resp, body := s.Do(t, "GET", "/admin/v1/objects/"+string(kind)+"/"+url.PathEscape(name), "")
	if resp.StatusCode == http.StatusNotFound {
		return core.Object{}, false
	}
	if err := json.Unmarshal(body, &obj); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("get %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
	return obj, true
}

func importLabels(t *testing.T, s *servertest.Server, name string) map[string]int64 {
	t.Helper()
	obj, found := importObject(t, s, core.KindPromptLabels, name)
	if !found {
		return nil
	}
	var spec core.PromptLabelsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	return spec.Labels
}

var importNames = []string{"onboarding/chat", "onboarding/footer", "onboarding/welcome"}

// TestImportLangfuse is acceptance step 15 on the default fixture. Until includes are built (prompts task 07),
// bobr refuses the chat prompt's include, and the test checks that the import stops there.
func TestImportLangfuse(t *testing.T) {
	s, lf := importStart(t)
	out, errOut, code := s.CLI(t, importArgs(lf, "--reason", "import")...)
	switch {
	case code == 0:
		t.Log("includes are built: the whole import ran")
	case code == 5 && strings.Contains(errOut, "includes are not built yet"):
		t.Log("includes are not built yet: the import stopped at onboarding/chat")
		if !strings.Contains(out, "stopped after") {
			t.Errorf("stdout %q, want stopped after", out)
		}
		if _, found := importObject(t, s, core.KindPrompt, "onboarding/footer"); !found {
			t.Error("onboarding/footer was not written")
		}
		if _, found := importObject(t, s, core.KindPrompt, "onboarding/chat"); found {
			t.Error("onboarding/chat was written")
		}
		return
	default:
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	for _, want := range []string{"3 prompts read, 5 versions imported, 4 labels moved", "renamed Onboarding/Welcome to onboarding/welcome"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q, want %q", out, want)
		}
	}
	if show := s.MustCLI(t, "prompt", "show", "onboarding/welcome", "--label", "production"); !strings.Contains(show, "Welcome to {{product}}, {{name}}. Reply any time.") {
		t.Errorf("prompt show --label production:\n%s", show)
	}
	chat, _ := importObject(t, s, core.KindPrompt, "onboarding/chat")
	var spec struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(chat.Spec, &spec); err != nil || len(spec.Messages) != 3 {
		t.Fatalf("chat spec %s", chat.Spec)
	}
	var system core.PromptMessage
	_ = json.Unmarshal(spec.Messages[0], &system)
	if system.Role != core.RoleSystem || !strings.HasSuffix(system.Content, "{{> onboarding/footer@v1}}") {
		t.Errorf("system message %s", spec.Messages[0])
	}
	var placeholder map[string]string
	if err := json.Unmarshal(spec.Messages[1], &placeholder); err != nil || !reflect.DeepEqual(placeholder, map[string]string{"placeholder": "history"}) {
		t.Errorf("placeholder message %s", spec.Messages[1])
	}
	welcome := importChanges(t, s, core.KindPrompt, "onboarding/welcome")
	if len(welcome) != 3 || welcome[0].Version != 3 || !strings.HasPrefix(welcome[0].Reason, "langfuse import Onboarding/Welcome v3: shorter") {
		t.Fatalf("welcome changes %+v", welcome)
	}
	var after struct {
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal(welcome[0].After, &after); err != nil || !reflect.DeepEqual(after.Config, map[string]any{"temperature": 0.2, "max_tokens": 300.0}) {
		t.Errorf("v3 config %s", welcome[0].After)
	}

	counts := map[string]int{}
	for _, n := range importNames {
		counts[n] = len(importChanges(t, s, "", n))
	}
	out = s.MustCLI(t, importArgs(lf, "--reason", "import")...)
	if !strings.Contains(out, "0 versions imported") || !strings.Contains(out, "0 labels moved") {
		t.Errorf("rerun: %q", out)
	}
	for _, n := range importNames {
		if got := len(importChanges(t, s, "", n)); got != counts[n] {
			t.Errorf("rerun: %s has %d changes, had %d", n, got, counts[n])
		}
	}
}

func TestImportLangfuseNoIncludes(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(importNoIncludes(t)))
	out := s.MustCLI(t, importArgs(lf, "--reason", "import", "--on-behalf-of", "ISSUE-1")...)
	if !strings.Contains(out, "3 prompts read, 5 versions imported, 4 labels moved") {
		t.Errorf("stdout %q", out)
	}
	if got := importLabels(t, s, "onboarding/welcome"); !reflect.DeepEqual(got, map[string]int64{"production": 2, "staging": 3}) {
		t.Errorf("welcome labels %v", got)
	}
	if ch := importChanges(t, s, core.KindPrompt, "onboarding/footer"); len(ch) != 1 || ch[0].OnBehalfOf != "ISSUE-1" ||
		ch[0].Reason != "langfuse import onboarding/footer v1 (import)" {
		t.Errorf("footer changes %+v", ch)
	}
	reqs := lf.Requests()
	if len(reqs) != 6 { // one list page, five versions
		t.Errorf("%d requests to Langfuse, want 6", len(reqs))
	}
	for _, r := range reqs {
		if r.BasicUser != "pk-test" {
			t.Errorf("request %+v without Basic auth user pk-test", r)
		}
		if r.RawPath != "/api/public/v2/prompts" && r.Query.Get("resolve") != "false" {
			t.Errorf("version request %+v without resolve=false", r)
		}
	}
	if out = s.MustCLI(t, importArgs(lf, "--reason", "import")...); !strings.Contains(out, "0 versions imported") {
		t.Errorf("rerun: %q", out)
	}

	// A prompt deleted in bobr after the import is imported again, numbered after the delete.
	for _, kind := range []core.Kind{core.KindPromptLabels, core.KindPrompt} {
		if resp, body := s.Do(t, "DELETE", "/admin/v1/objects/"+string(kind)+"/onboarding%2Ffooter", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("delete %s: %d %s", kind, resp.StatusCode, body)
		}
	}
	if out = s.MustCLI(t, importArgs(lf, "--reason", "import")...); !strings.Contains(out, "3 prompts read, 1 versions imported, 1 labels moved") {
		t.Errorf("rerun after a delete: %q", out)
	}
	if footer, found := importObject(t, s, core.KindPrompt, "onboarding/footer"); !found || footer.Version != 3 {
		t.Errorf("footer after the rerun: found %v, %+v", found, footer)
	}
	if got := importLabels(t, s, "onboarding/footer"); !reflect.DeepEqual(got, map[string]int64{"production": 3}) {
		t.Errorf("footer labels %v", got)
	}
}

// TestImportLangfuseRerunAfterNoChange: bobr already holds Langfuse v1's text, so the first run's write of v1
// is a no_change, which leaves no marker. The rerun writes nothing, and bobr keeps Langfuse's newest text.
func TestImportLangfuseRerunAfterNoChange(t *testing.T) {
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "seeded/one", Versions: []langfuse.Prompt{
		{Type: "text", Prompt: json.RawMessage(`"Text A."`)}, {Type: "text", Prompt: json.RawMessage(`"Text B."`)},
	}}}}
	s, lf := importStart(t, fakelangfuse.WithFixture(f))
	if resp, body := s.Do(t, "PUT", "/admin/v1/objects/prompt/seeded%2Fone", `{"spec":{"type":"text","text":"Text A."}}`, core.HeaderReason, "by hand"); resp.StatusCode != http.StatusOK {
		t.Fatalf("seed: %d %s", resp.StatusCode, body)
	}
	for i, want := range []string{"1 versions imported", "0 versions imported", "0 versions imported"} {
		if out := s.MustCLI(t, importArgs(lf)...); !strings.Contains(out, want) {
			t.Errorf("run %d: %q, want %q", i+1, out, want)
		}
	}
	if obj, _ := importObject(t, s, core.KindPrompt, "seeded/one"); obj.Version != 2 || !strings.Contains(string(obj.Spec), "Text B.") {
		t.Errorf("seeded/one %d %s, want v2 with Text B.", obj.Version, obj.Spec)
	}
}

func TestImportLangfuseErrors(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(importNoIncludes(t)))

	down := fakelangfuse.Start(t)
	down.Close()
	out, errOut, code := s.CLI(t, importArgs(down)...)
	if code != 1 || !strings.Contains(errOut, "Langfuse") || len(importChanges(t, s, core.KindPrompt, "")) != 0 {
		t.Errorf("Langfuse down: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	_, errOut, code = s.CLI(t, "prompt", "import", "langfuse", "--url", lf.URL, "--public-key", "pk-wrong")
	if code != 1 || !strings.Contains(errOut, "Langfuse") || !strings.Contains(errOut, "401") {
		t.Errorf("wrong public key: exit %d, stderr %s", code, errOut)
	}

	delete(s.Env, "LANGFUSE_SECRET_KEY")
	out, _, code = s.CLI(t, importArgs(lf, "--json")...)
	if code != 2 || !strings.Contains(out, `"code": "usage"`) || !strings.Contains(out, "LANGFUSE_SECRET_KEY is not set") {
		t.Errorf("no secret key: exit %d, stdout %s", code, out)
	}
	s.Env["LANGFUSE_SECRET_KEY"] = lf.SecretKey

	for _, line := range [][]string{
		importArgs(lf, "--rename", "nothing"),
		importArgs(lf, "--rename", "a="),
		{"prompt", "import", "langfuse", "--public-key", "pk-test"},
		{"prompt", "import", "langfuse", "--url", "127.0.0.1:3100", "--public-key", "pk-test"},
		{"prompt", "import", "langfuse", "--url", lf.URL},
		importArgs(lf, "extra"),
	} {
		if _, errOut, code = s.CLI(t, line...); code != 2 {
			t.Errorf("%v: exit %d, want 2\nstderr: %s", line, code, errOut)
		}
	}
	if _, errOut, _ = s.CLI(t, importArgs(lf, "--rename", "nothing")...); !strings.Contains(errOut, `--rename must be old=new, not "nothing"`) {
		t.Errorf("--rename nothing: stderr %s", errOut)
	}
	if n := len(importChanges(t, s, core.KindPrompt, "")); n != 0 {
		t.Errorf("%d prompt changes after the failures, want 0", n)
	}

	// A bad --on-behalf-of stops before Langfuse is read.
	n := len(lf.Requests())
	_, errOut, code = s.CLI(t, importArgs(lf, "--on-behalf-of", "line\nbreak")...)
	if code != 2 || !strings.Contains(errOut, "--on-behalf-of must be at most 1000 bytes of valid UTF-8, with no control characters") || len(lf.Requests()) != n {
		t.Errorf("--on-behalf-of with a line break: exit %d, %d requests to Langfuse\nstderr: %s", code, len(lf.Requests())-n, errOut)
	}

	f := importNoIncludes(t)
	f.Prompts = append(f.Prompts, fakelangfuse.FixturePrompt{Name: "bad?name", Versions: []langfuse.Prompt{{Type: "text", Prompt: json.RawMessage(`"Fixed text."`)}}})
	bad := fakelangfuse.Start(t, fakelangfuse.WithFixture(f))
	_, errOut, code = s.CLI(t, importArgs(bad)...)
	if code != 1 || !strings.Contains(errOut, `--rename "bad?name"=`) || len(importChanges(t, s, core.KindPrompt, "")) != 0 {
		t.Errorf("bad name: exit %d, stderr %s", code, errOut)
	}
	out = s.MustCLI(t, importArgs(bad, "--rename", "bad?name=imported/fixed")...)
	if _, found := importObject(t, s, core.KindPrompt, "imported/fixed"); !found || !strings.Contains(out, "renamed bad?name to imported/fixed") {
		t.Errorf("--rename: imported/fixed found %v, stdout %s", found, out)
	}
}

// TestImportLangfuseRefused: bobr refuses the first write, as it refuses a read key's: exit 5, and what was
// written so far is said.
func TestImportLangfuseRefused(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(importNoIncludes(t)))
	resp, body := s.Do(t, "POST", "/admin/v1/keys", `{"name":"reader","role":"read"}`, core.HeaderReason, "test")
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &key); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key: %d %s", resp.StatusCode, body)
	}
	s.Env["BOBR_KEY"] = key.Key

	out, errOut, code := s.CLI(t, importArgs(lf)...)
	if code != 5 || !strings.Contains(out, "stopped after 0 versions imported and 0 labels moved") || !strings.Contains(errOut, "error: ") {
		t.Errorf("text: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	out, _, code = s.CLI(t, importArgs(lf, "--json")...)
	var v struct {
		PromptsRead int `json:"prompts_read"`
		Error       struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 5 || v.PromptsRead != 3 || v.Error.Code == "" {
		t.Errorf("--json: exit %d, stdout %s", code, out)
	}
}

// TestImportLangfuseUnreadableAnswer: bobr answers a write 200 with something that is not JSON. The import
// stops there, says what it wrote before, and exits 1.
func TestImportLangfuseUnreadableAnswer(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(importNoIncludes(t)))
	bobr, err := url.Parse(s.Env["BOBR_URL"])
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(bobr)
	var puts atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && puts.Add(1) == 2 {
			_, _ = w.Write([]byte("<html>not JSON</html>"))
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer hs.Close()
	s.Env["BOBR_URL"] = hs.URL

	// footer v1 is written; the footer labels write gets the answer that is not JSON.
	out, errOut, code := s.CLI(t, importArgs(lf)...)
	if code != 1 || !strings.Contains(out, "stopped after 1 versions imported and 0 labels moved") || !strings.Contains(errOut, "cannot read the answer of bobr") {
		t.Errorf("text: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}

	// The rerun writes the footer labels, then gets the answer that is not JSON for chat v1.
	puts.Store(0)
	out, _, code = s.CLI(t, importArgs(lf, "--json")...)
	var v struct {
		VersionsImported int `json:"versions_imported"`
		LabelsMoved      int `json:"labels_moved"`
		Error            struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || code != 1 || v.VersionsImported != 0 || v.LabelsMoved != 1 || v.Error.Code != "local" {
		t.Errorf("--json: exit %d, stdout %s", code, out)
	}
}

func TestImportLangfuseSecretStaysHome(t *testing.T) {
	const secret = "sk-only-for-langfuse-31337"
	s, lf := importStart(t, fakelangfuse.WithKeys("pk-test", secret), fakelangfuse.WithFixture(importNoIncludes(t)))
	if s.Env["LANGFUSE_SECRET_KEY"] != secret {
		t.Fatal("the secret key is not in the environment")
	}
	runs := [][]string{
		importArgs(lf, "--reason", "import"),
		{"prompt", "import", "langfuse", "--url", lf.URL, "--public-key", "pk-wrong"},
		{"prompt", "import", "langfuse", "--url", lf.URL, "--public-key", "pk-wrong", "--json"},
		importArgs(lf, "--dry-run"),
		importArgs(lf, "--dry-run", "--json"),
	}
	for _, line := range runs {
		out, errOut, code := s.CLI(t, line...)
		if strings.Contains(out, secret) || strings.Contains(errOut, secret) {
			t.Errorf("%v (exit %d) printed the secret key\nstdout: %s\nstderr: %s", line, code, out, errOut)
		}
	}
	changes := importChanges(t, s, "", "")
	if len(changes) == 0 {
		t.Fatal("the import wrote nothing")
	}
	for _, c := range changes {
		if strings.Contains(c.Reason, secret) || strings.Contains(string(c.After), secret) || strings.Contains(c.OnBehalfOf, secret) {
			t.Errorf("change %d holds the secret key", c.ID)
		}
	}
}

func TestImportLangfuseDryRun(t *testing.T) {
	s, lf := importStart(t)
	out := s.MustCLI(t, importArgs(lf, "--dry-run")...)
	for _, want := range []string{
		"would import Onboarding/Welcome v1 as onboarding/welcome v1",
		"would import Onboarding/Welcome v3 as onboarding/welcome v3",
		"would move onboarding/welcome label staging to v3",
		"dry run: 3 prompts read, 5 versions imported, 4 labels moved",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q, want %q", out, want)
		}
	}
	if n := len(importChanges(t, s, core.KindPrompt, "")) + len(importChanges(t, s, core.KindPromptLabels, "")); n != 0 {
		t.Errorf("%d prompt changes after a dry run, want 0", n)
	}
}

func TestImportLangfuseJSON(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(importNoIncludes(t)))
	out := s.MustCLI(t, importArgs(lf, "--json")...)
	var v struct {
		PromptsRead      int                 `json:"prompts_read"`
		VersionsImported int                 `json:"versions_imported"`
		Renames          []map[string]string `json:"renames"`
		DryRun           bool                `json:"dry_run"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, out)
	}
	if v.PromptsRead != 3 || v.VersionsImported != 5 || v.DryRun ||
		!reflect.DeepEqual(v.Renames, []map[string]string{{"from": "Onboarding/Welcome", "to": "onboarding/welcome"}}) {
		t.Errorf("summary %s", out)
	}
}

func TestImportLangfuseKeepsOrigins(t *testing.T) {
	t1 := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "dated/one", Versions: []langfuse.Prompt{
		{Type: "text", Prompt: json.RawMessage(`"Text A."`), CreatedAt: &t1, CreatedBy: "alice"},
	}}}}
	s, lf := importStart(t, fakelangfuse.WithFixture(f))
	if out := s.MustCLI(t, importArgs(lf)...); !strings.Contains(out, "1 versions imported") || !strings.Contains(out, "1 origins stamped") {
		t.Fatalf("import printed %q", out)
	}
	cs := importChanges(t, s, core.KindPrompt, "dated/one")
	if len(cs) != 1 || cs[0].OriginAt == nil || !cs[0].OriginAt.Equal(t1) || cs[0].OriginBy != "langfuse:alice" {
		t.Fatalf("changes %+v", cs)
	}
	if out := s.MustCLI(t, importArgs(lf)...); !strings.Contains(out, "0 origins stamped") {
		t.Fatalf("rerun printed %q", out)
	}
}

// TestImportLangfuseOriginsNeedAdmin: a change key writes every version with no origin and warns once; an admin
// key run after it writes nothing and stamps each version; a third run stamps nothing.
func TestImportLangfuseOriginsNeedAdmin(t *testing.T) {
	t1 := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 4, 2, 11, 30, 0, 0, time.UTC)
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "dated/two", Versions: []langfuse.Prompt{
		{Type: "text", Prompt: json.RawMessage(`"Text A."`), CreatedAt: &t1, CreatedBy: "alice"},
		{Type: "text", Prompt: json.RawMessage(`"Text B."`), CreatedAt: &t2},
	}}}}
	s, lf := importStart(t, fakelangfuse.WithFixture(f))
	admin := s.Env["BOBR_KEY"]
	s.Env["BOBR_KEY"] = promptKey(t, s, "importer", core.RoleChange)
	out := s.MustCLI(t, importArgs(lf, "--on-behalf-of", "OPS-1")...)
	if !strings.Contains(out, "2 versions imported, 0 labels moved, 0 origins stamped") ||
		strings.Count(out, "warning: origins not kept") != 1 {
		t.Fatalf("change key import printed %q", out)
	}
	for _, c := range importChanges(t, s, core.KindPrompt, "dated/two") {
		if c.OriginAt != nil || c.OriginBy != "" {
			t.Fatalf("change %+v has an origin a change key set", c)
		}
	}

	s.Env["BOBR_KEY"] = admin
	if out := s.MustCLI(t, importArgs(lf)...); !strings.Contains(out, "0 versions imported, 0 labels moved, 2 origins stamped") ||
		strings.Contains(out, "origins not kept") {
		t.Fatalf("admin rerun printed %q", out)
	}
	cs := importChanges(t, s, core.KindPrompt, "dated/two") // newest first
	if len(cs) != 2 || cs[1].OriginAt == nil || !cs[1].OriginAt.Equal(t1) || cs[1].OriginBy != "langfuse:alice" ||
		cs[0].OriginAt == nil || !cs[0].OriginAt.Equal(t2) || cs[0].OriginBy != "langfuse" {
		t.Fatalf("changes after stamping %+v", cs)
	}
	if stamps := importChanges(t, s, core.KindOrigin, ""); len(stamps) != 2 {
		t.Fatalf("%d origin changes after stamping two versions, want 2: %+v", len(stamps), stamps)
	}
	if out := s.MustCLI(t, importArgs(lf)...); !strings.Contains(out, "0 versions imported, 0 labels moved, 0 origins stamped") {
		t.Fatalf("third run printed %q", out)
	}
	if stamps := importChanges(t, s, core.KindOrigin, ""); len(stamps) != 2 {
		t.Fatalf("%d origin changes after a run that stamped nothing, want 2", len(stamps))
	}
}

// behindClock is a clock that runs d behind the real one.
type behindClock struct{ d time.Duration }

func (c behindClock) Now() time.Time { return time.Now().Add(-c.d) }

// TestImportLangfuseOriginAheadOfBobr: bobr's clock runs 30 seconds behind, and Langfuse dated a version 10 seconds
// ago, so bobr refuses its origin as after now. The import writes that version with no origin and warns, and a
// rerun with an admin key skips its stamp the same way; both finish.
func TestImportLangfuseOriginAheadOfBobr(t *testing.T) {
	recent := time.Now().Add(-10 * time.Second).UTC()
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "dated/recent", Versions: []langfuse.Prompt{
		{Type: "text", Prompt: json.RawMessage(`"Text A."`), CreatedAt: &recent, CreatedBy: "alice"},
	}}}}
	s := servertest.Start(t, func(p *api.Parts) { p.Clock = behindClock{30 * time.Second} })
	lf := fakelangfuse.Start(t, fakelangfuse.WithFixture(f))
	s.Env["LANGFUSE_SECRET_KEY"] = lf.SecretKey
	skipped := "warning: origin of Langfuse prompt dated/recent v1 not kept"

	out, errOut, code := s.CLI(t, importArgs(lf)...)
	if code != 0 || !strings.Contains(out, "1 versions imported, 0 labels moved, 0 origins stamped") || strings.Count(out, skipped) != 1 {
		t.Fatalf("import: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if cs := importChanges(t, s, core.KindPrompt, "dated/recent"); len(cs) != 1 || cs[0].OriginAt != nil {
		t.Fatalf("changes %+v, want one with no origin", cs)
	}

	out, errOut, code = s.CLI(t, importArgs(lf)...)
	if code != 0 || !strings.Contains(out, "0 versions imported, 0 labels moved, 0 origins stamped") || strings.Count(out, skipped) != 1 {
		t.Fatalf("rerun: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if stamps := importChanges(t, s, core.KindOrigin, ""); len(stamps) != 0 {
		t.Fatalf("origin changes %+v, want none", stamps)
	}
}

// datedTwo is one prompt, dated/two, with two versions Langfuse dated.
func datedTwo() fakelangfuse.Fixture {
	t1 := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 4, 2, 11, 30, 0, 0, time.UTC)
	return fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "dated/two", Versions: []langfuse.Prompt{
		{Type: "text", Prompt: json.RawMessage(`"Text A."`), CreatedAt: &t1, CreatedBy: "alice"},
		{Type: "text", Prompt: json.RawMessage(`"Text B."`), CreatedAt: &t2},
	}}}}
}

// importUnstamped boots bobr and a fake Langfuse with datedTwo, imports it with a change key, so neither version
// has an origin, and leaves the admin key in the CLI's environment.
func importUnstamped(t *testing.T) (*servertest.Server, *fakelangfuse.Server) {
	t.Helper()
	s, lf := importStart(t, fakelangfuse.WithFixture(datedTwo()))
	admin := s.Env["BOBR_KEY"]
	s.Env["BOBR_KEY"] = promptKey(t, s, "importer", core.RoleChange)
	if out := s.MustCLI(t, importArgs(lf, "--on-behalf-of", "alice")...); !strings.Contains(out, "2 versions imported, 0 labels moved, 0 origins stamped") {
		t.Fatalf("change key import printed %q", out)
	}
	s.Env["BOBR_KEY"] = admin
	return s, lf
}

// originProxy puts a proxy in front of bobr for the CLI: patch answers each PATCH of a change's origin, given the
// proxy to bobr, and every other request goes to bobr. It answers how many such PATCHes the CLI sent.
func originProxy(t *testing.T, s *servertest.Server, patch func(w http.ResponseWriter, r *http.Request, bobr http.Handler)) *atomic.Int32 {
	t.Helper()
	target, err := url.Parse(s.Env["BOBR_URL"])
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var patches atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" && strings.HasSuffix(r.URL.Path, "/origin") {
			patches.Add(1)
			patch(w, r, proxy)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	s.Env["BOBR_URL"] = hs.URL
	return &patches
}

// TestImportLangfuseStampRace: another import stamps each change just before this one, which gets 409. This one
// counts no stamp of its own, warns nothing and finishes.
func TestImportLangfuseStampRace(t *testing.T) {
	s, lf := importUnstamped(t)
	originProxy(t, s, func(w http.ResponseWriter, r *http.Request, bobr http.Handler) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		other := r.Clone(r.Context())
		other.Body = io.NopCloser(bytes.NewReader(body))
		rec := httptest.NewRecorder()
		bobr.ServeHTTP(rec, other)
		if rec.Code != http.StatusOK {
			t.Errorf("the other import's stamp: %d %s", rec.Code, rec.Body)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		bobr.ServeHTTP(w, r)
	})
	out, errOut, code := s.CLI(t, importArgs(lf)...)
	if code != 0 || !strings.Contains(out, "0 versions imported, 0 labels moved, 0 origins stamped") || strings.Contains(out, "warning") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if stamps := importChanges(t, s, core.KindOrigin, ""); len(stamps) != 2 {
		t.Fatalf("%d origin changes, want the other import's 2: %+v", len(stamps), stamps)
	}
}

// TestImportLangfuseServerWithoutStamps: a bobr older than origins has no PATCH route for them and answers 404 or
// 405. The import warns once, sends no more stamps and finishes.
func TestImportLangfuseServerWithoutStamps(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			s, lf := importUnstamped(t)
			patches := originProxy(t, s, func(w http.ResponseWriter, _ *http.Request, _ http.Handler) {
				http.Error(w, http.StatusText(status), status)
			})
			out, errOut, code := s.CLI(t, importArgs(lf)...)
			if code != 0 || !strings.Contains(out, "0 versions imported, 0 labels moved, 0 origins stamped") ||
				strings.Count(out, "warning: origins not kept") != 1 {
				t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
			}
			if n := patches.Load(); n != 1 {
				t.Errorf("%d stamps sent, want 1: the first answer says bobr takes none", n)
			}
		})
	}
}

// TestImportLangfuseServerDropsOrigins: a bobr older than origins ignores the origin headers of a write and answers
// 200 with a change that has no origin. The first run counts no stamp and warns once; once bobr takes origins, a
// rerun stamps both versions.
func TestImportLangfuseServerDropsOrigins(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(datedTwo()))
	target, err := url.Parse(s.Env["BOBR_URL"])
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	var withOrigin atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(core.HeaderOriginAt) != "" {
			withOrigin.Add(1)
		}
		r.Header.Del(core.HeaderOriginAt)
		r.Header.Del(core.HeaderOriginBy)
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	newer := s.Env["BOBR_URL"]
	s.Env["BOBR_URL"] = hs.URL

	out, errOut, code := s.CLI(t, importArgs(lf)...)
	if code != 0 || !strings.Contains(out, "2 versions imported, 0 labels moved, 0 origins stamped") ||
		strings.Count(out, "warning: origins not kept: this bobr is older than origins") != 1 {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if n := withOrigin.Load(); n != 1 {
		t.Errorf("%d writes sent an origin, want 1: its answer says bobr keeps none", n)
	}
	for _, c := range importChanges(t, s, core.KindPrompt, "dated/two") {
		if c.OriginAt != nil {
			t.Fatalf("change %+v has an origin the older bobr dropped", c)
		}
	}

	s.Env["BOBR_URL"] = newer
	if out := s.MustCLI(t, importArgs(lf)...); !strings.Contains(out, "0 versions imported, 0 labels moved, 2 origins stamped") {
		t.Fatalf("rerun printed %q", out)
	}
}

// TestImportLangfuseStoppedCountsStamps: an admin rerun stamps dated/two's versions, then bobr refuses the write of
// a prompt added in Langfuse since. Each stamp wrote an origin change, so the stopped line counts them.
func TestImportLangfuseStoppedCountsStamps(t *testing.T) {
	s, _ := importUnstamped(t)
	f := datedTwo()
	f.Prompts = append(f.Prompts, fakelangfuse.FixturePrompt{Name: "dated/zzz", Versions: []langfuse.Prompt{
		{Type: "text", Prompt: json.RawMessage(`"Text Z."`)},
	}})
	lf := fakelangfuse.Start(t, fakelangfuse.WithFixture(f))
	s.Env["LANGFUSE_SECRET_KEY"] = lf.SecretKey
	bobr, err := url.Parse(s.Env["BOBR_URL"])
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(bobr)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"this write is refused"}}`))
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer hs.Close()
	s.Env["BOBR_URL"] = hs.URL

	out, errOut, code := s.CLI(t, importArgs(lf)...)
	if code != 5 || !strings.Contains(out, "stopped after 0 versions imported and 0 labels moved, 2 origins stamped") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
}

// TestImportLangfuseNote: --note says why the import is made, as on every other write command, and ends each
// change's note. --reason, its older name, still works: the tests above give it.
func TestImportLangfuseNote(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(importNoIncludes(t)))
	if out := s.MustCLI(t, importArgs(lf, "--note", "move prompts to bobr")...); !strings.Contains(out, "3 prompts read, 5 versions imported, 4 labels moved") {
		t.Errorf("stdout %q", out)
	}
	if ch := importChanges(t, s, core.KindPrompt, "onboarding/footer"); len(ch) != 1 || ch[0].Reason != "langfuse import onboarding/footer v1 (move prompts to bobr)" {
		t.Errorf("footer changes %+v", ch)
	}
}

// TestImportLangfuseHelp: the import's usage and help name --note, as every other write command's do, and keep
// --reason as its older name.
func TestImportLangfuseHelp(t *testing.T) {
	out, _, code := run(map[string]string{"HOME": t.TempDir()}, "", "prompt", "import", "langfuse", "--help")
	if code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, want := range []string{
		"[--note N]", "\n  --note string", "why this import is made; it is added to the note of each change",
		"\n  --reason string", "the older name of --note",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prompt import langfuse --help has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[--reason R]") || strings.Contains(out, "reason of each change") {
		t.Errorf("prompt import langfuse --help still names the note a reason:\n%s", out)
	}
}

// TestImportLangfuseBlankNote: a note of spaces is no note, as --reason's was: each change's note is the import's
// marker alone, with no empty "()" after it. Given both, --note wins over --reason.
func TestImportLangfuseBlankNote(t *testing.T) {
	s, lf := importStart(t, fakelangfuse.WithFixture(importNoIncludes(t)))
	s.MustCLI(t, importArgs(lf, "--note", "   ")...)
	if ch := importChanges(t, s, core.KindPrompt, "onboarding/footer"); len(ch) != 1 || ch[0].Reason != "langfuse import onboarding/footer v1" {
		t.Errorf("footer changes %+v", ch)
	}
	for _, kind := range []core.Kind{core.KindPromptLabels, core.KindPrompt} {
		if resp, body := s.Do(t, "DELETE", "/admin/v1/objects/"+string(kind)+"/onboarding%2Ffooter", "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
			t.Fatalf("delete %s: %d %s", kind, resp.StatusCode, body)
		}
	}
	s.MustCLI(t, importArgs(lf, "--note", "the note", "--reason", "the old flag")...)
	if ch := importChanges(t, s, core.KindPrompt, "onboarding/footer"); len(ch) == 0 || ch[0].Reason != "langfuse import onboarding/footer v1 (the note)" {
		t.Errorf("footer changes after the rerun %+v", ch)
	}
}
