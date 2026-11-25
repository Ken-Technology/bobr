// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakelangfuse

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// get sends GET path with Basic auth when user is not "", and returns the status and the body.
func get(t *testing.T, s *Server, path, user, pass string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest("GET", s.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

func wantError(t *testing.T, what string, status int, body []byte, wantStatus int, wantMessage, wantKind string) {
	t.Helper()
	var e langfuse.Error
	if err := json.Unmarshal(body, &e); err != nil || status != wantStatus || e.Message != wantMessage || e.Error != wantKind {
		t.Errorf("%s: %d %s; want %d {message %q, error %q}", what, status, body, wantStatus, wantMessage, wantKind)
	}
}

func getPrompt(t *testing.T, s *Server, path string) langfuse.Prompt {
	t.Helper()
	status, body := get(t, s, path, "pk-test", "sk-test")
	var p langfuse.Prompt
	if err := json.Unmarshal(body, &p); err != nil || status != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, status, body)
	}
	return p
}

func TestFakeAuth(t *testing.T) {
	s := Start(t)
	status, body := get(t, s, "/api/public/v2/prompts", "", "")
	wantError(t, "no auth", status, body, 401, "Invalid credentials", "UnauthorizedError")
	status, body = get(t, s, "/api/public/v2/prompts", "pk-test", "sk-wrong")
	wantError(t, "wrong secret", status, body, 401, "Invalid credentials", "UnauthorizedError")
	if status, body = get(t, s, "/api/public/v2/prompts", "pk-test", "sk-test"); status != http.StatusOK {
		t.Errorf("right keys: %d %s", status, body)
	}

	other := Start(t, WithKeys("pk-other", "sk-other"))
	if status, _ = get(t, other, "/api/public/v2/prompts", "pk-test", "sk-test"); status != 401 {
		t.Errorf("WithKeys: the default keys answered %d, want 401", status)
	}
	if status, _ = get(t, other, "/api/public/v2/prompts", "pk-other", "sk-other"); status != 200 {
		t.Errorf("WithKeys: the keys given answered %d, want 200", status)
	}
	reqs := other.Requests()
	if len(reqs) != 2 || reqs[0].BasicUser != "pk-test" || !reqs[1].HasAuth || reqs[1].RawPath != "/api/public/v2/prompts" {
		t.Errorf("requests: %+v", reqs)
	}
}

func TestFakeList(t *testing.T) {
	s := Start(t)
	status, body := get(t, s, "/api/public/v2/prompts", "pk-test", "sk-test")
	var list langfuse.PromptList
	if err := json.Unmarshal(body, &list); err != nil || status != 200 {
		t.Fatalf("list: %d %s", status, body)
	}
	var names []string
	for _, m := range list.Data {
		names = append(names, m.Name)
	}
	if want := []string{"Onboarding/Welcome", "onboarding/chat", "onboarding/footer"}; !slices.Equal(names, want) {
		t.Errorf("names %v, want %v", names, want)
	}
	if list.Meta.TotalItems != 3 || list.Meta.TotalPages != 1 || list.Meta.Page != 1 || list.Meta.Limit != 50 {
		t.Errorf("meta %+v", list.Meta)
	}
	w := list.Data[0]
	if !slices.Equal(w.Versions, []int64{1, 2, 3}) || !slices.Equal(w.Labels, []string{"latest", "production", "staging"}) ||
		!slices.Equal(w.Tags, []string{"onboarding"}) || w.Type != "text" || w.LastUpdatedAt.IsZero() {
		t.Errorf("Onboarding/Welcome: %+v", w)
	}
	var cfg map[string]float64
	if err := json.Unmarshal(w.LastConfig, &cfg); err != nil || cfg["temperature"] != 0.2 || cfg["max_tokens"] != 300 {
		t.Errorf("lastConfig %s", w.LastConfig)
	}

	var pages [][]string
	for page := 1; page <= 2; page++ {
		_, body = get(t, s, "/api/public/v2/prompts?limit=2&page="+strconv.Itoa(page), "pk-test", "sk-test")
		var l langfuse.PromptList
		if err := json.Unmarshal(body, &l); err != nil {
			t.Fatal(err)
		}
		if l.Meta.TotalPages != 2 || l.Meta.TotalItems != 3 {
			t.Errorf("page %d meta %+v", page, l.Meta)
		}
		var ns []string
		for _, m := range l.Data {
			ns = append(ns, m.Name)
		}
		pages = append(pages, ns)
	}
	if len(pages[0]) != 2 || len(pages[1]) != 1 || pages[1][0] != "onboarding/footer" {
		t.Errorf("limit=2 pages %v", pages)
	}
	// A page past the end is empty, however far past.
	for _, page := range []string{"3", "9223372036854775807"} {
		status, body = get(t, s, "/api/public/v2/prompts?limit=2&page="+page, "pk-test", "sk-test")
		var l langfuse.PromptList
		if err := json.Unmarshal(body, &l); err != nil || status != 200 || len(l.Data) != 0 {
			t.Errorf("page %s: %d %s", page, status, body)
		}
	}

	empty := Start(t, WithFixture(Fixture{}))
	_, body = get(t, empty, "/api/public/v2/prompts", "pk-test", "sk-test")
	if err := json.Unmarshal(body, &list); err != nil || len(list.Data) != 0 || list.Meta.TotalPages != 1 {
		t.Errorf("empty fixture: %s", body)
	}
}

func TestFakeGetVersion(t *testing.T) {
	s := Start(t)
	p := getPrompt(t, s, "/api/public/v2/prompts/Onboarding%2FWelcome?version=2&resolve=false")
	var text string
	_ = json.Unmarshal(p.Prompt, &text)
	if p.Name != "Onboarding/Welcome" || p.Version != 2 || p.Type != "text" || !slices.Equal(p.Labels, []string{"production"}) ||
		text != "Welcome to {{product}}, {{name}}. Reply any time." || p.CommitMessage != nil || string(p.Config) != "{}" {
		t.Errorf("version 2: %+v", p)
	}
	if p = getPrompt(t, s, "/api/public/v2/prompts/Onboarding%2FWelcome?label=staging"); p.Version != 3 || p.CommitMessage == nil || *p.CommitMessage != "shorter" {
		t.Errorf("label staging: %+v", p)
	}
	if p = getPrompt(t, s, "/api/public/v2/prompts/Onboarding%2FWelcome"); p.Version != 2 {
		t.Errorf("no query: version %d, want 2", p.Version)
	}
	status, body := get(t, s, "/api/public/v2/prompts/Onboarding%2FWelcome?version=9", "pk-test", "sk-test")
	wantError(t, "version 9", status, body, 404, "Prompt not found", "LangfuseNotFoundError")
	status, body = get(t, s, "/api/public/v2/prompts/nope?version=1", "pk-test", "sk-test")
	wantError(t, "unknown prompt", status, body, 404, "Prompt not found", "LangfuseNotFoundError")

	// A chat prompt comes back with its dependency tag unresolved, whatever resolve says.
	p = getPrompt(t, s, "/api/public/v2/prompts/onboarding%2Fchat?version=1&resolve=true")
	var msgs []langfuse.ChatMessage
	if err := json.Unmarshal(p.Prompt, &msgs); err != nil || len(msgs) != 3 || msgs[1].Type != "placeholder" || msgs[1].Name != "history" ||
		msgs[0].Content != "You help new users of {{product}}.\n@@@langfusePrompt:name=onboarding/footer|version=1@@@" {
		t.Errorf("chat: %s", p.Prompt)
	}
	reqs := s.Requests()
	if last := reqs[len(reqs)-1]; last.RawPath != "/api/public/v2/prompts/onboarding%2Fchat" || last.Query.Get("resolve") != "true" {
		t.Errorf("last request %+v", last)
	}
}

func TestFakeFailWith(t *testing.T) {
	s := Start(t, FailWith(500))
	for _, path := range []string{"/api/public/v2/prompts", "/api/public/v2/prompts/onboarding%2Ffooter?version=1", "/nope"} {
		status, body := get(t, s, path, "pk-test", "sk-test")
		wantError(t, path, status, body, 500, "fake failure", "InternalServerError")
	}
	if n := len(s.Requests()); n != 3 {
		t.Errorf("%d requests recorded, want 3", n)
	}
}

func TestDefaultFixtureIsFresh(t *testing.T) {
	a := DefaultFixture()
	a.Prompts[0].Versions[0].Labels = append(a.Prompts[0].Versions[0].Labels, "changed")
	a.Prompts = a.Prompts[:1]
	b := DefaultFixture()
	if len(b.Prompts) != 3 || len(b.Prompts[0].Versions[0].Labels) != 0 {
		t.Errorf("DefaultFixture shares state between calls: %+v", b.Prompts[0].Versions[0])
	}
	if v := b.Prompts[2].Versions[0]; v.Name != "onboarding/chat" || v.Version != 1 {
		t.Errorf("name and version not filled: %+v", v)
	}
}
