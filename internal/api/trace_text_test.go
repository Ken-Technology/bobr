// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
)

const mediaTrace = "8d1e2f3041526374a5b6c7d8e9fa0b1c" // examples/traces/media.json

// textServer starts bobr with the bootstrap token tok, the slice, bobr.test as a gateway host and spans kept 3650
// days (the fixtures' spans start on 2026-01-01), and posts the named fixtures of examples/traces.
func textServer(t *testing.T, files []string, tweaks ...func(*api.Parts)) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t, append([]func(*api.Parts){func(p *api.Parts) { p.BootstrapToken = "tok" }}, tweaks...)...)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	for _, f := range files {
		b, err := os.ReadFile("../../examples/traces/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(b)); resp.StatusCode != http.StatusOK {
			t.Fatalf("post %s: %d %s", f, resp.StatusCode, body)
		}
	}
	return srv
}

// otherProjectKey creates project other and answers its admin key.
func otherProjectKey(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, body)
	}
	key, _ := decode(t, body)["key"].(string)
	return key
}

// spanDetail is GET /admin/v1/traces/{trace_id}/spans/{span_id} with the key, each field as raw JSON.
func spanDetail(t *testing.T, srv *servertest.Server, key, trace, span string) map[string]json.RawMessage {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+trace+"/spans/"+span, "", "Authorization", "Bearer "+key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("span %s: %d %s", span, resp.StatusCode, body)
	}
	var v map[string]json.RawMessage
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// fixtureSHA is the test.expected_sha256 attribute of a fixture's first span.
func fixtureSHA(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../examples/traces/" + name)
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(b), `"test.expected_sha256"`)
	if i < 0 {
		t.Fatalf("%s has no test.expected_sha256", name)
	}
	var kv struct {
		Value struct {
			StringValue string `json:"stringValue"`
		} `json:"value"`
	}
	start := strings.LastIndex(string(b[:i]), "{")
	if json.NewDecoder(strings.NewReader(string(b[start:]))).Decode(&kv) != nil || len(kv.Value.StringValue) != 64 {
		t.Fatalf("%s has no test.expected_sha256", name)
	}
	return kv.Value.StringValue
}

// Acceptance step 3: each span of agent-run.json answers its text: S3 in the span shape, S5 with its exception and
// status message, S2 as its call's capture, S6 none.
func TestGetSpan(t *testing.T) {
	srv := textServer(t, []string{"agent-run.json"})
	read := rolesKeys(t, srv)[core.RoleRead]

	s3 := spanDetail(t, srv, read, agentTrace, "00f067aa0ba90202")
	var keys []string
	for k := range s3 {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"input", "media", "output", "span", "text_format", "truncated"}) {
		t.Fatalf("keys %v", keys)
	}
	if string(s3["text_format"]) != `"span"` || string(s3["input"]) != `{"gen_ai.tool.call.arguments":{"order_id":"1234"}}` ||
		string(s3["output"]) != `{"gen_ai.tool.call.result":{"status":"shipped"}}` || string(s3["truncated"]) != "false" ||
		string(s3["media"]) != "[]" {
		t.Errorf("S3: %s", mustJSON(t, s3))
	}
	var span core.SpanRecord
	if err := json.Unmarshal(s3["span"], &span); err != nil || span.SpanID != "00f067aa0ba90202" || span.TraceID != agentTrace ||
		!span.HasText || span.Name != "execute_tool lookup_order" {
		t.Errorf("S3's span: %v %s", err, s3["span"])
	}
	if s1 := spanDetail(t, srv, read, agentTrace, "b7ad6b7169203331"); string(s1["input"]) != `{"bobr.input":"Where is order 1234?"}` ||
		string(s1["output"]) != `{"bobr.output":"Order 1234 ships today."}` {
		t.Errorf("S1: %s", mustJSON(t, s1))
	}

	s5 := spanDetail(t, srv, read, agentTrace, "00f067aa0ba90204")
	var out struct {
		StatusMessage string `json:"status_message"`
		Exceptions    []struct {
			Type, Message string
		} `json:"exceptions"`
	}
	if err := json.Unmarshal(s5["output"], &out); err != nil || out.StatusMessage != "refund not allowed" || len(out.Exceptions) != 1 ||
		out.Exceptions[0].Message != "refund not allowed for order 1234" || out.Exceptions[0].Type != "PermissionDenied" {
		t.Errorf("S5: %v %s", err, mustJSON(t, s5))
	}

	// S2 answers its call's capture, as GET /admin/v1/calls/{call_id}/capture does.
	s2 := spanDetail(t, srv, read, agentTrace, "00f067aa0ba90201")
	var s2span core.SpanRecord
	if err := json.Unmarshal(s2["span"], &s2span); err != nil || s2span.CallID == "" {
		t.Fatalf("S2's span: %v %s", err, s2["span"])
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+s2span.CallID+"/capture", "", "Authorization", "Bearer "+read)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("capture: %d %s", resp.StatusCode, body)
	}
	var capture struct {
		Request   json.RawMessage `json:"request"`
		Response  json.RawMessage `json:"response"`
		Truncated json.RawMessage `json:"truncated"`
	}
	if err := json.Unmarshal(body, &capture); err != nil {
		t.Fatal(err)
	}
	if string(s2["text_format"]) != `"call"` || string(s2["input"]) != string(capture.Request) ||
		string(s2["output"]) != string(capture.Response) || string(s2["truncated"]) != string(capture.Truncated) ||
		!strings.Contains(string(capture.Request), "Where is order 1234?") {
		t.Errorf("S2: %s\ncapture %s", mustJSON(t, s2), body)
	}

	if s6 := spanDetail(t, srv, read, agentTrace, "00f067aa0ba90205"); string(s6["text_format"]) != `"none"` ||
		string(s6["input"]) != "null" || string(s6["output"]) != "null" || string(s6["media"]) != "[]" || string(s6["truncated"]) != "false" {
		t.Errorf("S6: %s", mustJSON(t, s6))
	}
}

// A bad trace or span id is 400; a span that is not stored, or another project's, is 404.
func TestGetSpanErrors(t *testing.T) {
	srv := textServer(t, []string{"agent-run.json"})
	keys := rolesKeys(t, srv)
	read := keys[core.RoleRead]
	const badTrace, badSpan = "trace_id must be 32 lowercase hex characters, not all zeros",
		"span_id must be 16 lowercase hex characters, not all zeros"
	for path, msg := range map[string]string{
		"/admin/v1/traces/0AF7651916CD43DD8448EB211C80319C/spans/00f067aa0ba90202": badTrace,
		"/admin/v1/traces/00000000000000000000000000000000/spans/00f067aa0ba90202": badTrace,
		"/admin/v1/traces/0af7651916cd43dd/spans/00f067aa0ba90202":                 badTrace,
		"/admin/v1/traces/" + agentTrace + "/spans/0000000000000000":               badSpan,
		"/admin/v1/traces/" + agentTrace + "/spans/00F067AA0BA90202":               badSpan,
		"/admin/v1/traces/" + agentTrace + "/spans/00f067aa0ba9020":                badSpan,
	} {
		resp, body := srv.Do(t, "GET", path, "", "Authorization", "Bearer "+read)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", msg)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+agentTrace+"/spans/00f067aa0ba902ff", "", "Authorization", "Bearer "+read)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "span 00f067aa0ba902ff of trace "+agentTrace+" is not stored")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+agentTrace+"/spans/00f067aa0ba90202", "",
		"Authorization", "Bearer "+otherProjectKey(t, srv))
	wantError(t, resp, body, http.StatusNotFound, "not_found", "span 00f067aa0ba90202 of trace "+agentTrace+" is not stored")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+agentTrace+"/spans/00f067aa0ba90202", "", "Authorization", "Bearer "+keys[core.RoleCall])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// Acceptance step 20: media.json's image is named in the span's text and answers as image/png bytes with the
// fixture's SHA-256, to a read key of its project only.
func TestGetMedia(t *testing.T) {
	srv := textServer(t, []string{"media.json"})
	read := rolesKeys(t, srv)[core.RoleRead]
	m1 := spanDetail(t, srv, read, mediaTrace, "5d00000000000001")
	var media []string
	if err := json.Unmarshal(m1["media"], &media); err != nil || len(media) != 1 || !core.ValidID(media[0]) {
		t.Fatalf("M1's media: %v %s", err, m1["media"])
	}
	id := media[0]
	if want := `{"bobr.input":{"image":"` + traces.MediaToken("image/png", id) + `"}}`; string(m1["input"]) != want ||
		string(m1["text_format"]) != `"span"` || string(m1["output"]) != "null" {
		t.Fatalf("M1: %s, want input %s", mustJSON(t, m1), want)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/media/"+id, "", "Authorization", "Bearer "+read)
	sum := sha256.Sum256(body)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" ||
		hex.EncodeToString(sum[:]) != fixtureSHA(t, "media.json") || resp.Header.Get("Content-Disposition") != "" {
		t.Fatalf("media: %d %s, %d bytes", resp.StatusCode, resp.Header, len(body))
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/media/"+id, "", "Authorization", "Bearer "+otherProjectKey(t, srv))
	wantError(t, resp, body, http.StatusNotFound, "not_found", "media "+id+" does not exist")
	resp, body = srv.Do(t, "GET", "/admin/v1/media/"+id, "", "Authorization", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/media/not-a-uuid", "", "Authorization", "Bearer "+read)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "media not-a-uuid does not exist")

	// An item with no bytes yet, an expired item and one whose bytes do not open.
	ctx := context.Background()
	put := func(sum string, exp time.Time, sealed []byte) string {
		t.Helper()
		id, _, err := srv.Store.PutMedia(ctx, core.TraceMedia{Project: srv.Project, ContentType: "image/png", Size: 1,
			SHA256: strings.Repeat(sum, 64), Source: core.MediaSourceUpload, ExpiresAt: exp}, sealed)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	pending := put("a", time.Now().Add(time.Hour), nil)
	resp, body = srv.Do(t, "GET", "/admin/v1/media/"+pending, "", "Authorization", "Bearer "+read)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "media "+pending+" has no bytes yet")
	sealed, err := srv.Parts.TraceMedia.Seal([]byte("x"), traces.MediaAAD(srv.Project, strings.Repeat("b", 64)))
	if err != nil {
		t.Fatal(err)
	}
	expired := put("b", time.Now().Add(-time.Second), sealed)
	resp, body = srv.Do(t, "GET", "/admin/v1/media/"+expired, "", "Authorization", "Bearer "+read)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "media "+expired+" does not exist")
	moved := put("c", time.Now().Add(time.Hour), sealed) // sealed for SHA-256 bbb..., stored under ccc...
	resp, body = srv.Do(t, "GET", "/admin/v1/media/"+moved, "", "Authorization", "Bearer "+read)
	wantError(t, resp, body, http.StatusInternalServerError, "internal", "the media cannot be decrypted")

	// With no media box the route is not built.
	off := servertest.Start(t, func(p *api.Parts) { p.TraceMedia = nil })
	resp, body = off.Do(t, "GET", "/admin/v1/media/"+id, "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "GET /admin/v1/media/{id} is not built yet")
}

// Security rule: an item whose type a browser could run (text/html, image/svg+xml) is answered as an attachment;
// every answer is nosniff and sandboxed.
func TestGetMediaHeaders(t *testing.T) {
	srv := servertest.Start(t)
	read := rolesKeys(t, srv)[core.RoleRead]
	for i, c := range []struct {
		contentType string
		attachment  bool
	}{{"text/html", true}, {"image/svg+xml", true}, {"image/png", false}, {"audio/wav", false}, {"application/pdf", true}} {
		data := []byte("<svg onload=alert(1)>" + c.contentType)
		sum := sha256.Sum256(data)
		hexSum := hex.EncodeToString(sum[:])
		sealed, err := srv.Parts.TraceMedia.Seal(data, traces.MediaAAD(srv.Project, hexSum))
		if err != nil {
			t.Fatal(err)
		}
		id, _, err := srv.Store.PutMedia(context.Background(), core.TraceMedia{Project: srv.Project, ContentType: c.contentType,
			Size: int64(len(data)), SHA256: hexSum, Source: core.MediaSourceDataURI, ExpiresAt: time.Now().Add(time.Hour)}, sealed)
		if err != nil {
			t.Fatal(err)
		}
		resp, body := srv.Do(t, "GET", "/admin/v1/media/"+id, "", "Authorization", "Bearer "+read)
		want := http.Header{"Content-Type": {c.contentType}, "X-Content-Type-Options": {"nosniff"}, "Content-Security-Policy": {"sandbox"}}
		if c.attachment {
			want["Content-Disposition"] = []string{"attachment"}
		}
		got := http.Header{}
		for k := range want {
			got[k] = resp.Header.Values(k)
		}
		if resp.StatusCode != http.StatusOK || string(body) != string(data) || !reflect.DeepEqual(got, want) ||
			(!c.attachment && resp.Header.Get("Content-Disposition") != "") {
			t.Errorf("item %d (%s): %d %v, want %v", i, c.contentType, resp.StatusCode, resp.Header, want)
		}
	}
	// A 404 is sandboxed and nosniff too.
	resp, _ := srv.Do(t, "GET", "/admin/v1/media/"+core.NewID(), "", "Authorization", "Bearer "+read)
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		resp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("404: %d %v", resp.StatusCode, resp.Header)
	}
}
