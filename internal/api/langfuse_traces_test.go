// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
)

// The trace the Langfuse tests send: an agent span and a tool span under it, as a Langfuse SDK exports them.
const (
	lfTrace = "a1b2c3d4e5f60718293a4b5c6d7e8f90"
	lfAgent = "1a2b3c4d5e6f7081"
	lfTool  = "1a2b3c4d5e6f7082"
)

// lfAuth is what a Langfuse SDK sends with each request: Basic auth with its public key as the user name and the
// bobr key as the password, and its SDK headers, which bobr ignores. header (name, value pairs) follows them.
func lfAuth(key string, header ...string) []string {
	return append([]string{
		"Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-lf-test:"+key)),
		"X-Langfuse-Sdk-Name", "python",
		"X-Langfuse-Sdk-Version", "3.3.0",
		"X-Langfuse-Public-Key", "pk-lf-test",
		"X-Langfuse-Ingestion-Version", "4",
	}, header...)
}

// lfServer starts bobr and answers it with a call key and a read key.
func lfServer(t *testing.T) (*servertest.Server, string, string) {
	t.Helper()
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	return srv, keys[core.RoleCall], keys[core.RoleRead]
}

// lfExport is lfTrace's two spans as OTLP JSON, the way the Langfuse JS SDK sends them: each with
// langfuse.observation.type, the scope the SDK names.
func lfExport() string {
	start := time.Now().Add(-time.Minute)
	span := func(id, parent, name, typ string) string {
		p := ""
		if parent != "" {
			p = fmt.Sprintf(`"parentSpanId":%q,`, parent)
		}
		return fmt.Sprintf(`{"traceId":%q,"spanId":%q,%s"name":%q,"kind":1,"startTimeUnixNano":"%d","endTimeUnixNano":"%d",`+
			`"attributes":[{"key":"langfuse.observation.type","value":{"stringValue":%q}}],"status":{}}`,
			lfTrace, id, p, name, start.UnixNano(), start.Add(time.Second).UnixNano(), typ)
	}
	return `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"support-bot"}}]},` +
		`"scopeSpans":[{"scope":{"name":"langfuse-sdk","version":"3.3.0"},"spans":[` +
		span(lfAgent, "", "support.reply", "agent") + "," + span(lfTool, lfAgent, "lookup-order", "tool") + `]}]}]}`
}

func spanIDs(spans []core.SpanRecord) []string {
	out := make([]string, len(spans))
	for i, s := range spans {
		out[i] = s.SpanID
	}
	slices.Sort(out)
	return out
}

// The Python SDK sends its spans as gzipped protobuf. They are stored as /otlp/v1/traces stores them: the same
// body sent there after adds no span.
func TestLangfuseOTLPProtobuf(t *testing.T) {
	srv, call, _ := lfServer(t)
	req, err := otlp.DecodeJSON([]byte(lfExport()))
	if err != nil {
		t.Fatal(err)
	}
	pb, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	body := gzipped(t, pb)
	resp, got := srv.Do(t, "POST", "/api/public/otel/v1/traces", body,
		lfAuth(call, "Content-Type", "application/x-protobuf", "Content-Encoding", "gzip")...)
	var answer coltracepb.ExportTraceServiceResponse
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/x-protobuf" ||
		proto.Unmarshal(got, &answer) != nil || answer.GetPartialSuccess() != nil {
		t.Fatalf("POST: %d %q %x", resp.StatusCode, resp.Header.Get("Content-Type"), got)
	}
	if ids := spanIDs(traceSpansOf(t, srv, lfTrace)); !slices.Equal(ids, []string{lfAgent, lfTool}) {
		t.Fatalf("stored spans %v", ids)
	}
	resp, got = srv.Do(t, "POST", "/otlp/v1/traces", body, "Authorization", "Bearer "+call,
		"Content-Type", "application/x-protobuf", "Content-Encoding", "gzip")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /otlp/v1/traces: %d %x", resp.StatusCode, got)
	}
	if spans := traceSpansOf(t, srv, lfTrace); len(spans) != 2 {
		t.Fatalf("after the same body on /otlp/v1/traces: %d spans", len(spans))
	}
}

// The JS SDK sends OTLP JSON.
func TestLangfuseOTLPJSON(t *testing.T) {
	srv, call, _ := lfServer(t)
	resp, got := srv.Do(t, "POST", "/api/public/otel/v1/traces", lfExport(), lfAuth(call, "Content-Type", "application/json")...)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("POST: %d %q %s", resp.StatusCode, resp.Header.Get("Content-Type"), got)
	}
	if ids := spanIDs(traceSpansOf(t, srv, lfTrace)); !slices.Equal(ids, []string{lfAgent, lfTool}) {
		t.Fatalf("stored spans %v", ids)
	}
}

// Security rule: every Langfuse trace route but the upload needs a key, and answers 401 in Langfuse's shape.
func TestLangfuseNeedsKey(t *testing.T) {
	srv, _, _ := lfServer(t)
	for _, pattern := range traceLangfuseRoutes {
		if strings.HasSuffix(pattern, "/upload") {
			continue
		}
		for name, auth := range map[string]string{
			"no key":         "",
			"wrong password": "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-lf-test:"+core.KeyPrefix+"nope")),
		} {
			resp, body := doPattern(t, srv, pattern, "Authorization", auth)
			var v map[string]any
			if resp.StatusCode != http.StatusUnauthorized || json.Unmarshal(body, &v) != nil || len(v) != 2 ||
				v["error"] != "UnauthorizedError" || v["message"] == nil {
				t.Errorf("%s, %s: %d %s, want 401 {message, error: UnauthorizedError}", pattern, name, resp.StatusCode, body)
			}
		}
	}
}

// The Python SDK's auth check reads the project with its organization and metadata.
func TestLangfuseProjects(t *testing.T) {
	srv, call, _ := lfServer(t)
	resp, body := srv.Do(t, "GET", "/api/public/projects", "", lfAuth(call)...)
	want := `{"data":[{"id":"demo","name":"demo","metadata":{},"organization":{"id":"bobr","name":"bobr"}}]}`
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != want {
		t.Fatalf("GET /api/public/projects: %d %s, want %s", resp.StatusCode, body, want)
	}
}

// lfScoreRow is one score of bobr score list.
type lfScoreRow struct {
	Name       string   `json:"name"`
	Value      *float64 `json:"value"`
	Choice     string   `json:"choice"`
	Comment    string   `json:"comment"`
	Source     string   `json:"source"`
	ExternalID string   `json:"external_id"`
	SpanID     string   `json:"span_id"`
}

// lfScoreList is bobr score list --trace trace --json.
func lfScoreList(t *testing.T, srv *servertest.Server, trace string) []lfScoreRow {
	t.Helper()
	var out struct {
		Scores []lfScoreRow `json:"scores"`
	}
	if out2 := srv.MustCLI(t, "score", "list", "--trace", trace, "--json"); json.Unmarshal([]byte(out2), &out) != nil {
		t.Fatalf("score list: %s", out2)
	}
	return out.Scores
}

// postLangfuseScores posts a scores body with the call key.
func postLangfuseScores(t *testing.T, srv *servertest.Server, key, body string) (*http.Response, string) {
	t.Helper()
	resp, got := srv.Do(t, "POST", "/api/public/scores", body, lfAuth(key)...)
	return resp, strings.TrimSpace(string(got))
}

// Acceptance step 20: one score object answers 200 {"id"}; it is an evals score with source feedback and external
// id langfuse:<id>, so posting it again replaces it.
func TestLangfuseScoreObject(t *testing.T) {
	srv, call, _ := lfServer(t)
	postOTLP(t, srv, lfExport())
	score := `{"id":"s-1","traceId":"` + lfTrace + `","observationId":"` + lfTool + `","name":"accuracy","value":%s,"dataType":"NUMERIC"}`
	if resp, got := postLangfuseScores(t, srv, call, fmt.Sprintf(score, "1")); resp.StatusCode != http.StatusOK || got != `{"id":"s-1"}` {
		t.Fatalf("POST: %d %s", resp.StatusCode, got)
	}
	list := lfScoreList(t, srv, lfTrace)
	if len(list) != 1 || list[0].Name != "accuracy" || list[0].Value == nil || *list[0].Value != 1 ||
		list[0].Source != core.ScoreSourceFeedback || list[0].ExternalID != "langfuse:s-1" || list[0].SpanID != lfTool {
		t.Fatalf("score list: %+v", list)
	}
	if resp, got := postLangfuseScores(t, srv, call, fmt.Sprintf(score, "0")); resp.StatusCode != http.StatusOK || got != `{"id":"s-1"}` {
		t.Fatalf("POST again: %d %s", resp.StatusCode, got)
	}
	if list = lfScoreList(t, srv, lfTrace); len(list) != 1 || *list[0].Value != 0 {
		t.Fatalf("after posting again: %+v", list)
	}

	// With no id the answer is the stored score's id.
	resp, got := postLangfuseScores(t, srv, call, `{"traceId":"`+lfTrace+`","name":"resolved","value":1}`)
	var out struct {
		ID string `json:"id"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(got), &out) != nil || !core.ValidID(out.ID) {
		t.Fatalf("no id: %d %s", resp.StatusCode, got)
	}
	resp, got = postLangfuseScores(t, srv, call, `"accuracy"`)
	if resp.StatusCode != http.StatusBadRequest || got != `{"message":"the body must be a score or an array of scores","error":"InvalidRequestError"}` {
		t.Fatalf("a string body: %d %s", resp.StatusCode, got)
	}
}

// A list of scores is 202 when every one was stored, else 207 naming the refused ones, the valid ones stored.
func TestLangfuseScoreBatch(t *testing.T) {
	srv, call, _ := lfServer(t)
	resp, got := postLangfuseScores(t, srv, call, `[`+
		`{"traceId":"`+lfTrace+`","name":"resolved","value":1},`+
		`{"traceId":"`+lfTrace+`","observationId":"`+lfTool+`","name":"correct","value":"yes","dataType":"CATEGORICAL"},`+
		`{"sessionId":"sess-lf","name":"satisfied","value":0.5,"dataType":"NUMERIC","metadata":{"from":"widget"}}]`)
	if resp.StatusCode != http.StatusAccepted || got != `{"message":"Accepted"}` {
		t.Fatalf("three valid: %d %s", resp.StatusCode, got)
	}
	if list := targetScores(t, srv, srv.AdminKey, "/admin/v1/traces/"+lfTrace+"/scores"); scoreNames(list) != "resolved,correct" {
		t.Fatalf("the trace's scores: %+v", list)
	}
	if list := targetScores(t, srv, srv.AdminKey, "/admin/v1/sessions/sess-lf/scores"); scoreNames(list) != "satisfied" {
		t.Fatalf("the session's scores: %+v", list)
	}

	other := "b1b2c3d4e5f60718293a4b5c6d7e8f90"
	resp, got = postLangfuseScores(t, srv, call, `[`+
		`{"traceId":"`+other+`","name":"note","value":"long words","dataType":"TEXT"},`+
		`{"traceId":"`+other+`","name":"accuracy","value":1,"datasetRunId":"run-1"},`+
		`{"observationId":"`+lfTool+`","name":"accuracy","value":1},`+
		`{"traceId":"`+other+`","name":"accuracy","value":1}]`)
	want := `{"accepted":1,"rejected":3,"errors":[` +
		`{"message":"scores[0]: dataType TEXT is not supported: bobr scores are numbers or choices"},` +
		`{"message":"scores[1]: scores on dataset runs are not supported"},` +
		`{"message":"scores[2]: observationId needs traceId"}]}`
	if resp.StatusCode != http.StatusMultiStatus || got != want {
		t.Fatalf("mixed: %d %s, want %s", resp.StatusCode, got, want)
	}
	if list := targetScores(t, srv, srv.AdminKey, "/admin/v1/traces/"+other+"/scores"); len(list) != 1 || list[0].Name != "accuracy" {
		t.Fatalf("the other trace's scores: %+v", list)
	}

	many := make([]string, 101)
	for i := range many {
		many[i] = `{"traceId":"` + lfTrace + `","name":"many","value":1}`
	}
	resp, got = postLangfuseScores(t, srv, call, "["+strings.Join(many, ",")+"]")
	if resp.StatusCode != http.StatusBadRequest || got != `{"message":"send at most 100 scores a request","error":"InvalidRequestError"}` {
		t.Fatalf("101 scores: %d %s", resp.StatusCode, got)
	}
	resp, got = postLangfuseScores(t, srv, call, "["+strings.Join(many[:100], ",")+"]")
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("100 scores: %d %s", resp.StatusCode, got)
	}
	resp, got = postLangfuseScores(t, srv, call, `[`+strings.Repeat(" ", 4<<20)+`]`)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("a body over 4 MiB: %d %s", resp.StatusCode, got)
	}
}

// Each dataType maps to a value or a choice; a value of the wrong kind is refused.
func TestLangfuseScoreTypes(t *testing.T) {
	srv, call, _ := lfServer(t)
	trace := "c1b2c3d4e5f60718293a4b5c6d7e8f90"
	for _, c := range []struct {
		name, fields string
		value        *float64
		choice       string
		problem      string
	}{
		{"numeric", `"value":0.5,"dataType":"NUMERIC"`, ptr(0.5), "", ""},
		{"boolean", `"value":1,"dataType":"BOOLEAN"`, ptr(1.0), "", ""},
		{"boolean-two", `"value":2,"dataType":"BOOLEAN"`, nil, "", "dataType BOOLEAN needs value 0 or 1"},
		{"categorical", `"stringValue":"good","dataType":"CATEGORICAL"`, nil, "good", ""},
		{"untyped-string", `"value":"good"`, nil, "good", ""},
		{"untyped-number", `"value":3`, ptr(3.0), "", ""},
		{"numeric-string", `"value":"0.5","dataType":"NUMERIC"`, nil, "", "dataType NUMERIC needs a number value"},
		{"correction", `"value":"fixed","dataType":"CORRECTION"`, nil, "",
			"dataType CORRECTION is not supported: bobr scores are numbers or choices"},
	} {
		resp, got := postLangfuseScores(t, srv, call, `{"traceId":"`+trace+`","name":"`+c.name+`",`+c.fields+`}`)
		if c.problem != "" {
			if want := `{"message":"` + c.problem + `","error":"InvalidRequestError"}`; resp.StatusCode != http.StatusBadRequest || got != want {
				t.Errorf("%s: %d %s, want 400 %s", c.name, resp.StatusCode, got, want)
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d %s", c.name, resp.StatusCode, got)
		}
	}
	stored := map[string]lfScoreRow{}
	for _, s := range lfScoreList(t, srv, trace) {
		stored[s.Name] = s
	}
	for _, c := range []struct {
		name   string
		value  *float64
		choice string
	}{{"numeric", ptr(0.5), ""}, {"boolean", ptr(1.0), ""}, {"categorical", nil, "good"}, {"untyped-string", nil, "good"},
		{"untyped-number", ptr(3.0), ""}} {
		s, ok := stored[c.name]
		if !ok || (s.Value == nil) != (c.value == nil) || c.value != nil && *s.Value != *c.value || s.Choice != c.choice {
			t.Errorf("%s: stored %+v, want value %v choice %q", c.name, s, c.value, c.choice)
		}
	}
	if len(stored) != 5 {
		t.Errorf("stored %d scores, want 5: %+v", len(stored), stored)
	}
}

func ptr(f float64) *float64 { return &f }

// A score's target problems name Langfuse's fields, not bobr's.
func TestLangfuseScoreTargetNames(t *testing.T) {
	srv, call, _ := lfServer(t)
	for _, c := range []struct{ fields, problem string }{
		{``, "set traceId or sessionId"},
		{`"observationId":"` + lfTool + `",`, "observationId needs traceId"},
		{`"sessionId":"s-1","observationId":"` + lfTool + `",`, "observationId needs traceId"},
		{`"traceId":"` + lfTrace + `","sessionId":"s-1",`, "set traceId or sessionId, not both"},
		{`"traceId":"` + strings.ToUpper(lfTrace) + `",`, "traceId must be 32 lowercase hex characters, not all zeros"},
		{`"traceId":"` + lfTrace + `","observationId":"abc",`, "observationId must be 16 lowercase hex characters, not all zeros"},
		{`"sessionId":"a\nb",`, "sessionId must be at most 256 bytes of valid UTF-8, with no control characters"},
	} {
		resp, got := postLangfuseScores(t, srv, call, `{`+c.fields+`"name":"accuracy","value":1}`)
		if want := `{"message":"` + c.problem + `","error":"InvalidRequestError"}`; resp.StatusCode != http.StatusBadRequest || got != want {
			t.Errorf("%s: %d %s, want 400 %s", c.fields, resp.StatusCode, got, want)
		}
	}
}

// Security rule: a comment on a span posted with bobr.sensitive is dropped; the score is stored.
func TestLangfuseScoreCommentOnSensitiveSpan(t *testing.T) {
	srv, call, _ := lfServer(t)
	trace := "d1b2c3d4e5f60718293a4b5c6d7e8f90"
	postOTLP(t, srv, otlpExport(otlpStep(trace, "2000000000000001", true), otlpStep(trace, "2000000000000002", false)))
	for _, c := range []struct{ span, name string }{{"2000000000000001", "on_sensitive"}, {"2000000000000002", "on_plain"}} {
		resp, got := postLangfuseScores(t, srv, call, `{"traceId":"`+trace+`","observationId":"`+c.span+`","name":"`+c.name+
			`","value":1,"comment":"private words"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", c.name, resp.StatusCode, got)
		}
	}
	comments := map[string]string{}
	for _, s := range targetScores(t, srv, srv.AdminKey, "/admin/v1/traces/"+trace+"/scores") {
		comments[s.Name] = s.Comment
	}
	if c, ok := comments["on_sensitive"]; !ok || c != "" || comments["on_plain"] != "private words" {
		t.Fatalf("comments %q, want none on the sensitive span and the plain span's kept", comments)
	}
}

// An older Python SDK's ingestion batch: score-create events become scores, every other event is refused alone.
func TestLangfuseIngestion(t *testing.T) {
	srv, call, _ := lfServer(t)
	ts := `"timestamp":"2026-11-01T10:00:00.000Z"`
	body := `{"batch":[` +
		`{"id":"ev-1","type":"score-create",` + ts + `,"body":{"id":"s-ing","traceId":"` + lfTrace + `","name":"helpful","value":1}},` +
		`{"id":"ev-2","type":"trace-create",` + ts + `,"body":{"id":"` + lfTrace + `","name":"support.reply"}},` +
		`{"id":"ev-3","type":"generation-create",` + ts + `,"body":{"id":"gen-1","traceId":"` + lfTrace + `","model":"small-1"}}],` +
		`"metadata":{"sdk_name":"python"}}`
	resp, got := srv.Do(t, "POST", "/api/public/ingestion", body, lfAuth(call)...)
	want := `{"successes":[{"id":"ev-1","status":201}],"errors":[` +
		`{"id":"ev-2","status":400,"message":"bobr takes traces over OTLP: use a Langfuse SDK built on OpenTelemetry","error":"InvalidRequestError"},` +
		`{"id":"ev-3","status":400,"message":"bobr takes traces over OTLP: use a Langfuse SDK built on OpenTelemetry","error":"InvalidRequestError"}]}`
	if resp.StatusCode != http.StatusMultiStatus || strings.TrimSpace(string(got)) != want {
		t.Fatalf("batch: %d %s, want %s", resp.StatusCode, got, want)
	}
	if list := lfScoreList(t, srv, lfTrace); len(list) != 1 || list[0].Name != "helpful" || list[0].ExternalID != "langfuse:s-ing" ||
		list[0].Source != core.ScoreSourceFeedback {
		t.Fatalf("stored: %+v", list)
	}

	resp, got = srv.Do(t, "POST", "/api/public/ingestion", `{"batch":[{"id":"ev-4","type":"score-create","body":{"name":"x"}}]}`, lfAuth(call)...)
	if resp.StatusCode != http.StatusMultiStatus || !strings.Contains(string(got), `"successes":[],"errors":[{"id":"ev-4","status":400,"message":"set traceId or sessionId"`) {
		t.Fatalf("a bad score: %d %s", resp.StatusCode, got)
	}

	events := make([]string, 1001)
	for i := range events {
		events[i] = `{"id":"e","type":"trace-create","body":{}}`
	}
	resp, got = srv.Do(t, "POST", "/api/public/ingestion", `{"batch":[`+strings.Join(events, ",")+`]}`, lfAuth(call)...)
	if resp.StatusCode != http.StatusBadRequest ||
		strings.TrimSpace(string(got)) != `{"message":"send at most 1000 events a request","error":"InvalidRequestError"}` {
		t.Fatalf("1001 events: %d %s", resp.StatusCode, got)
	}
	resp, got = srv.Do(t, "POST", "/api/public/ingestion", `{"batch":[`+strings.Join(events[:1000], ",")+`]}`, lfAuth(call)...)
	if resp.StatusCode != http.StatusMultiStatus {
		t.Fatalf("1000 events: %d %s", resp.StatusCode, got)
	}
	resp, got = srv.Do(t, "POST", "/api/public/ingestion", `{"batch":[`+strings.Repeat(" ", 4<<20)+`]}`, lfAuth(call)...)
	if resp.StatusCode != http.StatusRequestEntityTooLarge ||
		strings.TrimSpace(string(got)) != `{"message":"the body is larger than 4 MiB","error":"InvalidRequestError"}` {
		t.Fatalf("a body over 4 MiB: %d %s", resp.StatusCode, got)
	}
}

// lfMediaStart is the body of POST /api/public/media for data on span of lfTrace, as the SDKs send it.
func lfMediaStart(data []byte, span string, length int) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf(`{"traceId":%q,"observationId":%q,"contentType":"image/png","contentLength":%d,"sha256Hash":%q,"field":"input"}`,
		lfTrace, span, length, base64.StdEncoding.EncodeToString(sum[:]))
}

// startMedia posts a media start and answers its media id and upload URL ("" when null).
func startMedia(t *testing.T, srv *servertest.Server, key, body string) (string, string) {
	t.Helper()
	resp, got := srv.Do(t, "POST", "/api/public/media", body, lfAuth(key)...)
	var out struct {
		MediaID   string  `json:"mediaId"`
		UploadURL *string `json:"uploadUrl"`
	}
	var raw map[string]json.RawMessage
	if resp.StatusCode != http.StatusOK || json.Unmarshal(got, &out) != nil || json.Unmarshal(got, &raw) != nil || len(raw) != 2 {
		t.Fatalf("media start: %d %s", resp.StatusCode, got)
	}
	if out.UploadURL == nil {
		return out.MediaID, ""
	}
	return out.MediaID, *out.UploadURL
}

// uploadMedia PUTs data to an upload URL of srv as the SDKs do: no key, its three headers.
func uploadMedia(t *testing.T, srv *servertest.Server, link string, data []byte) (*http.Response, string) {
	t.Helper()
	path, ok := strings.CutPrefix(link, srv.URL)
	if !ok {
		t.Fatalf("the upload URL %s is not on %s", link, srv.URL)
	}
	sum := sha256.Sum256(data)
	resp, got := srv.Do(t, "PUT", path, string(data), "Authorization", "", "Content-Type", "image/png",
		"x-amz-checksum-sha256", base64.StdEncoding.EncodeToString(sum[:]), "x-ms-blob-type", "BlockBlob")
	return resp, strings.TrimSpace(string(got))
}

var lfPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR a small invented image for support-bot")

// Acceptance step 20: start, PUT and PATCH as the SDKs do; bobr's media route answers the bytes by the SDK's own
// media id; a second start of the same bytes has nothing to upload.
func TestLangfuseMediaRoundTrip(t *testing.T) {
	srv, call, read := lfServer(t)
	postOTLP(t, srv, lfExport())
	sum := sha256.Sum256(lfPNG)
	sdkID := base64.URLEncoding.EncodeToString(sum[:])[:22] // the Python SDK's computation

	id, link := startMedia(t, srv, call, lfMediaStart(lfPNG, lfTool, len(lfPNG)))
	if id != sdkID || id != langfuse.MediaID(sum) || !strings.HasPrefix(link, srv.URL+"/api/public/media/"+id+"/upload?") {
		t.Fatalf("start: %s %s, want media id %s", id, link, sdkID)
	}
	if resp, got := uploadMedia(t, srv, link, lfPNG); resp.StatusCode != http.StatusOK || got != "" {
		t.Fatalf("PUT: %d %s", resp.StatusCode, got)
	}
	patch := `{"uploadedAt":"` + time.Now().UTC().Format(time.RFC3339Nano) + `","uploadHttpStatus":200,"uploadHttpError":null,"uploadTimeMs":12}`
	if resp, got := srv.Do(t, "PATCH", "/api/public/media/"+id, patch, lfAuth(call)...); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PATCH: %d %s", resp.StatusCode, got)
	}
	resp, got := srv.Do(t, "GET", "/admin/v1/media/"+id, "", "Authorization", "Bearer "+read)
	if resp.StatusCode != http.StatusOK || string(got) != string(lfPNG) || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("GET /admin/v1/media/%s: %d %q %q", id, resp.StatusCode, resp.Header.Get("Content-Type"), got)
	}
	m, _, err := srv.Store.GetMedia(t.Context(), srv.Project, id)
	if err != nil || m.Source != core.MediaSourceUpload || m.TraceID != lfTrace || m.SpanID != lfTool || m.UploadedAt == nil ||
		m.ExpiresAt.Before(time.Now().Add(29*24*time.Hour)) {
		t.Fatalf("stored: %+v %v", m, err)
	}
	if again, link := startMedia(t, srv, call, lfMediaStart(lfPNG, lfAgent, len(lfPNG))); again != id || link != "" {
		t.Fatalf("a second start: %s %q, want %s and no upload URL", again, link, id)
	}
	// The link is answered once the bytes are held: 200, nothing written.
	if resp, got := uploadMedia(t, srv, link, lfPNG); resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT again: %d %s", resp.StatusCode, got)
	}
}

// Security rule: the link is the only auth of an upload. A changed token, another project, an expired link,
// bytes that differ from the start and a body over 10 MiB store nothing.
func TestLangfuseMediaUploadRefusals(t *testing.T) {
	srv, call, _ := lfServer(t)
	id, link := startMedia(t, srv, call, lfMediaStart(lfPNG, "", len(lfPNG)))
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	with := func(pairs ...string) string { // the link with these query values replaced
		q := u.Query()
		for i := 0; i < len(pairs); i += 2 {
			q.Set(pairs[i], pairs[i+1])
		}
		v := *u
		v.RawQuery = q.Encode()
		return v.String()
	}
	token := u.Query().Get("token")
	flipped := token[:len(token)-1] + "0"
	if token[len(token)-1] == '0' {
		flipped = token[:len(token)-1] + "1"
	}
	// An expired link signed with the right key.
	past := strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10)
	mac := hmac.New(sha256.New, srv.Parts.MediaUploadKey)
	mac.Write([]byte(srv.Project + "\n" + id + "\n" + past))
	expired := with("expires", past, "token", hex.EncodeToString(mac.Sum(nil)))

	other := append([]byte{}, lfPNG...)
	other[len(other)-1] ^= 1
	for _, c := range []struct {
		name, link string
		data       []byte
		status     int
		message    string
	}{
		{"changed token", with("token", flipped), lfPNG, http.StatusForbidden, "the upload link is not valid"},
		{"no token", with("token", ""), lfPNG, http.StatusForbidden, "the upload link is not valid"},
		{"another project", with("project", "other"), lfPNG, http.StatusForbidden, "the upload link is not valid"},
		{"expired", expired, lfPNG, http.StatusForbidden, "the upload link has expired"},
		{"other bytes", link, other, http.StatusBadRequest, "the upload's SHA-256 does not match its start"},
		{"one byte more", link, append(append([]byte{}, lfPNG...), 'x'), http.StatusBadRequest,
			fmt.Sprintf("the upload has %d bytes; its start named %d", len(lfPNG)+1, len(lfPNG))},
		{"over 10 MiB", link, make([]byte, 10<<20+1), http.StatusRequestEntityTooLarge, "media is larger than 10 MiB"},
	} {
		resp, got := uploadMedia(t, srv, c.link, c.data)
		if want := fmt.Sprintf(`{"message":%q,"error":%q}`, c.message, map[int]string{400: "InvalidRequestError",
			403: "ForbiddenError", 413: "InvalidRequestError"}[c.status]); resp.StatusCode != c.status || got != want {
			t.Errorf("%s: %d %s, want %d %s", c.name, resp.StatusCode, got, c.status, want)
		}
		if _, sealed, err := srv.Store.GetMedia(t.Context(), srv.Project, id); err != nil || sealed != nil {
			t.Fatalf("%s: stored %d bytes (%v)", c.name, len(sealed), err)
		}
	}

	big := make([]byte, 10<<20+1)
	resp, got := srv.Do(t, "POST", "/api/public/media", lfMediaStart(big, "", len(big)), lfAuth(call)...)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), `"contentLength must be 1 to 10485760 bytes"`) {
		t.Fatalf("a start of 10485761 bytes: %d %s", resp.StatusCode, got)
	}
	if _, _, err := srv.Store.GetMedia(t.Context(), srv.Project, langfuse.MediaID(sha256.Sum256(big))); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the refused start left a row: %v", err)
	}
	// The largest item is taken.
	most := make([]byte, 10<<20)
	_, mostLink := startMedia(t, srv, call, lfMediaStart(most, "", len(most)))
	if resp, got := uploadMedia(t, srv, mostLink, most); resp.StatusCode != http.StatusOK {
		t.Fatalf("10 MiB: %d %s", resp.StatusCode, got)
	}
}

// Each start check answers 400; a start on a stored sensitive span keeps no row.
func TestLangfuseMediaStartChecks(t *testing.T) {
	srv, call, _ := lfServer(t)
	sensitive := "3000000000000001"
	postOTLP(t, srv, otlpExport(otlpStep(lfTrace, sensitive, true)))
	good := lfMediaStart(lfPNG, "", len(lfPNG))
	for _, c := range []struct{ body, message string }{
		{strings.Replace(good, `"sha256Hash":"`, `"sha256Hash":"x`, 1), "sha256Hash must be the base64 of a SHA-256 digest"},
		{strings.Replace(good, `"field":"input"`, `"field":"body"`, 1), "field must be input, output or metadata"},
		{strings.Replace(good, `{`, `{"datasetId":"ds-1","datasetItemId":"item-1",`, 1), "bobr does not store dataset media"},
		{strings.Replace(good, lfTrace, strings.ToUpper(lfTrace), 1), "traceId must be 32 lowercase hex characters, not all zeros"},
		{strings.Replace(good, `"observationId":""`, `"observationId":"abc"`, 1), "observationId must be 16 lowercase hex characters, not all zeros"},
		{strings.Replace(good, `"image/png"`, `"png"`, 1), "contentType must be a media type"},
		{strings.Replace(good, `"contentLength":`+strconv.Itoa(len(lfPNG)), `"contentLength":0`, 1), "contentLength must be 1 to 10485760 bytes"},
		{lfMediaStart(lfPNG, sensitive, len(lfPNG)), "media is not kept on a sensitive span"},
	} {
		resp, got := srv.Do(t, "POST", "/api/public/media", c.body, lfAuth(call)...)
		if want := `{"message":"` + c.message + `","error":"InvalidRequestError"}`; resp.StatusCode != http.StatusBadRequest ||
			strings.TrimSpace(string(got)) != want {
			t.Errorf("%s: %d %s, want 400 %s", c.body, resp.StatusCode, got, want)
		}
	}
	if _, _, err := srv.Store.GetMedia(t.Context(), srv.Project, langfuse.MediaID(sha256.Sum256(lfPNG))); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a refused start left a trace_media row: %v", err)
	}

	// With no upload key the media routes are not built.
	off := servertest.Start(t, func(p *api.Parts) { p.MediaUploadKey = nil })
	resp, got := off.Do(t, "POST", "/api/public/media", good)
	wantLangfuseNotBuilt(t, resp, got, "POST /api/public/media")
}

// A PATCH names media the project holds: an id never started is 404, an id of another form 400.
func TestLangfuseMediaPatchUnknown(t *testing.T) {
	srv, call, _ := lfServer(t)
	patch := `{"uploadedAt":"2026-11-01T10:00:00Z","uploadHttpStatus":200}`
	id := langfuse.MediaID(sha256.Sum256([]byte("never started")))
	resp, got := srv.Do(t, "PATCH", "/api/public/media/"+id, patch, lfAuth(call)...)
	if want := `{"message":"media ` + id + ` does not exist","error":"LangfuseNotFoundError"}`; resp.StatusCode != http.StatusNotFound ||
		strings.TrimSpace(string(got)) != want {
		t.Fatalf("PATCH unknown: %d %s, want %s", resp.StatusCode, got, want)
	}
	resp, got = srv.Do(t, "PATCH", "/api/public/media/not-an-id", patch, lfAuth(call)...)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("PATCH not-an-id: %d %s", resp.StatusCode, got)
	}
}

// The upload link is on BOBR_PUBLIC_URL, which a proxy that rewrites Host cannot change, and expires one hour
// after its start.
func TestLangfuseMediaLink(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	srv := servertest.Start(t, func(p *api.Parts) {
		p.PublicURL = "https://bobr.example.com/"
		p.Clock = bpClock{at: at}
	})
	call := rolesKeys(t, srv)[core.RoleCall]
	id, link := startMedia(t, srv, call, lfMediaStart(lfPNG, "", len(lfPNG)))
	path, ok := strings.CutPrefix(link, "https://bobr.example.com/api/public/media/"+id+"/upload?")
	if !ok {
		t.Fatalf("the upload link %s is not on BOBR_PUBLIC_URL", link)
	}
	q, err := url.ParseQuery(path)
	if err != nil || q.Get("expires") != strconv.FormatInt(at.Add(time.Hour).Unix(), 10) {
		t.Fatalf("the link's expiry: %q (%v), want an hour after %s", q.Get("expires"), err, at)
	}
	if resp, got := uploadMedia(t, srv, srv.URL+strings.TrimPrefix(link, "https://bobr.example.com"), lfPNG); resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT: %d %s", resp.StatusCode, got)
	}
}

// traceSpansCounter counts TraceSpans reads.
type traceSpansCounter struct {
	core.Store
	n *atomic.Int64
}

func (s traceSpansCounter) TraceSpans(ctx context.Context, project, traceID string) ([]core.SpanRecord, error) {
	s.n.Add(1)
	return s.Store.TraceSpans(ctx, project, traceID)
}

// A media start on a span checks that one span, not the whole trace.
func TestLangfuseMediaStartReadsOneSpan(t *testing.T) {
	var reads atomic.Int64
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = traceSpansCounter{p.Store, &reads} })
	call := rolesKeys(t, srv)[core.RoleCall]
	sensitive, plain := "3000000000000001", "3000000000000002"
	postOTLP(t, srv, otlpExport(otlpStep(lfTrace, sensitive, true), otlpStep(lfTrace, plain, false)))
	resp, got := srv.Do(t, "POST", "/api/public/media", lfMediaStart(lfPNG, sensitive, len(lfPNG)), lfAuth(call)...)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(got), "media is not kept on a sensitive span") {
		t.Fatalf("on the sensitive span: %d %s", resp.StatusCode, got)
	}
	if _, link := startMedia(t, srv, call, lfMediaStart(lfPNG, plain, len(lfPNG))); link == "" {
		t.Fatal("on the plain span: no upload link")
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("the starts read the whole trace %d times", n)
	}
}

// A first start that named the wrong length does not block a later upload of the right bytes.
func TestLangfuseMediaWrongLength(t *testing.T) {
	srv, call, read := lfServer(t)
	id, wrong := startMedia(t, srv, call, lfMediaStart(lfPNG, "", len(lfPNG)+5))
	again, link := startMedia(t, srv, call, lfMediaStart(lfPNG, "", len(lfPNG)))
	if again != id || link == "" || wrong == "" {
		t.Fatalf("starts: %s %q, then %s %q", id, wrong, again, link)
	}
	if resp, got := uploadMedia(t, srv, link, lfPNG); resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT the right bytes: %d %s", resp.StatusCode, got)
	}
	resp, got := srv.Do(t, "GET", "/admin/v1/media/"+id, "", "Authorization", "Bearer "+read)
	if resp.StatusCode != http.StatusOK || string(got) != string(lfPNG) {
		t.Fatalf("GET: %d %q", resp.StatusCode, got)
	}
}

// A body is one JSON value; PATCH takes uploadedAt in any form, since bobr never reads it.
func TestLangfuseBodyEdges(t *testing.T) {
	srv, call, _ := lfServer(t)
	resp, got := srv.Do(t, "POST", "/api/public/media", lfMediaStart(lfPNG, "", len(lfPNG))+`{"traceId":"x"}`, lfAuth(call)...)
	if want := `{"message":"the body is not the JSON this route takes: data after the JSON value","error":"InvalidRequestError"}`; resp.StatusCode != http.StatusBadRequest ||
		strings.TrimSpace(string(got)) != want {
		t.Fatalf("trailing data: %d %s, want 400 %s", resp.StatusCode, got, want)
	}
	id, _ := startMedia(t, srv, call, lfMediaStart(lfPNG, "", len(lfPNG)))
	for _, at := range []string{`"2026-11-01T10:00:00"`, `"2026-11-01T10:00:00Z"`, `null`} {
		patch := `{"uploadedAt":` + at + `,"uploadHttpStatus":200}`
		if resp, got := srv.Do(t, "PATCH", "/api/public/media/"+id, patch, lfAuth(call)...); resp.StatusCode != http.StatusNoContent {
			t.Errorf("uploadedAt %s: %d %s", at, resp.StatusCode, got)
		}
	}
}

// Security rule: neither an upload link's token nor a PATCH's uploadHttpError reaches the log; a failed upload is
// logged by its status alone.
func TestLangfuseMediaLogRule(t *testing.T) {
	log := servertest.CaptureLog(t)
	srv, call, _ := lfServer(t)
	id, link := startMedia(t, srv, call, lfMediaStart(lfPNG, "", len(lfPNG)))
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	token := u.Query().Get("token")
	other := append([]byte{}, lfPNG...)
	other[0] ^= 1
	if resp, got := uploadMedia(t, srv, link, other); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT other bytes: %d %s", resp.StatusCode, got)
	}
	if resp, got := uploadMedia(t, srv, link, lfPNG); resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT: %d %s", resp.StatusCode, got)
	}
	const secret = "SignatureDoesNotMatch for private-bucket-words"
	patch := `{"uploadedAt":"2026-11-01T10:00:00Z","uploadHttpStatus":403,"uploadHttpError":"` + secret + `"}`
	if resp, got := srv.Do(t, "PATCH", "/api/public/media/"+id, patch, lfAuth(call)...); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PATCH: %d %s", resp.StatusCode, got)
	}
	text := log.String()
	if !strings.Contains(text, `"msg":"langfuse media upload failed"`) || !strings.Contains(text, `"status":403`) {
		t.Fatalf("the failed upload was not logged by its status:\n%s", text)
	}
	if strings.Contains(text, token) || strings.Contains(text, "private-bucket-words") {
		t.Fatalf("the log holds the token or uploadHttpError:\n%s", text)
	}
}
