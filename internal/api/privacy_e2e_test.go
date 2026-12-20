// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// privSlice is the slice of acceptance step 1: vendors fake-a (no claims), fake-z (zdr and no-training on the
// account, eu-west-1, key op-z) and fake-r (zdr and no-training on request, us, key op-r); models private-1
// (fake-a, fake-z) and mixed-1 (fake-a, fake-r); operations support.private and support.mixed in group support.
type privSlice struct {
	srv     *servertest.Server
	a, z, r *fakevendor.Vendor
}

const privChat = `{"model":"small-1","messages":[{"role":"user","content":"Where is my order?"}]}`

// addPrivVendor adds an openai vendor on a new fake vendor with key, and answers the fake.
func addPrivVendor(t *testing.T, srv *servertest.Server, name, key, adapter string) *fakevendor.Vendor {
	t.Helper()
	v := fakevendor.Start(t)
	base := v.URL + "/v1"
	if adapter == "anthropic" {
		base = v.URL
	}
	srv.MustCLI(t, "vendor", "add", name, "--adapter", adapter, "--base-url", base)
	srv.MustCLI(t, "vendor", "key", "set", name, "--value", key)
	v.Key = key
	return v
}

func newPrivSlice(t *testing.T) *privSlice {
	t.Helper()
	s := &privSlice{srv: servertest.Start(t), a: fakevendor.Start(t)}
	s.srv.RegisterSlice(t, s.a, nil)
	s.z = addPrivVendor(t, s.srv, "fake-z", "op-z", "openai")
	s.r = addPrivVendor(t, s.srv, "fake-r", "op-r", "openai")
	s.srv.MustCLI(t, "set", "vendor", "fake-z", "--patch",
		`{"privacy":{"zdr":"account","no_training":"account","regions":["eu-west-1"],"evidence":"test DPA, section 4"}}`, "--reason", "test")
	s.srv.MustCLI(t, "set", "vendor", "fake-r", "--patch",
		`{"privacy":{"zdr":"request","no_training":"request","regions":["us"],"request":{"body":{"zdr":true,"data_collection":"deny"}}}}`,
		"--reason", "zero retention on request")
	s.srv.MustCLI(t, "model", "add", "private-1", "--tier", "fake-a", "--tier", "fake-z")
	s.srv.MustCLI(t, "model", "add", "mixed-1", "--tier", "fake-a", "--tier", "fake-r")
	s.srv.MustCLI(t, "op", "add", "support.private", "--group", "support", "--model", "private-1")
	s.srv.MustCLI(t, "op", "add", "support.mixed", "--group", "support", "--model", "mixed-1")
	return s
}

// call posts a chat call of op for tenant, with header name, value pairs.
func (s *privSlice) call(t *testing.T, op, tenant string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return s.srv.Do(t, "POST", "/v1/chat/completions", privChat, append([]string{core.HeaderOperation, op, core.HeaderTenant, tenant}, header...)...)
}

// lastPrivBody is the JSON body of the last request v received.
func lastPrivBody(t *testing.T, v *fakevendor.Vendor) map[string]any {
	t.Helper()
	reqs := v.Requests()
	if len(reqs) == 0 {
		t.Fatal("the fake vendor got no request")
	}
	return decode(t, reqs[len(reqs)-1].Body)
}

// onlyRow is the one row of a call.
func onlyRow(t *testing.T, srv *servertest.Server, resp *http.Response) core.CallRow {
	t.Helper()
	rows := rowsOf(t, srv, resp)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want one", rows)
	}
	return rows[0]
}

func TestPrivacyVendorEvidenceRequired(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	addPrivVendor(t, srv, "fake-z", "op-z", "openai")
	_, stderr, code := srv.CLI(t, "set", "vendor", "fake-z", "--patch",
		`{"privacy":{"zdr":"account","no_training":"account","regions":["eu-west-1"]}}`, "--reason", "test")
	if code != 5 || !strings.Contains(stderr, "error: invalid") || !strings.Contains(stderr, "evidence") {
		t.Fatalf("a claim with no evidence: exit %d, stderr %q", code, stderr)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-z", "")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "spec", "privacy") != nil {
		t.Fatalf("the refused write changed the vendor: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "set", "vendor", "fake-z", "--patch",
		`{"privacy":{"zdr":"account","no_training":"account","regions":["eu-west-1"],"evidence":"test DPA, section 4"}}`, "--reason", "test")
	_, body = srv.Do(t, "GET", "/admin/v1/objects/vendor/fake-z", "")
	if at(decode(t, body), "spec", "privacy", "evidence") != "test DPA, section 4" {
		t.Fatalf("the vendor after the write: %s", body)
	}
	// A claim may not replace the key header.
	_, stderr, code = srv.CLI(t, "set", "vendor", "fake-z", "--patch",
		`{"privacy":{"zdr":"request","request":{"headers":{"Authorization":"Bearer x"}}}}`, "--reason", "test")
	if code != 5 || !strings.Contains(stderr, "must not set Authorization") {
		t.Fatalf("a request header naming the key: exit %d, stderr %q", code, stderr)
	}
}

// TestPrivacyRoutesToMeetingVendor is acceptance steps 1 and 2.
func TestPrivacyRoutesToMeetingVendor(t *testing.T) {
	s := newPrivSlice(t)
	resp, body := s.call(t, "support.private", "t1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderPrivacy) != "" {
		t.Fatalf("a plain call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if row := onlyRow(t, s.srv, resp); row.Privacy != "" || row.PrivacyMet {
		t.Fatalf("a plain call's row: privacy %q, met %v", row.Privacy, row.PrivacyMet)
	}

	seenA := len(s.a.Requests())
	resp, body = s.call(t, "support.private", "t1", core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" || resp.Header.Get(core.HeaderPrivacy) != "zdr" {
		t.Fatalf("a zdr call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if got := len(s.a.Requests()); got != seenA {
		t.Fatalf("fake-a got %d more requests", got-seenA)
	}
	reqs := s.z.Requests()
	if last := reqs[len(reqs)-1]; last.Header.Get("Authorization") != "Bearer op-z" {
		t.Fatalf("the request at fake-z carried %q", last.Header.Get("Authorization"))
	}
	if b := lastPrivBody(t, s.z); b["zdr"] != nil {
		t.Fatalf("an account claim sent request fields: %v", b)
	}
	row := onlyRow(t, s.srv, resp)
	if row.Privacy != "zdr" || !row.PrivacyMet || !row.Sensitive || row.FellBack || row.Vendor != "fake-z" {
		t.Fatalf("the zdr call's row: %+v", row)
	}
	resp, body = s.srv.Do(t, "GET", "/admin/v1/calls/"+resp.Header.Get(core.HeaderCallID)+"/capture", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the capture of a zdr call: %d %s", resp.StatusCode, body)
	}
}

// TestPrivacyRequestFieldsOnlyWhenNeeded is acceptance step 3.
func TestPrivacyRequestFieldsOnlyWhenNeeded(t *testing.T) {
	s := newPrivSlice(t)
	resp, body := s.call(t, "support.mixed", "t1", core.HeaderPrivacy, "zdr, no-training")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-r" ||
		resp.Header.Get(core.HeaderPrivacy) != "zdr, no-training" {
		t.Fatalf("a zdr, no-training call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if b := lastPrivBody(t, s.r); b["zdr"] != true || b["data_collection"] != "deny" {
		t.Fatalf("the body at fake-r: %v", b)
	}

	// fake-r alone, with no requirement: none of the fields.
	s.srv.MustCLI(t, "model", "add", "ronly-1", "--tier", "fake-r")
	s.srv.MustCLI(t, "op", "add", "support.ronly", "--group", "support", "--model", "ronly-1")
	resp, body = s.call(t, "support.ronly", "t1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-r" {
		t.Fatalf("a plain call on fake-r: %d %s", resp.StatusCode, body)
	}
	if b := lastPrivBody(t, s.r); b["zdr"] != nil || b["data_collection"] != nil {
		t.Fatalf("a call with no requirement got the request fields: %v", b)
	}

	// A claim's request headers go only when needed, and never replace the key.
	h := addPrivVendor(t, s.srv, "fake-h", "op-h", "openai")
	s.srv.MustCLI(t, "set", "vendor", "fake-h", "--patch",
		`{"privacy":{"zdr":"request","request":{"headers":{"X-Privacy-Mode":"zdr"}}}}`, "--reason", "test")
	s.srv.MustCLI(t, "model", "add", "honly-1", "--tier", "fake-h")
	s.srv.MustCLI(t, "op", "add", "support.honly", "--group", "support", "--model", "honly-1")
	for _, c := range []struct {
		header []string
		want   string
	}{{[]string{core.HeaderPrivacy, "zdr"}, "zdr"}, {nil, ""}} {
		resp, body = s.call(t, "support.honly", "t1", c.header...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("fake-h %v: %d %s", c.header, resp.StatusCode, body)
		}
		reqs := h.Requests()
		last := reqs[len(reqs)-1]
		if last.Header.Get("X-Privacy-Mode") != c.want || last.Header.Get("Authorization") != "Bearer op-h" {
			t.Fatalf("fake-h %v: headers %v", c.header, last.Header)
		}
	}
	// A vendor whose key goes in its own header: a request header of that name never replaces the key.
	k := fakevendor.Start(t)
	k.Key = "op-k"
	s.srv.MustCLI(t, "vendor", "add", "fake-k", "--adapter", "openai", "--base-url", k.URL+"/v1", "--key-header", "api-key")
	s.srv.MustCLI(t, "vendor", "key", "set", "fake-k", "--value", "op-k")
	s.srv.MustCLI(t, "set", "vendor", "fake-k", "--patch",
		`{"privacy":{"zdr":"request","request":{"headers":{"api-key":"not-the-key","X-Privacy-Mode":"zdr"}}}}`, "--reason", "test")
	s.srv.MustCLI(t, "model", "add", "konly-1", "--tier", "fake-k")
	s.srv.MustCLI(t, "op", "add", "support.konly", "--group", "support", "--model", "konly-1")
	resp, body = s.call(t, "support.konly", "t1", core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-k" {
		t.Fatalf("fake-k zdr: %d %s", resp.StatusCode, body)
	}
	if reqs := k.Requests(); len(reqs) != 1 || reqs[0].Header.Get("api-key") != "op-k" || reqs[0].Header.Get("X-Privacy-Mode") != "zdr" {
		t.Fatalf("fake-k got %+v, want one request with the key op-k in api-key", reqs)
	}

	// resolve shows the request fields only with a requirement.
	stdout := s.srv.MustCLI(t, "resolve", "--op", "support.mixed", "--json")
	if strings.Contains(stdout, `"send"`) {
		t.Fatalf("resolve with no requirement holds send: %s", stdout)
	}
	stdout = s.srv.MustCLI(t, "resolve", "--op", "support.mixed", "--privacy", "zdr", "--json")
	var res core.Resolved
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Model.Route) != 1 || len(res.Model.Route[0].Vendors) != 1 || res.Model.Route[0].Vendors[0].Vendor != "fake-r" ||
		res.Model.Route[0].Vendors[0].Send == nil || !res.NoDirectFallback ||
		len(res.Dropped) != 1 || res.Dropped[0] != (core.RouteDrop{Vendor: "fake-a", Reason: "zdr: not declared"}) {
		t.Fatalf("resolve --privacy zdr: %s", stdout)
	}
}

// TestPrivacyFailsClosedE2E is acceptance step 4.
func TestPrivacyFailsClosedE2E(t *testing.T) {
	s := newPrivSlice(t)
	seenA, seenR := len(s.a.Requests()), len(s.r.Requests())
	resp, body := s.call(t, "support.mixed", "t1", core.HeaderPrivacy, "region=eu")
	v := decode(t, body)
	msg, _ := at(v, "error", "message").(string)
	if resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != "privacy_unmet" ||
		!strings.Contains(msg, "fake-a (region: none declared)") || !strings.Contains(msg, "fake-r (region: us is not in eu)") {
		t.Fatalf("region=eu: %d %s", resp.StatusCode, body)
	}
	if len(s.a.Requests()) != seenA || len(s.r.Requests()) != seenR {
		t.Fatal("a vendor got a request")
	}
	row := onlyRow(t, s.srv, resp)
	if row.Status != "refused" || row.ErrorKind != core.ErrPrivacy || row.Privacy != "region=eu" || row.PrivacyMet {
		t.Fatalf("the refused row: %+v", row)
	}

	// The Anthropic route answers in its own shape.
	resp, body = s.srv.Do(t, "POST", "/v1/messages", `{"model":"mixed-1","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
		"Authorization", "", "x-api-key", s.srv.AdminKey, "anthropic-version", "2023-06-01",
		core.HeaderOperation, "support.mixed", core.HeaderPrivacy, "region=eu")
	v = decode(t, body)
	if resp.StatusCode != http.StatusBadRequest || at(v, "type") != "error" || at(v, "error", "type") != "invalid_request_error" ||
		!strings.Contains(at(v, "error", "message").(string), "no vendor of model mixed-1 meets region=eu") {
		t.Fatalf("messages: %d %s", resp.StatusCode, body)
	}
	// The native route answers code privacy_unmet with kind privacy.
	resp, body = s.srv.Do(t, "POST", "/v1/calls", `{"operation":"support.mixed",`+
		`"request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]},"privacy":{"regions":["eu"]}}`)
	v = decode(t, body)
	if resp.StatusCode != http.StatusBadRequest || at(v, "error", "code") != "privacy_unmet" || at(v, "error", "kind") != "privacy" {
		t.Fatalf("native: %d %s", resp.StatusCode, body)
	}
	if len(s.a.Requests()) != seenA || len(s.r.Requests()) != seenR {
		t.Fatal("a vendor got a request")
	}

	// The CLI line of acceptance step 4.
	_, stderr, code := s.srv.CLI(t, "resolve", "--op", "support.mixed", "--privacy", "region=eu", "--explain")
	want := "error: privacy_unmet: no vendor of model mixed-1 meets region=eu: fake-a (region: none declared), fake-r (region: us is not in eu)\n"
	if code != 5 || stderr != want {
		t.Fatalf("resolve --privacy region=eu --explain: exit %d, stderr %q, want %q", code, stderr, want)
	}
}

func TestPrivacyBadHeader(t *testing.T) {
	s := newPrivSlice(t)
	seenA, seenR := len(s.a.Requests()), len(s.r.Requests())
	resp, body := s.call(t, "support.mixed", "t1", core.HeaderPrivacy, "zdr, bogus")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" ||
		!strings.Contains(string(body), `unknown item \"bogus\"`) {
		t.Fatalf("zdr, bogus: %d %s", resp.StatusCode, body)
	}
	if row := onlyRow(t, s.srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrBadRequest {
		t.Fatalf("the row: %+v", row)
	}
	if len(s.a.Requests()) != seenA || len(s.r.Requests()) != seenR {
		t.Fatal("a vendor got a request")
	}
}

func TestPrivacyNativeBody(t *testing.T) {
	s := newPrivSlice(t)
	native := func(privacy string, header ...string) (*http.Response, []byte) {
		t.Helper()
		return s.srv.Do(t, "POST", "/v1/calls", `{"operation":"support.private",`+
			`"request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]},"privacy":`+privacy+`}`, header...)
	}
	resp, body := native(`{"zdr":true}`)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "vendor") != "fake-z" || resp.Header.Get(core.HeaderPrivacy) != "zdr" {
		t.Fatalf("native zdr: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	// The same requirement in the header and the body is fine; a different one is refused.
	if resp, body = native(`{"zdr":true}`, core.HeaderPrivacy, "zdr"); resp.StatusCode != http.StatusOK {
		t.Fatalf("the same in both: %d %s", resp.StatusCode, body)
	}
	resp, body = native(`{"zdr":true}`, core.HeaderPrivacy, "no-training")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" ||
		!strings.Contains(string(body), "privacy is set in the body and in X-Bobr-Privacy with different values") {
		t.Fatalf("body and header differ: %d %s", resp.StatusCode, body)
	}
	// A bad header is refused even with a body requirement.
	if resp, body = native(`{"zdr":true}`, core.HeaderPrivacy, "zdr, bogus"); resp.StatusCode != http.StatusBadRequest ||
		at(decode(t, body), "error", "code") != "invalid" {
		t.Fatalf("a bad header with a body requirement: %d %s", resp.StatusCode, body)
	}
	resp, body = native(`{"regions":["EU"]}`)
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
		t.Fatalf("region EU: %d %s", resp.StatusCode, body)
	}
	// A comma inside a body label never becomes more header items: not another allowed region, not zdr.
	seenA, seenZ := len(s.a.Requests()), len(s.z.Requests())
	for _, privacy := range []string{`{"regions":["eu,region=us"]}`, `{"regions":["eu,zdr"]}`} {
		resp, body = native(privacy)
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" ||
			!strings.Contains(string(body), "privacy.regions") || resp.Header.Get(core.HeaderPrivacy) != "" {
			t.Fatalf("privacy %s: %d %v %s", privacy, resp.StatusCode, resp.Header, body)
		}
	}
	if len(s.a.Requests()) != seenA || len(s.z.Requests()) != seenZ {
		t.Fatal("a vendor got a request for a body region holding a comma")
	}
}

func TestPrivacyOperationAndOverrideNarrow(t *testing.T) {
	s := newPrivSlice(t)
	s.srv.MustCLI(t, "op", "set", "support.private", "--privacy", "zdr", "--reason", "zero retention for this operation")
	s.srv.MustCLI(t, "override", "add", "eu-tenant", "--tenant", "t-eu", "--group", "support", "--privacy", "region=eu")

	resp, body := s.call(t, "support.private", "t1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" || resp.Header.Get(core.HeaderPrivacy) != "zdr" {
		t.Fatalf("t1: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if row := onlyRow(t, s.srv, resp); row.Privacy != "zdr" || !row.PrivacyMet {
		t.Fatalf("t1's row: privacy %q, met %v", row.Privacy, row.PrivacyMet)
	}
	resp, body = s.call(t, "support.private", "t-eu")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" || resp.Header.Get(core.HeaderPrivacy) != "zdr, region=eu" {
		t.Fatalf("t-eu: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	resp, body = s.call(t, "support.mixed", "t-eu", core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "privacy_unmet" {
		t.Fatalf("support.mixed for t-eu: %d %s", resp.StatusCode, body)
	}
	// --privacy none clears the operation's requirement.
	s.srv.MustCLI(t, "op", "set", "support.private", "--privacy", "none", "--reason", "test")
	if resp, _ = s.call(t, "support.private", "t1"); resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderPrivacy) != "" {
		t.Fatalf("after --privacy none: %v", resp.Header)
	}
}

func TestPrivacyStreamHeader(t *testing.T) {
	s := newPrivSlice(t)
	resp, body := s.srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Where is my order?"}]}`,
		core.HeaderOperation, "support.private", core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderPrivacy) != "zdr" || resp.Header.Get(core.HeaderVendor) != "fake-z" ||
		!strings.Contains(string(body), "data: [DONE]") {
		t.Fatalf("a streamed zdr call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
}

func TestPrivacyEmbeddings(t *testing.T) {
	s := newPrivSlice(t)
	s.srv.MustCLI(t, "model", "add", "embed-r", "--tier", "fake-r", "--type", "embedding")
	s.srv.MustCLI(t, "op", "add", "docs.embed", "--group", "support", "--type", "embedding", "--model", "embed-r")
	for _, c := range []struct {
		header []string
		want   any
	}{{[]string{core.HeaderPrivacy, "zdr"}, true}, {nil, nil}} {
		resp, body := s.srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-r","input":["first text"]}`,
			append([]string{core.HeaderOperation, "docs.embed"}, c.header...)...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("embeddings %v: %d %s", c.header, resp.StatusCode, body)
		}
		if b := lastPrivBody(t, s.r); b["zdr"] != c.want || b["model"] != "embed-r" {
			t.Fatalf("embeddings %v: the body at fake-r: %v", c.header, b)
		}
	}
}

func TestPrivacyAnthropicVendor(t *testing.T) {
	s := newPrivSlice(t)
	ra := addPrivVendor(t, s.srv, "fake-ra", "op-ra", "anthropic")
	s.srv.MustCLI(t, "set", "vendor", "fake-ra", "--patch", `{"privacy":{"zdr":"request","request":{"body":{"zdr":true}}}}`, "--reason", "test")
	s.srv.MustCLI(t, "model", "add", "anth-1", "--tier", "fake-ra")
	s.srv.MustCLI(t, "op", "add", "support.anth", "--group", "support", "--model", "anth-1")
	for _, c := range []struct {
		header []string
		want   any
	}{{[]string{core.HeaderPrivacy, "zdr"}, true}, {nil, nil}} {
		resp, body := s.call(t, "support.anth", "t1", c.header...)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-ra" {
			t.Fatalf("anthropic %v: %d %s", c.header, resp.StatusCode, body)
		}
		if b := lastPrivBody(t, ra); b["zdr"] != c.want {
			t.Fatalf("anthropic %v: the body at fake-ra: %v", c.header, b)
		}
	}
}

func TestResolvePrivacy(t *testing.T) {
	s := newPrivSlice(t)
	resp, body := s.srv.Do(t, "GET", "/admin/v1/resolve?operation=support.mixed&privacy=zdr", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve zdr: %d %s", resp.StatusCode, body)
	}
	var res core.Resolved
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Model.Route) != 1 || len(res.Model.Route[0].Vendors) != 1 || res.Model.Route[0].Vendors[0].Vendor != "fake-r" ||
		res.Model.Route[0].Vendors[0].Send == nil || !res.NoDirectFallback || res.Privacy.String() != "zdr" {
		t.Fatalf("resolve zdr: %s", body)
	}
	dropped, _ := json.Marshal(res.Dropped)
	if string(dropped) != `[{"vendor":"fake-a","reason":"zdr: not declared"}]` {
		t.Fatalf("dropped = %s", dropped)
	}
	if _, ok := res.Vendors["fake-a"]; ok {
		t.Fatalf("vendors holds a dropped vendor: %s", body)
	}

	resp, body = s.srv.Do(t, "GET", "/admin/v1/resolve?operation=support.mixed&privacy="+url.QueryEscape("region=eu"), "")
	wantError(t, resp, body, http.StatusBadRequest, "privacy_unmet",
		"no vendor of model mixed-1 meets region=eu: fake-a (region: none declared), fake-r (region: us is not in eu)")
	resp, body = s.srv.Do(t, "GET", "/admin/v1/resolve?operation=support.mixed&privacy=bogus", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")

	// The human output lists each dropped vendor.
	out := s.srv.MustCLI(t, "resolve", "--op", "support.mixed", "--privacy", "zdr", "--explain")
	if !strings.Contains(out, "vendors fake-r (request fields)\n") || !strings.Contains(out, "dropped fake-a: zdr: not declared\n") {
		t.Fatalf("resolve --explain:\n%s", out)
	}
}

// TestZdrSetsNoSessionCacheKey: bobr adds no prompt-cache key of its own to a sensitive call, whether a zdr
// requirement or the operation's sensitive flag made it so.
func TestZdrSetsNoSessionCacheKey(t *testing.T) {
	s := newPrivSlice(t)
	s.srv.MustCLI(t, "model", "add", "zonly-1", "--tier", "fake-z")
	s.srv.MustCLI(t, "set", "model", "zonly-1", "--patch", `{"capabilities":{"prompt_cache":true}}`, "--reason", "test")
	s.srv.MustCLI(t, "op", "add", "support.zonly", "--group", "support", "--model", "zonly-1")
	s.srv.MustCLI(t, "op", "add", "support.zsens", "--group", "support", "--model", "zonly-1", "--sensitive")
	for _, c := range []struct {
		op      string
		header  []string
		wantKey bool
	}{
		{"support.zonly", nil, true},
		{"support.zonly", []string{core.HeaderPrivacy, "zdr"}, false},
		{"support.zsens", nil, false},
	} {
		resp, body := s.call(t, c.op, "t1", append([]string{core.HeaderSession, "s1"}, c.header...)...)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-z" {
			t.Fatalf("%s %v: %d %s", c.op, c.header, resp.StatusCode, body)
		}
		_, hasKey := lastPrivBody(t, s.z)["prompt_cache_key"]
		if hasKey != c.wantKey {
			t.Errorf("%s %v: prompt_cache_key sent %v, want %v", c.op, c.header, hasKey, c.wantKey)
		}
	}
}

// A claim's body field reaches an openai-adapter vendor even when it is service_tier, which the route does not set
// here; one that sets a field bobr writes to another value is refused before anything is sent. That attempt's row is
// refused and does not say its privacy was met, and with no other vendor that meets zdr the call fails closed.
// A security rule: a call never goes out without a field its vendor's claim relies on.
func TestPrivacyClaimBodyFieldsSentOrRefused(t *testing.T) {
	s := newPrivSlice(t)
	s.srv.MustCLI(t, "set", "vendor", "fake-r", "--patch",
		`{"privacy":{"request":{"body":{"zdr":true,"service_tier":"flex"}}}}`, "--reason", "test: a service tier on request")
	resp, body := s.call(t, "support.mixed", "t1", core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-r" {
		t.Fatalf("a zdr call: %d %s", resp.StatusCode, body)
	}
	if b := lastPrivBody(t, s.r); b["zdr"] != true || b["service_tier"] != "flex" {
		t.Fatalf("the body at fake-r: %v, want zdr and the claim's service_tier", b)
	}

	s.srv.MustCLI(t, "set", "vendor", "fake-r", "--patch", `{"privacy":{"request":{"body":{"zdr":true,"service_tier":null,"model":"other-model"}}}}`,
		"--reason", "test: a claim that contradicts the model")
	seenA, seenR := len(s.a.Requests()), len(s.r.Requests())
	resp, body = s.call(t, "support.mixed", "t1", core.HeaderPrivacy, "zdr")
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("a zdr call on a claim that contradicts the model: %d %s", resp.StatusCode, body)
	}
	if len(s.a.Requests()) != seenA || len(s.r.Requests()) != seenR {
		t.Fatal("a vendor got a request")
	}
	rows := rowsOf(t, s.srv, resp)
	if len(rows) != 1 || rows[0].Vendor != "fake-r" || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrPrivacy ||
		rows[0].PrivacyMet || rows[0].Privacy != "zdr" {
		t.Fatalf("rows %+v, want one refused privacy row at fake-r that does not say privacy_met", rows)
	}
}

// A route entry's body goes out on every request at the entry, with or without a privacy requirement. A claim's body
// fields merge into it, an object key by key, so the vendor gets both; when a leaf both set differs, the attempt is
// refused with kind privacy before anything is sent, and the claim never goes out changed.
func TestRouteEntryBodyMergesWithClaim(t *testing.T) {
	s := newPrivSlice(t)
	s.srv.MustCLI(t, "set", "vendor", "fake-r", "--patch",
		`{"privacy":{"request":{"body":{"zdr":null,"data_collection":null,"provider":{"data_collection":"deny"}}}}}`, "--reason", "test: a nested claim")
	route := func(body string) string {
		return `{"route":[{"vendors":[{"vendor":"fake-r","vendor_model":"small-1","body":` + body + `}]},{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`
	}
	s.srv.MustCLI(t, "set", "model", "mixed-1", "--patch", route(`{"provider":{"ignore":["p1","p2"],"max_price":{"prompt":0.15,"completion":0.5}},"route_hint":"x"}`),
		"--reason", "test: an entry body")

	resp, body := s.call(t, "support.mixed", "t1")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-r" {
		t.Fatalf("a plain call: %d %s", resp.StatusCode, body)
	}
	if b := lastPrivBody(t, s.r); at(b, "provider", "ignore") == nil || at(b, "provider", "data_collection") != nil || b["route_hint"] != "x" {
		t.Fatalf("a plain call's body at fake-r: %v, want the entry's fields and no claim", b)
	}

	resp, body = s.call(t, "support.mixed", "t1", core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-r" {
		t.Fatalf("a zdr call: %d %s", resp.StatusCode, body)
	}
	got, _ := json.Marshal(lastPrivBody(t, s.r)["provider"])
	if want := `{"data_collection":"deny","ignore":["p1","p2"],"max_price":{"completion":0.5,"prompt":0.15}}`; string(got) != want {
		t.Fatalf("a zdr call's provider at fake-r: %s, want %s", got, want)
	}

	s.srv.MustCLI(t, "set", "model", "mixed-1", "--patch", route(`{"provider":{"data_collection":"allow"}}`), "--reason", "test: a body that contradicts the claim")
	seenA, seenR := len(s.a.Requests()), len(s.r.Requests())
	resp, body = s.call(t, "support.mixed", "t1", core.HeaderPrivacy, "zdr")
	if resp.StatusCode == http.StatusOK || len(s.a.Requests()) != seenA || len(s.r.Requests()) != seenR {
		t.Fatalf("a zdr call on a body that contradicts the claim: %d %s, and a vendor got a request", resp.StatusCode, body)
	}
	rows := rowsOf(t, s.srv, resp)
	if len(rows) != 1 || rows[0].Vendor != "fake-r" || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrPrivacy || rows[0].PrivacyMet {
		t.Fatalf("rows %+v, want one refused privacy row at fake-r", rows)
	}
}
