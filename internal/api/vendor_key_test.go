// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// keyResult is the answer of POST /admin/v1/vendors/{name}/key.
type keyResult struct {
	Change     *core.Change `json:"change"`
	Checked    bool         `json:"checked"`
	AlsoUsedBy []string     `json:"also_used_by"`
}

// vendorKeySlice is the slice with fake-a also taking key sk-fake-a-2, and vendor fake-d, which sends
// fake-a's secret as its key too. fake-b's base URL answers nobody.
func vendorKeySlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	a := fakevendor.Start(t)
	a.Keys = []string{"sk-fake-a-2"}
	srv := servertest.Start(t)
	srv.RegisterSlice(t, a, nil)
	put(t, srv, "vendor", "fake-d", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","key_ref":"fake-a"}`)
	return srv, a
}

// rotateKey posts body to vendor's key route with query and answers the status and the raw answer.
func rotateKey(t *testing.T, srv *servertest.Server, vendor, query, body string) (int, []byte) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", "/admin/v1/vendors/"+vendor+"/key"+query, body, core.HeaderReason, "test")
	return resp.StatusCode, raw
}

// keyAnswer decodes a 200 answer, failing on another status, a missing field or the key in the text.
func keyAnswer(t *testing.T, what string, status int, raw []byte, key string) keyResult {
	t.Helper()
	var ans keyResult
	if status != http.StatusOK || json.Unmarshal(raw, &ans) != nil || ans.Change == nil || ans.AlsoUsedBy == nil {
		t.Fatalf("%s: %d %s", what, status, raw)
	}
	if strings.Contains(string(raw), key) {
		t.Fatalf("%s: the answer holds the key: %s", what, raw)
	}
	return ans
}

// storedKey is the opened value of secret name in project demo.
func storedKey(t *testing.T, srv *servertest.Server, name string) string {
	t.Helper()
	sealed, err := srv.Store.GetSecret(context.Background(), "demo", name)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("demo", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(plain)
}

// A key the vendor refuses is not stored; one it takes is stored and checked; check false stores a key without
// a request; a dry run stores nothing; a vendor that does not answer, a missing vendor and a vendor with no
// key_ref are refused; the key is in no answer.
func TestVendorKeyRotate(t *testing.T) {
	srv, a := vendorKeySlice(t)
	ctx := context.Background()
	versions := func() int {
		t.Helper()
		chs, err := srv.Store.ListChanges(ctx, "demo", core.KindSecret, "fake-a", 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		return len(chs)
	}
	start := versions()

	status, raw := rotateKey(t, srv, "fake-a", "", `{"value":"sk-wrong-1"}`)
	code, msg := errorOf(t, "a refused key", status, raw, http.StatusBadRequest)
	if code != "invalid" || !strings.HasPrefix(msg, "fake-a refused the key: GET ") || !strings.HasSuffix(msg, "/v1/models: HTTP 401") ||
		strings.Contains(string(raw), "sk-wrong-1") || versions() != start || storedKey(t, srv, "fake-a") != "sk-fake-a" {
		t.Fatalf("a refused key: %s, %d changes", raw, versions()-start)
	}

	status, raw = rotateKey(t, srv, "fake-a", "?dry_run=true", `{"value":"sk-fake-a-2"}`)
	ans := keyAnswer(t, "a dry run", status, raw, "sk-fake-a-2")
	if !ans.Checked || ans.Change.ID != 0 || ans.Change.Name != "fake-a" || ans.Change.Kind != core.KindSecret ||
		!slices.Equal(ans.AlsoUsedBy, []string{"fake-d"}) || versions() != start || storedKey(t, srv, "fake-a") != "sk-fake-a" {
		t.Fatalf("a dry run: %s", raw)
	}

	status, raw = rotateKey(t, srv, "fake-a", "", `{"value":"sk-fake-a-2"}`)
	ans = keyAnswer(t, "a key the vendor takes", status, raw, "sk-fake-a-2")
	if !ans.Checked || ans.Change.ID == 0 || ans.Change.Name != "fake-a" || ans.Change.Version != int64(start+1) ||
		!slices.Equal(ans.AlsoUsedBy, []string{"fake-d"}) || storedKey(t, srv, "fake-a") != "sk-fake-a-2" {
		t.Fatalf("a key the vendor takes: %s", raw)
	}

	before := len(a.Requests())
	status, raw = rotateKey(t, srv, "fake-a", "", `{"value":"sk-unchecked-3","check":false}`)
	ans = keyAnswer(t, "check false", status, raw, "sk-unchecked-3")
	if ans.Checked || len(a.Requests()) != before || storedKey(t, srv, "fake-a") != "sk-unchecked-3" {
		t.Fatalf("check false: %s, %d requests", raw, len(a.Requests())-before)
	}

	out := srv.MustCLI(t, "vendor", "key", "rotate", "fake-a", "--value", "sk-fake-a")
	if !strings.HasPrefix(out, "key stored in secret fake-a, version ") || !strings.HasSuffix(out, " (the vendor took it)\nalso used by: fake-d\n") {
		t.Fatalf("vendor key rotate: %q", out)
	}
	if _, stderr, code := srv.CLI(t, "vendor", "key", "rotate", "fake-a", "--value", "sk-wrong-1"); code == 0 ||
		!strings.Contains(stderr, "fake-a refused the key") || strings.Contains(stderr, "sk-wrong-1") {
		t.Fatalf("vendor key rotate, a refused key: exit %d, %q", code, stderr)
	}

	status, raw = rotateKey(t, srv, "fake-b", "", `{"value":"sk-fake-b-1"}`)
	if code, msg := errorOf(t, "a vendor that does not answer", status, raw, http.StatusBadRequest); code != "invalid" ||
		!strings.HasPrefix(msg, "could not check the key with fake-b: ") || !strings.HasSuffix(msg, `; send "check": false to store it unchecked`) {
		t.Fatalf("a vendor that does not answer: %s", raw)
	}
	status, raw = rotateKey(t, srv, "fake-b", "", `{"value":"sk-fake-b-1","check":false}`)
	if ans := keyAnswer(t, "fake-b unchecked", status, raw, "sk-fake-b-1"); ans.Checked || len(ans.AlsoUsedBy) != 0 ||
		storedKey(t, srv, "fake-b") != "sk-fake-b-1" {
		t.Fatalf("fake-b unchecked: %s", raw)
	}

	status, raw = rotateKey(t, srv, "nope", "", `{"value":"sk-x"}`)
	if code, msg := errorOf(t, "a missing vendor", status, raw, http.StatusNotFound); code != "not_found" || msg != "vendor nope does not exist" {
		t.Fatalf("a missing vendor: %s", raw)
	}
	put(t, srv, "vendor", "fake-e", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	status, raw = rotateKey(t, srv, "fake-e", "", `{"value":"sk-x"}`)
	if _, msg := errorOf(t, "no key_ref", status, raw, http.StatusBadRequest); msg !=
		`vendor fake-e has no key_ref: set one first, like bobr set vendor fake-e --patch '{"key_ref":"fake-e"}'` {
		t.Fatalf("no key_ref: %s", raw)
	}
	for body, want := range map[string]string{
		`{}`:                      "value is required",
		`{"value":"sk-line-4\n"}`: "value must not hold control characters, such as a line break at its end",
	} {
		status, raw = rotateKey(t, srv, "fake-a", "", body)
		if _, msg := errorOf(t, body, status, raw, http.StatusBadRequest); msg != want {
			t.Errorf("%s: %q, want %q", body, msg, want)
		}
	}
}

// With no catalog service, or for a vendor bobr cannot list (its catalog list is off), the key is stored with
// checked false and the vendor gets no request.
func TestVendorKeyRotateNotListed(t *testing.T) {
	a := fakevendor.Start(t)
	srv := servertest.Start(t, func(p *api.Parts) { p.Catalog = nil })
	srv.RegisterSlice(t, a, nil)
	before := len(a.Requests())
	status, raw := rotateKey(t, srv, "fake-a", "", `{"value":"sk-new-1"}`)
	if ans := keyAnswer(t, "no catalog service", status, raw, "sk-new-1"); ans.Checked || len(a.Requests()) != before ||
		storedKey(t, srv, "fake-a") != "sk-new-1" {
		t.Fatalf("no catalog service: %s, %d requests", raw, len(a.Requests())-before)
	}

	srv, a = vendorKeySlice(t)
	put(t, srv, "vendor", "fake-f", `{"adapter":"openai","base_url":"`+a.URL+`/v1","key_ref":"fake-f","catalog":{"list":"off"}}`)
	before = len(a.Requests())
	status, raw = rotateKey(t, srv, "fake-f", "", `{"value":"sk-new-2"}`)
	if ans := keyAnswer(t, "list off", status, raw, "sk-new-2"); ans.Checked || len(a.Requests()) != before ||
		storedKey(t, srv, "fake-f") != "sk-new-2" || ans.Change.Version != 1 {
		t.Fatalf("list off: %s, %d requests", raw, len(a.Requests())-before)
	}
}

// vendor key rotate --dry-run checks the key and prints what it would write; --no-check says the vendor was not
// asked and sends it nothing. The change row holds the secret's name and the reason, and neither it, the log nor
// an answer holds a key, refused or stored.
func TestVendorKeyRotateCLIAndTrail(t *testing.T) {
	log := servertest.CaptureLog(t)
	srv, a := vendorKeySlice(t)
	ctx := context.Background()
	latest := func() core.Change {
		t.Helper()
		chs, err := srv.Store.ListChanges(ctx, "demo", core.KindSecret, "fake-a", 0, 1)
		if err != nil || len(chs) != 1 {
			t.Fatalf("changes of secret fake-a: %v %v", chs, err)
		}
		return chs[0]
	}
	v := latest().Version

	out := srv.MustCLI(t, "vendor", "key", "rotate", "fake-a", "--value", "sk-fake-a-2", "--dry-run")
	if want := fmt.Sprintf("dry run: secret fake-a would be version %d (the vendor took it); nothing was written\nalso used by: fake-d\n", v+1); out != want ||
		latest().Version != v || storedKey(t, srv, "fake-a") != "sk-fake-a" {
		t.Fatalf("--dry-run: %q, want %q", out, want)
	}

	before := len(a.Requests())
	out = srv.MustCLI(t, "vendor", "key", "rotate", "fake-a", "--value", "sk-unchecked-5", "--no-check", "--reason", "rotate it")
	if want := fmt.Sprintf("key stored in secret fake-a, version %d (not checked with the vendor)\nalso used by: fake-d\n", v+1); out != want ||
		len(a.Requests()) != before || storedKey(t, srv, "fake-a") != "sk-unchecked-5" {
		t.Fatalf("--no-check: %q, want %q, %d requests", out, want, len(a.Requests())-before)
	}
	ch := latest()
	var after map[string]any
	if json.Unmarshal(ch.After, &after) != nil || len(after) != 1 || after["name"] != "fake-a" || ch.Version != v+1 ||
		ch.Reason != "rotate it" || ch.Kind != core.KindSecret {
		t.Fatalf("the change row: %+v", ch)
	}

	status, raw := rotateKey(t, srv, "fake-a", "", `{"value":"sk-wrong-9"}`)
	errorOf(t, "a refused key", status, raw, http.StatusBadRequest)
	status, raw = rotateKey(t, srv, "fake-a", "", `{"value":"sk-fake-a-2"}`)
	keyAnswer(t, "a key the vendor takes", status, raw, "sk-fake-a-2")

	chs, err := srv.Store.ListChanges(ctx, "demo", core.KindSecret, "fake-a", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := json.Marshal(chs)
	for _, key := range []string{"sk-fake-a-2", "sk-unchecked-5", "sk-wrong-9"} {
		if strings.Contains(string(rows), key) || strings.Contains(log.String(), key) {
			t.Errorf("key %s is in a change row or the log", key)
		}
	}
	if !strings.Contains(log.String(), `"msg":"vendor key stored"`) {
		t.Errorf("the log has no line for the stored key:\n%s", log.String())
	}
}

// The plain secret write stays unchecked: vendor key set and PUT /admin/v1/secrets/{name} store a key the vendor
// would refuse, without asking it, and answer every vendor that sends the secret.
func TestSecretPutStaysUnchecked(t *testing.T) {
	srv, a := vendorKeySlice(t)
	before := len(a.Requests())
	srv.MustCLI(t, "vendor", "key", "set", "fake-a", "--value", "sk-refused-6")
	if len(a.Requests()) != before || storedKey(t, srv, "fake-a") != "sk-refused-6" {
		t.Fatalf("vendor key set: %d requests, stored %q", len(a.Requests())-before, storedKey(t, srv, "fake-a"))
	}
	resp, raw := srv.Do(t, "PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-refused-7"}`, core.HeaderReason, "test")
	var ans struct {
		Vendors []string `json:"vendors"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil || !slices.Equal(ans.Vendors, []string{"fake-a", "fake-d"}) ||
		len(a.Requests()) != before || storedKey(t, srv, "fake-a") != "sk-refused-7" {
		t.Fatalf("PUT /admin/v1/secrets/fake-a: %d %s, %d requests", resp.StatusCode, raw, len(a.Requests())-before)
	}
}
