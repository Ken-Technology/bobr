// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// fetchSlice is acceptance step 2 with support/reply-system v1 labelled production, and a call key.
func fetchSlice(t *testing.T) (*servertest.Server, string) {
	t.Helper()
	srv, _ := fillSlice(t, false)
	key, _ := rolesNewKey(t, srv, "app", core.RoleCall)
	return srv, key
}

// fetchAs is one GET with key, and If-None-Match when etag is not "".
func fetchAs(t *testing.T, srv *servertest.Server, key, path, etag string) (*http.Response, []byte) {
	t.Helper()
	header := rolesAs(key)
	if etag != "" {
		header = append(header, "If-None-Match", etag)
	}
	return srv.Do(t, "GET", path, "", header...)
}

// fetchUntil repeats fetchAs until ok accepts the answer, for at most 10 seconds: the snapshot the fetch routes
// read reloads within seconds of a write.
func fetchUntil(t *testing.T, srv *servertest.Server, key, path, etag string, ok func(*http.Response, []byte) bool) (*http.Response, []byte) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		resp, body := fetchAs(t, srv, key, path, etag)
		if ok(resp, body) {
			return resp, body
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s: still %d %s after 10 seconds", path, resp.StatusCode, body)
		}
	}
}

// fetched decodes one fetched prompt.
func fetched(t *testing.T, body []byte) core.ResolvedPrompt {
	t.Helper()
	var p core.ResolvedPrompt
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("not a prompt: %v: %s", err, body)
	}
	return p
}

// atVersion accepts a 200 answer of version v.
func atVersion(t *testing.T, v int64) func(*http.Response, []byte) bool {
	return func(resp *http.Response, body []byte) bool {
		return resp.StatusCode == http.StatusOK && fetched(t, body).Version == v
	}
}

// tagOf is the ETag of one fetched prompt: the first 16 hex characters of the SHA-256 of "<version> <hash>",
// quoted.
func tagOf(p core.ResolvedPrompt) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d %s", p.Version, p.Hash))
	return `"` + hex.EncodeToString(sum[:])[:16] + `"`
}

// fetchedList is the answer of GET /v1/prompts.
type fetchedList struct {
	Label   string                `json:"label"`
	Prompts []core.ResolvedPrompt `json:"prompts"`
}

func decodeList(t *testing.T, body []byte) fetchedList {
	t.Helper()
	var l fetchedList
	if err := json.Unmarshal(body, &l); err != nil {
		t.Fatalf("not a prompt list: %v: %s", err, body)
	}
	return l
}

// listNames are the names of the prompts of l, in order.
func listNames(l fetchedList) []string {
	out := []string{}
	for _, p := range l.Prompts {
		out = append(out, p.Name)
	}
	return out
}

// TestFetchByLabel is acceptance step 12: the prompt at production with its ETag, then 304 for that ETag.
func TestFetchByLabel(t *testing.T) {
	srv, key := fetchSlice(t)
	const path = "/v1/prompts/support%2Freply-system?label=production"
	resp, body := fetchUntil(t, srv, key, path, "", atVersion(t, 1))
	p := fetched(t, body)
	etag := resp.Header.Get("ETag")
	if p.Name != "support/reply-system" || p.Label != "production" || p.Type != "text" || p.Text != replySystemV1 ||
		len(p.Variables) != 2 || len(p.Hash) != 16 || etag != tagOf(p) || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("fetch: ETag %q, Cache-Control %q, %s", etag, resp.Header.Get("Cache-Control"), body)
	}

	for _, inm := range []string{etag, `"0000000000000000", ` + etag, "W/" + etag, "*"} {
		resp, again := fetchAs(t, srv, key, path, inm)
		if resp.StatusCode != http.StatusNotModified || resp.Header.Get("ETag") != etag || len(again) != 0 {
			t.Fatalf("If-None-Match %s: %d, ETag %q, body %q; want 304 with the ETag and no body", inm, resp.StatusCode, resp.Header.Get("ETag"), again)
		}
	}
	if resp, again := fetchAs(t, srv, key, path, `"0000000000000000"`); resp.StatusCode != http.StatusOK || string(again) != string(body) {
		t.Fatalf("another ETag: %d %s", resp.StatusCode, again)
	}
	if resp, again := fetchAs(t, srv, key, "/v1/prompts/support%2Freply-system", ""); resp.StatusCode != http.StatusOK ||
		string(again) != string(body) || resp.Header.Get("ETag") != etag {
		t.Fatalf("no query: %d %s; want the production answer", resp.StatusCode, again)
	}
}

// TestFetchByVersion: a version the snapshot holds, an old one it does not (read from the store), latest, and the
// errors.
func TestFetchByVersion(t *testing.T) {
	srv, key := fetchSlice(t)
	const path = "/v1/prompts/support%2Freply-system"
	writeVersion := func(n int) {
		t.Helper()
		promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
			fmt.Sprintf(`{"spec":{"type":"text","text":"Version %d for {{customer_name}}.","variables":[{"name":"customer_name"}]}}`, n))
	}
	writeVersion(2)
	_, body := fetchUntil(t, srv, key, path+"?version=2", "", atVersion(t, 2))
	if p := fetched(t, body); p.Label != "" || p.Text != "Version 2 for {{customer_name}}." {
		t.Fatalf("version 2: %s", body)
	}

	// v1 is neither labelled nor the newest once v3 is written and production names v3.
	writeVersion(3)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":3}}}`)
	fetchUntil(t, srv, key, path+"?label=production", "", atVersion(t, 3))
	snap, err := srv.Parts.Registry.Snapshot("demo")
	if err != nil || snap.Prompts["support/reply-system@v1"] != nil {
		t.Fatalf("the snapshot still holds v1: %v", err)
	}
	resp, body := fetchAs(t, srv, key, path+"?version=1", "")
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Version != 1 || p.Text != replySystemV1 || p.Label != "" ||
		resp.Header.Get("ETag") != tagOf(p) {
		t.Fatalf("version 1 from the store: %d %s", resp.StatusCode, body)
	}
	resp, body = fetchAs(t, srv, key, path+"?label=latest", "")
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Version != 3 || p.Label != "latest" {
		t.Fatalf("latest: %d %s", resp.StatusCode, body)
	}

	for _, c := range []struct {
		path, code, message string
		status              int
	}{
		{path + "?label=staging", "not_found", "prompt support/reply-system has no label staging", http.StatusNotFound},
		{path + "?version=9", "not_found", "", http.StatusNotFound},
		{"/v1/prompts/support%2Fnope", "not_found", "prompt support/nope does not exist", http.StatusNotFound},
		{path + "?label=production&version=1", "invalid", "set label or version, not both", http.StatusBadRequest},
		{path + "?version=x", "invalid", "", http.StatusBadRequest},
		{path + "?version=0", "invalid", "", http.StatusBadRequest},
		{"/v1/prompts/Support", "invalid", "", http.StatusBadRequest},
	} {
		resp, body := fetchAs(t, srv, key, c.path, "")
		if resp.StatusCode != c.status || at(decode(t, body), "error", "code") != c.code || c.message != "" && errMessage(t, body) != c.message {
			t.Errorf("GET %s: %d %s; want %d %s %q", c.path, resp.StatusCode, body, c.status, c.code, c.message)
		}
	}
}

// TestFetchChangesETag: once production moves to a version with other content, the old ETag no longer gives 304.
func TestFetchChangesETag(t *testing.T) {
	srv, key := fetchSlice(t)
	const path = "/v1/prompts/support%2Freply-system?label=production"
	resp, _ := fetchUntil(t, srv, key, path, "", atVersion(t, 1))
	old := resp.Header.Get("ETag")

	const v2 = "You reply for {{product}}. The customer is {{customer_name}}.\n"
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":`+jsonText(v2)+`,"variables":`+replySystemVars+`}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":2}}}`)
	resp, body := fetchUntil(t, srv, key, path, old, func(resp *http.Response, _ []byte) bool { return resp.StatusCode != http.StatusNotModified })
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Version != 2 || p.Text != v2 || resp.Header.Get("ETag") == old ||
		resp.Header.Get("ETag") != tagOf(p) {
		t.Fatalf("after the move: %d, ETag %q (old %q), %s", resp.StatusCode, resp.Header.Get("ETag"), old, body)
	}
}

// TestFetchETagHasVersion: two versions with the same template share a hash, but not an ETag. When production
// moves from one to the other, a revalidation with the old ETag answers 200 with the new version, not 304, for
// one prompt and for the list.
func TestFetchETagHasVersion(t *testing.T) {
	srv, key := fetchSlice(t)
	const path, list = "/v1/prompts/support%2Freply-system?label=production", "/v1/prompts?label=production"
	resp, body := fetchUntil(t, srv, key, path, "", atVersion(t, 1))
	old, oldHash := resp.Header.Get("ETag"), fetched(t, body).Hash
	resp, _ = fetchAs(t, srv, key, list, "")
	oldList := resp.Header.Get("ETag")

	// v2 has v1's template and variables and a new description: the same hash.
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system",
		`{"spec":{"type":"text","text":`+jsonText(replySystemV1)+`,"variables":`+replySystemVars+`,"description":"Reworded notes."}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":2}}}`)
	resp, body = fetchUntil(t, srv, key, path, old, func(resp *http.Response, _ []byte) bool { return resp.StatusCode != http.StatusNotModified })
	if p := fetched(t, body); resp.StatusCode != http.StatusOK || p.Version != 2 || p.Hash != oldHash || resp.Header.Get("ETag") != tagOf(p) {
		t.Fatalf("after the move: %d, ETag %q (old %q), %s; want 200 with version 2 and v1's hash", resp.StatusCode, resp.Header.Get("ETag"), old, body)
	}
	if resp, body := fetchAs(t, srv, key, list, oldList); resp.StatusCode != http.StatusOK || decodeList(t, body).Prompts[0].Version != 2 {
		t.Fatalf("the list after the move: %d %s; want 200 with version 2", resp.StatusCode, body)
	}
}

// TestFetchList: every prompt at a label in one answer, sorted, under one ETag for the set.
func TestFetchList(t *testing.T) {
	srv, key := fetchSlice(t)
	for _, p := range []struct{ name, text string }{{"support/tone", "Be brief."}, {"billing/x", "Invoice {{number}}."}, {"support/draft", "Draft."}} {
		promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/"+url.PathEscape(p.name), `{"spec":{"type":"text","text":`+jsonText(p.text)+`}}`)
		if p.name != "support/draft" {
			promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/"+url.PathEscape(p.name), `{"spec":{"labels":{"production":1}}}`)
		}
	}

	const path = "/v1/prompts?label=production"
	resp, body := fetchUntil(t, srv, key, path, "", func(resp *http.Response, body []byte) bool {
		return resp.StatusCode == http.StatusOK && len(decodeList(t, body).Prompts) == 3
	})
	l := decodeList(t, body)
	if l.Label != "production" || !reflect.DeepEqual(listNames(l), []string{"billing/x", "support/reply-system", "support/tone"}) {
		t.Fatalf("list: %s", body)
	}
	lines := ""
	for _, p := range l.Prompts {
		if p.Label != "production" || p.Version != 1 || len(p.Hash) != 16 {
			t.Fatalf("list entry %+v", p)
		}
		lines += fmt.Sprintf("%s %d %s\n", p.Name, p.Version, p.Hash)
	}
	sum := sha256.Sum256([]byte(lines))
	etag := resp.Header.Get("ETag")
	if etag != `"`+hex.EncodeToString(sum[:])[:16]+`"` || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("list ETag %q, Cache-Control %q", etag, resp.Header.Get("Cache-Control"))
	}
	if resp, again := fetchAs(t, srv, key, path, etag); resp.StatusCode != http.StatusNotModified || resp.Header.Get("ETag") != etag || len(again) != 0 {
		t.Fatalf("If-None-Match: %d %q", resp.StatusCode, again)
	}
	if resp, again := fetchAs(t, srv, key, "/v1/prompts", ""); resp.StatusCode != http.StatusOK || string(again) != string(body) {
		t.Fatalf("no label: %d %s; want the production answer", resp.StatusCode, again)
	}

	resp, body = fetchAs(t, srv, key, "/v1/prompts?label=latest", "")
	if l := decodeList(t, body); resp.StatusCode != http.StatusOK || l.Label != "latest" ||
		!reflect.DeepEqual(listNames(l), []string{"billing/x", "support/draft", "support/reply-system", "support/tone"}) || l.Prompts[1].Label != "latest" {
		t.Fatalf("latest: %d %s", resp.StatusCode, body)
	}
	resp, body = fetchAs(t, srv, key, "/v1/prompts?label=staging", "")
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"label":"staging","prompts":[]}`) || resp.Header.Get("ETag") == "" {
		t.Fatalf("a label nobody has: %d %s", resp.StatusCode, body)
	}
	resp, body = fetchAs(t, srv, key, "/v1/prompts?prefix=support/", "")
	if l := decodeList(t, body); resp.StatusCode != http.StatusOK || !reflect.DeepEqual(listNames(l), []string{"support/reply-system", "support/tone"}) {
		t.Fatalf("prefix support/: %d %s", resp.StatusCode, body)
	}

	// Moving one label changes the set's ETag.
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Ftone", `{"spec":{"type":"text","text":"Be very brief."}}`)
	promptWrite(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Ftone", `{"spec":{"labels":{"production":2}}}`)
	resp, _ = fetchUntil(t, srv, key, path, etag, func(resp *http.Response, _ []byte) bool { return resp.StatusCode != http.StatusNotModified })
	if resp.StatusCode != http.StatusOK || resp.Header.Get("ETag") == etag {
		t.Fatalf("after a label move: %d, ETag %q", resp.StatusCode, resp.Header.Get("ETag"))
	}
}

// TestFetchNeedsKey: both routes need a key; a call key is enough.
func TestFetchNeedsKey(t *testing.T) {
	srv, key := fetchSlice(t)
	for _, path := range []string{"/v1/prompts/support%2Freply-system", "/v1/prompts"} {
		resp, body := srv.Do(t, "GET", path, "", "Authorization", "")
		wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
		fetchUntil(t, srv, key, path, "", func(resp *http.Response, _ []byte) bool { return resp.StatusCode == http.StatusOK })
	}
}
