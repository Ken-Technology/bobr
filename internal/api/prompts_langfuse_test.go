// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const replySystemV2 = "You reply for {{product}}. The customer is {{customer_name}}.\n"

// langfuseServer starts a server with support/reply-system v1 (reason first, production) and v2 (reason edit,
// staging), support/tone v1 (production), and a call key, which it returns.
func langfuseServer(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, string) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", "first",
		`{"spec":{"type":"text","text":`+jsonText(replySystemV1)+`,"tags":["support"],"config":{"temperature":0.2}}}`)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", "edit",
		`{"spec":{"type":"text","text":`+jsonText(replySystemV2)+`,"tags":["support"],"config":{"temperature":0.4}}}`)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", "labels",
		`{"spec":{"labels":{"production":1,"staging":2}}}`)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Ftone", "tone", `{"spec":{"type":"text","text":"Be brief."}}`)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Ftone", "labels", `{"spec":{"labels":{"production":1}}}`)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"langfuse-app","role":"call"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create the call key: %d %s", resp.StatusCode, body)
	}
	key, _ := decode(t, body)["key"].(string)
	if !strings.HasPrefix(key, core.KeyPrefix) {
		t.Fatalf("create the call key: %s", body)
	}
	return srv, key
}

// langfuseWrite sends one admin write with reason as its X-Bobr-Reason and wants 200.
func langfuseWrite(t *testing.T, srv *servertest.Server, method, path, reason, body string) {
	t.Helper()
	if resp, got := srv.Do(t, method, path, body, core.HeaderReason, reason); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, got)
	}
}

// langfuseGet sends a GET as the Langfuse Python SDK does: Basic auth with its public key as the user name and the
// bobr key as the password, and its SDK headers, which bobr ignores. header (name, value pairs) is sent after them.
func langfuseGet(t *testing.T, s *servertest.Server, path, key string, header ...string) (*http.Response, []byte) {
	t.Helper()
	h := []string{
		"Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-test:"+key)),
		"X-Langfuse-Sdk-Name", "python",
		"X-Langfuse-Sdk-Version", "3.2.1",
		"X-Langfuse-Public-Key", "pk-test",
		"X-Fern-Language", "Python",
	}
	return s.Do(t, "GET", path, "", append(h, header...)...)
}

// langfusePrompt decodes a 200 answer of the single-prompt route, and checks it has exactly Langfuse's fields.
func langfusePrompt(t *testing.T, resp *http.Response, body []byte) langfuse.Prompt {
	t.Helper()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("%d %q %s, want a JSON 200", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range decode(t, body) {
			if !yield(k) {
				return
			}
		}
	})
	if want := []string{"commitMessage", "config", "labels", "name", "prompt", "tags", "type", "version"}; !slices.Equal(keys, want) {
		t.Fatalf("fields %v, want %v: %s", keys, want, body)
	}
	var p langfuse.Prompt
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return p
}

// promptText is a text prompt's template.
func promptText(t *testing.T, p langfuse.Prompt) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(p.Prompt, &s); err != nil {
		t.Fatalf("prompt is not a string: %s", p.Prompt)
	}
	return s
}

// wantLangfuseError checks an error answer: the status, and a body that is exactly {"message": <text>, "error": name}.
func wantLangfuseError(t *testing.T, resp *http.Response, body []byte, status int, name string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("status %d, want %d: %s", resp.StatusCode, status, body)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("Content-Type %q, want JSON: %s", resp.Header.Get("Content-Type"), body)
	}
	v := decode(t, body)
	msg, _ := v["message"].(string)
	if len(v) != 2 || msg == "" || v["error"] != name {
		t.Fatalf("body %s, want exactly {\"message\": <text>, \"error\": %q}", body, name)
	}
}

// sameRawJSON reports whether got holds the same JSON value as want.
func sameRawJSON(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var v any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatalf("not JSON: %v: %s", err, got)
	}
	return sameJSON(t, v, want)
}

// The Python SDK's get_prompt(name) with no label or version: the production version, every field Langfuse's
// shape has, and an ETag that answers 304 when sent back.
func TestLangfusePythonDefault(t *testing.T) {
	srv, key := langfuseServer(t)
	resp, body := langfuseGet(t, srv, "/api/public/v2/prompts/support%2Freply-system", key)
	p := langfusePrompt(t, resp, body)
	if p.Name != "support/reply-system" || p.Version != 1 || p.Type != "text" || promptText(t, p) != replySystemV1 {
		t.Fatalf("prompt %s", body)
	}
	if !slices.Equal(p.Labels, []string{"production"}) || !slices.Equal(p.Tags, []string{"support"}) ||
		!sameRawJSON(t, p.Config, `{"temperature":0.2}`) || p.CommitMessage == nil || *p.CommitMessage != "first" {
		t.Fatalf("prompt %s", body)
	}
	etag := resp.Header.Get("ETag")
	if len(etag) < 3 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		t.Fatalf("ETag %q, want a quoted tag", etag)
	}

	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		resp, body = langfuseGet(t, srv, "/api/public/v2/prompts/support%2Freply-system", key, "If-None-Match", inm)
		if resp.StatusCode != http.StatusNotModified || len(body) != 0 || resp.Header.Get("ETag") != etag {
			t.Fatalf("If-None-Match %s: %d %q %s, want 304 with the ETag and no body", inm, resp.StatusCode, resp.Header.Get("ETag"), body)
		}
	}
	resp, body = langfuseGet(t, srv, "/api/public/v2/prompts/support%2Freply-system", key, "If-None-Match", `"other"`)
	langfusePrompt(t, resp, body)

	// Another version has another ETag.
	resp, _ = langfuseGet(t, srv, "/api/public/v2/prompts/support%2Freply-system?version=2", key, "If-None-Match", etag)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("ETag") == etag {
		t.Fatalf("v2 with v1's ETag: %d %q", resp.StatusCode, resp.Header.Get("ETag"))
	}
}

// The ETag covers the whole answer, not only the text: after production moves to a version with the same text and
// another config, or a label moves, the old ETag answers 200 with the new answer, in both forms.
func TestLangfuseETagCoversTheAnswer(t *testing.T) {
	srv, key := langfuseServer(t)
	const path = "/api/public/v2/prompts/support%2Freply-system"
	resp, _ := langfuseGet(t, srv, path, key)
	oldTag := resp.Header.Get("ETag")
	resp, _ = langfuseGet(t, srv, path+"?resolve=false", key)
	oldRawTag := resp.Header.Get("ETag")
	resp, _ = langfuseGet(t, srv, path+"?version=1", key)
	oldV1Tag := resp.Header.Get("ETag")

	// v3: v1's text with another config; production moves to it.
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", "warmer",
		`{"spec":{"type":"text","text":`+jsonText(replySystemV1)+`,"tags":["support"],"config":{"temperature":0.9}}}`)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", "labels",
		`{"spec":{"labels":{"production":3,"staging":2}}}`)
	for query, tag := range map[string]string{"": oldTag, "?resolve=false": oldRawTag} {
		resp, body := langfuseGet(t, srv, path+query, key, "If-None-Match", tag)
		p := langfusePrompt(t, resp, body)
		if p.Version != 3 || promptText(t, p) != replySystemV1 || !sameRawJSON(t, p.Config, `{"temperature":0.9}`) ||
			resp.Header.Get("ETag") == tag {
			t.Fatalf("production %s after the move, with the old ETag %s: %s %q", query, tag, body, resp.Header.Get("ETag"))
		}
	}

	// v1 is the same version with the same text, but has lost its production label.
	resp, body := langfuseGet(t, srv, path+"?version=1", key, "If-None-Match", oldV1Tag)
	if p := langfusePrompt(t, resp, body); p.Version != 1 || len(p.Labels) != 0 || resp.Header.Get("ETag") == oldV1Tag {
		t.Fatalf("version 1 after its label moved, with its old ETag: %s %q", body, resp.Header.Get("ETag"))
	}
}

// The JS SDK sends the name through encodeURIComponent, label or version only when given, and its own headers.
func TestLangfuseJSRequest(t *testing.T) {
	srv, key := langfuseServer(t)
	js := []string{"X-Langfuse-Sdk-Name", "javascript", "X-Langfuse-Sdk-Version", "4.0.0", "X-Langfuse-Sdk-Variant", "langfuse",
		"X-Fern-Language", "JavaScript", "Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-lf-js:"+key))}
	path := "/api/public/v2/prompts/" + url.PathEscape("support") + "%2F" + url.PathEscape("reply-system")
	for query, want := range map[string]int64{"": 1, "?version=1": 1, "?label=staging": 2, "?label=production": 1} {
		resp, body := srv.Do(t, "GET", path+query, "", js...)
		if p := langfusePrompt(t, resp, body); p.Name != "support/reply-system" || p.Version != want {
			t.Errorf("%s: %s, want version %d", query, body, want)
		}
	}
}

// label and version pick the version; latest is the newest; bad values are 400 and a missing label 404.
func TestLangfuseLabelAndVersion(t *testing.T) {
	srv, key := langfuseServer(t)
	const path = "/api/public/v2/prompts/support%2Freply-system"

	resp, body := langfuseGet(t, srv, path+"?label=staging", key)
	p := langfusePrompt(t, resp, body)
	if p.Version != 2 || promptText(t, p) != replySystemV2 || !slices.Equal(p.Labels, []string{"latest", "staging"}) ||
		p.CommitMessage == nil || *p.CommitMessage != "edit" || !sameRawJSON(t, p.Config, `{"temperature":0.4}`) {
		t.Fatalf("label staging: %s", body)
	}
	resp, body = langfuseGet(t, srv, path+"?version=1", key)
	if p = langfusePrompt(t, resp, body); p.Version != 1 || promptText(t, p) != replySystemV1 || !slices.Equal(p.Labels, []string{"production"}) {
		t.Fatalf("version 1: %s", body)
	}
	resp, body = langfuseGet(t, srv, path+"?label=latest", key)
	if p = langfusePrompt(t, resp, body); p.Version != 2 {
		t.Fatalf("label latest: %s", body)
	}
	resp, body = langfuseGet(t, srv, path+"?label=&version=2", key) // an empty label is no label
	if p = langfusePrompt(t, resp, body); p.Version != 2 {
		t.Fatalf("empty label, version 2: %s", body)
	}

	for _, query := range []string{"?label=production&version=1", "?version=0", "?version=x", "?version=-1", "?version=%2B1"} {
		resp, body = langfuseGet(t, srv, path+query, key)
		wantLangfuseError(t, resp, body, http.StatusBadRequest, "InvalidRequestError")
	}
	resp, body = langfuseGet(t, srv, path+"?label=nope", key)
	wantLangfuseError(t, resp, body, http.StatusNotFound, "LangfuseNotFoundError")
	if msg := decode(t, body)["message"]; msg != "prompt support/reply-system has no label nope" {
		t.Fatalf("label nope: message %q", msg)
	}
	resp, body = langfuseGet(t, srv, path+"?version=9", key)
	wantLangfuseError(t, resp, body, http.StatusNotFound, "LangfuseNotFoundError")
	resp, body = langfuseGet(t, srv, "/api/public/v2/prompts/support%2Fnope", key)
	wantLangfuseError(t, resp, body, http.StatusNotFound, "LangfuseNotFoundError")
	if msg := decode(t, body)["message"]; msg != "prompt support/nope does not exist" {
		t.Fatalf("unknown prompt: message %q", msg)
	}
	resp, body = langfuseGet(t, srv, "/api/public/v2/prompts/Support%2Freply", key)
	wantLangfuseError(t, resp, body, http.StatusBadRequest, "InvalidRequestError")
}

// resolve=false answers the template as stored, each include written as a Langfuse dependency tag, under an ETag
// of its own. Before includes are built (prompts task 07), a write with an include is refused: then the rewrite is
// checked by TestAsDependencyTags, and here on a template with no include.
func TestLangfuseResolveFalse(t *testing.T) {
	srv, key := langfuseServer(t)
	const path = "/api/public/v2/prompts/support%2Freply-system"

	resp, body := langfuseGet(t, srv, path, key)
	resolved := langfusePrompt(t, resp, body)
	resolvedTag := resp.Header.Get("ETag")
	resp, body = langfuseGet(t, srv, path+"?resolve=false", key)
	raw := langfusePrompt(t, resp, body)
	rawTag := resp.Header.Get("ETag")
	if raw.Version != 1 || promptText(t, raw) != replySystemV1 || promptText(t, raw) != promptText(t, resolved) {
		t.Fatalf("resolve=false with no include: %s", body)
	}
	if rawTag == resolvedTag || !strings.HasSuffix(rawTag, `-raw"`) || !strings.HasPrefix(rawTag, `"`) {
		t.Fatalf("ETags: resolved %q, raw %q; want two, the raw one ending in -raw", resolvedTag, rawTag)
	}
	resp, _ = langfuseGet(t, srv, path+"?resolve=false", key, "If-None-Match", rawTag)
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("resolve=false with its own ETag: %d, want 304", resp.StatusCode)
	}
	resp, body = langfuseGet(t, srv, path+"?resolve=true", key)
	if p := langfusePrompt(t, resp, body); promptText(t, p) != replySystemV1 || resp.Header.Get("ETag") != resolvedTag {
		t.Fatalf("resolve=true: %s %q", body, resp.Header.Get("ETag"))
	}
	resp, body = langfuseGet(t, srv, path+"?resolve=maybe", key)
	wantLangfuseError(t, resp, body, http.StatusBadRequest, "InvalidRequestError")

	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":"Hello. {{> support/tone}} {{> support/tone@v1}}"}}`, core.HeaderReason, "includes")
	switch {
	case resp.StatusCode == http.StatusBadRequest && strings.Contains(string(body), "includes are not built yet"):
		t.Log("includes are not built yet (prompts task 07): the include rewrite is checked by TestAsDependencyTags only")
		return
	case resp.StatusCode != http.StatusOK:
		t.Fatalf("write v3 with includes: %d %s", resp.StatusCode, body)
	}
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", "beta",
		`{"spec":{"labels":{"production":1,"staging":2,"beta":3}}}`)
	resp, body = langfuseGet(t, srv, path+"?label=beta", key)
	if p := langfusePrompt(t, resp, body); p.Version != 3 || promptText(t, p) != "Hello. Be brief. Be brief." {
		t.Fatalf("label beta: %s", body)
	}
	resp, body = langfuseGet(t, srv, path+"?label=beta&resolve=false", key)
	want := "Hello. @@@langfusePrompt:name=support/tone|label=production@@@ @@@langfusePrompt:name=support/tone|version=1@@@"
	if p := langfusePrompt(t, resp, body); p.Version != 3 || promptText(t, p) != want {
		t.Fatalf("label beta, resolve=false: %s, want prompt %q", body, want)
	}
}

// A chat prompt is a list of chatmessage entries and placeholders.
func TestLangfuseChat(t *testing.T) {
	srv, key := langfuseServer(t)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Ftriage", "triage",
		`{"spec":{"type":"chat","messages":[{"role":"system","content":"Sort the ticket for {{product}}."},{"placeholder":"messages"},{"role":"assistant","content":"Category:"}]}}`)
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Ftriage", "labels", `{"spec":{"labels":{"production":1}}}`)
	const want = `[{"type":"chatmessage","role":"system","content":"Sort the ticket for {{product}}."},{"type":"placeholder","name":"messages"},{"type":"chatmessage","role":"assistant","content":"Category:"}]`
	for _, query := range []string{"", "?resolve=false"} {
		resp, body := langfuseGet(t, srv, "/api/public/v2/prompts/support%2Ftriage"+query, key)
		p := langfusePrompt(t, resp, body)
		if p.Type != "chat" || p.Version != 1 || !sameRawJSON(t, p.Prompt, want) || !slices.Equal(p.Labels, []string{"latest", "production"}) ||
			!sameRawJSON(t, p.Config, `{}`) || p.Tags == nil || len(p.Tags) != 0 || p.CommitMessage == nil || *p.CommitMessage != "triage" {
			t.Fatalf("chat prompt%s: %s", query, body)
		}
	}
}

// langfuseList gets one page of the list and decodes it.
func langfuseList(t *testing.T, srv *servertest.Server, query, key string) langfuse.PromptList {
	t.Helper()
	resp, body := langfuseGet(t, srv, "/api/public/v2/prompts"+query, key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list%s: %d %s", query, resp.StatusCode, body)
	}
	if _, ok := decode(t, body)["data"].([]any); !ok {
		t.Fatalf("list%s: data is not a list: %s", query, body)
	}
	var out langfuse.PromptList
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("list%s: %v: %s", query, err, body)
	}
	return out
}

func langfuseNames(l langfuse.PromptList) []string {
	out := []string{}
	for _, m := range l.Data {
		out = append(out, m.Name)
	}
	return out
}

// The list: Langfuse's paginated shape, sorted by name, with the name, label and tag filters.
func TestLangfuseList(t *testing.T) {
	srv, key := langfuseServer(t)
	l := langfuseList(t, srv, "", key)
	if !slices.Equal(langfuseNames(l), []string{"support/reply-system", "support/tone"}) ||
		l.Meta != (langfuse.PageMeta{Page: 1, Limit: 50, TotalItems: 2, TotalPages: 1}) {
		t.Fatalf("list: %+v", l)
	}
	m := l.Data[0]
	if m.Type != "text" || !slices.Equal(m.Versions, []int64{1, 2}) || !slices.Equal(m.Labels, []string{"latest", "production", "staging"}) ||
		!slices.Equal(m.Tags, []string{"support"}) || !sameRawJSON(t, m.LastConfig, `{"temperature":0.4}`) || m.LastUpdatedAt.IsZero() {
		t.Fatalf("support/reply-system: %+v", m)
	}
	if m = l.Data[1]; !slices.Equal(m.Versions, []int64{1}) || !slices.Equal(m.Labels, []string{"latest", "production"}) ||
		m.Tags == nil || len(m.Tags) != 0 || !sameRawJSON(t, m.LastConfig, `{}`) {
		t.Fatalf("support/tone: %+v", m)
	}

	for query, want := range map[string][]string{
		"?name=support/tone":    {"support/tone"},
		"?name=support%2Ftone":  {"support/tone"},
		"?name=support":         {},
		"?label=staging":        {"support/reply-system"},
		"?label=production":     {"support/reply-system", "support/tone"},
		"?label=latest":         {"support/reply-system", "support/tone"},
		"?label=nope":           {},
		"?tag=support":          {"support/reply-system"},
		"?tag=support&label=x":  {},
		"?limit=1&page=2":       {"support/tone"},
		"?limit=1":              {"support/reply-system"},
		"?limit=1&page=3":       {},
		"?page=2":               {},
		"?limit=100&page=1":     {"support/reply-system", "support/tone"},
		"?label=staging&page=1": {"support/reply-system"},
	} {
		if got := langfuseNames(langfuseList(t, srv, query, key)); !slices.Equal(got, want) {
			t.Errorf("list%s: %v, want %v", query, got, want)
		}
	}
	if meta := langfuseList(t, srv, "?limit=1&page=2", key).Meta; meta != (langfuse.PageMeta{Page: 2, Limit: 1, TotalItems: 2, TotalPages: 2}) {
		t.Errorf("limit 1 page 2: meta %+v", meta)
	}
	if meta := langfuseList(t, srv, "?label=nope", key).Meta; meta != (langfuse.PageMeta{Page: 1, Limit: 50, TotalItems: 0, TotalPages: 0}) {
		t.Errorf("no match: meta %+v", meta)
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?page=0", "?page=x", "?limit=-1"} {
		resp, body := langfuseGet(t, srv, "/api/public/v2/prompts"+query, key)
		wantLangfuseError(t, resp, body, http.StatusBadRequest, "InvalidRequestError")
	}

	// A deleted prompt is not listed; a prompt with a deleted version lists only the versions written.
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/scratch%2Fgone", "gone", `{"spec":{"type":"text","text":"Gone."}}`)
	langfuseWrite(t, srv, "DELETE", "/admin/v1/objects/prompt/scratch%2Fgone", "delete", "")
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/scratch%2Fagain", "one", `{"spec":{"type":"text","text":"One."}}`)
	langfuseWrite(t, srv, "DELETE", "/admin/v1/objects/prompt/scratch%2Fagain", "delete", "")
	langfuseWrite(t, srv, "PUT", "/admin/v1/objects/prompt/scratch%2Fagain", "three", `{"spec":{"type":"text","text":"Three."}}`)
	l = langfuseList(t, srv, "", key)
	if !slices.Equal(langfuseNames(l), []string{"scratch/again", "support/reply-system", "support/tone"}) || l.Meta.TotalItems != 3 {
		t.Fatalf("list after the deletes: %+v", l)
	}
	if m = l.Data[0]; !slices.Equal(m.Versions, []int64{1, 3}) || !slices.Equal(m.Labels, []string{"latest"}) {
		t.Fatalf("scratch/again: %+v", m)
	}
	resp, body := langfuseGet(t, srv, "/api/public/v2/prompts/scratch%2Fagain?version=2", key)
	wantLangfuseError(t, resp, body, http.StatusNotFound, "LangfuseNotFoundError")
	resp, body = langfuseGet(t, srv, "/api/public/v2/prompts/scratch%2Fgone?label=latest", key)
	wantLangfuseError(t, resp, body, http.StatusNotFound, "LangfuseNotFoundError")
}

// Basic auth takes the key from the password whatever the user name; Bearer works too; no key or a bad one is 401
// in Langfuse's shape.
func TestLangfuseAuth(t *testing.T) {
	srv, key := langfuseServer(t)
	basic := func(user, password string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	}
	for _, path := range []string{"/api/public/v2/prompts/support%2Freply-system", "/api/public/v2/prompts"} {
		for _, auth := range []string{basic("pk-test", key), basic("anything", key), basic("", key), basic("pk-test", " "+key+" "), "Bearer " + key} {
			if resp, body := srv.Do(t, "GET", path, "", "Authorization", auth); resp.StatusCode != http.StatusOK {
				t.Errorf("%s with %q: %d %s, want 200", path, auth[:6], resp.StatusCode, body)
			}
		}
		for _, auth := range []string{"", basic("pk-test", "bobr_wrong"), basic("pk-test", ""), "Basic !!!", "Basic " + base64.StdEncoding.EncodeToString([]byte(key))} {
			resp, body := srv.Do(t, "GET", path, "", "Authorization", auth)
			wantLangfuseError(t, resp, body, http.StatusUnauthorized, "UnauthorizedError")
		}
	}
}

// Security rule 7: Basic auth is taken only on routes with the format FormatLangfuse. On every other route a Basic
// header is no key at all, answered 401 in that route's own error format, even with the admin key in it.
func TestBasicAuthOnlyOnLangfuseRoutes(t *testing.T) {
	srv, _ := langfuseServer(t)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-test:"+srv.AdminKey))
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/admin/v1/me", ""},
		{"GET", "/v1/prompts/support%2Freply-system", ""},
		{"POST", "/v1/chat/completions", `{"model":"support.reply","messages":[{"role":"user","content":"hi"}]}`},
		{"POST", "/v1/messages", `{"model":"support.reply","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		resp, body := srv.Do(t, c.method, c.path, c.body, "Authorization", auth)
		v := decode(t, body)
		e, ok := v["error"].(map[string]any)
		if resp.StatusCode != http.StatusUnauthorized || !ok || e["message"] != "missing API key" {
			t.Errorf("%s %s with Basic auth: %d %s, want 401 missing API key in the route's own format", c.method, c.path, resp.StatusCode, body)
		}
	}
	// The same header is the key on a Langfuse route.
	if resp, body := srv.Do(t, "GET", "/api/public/v2/prompts", "", "Authorization", auth); resp.StatusCode != http.StatusOK {
		t.Fatalf("the Langfuse list with Basic auth: %d %s", resp.StatusCode, body)
	}
}

// Every error of the two routes is exactly {"message", "error"}; an unknown path under /api/public/ is a JSON 404,
// never the web app.
func TestLangfuseErrorShape(t *testing.T) {
	srv, key := langfuseServer(t, func(p *api.Parts) {
		p.Web = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<!doctype html>web app")) })
	})
	for _, c := range []struct {
		path, auth string
		status     int
		name       string
	}{
		{"/api/public/v2/prompts/support%2Freply-system", "", http.StatusUnauthorized, "UnauthorizedError"},
		{"/api/public/v2/prompts", "", http.StatusUnauthorized, "UnauthorizedError"},
		{"/api/public/v2/prompts/support%2Freply-system?version=x", key, http.StatusBadRequest, "InvalidRequestError"},
		{"/api/public/v2/prompts/support%2Freply-system?resolve=x", key, http.StatusBadRequest, "InvalidRequestError"},
		{"/api/public/v2/prompts/support%2Freply-system?label=a&version=1", key, http.StatusBadRequest, "InvalidRequestError"},
		{"/api/public/v2/prompts/Bad%20Name", key, http.StatusBadRequest, "InvalidRequestError"},
		{"/api/public/v2/prompts/support%2Fnope", key, http.StatusNotFound, "LangfuseNotFoundError"},
		{"/api/public/v2/prompts/support%2Freply-system?label=nope", key, http.StatusNotFound, "LangfuseNotFoundError"},
		{"/api/public/v2/prompts/support%2Freply-system?version=7", key, http.StatusNotFound, "LangfuseNotFoundError"},
		{"/api/public/v2/prompts?limit=x", key, http.StatusBadRequest, "InvalidRequestError"},
		{"/api/public/v2/prompts?page=0", key, http.StatusBadRequest, "InvalidRequestError"},
	} {
		auth := ""
		if c.auth != "" {
			auth = "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-test:"+c.auth))
		}
		resp, body := srv.Do(t, "GET", c.path, "", "Authorization", auth)
		wantLangfuseError(t, resp, body, c.status, c.name)
	}

	for _, path := range []string{"/api/public/health", "/api/public/projects/x", "/api/public/v2/prompts/a/b/c"} {
		resp, body := langfuseGet(t, srv, path, key)
		if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") ||
			strings.Contains(string(body), "web app") {
			t.Errorf("GET %s: %d %q %s, want a JSON 404", path, resp.StatusCode, resp.Header.Get("Content-Type"), body)
		}
	}
}

// pythonCompile is the Langfuse Python SDK's TextPromptClient.compile: each "{{" up to the next "}}" whose
// stripped inside names a given variable is replaced by its value; any other is left as written.
func pythonCompile(s string, vars map[string]string) string {
	var b strings.Builder
	for {
		open := strings.Index(s, "{{")
		if open < 0 {
			break
		}
		closing := strings.Index(s[open:], "}}")
		if closing < 0 {
			break
		}
		end := open + closing + 2
		b.WriteString(s[:open])
		if v, ok := vars[strings.TrimSpace(s[open+2:open+closing])]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(s[open:end])
		}
		s = s[end:]
	}
	b.WriteString(s)
	return b.String()
}

// Acceptance step 14 in Go: the production version that the Python SDK reads, compiled as its compile does,
// equals bobr's own render of that version with the same values.
func TestLangfuseCompileMatchesRender(t *testing.T) {
	srv, key := langfuseServer(t)
	resp, body := langfuseGet(t, srv, "/api/public/v2/prompts/support%2Freply-system", key)
	p := langfusePrompt(t, resp, body)
	rp, err := prompts.Load(context.Background(), srv.Store, srv.Project, core.PromptRef{Name: "support/reply-system"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != rp.Version {
		t.Fatalf("Langfuse version %d, production %d", p.Version, rp.Version)
	}
	vars := map[string]string{"customer_name": "Ana", "product": "Widget", "plan": "pro"}
	got, want := pythonCompile(promptText(t, p), vars), prompts.FillTemplate(rp, rp.Text, vars)
	if got != want || want != "You answer for Widget. The customer is Ana.\n" {
		t.Fatalf("compiled %q, bobr renders %q", got, want)
	}
}
