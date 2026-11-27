// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package capture_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

const (
	captureAsk    = "capture-ask-marker-5521"
	captureAnswer = "capture-answer-marker-7730"
)

// captureCall sends one chat call and returns its call id.
func captureCall(t *testing.T, srv *servertest.Server, operation, text string) string {
	t.Helper()
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"small-1","messages":[{"role":"user","content":"`+text+`"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(core.HeaderOperation, operation)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	id := resp.Header.Get(core.HeaderCallID)
	if id == "" {
		t.Fatalf("call answered %d with no call id", resp.StatusCode)
	}
	return id
}

// captureRow returns the last attempt's row of a call.
func captureRow(t *testing.T, srv *servertest.Server, callID string) core.CallRow {
	t.Helper()
	_, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	var detail struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &detail); err != nil || len(detail.Attempts) == 0 {
		t.Fatalf("call %s: %s", callID, body)
	}
	return detail.Attempts[len(detail.Attempts)-1]
}

// captureStored reads a capture row as stored, after the writer has written what it was given.
func captureStored(t *testing.T, srv *servertest.Server, callID string) (request, response []byte, life time.Duration, found bool) {
	t.Helper()
	srv.Settle(t)
	var created, expires time.Time
	err := srv.Store.Pool().QueryRow(context.Background(),
		`SELECT request, response, created_at, expires_at FROM captures WHERE call_id = $1`, callID).
		Scan(&request, &response, &created, &expires)
	if err != nil {
		return nil, nil, 0, false
	}
	return request, response, expires.Sub(created), true
}

func TestCaptureEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeA.SetDefault(fakevendor.Reply{Text: captureAnswer})

	// A normal call is captured.
	first := captureCall(t, srv, "support.reply", captureAsk)
	if row := captureRow(t, srv, first); !row.HasCapture || row.Sensitive {
		t.Fatalf("row has_capture %v, sensitive %v", row.HasCapture, row.Sensitive)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+first+"/capture", "")
	var text struct {
		Request  string `json:"request"`
		Response string `json:"response"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &text) != nil ||
		!strings.Contains(text.Request, captureAsk) || !strings.Contains(text.Response, captureAnswer) {
		t.Fatalf("capture route: %d %s", resp.StatusCode, body)
	}
	if out := srv.MustCLI(t, "calls", "capture", first); !strings.Contains(out, captureAsk) || !strings.Contains(out, captureAnswer) {
		t.Fatalf("bobr calls capture: %q", out)
	}

	// At rest the texts are sealed, and they expire after 30 days.
	request, response, life, found := captureStored(t, srv, first)
	if !found || bytes.Contains(request, []byte(captureAsk)) || bytes.Contains(response, []byte(captureAnswer)) {
		t.Fatalf("stored capture found %v, request %q", found, request)
	}
	if d := life - 30*24*time.Hour; d < -time.Second || d > time.Second {
		t.Fatalf("capture lives %v, want 30 days", life)
	}

	// The project's capture_days sets the period.
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/settings/project", `{"spec":{"capture_days":3}}`,
		core.HeaderReason, "shorter captures"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	second := captureCall(t, srv, "support.reply", captureAsk)
	if _, _, life, found := captureStored(t, srv, second); !found || life < 72*time.Hour-time.Second || life > 72*time.Hour+time.Second {
		t.Fatalf("capture found %v, lives %v, want 3 days", found, life)
	}

	// Expired captures are removed: both earlier captures have expired 31 days from now. This runs before step 11,
	// whose write marking support.reply sensitive deletes its captures itself.
	if n, err := srv.Store.DeleteExpiredCaptures(context.Background(), time.Now().Add(31*24*time.Hour)); err != nil || n != 2 {
		t.Fatalf("removed %d, %v; want 2", n, err)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/calls/"+first+"/capture", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("capture route after removal: %d", resp.StatusCode)
	}

	// Acceptance step 11: mark support.reply sensitive and call it.
	_, body = srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", "")
	var op struct {
		Version int64              `json:"version"`
		Spec    core.OperationSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &op); err != nil {
		t.Fatal(err)
	}
	op.Spec.Sensitive = true
	put, _ := json.Marshal(map[string]any{"spec": op.Spec, "expected_version": op.Version})
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply", string(put),
		core.HeaderReason, "holds customer text"); resp.StatusCode != http.StatusOK {
		t.Fatalf("mark sensitive: %d %s", resp.StatusCode, body)
	}
	secret := captureCall(t, srv, "support.reply", captureAsk)
	if row := captureRow(t, srv, secret); row.Status != "ok" || !row.Sensitive || row.HasCapture {
		t.Fatalf("sensitive row: status %q, sensitive %v, has_capture %v", row.Status, row.Sensitive, row.HasCapture)
	}
	if _, _, _, found := captureStored(t, srv, secret); found {
		t.Fatal("a sensitive call was captured")
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/calls/"+secret+"/capture", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("capture route for a sensitive call: %d", resp.StatusCode)
	}
}

// captureLog is the server's log: a buffer the server's goroutines and the test share.
type captureLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *captureLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *captureLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// captureLoggedServer is servertest.Start with the server's log, at debug level, kept in a buffer.
func captureLoggedServer(t *testing.T) (*servertest.Server, *captureLog) {
	t.Helper()
	st := testdb.Store(t)
	logs := &captureLog{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	s, err := server.Build(config.Config{MasterKey: master, Listen: "127.0.0.1:0", LogLevel: "debug"}, st, log, "test")
	if err != nil {
		t.Fatal(err)
	}
	stop := s.Background(context.Background())
	hs := httptest.NewServer(s.Handler)
	t.Cleanup(func() {
		hs.Close()
		stop()
	})
	home := t.TempDir()
	srv := &servertest.Server{URL: hs.URL, Home: home, Env: map[string]string{"BOBR_URL": hs.URL, "HOME": home}, Store: st, Parts: s.Parts}
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"demo"}`, "Authorization", "")
	var out struct {
		Project string `json:"project"`
		Key     string `json:"key"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &out) != nil {
		t.Fatalf("create project: %d %s", resp.StatusCode, body)
	}
	srv.Project, srv.AdminKey, srv.Env["BOBR_KEY"] = out.Project, out.Key, out.Key
	return srv, logs
}

// captureAttempts returns the body of GET /admin/v1/calls/{id} and its rows.
func captureAttempts(t *testing.T, srv *servertest.Server, callID string) (string, []core.CallRow) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	var detail struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &detail) != nil || len(detail.Attempts) == 0 {
		t.Fatalf("call %s: %d %s", callID, resp.StatusCode, body)
	}
	return string(body), detail.Attempts
}

// captureVendorError is an OpenAI error answer with the message given.
func captureVendorError(message string) fakevendor.Reply {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": message, "type": "server_error"}})
	return fakevendor.Reply{Status: http.StatusInternalServerError, Body: string(b)}
}

func TestCaptureNoTextInLogs(t *testing.T) {
	srv, logs := captureLoggedServer(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeA.SetDefault(fakevendor.Reply{Text: captureAnswer})
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")

	captureCall(t, srv, "support.reply", captureAsk) // captured: it is not sensitive
	ok := captureCall(t, srv, "support.secret", captureAsk)
	fakeA.Script(captureVendorError("upstream failed on " + captureAsk))
	failed := captureCall(t, srv, "support.secret", captureAsk)
	srv.Settle(t)

	text := logs.String()
	if !strings.Contains(text, `"msg":"http"`) {
		t.Fatalf("the log has no http line:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, captureAsk) || strings.Contains(line, captureAnswer) {
			t.Fatalf("a log line holds call text: %s", line)
		}
	}
	for _, id := range []string{ok, failed} {
		if _, _, _, found := captureStored(t, srv, id); found {
			t.Fatalf("sensitive call %s was captured", id)
		}
		_, rows := captureAttempts(t, srv, id)
		for _, r := range rows {
			if !r.Sensitive || r.HasCapture || r.ErrorMessage != "" {
				t.Fatalf("sensitive call %s row %d: sensitive %v, has_capture %v, error_message %q",
					id, r.Attempt, r.Sensitive, r.HasCapture, r.ErrorMessage)
			}
		}
		if id == failed && rows[len(rows)-1].Status != "error" {
			t.Fatalf("the failed call's last row has status %q", rows[len(rows)-1].Status)
		}
	}
}

func TestCaptureRedactsKeys(t *testing.T) {
	srv, logs := captureLoggedServer(t)
	vendorKey := "sk-capture-0123456789abcdef"
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "vendor", "key", "set", "fake-a", "--value", vendorKey)
	fakeA.Key = vendorKey

	fakeA.SetDefault(fakevendor.Reply{Text: "echo " + vendorKey + " " + srv.AdminKey})
	// The last key sits on its own line, the way people paste one: in the captured JSON it follows "\n".
	question, _ := json.Marshal("Authorization: Bearer " + srv.AdminKey + " and x-api-key: " + vendorKey + "\nmy key:\n" + vendorKey)
	first := captureCall(t, srv, "support.reply", strings.Trim(string(question), `"`))
	fakeA.Script(captureVendorError("bad key " + vendorKey))
	second := captureCall(t, srv, "support.reply", captureAsk)
	srv.Settle(t)

	resp, capBody := srv.Do(t, "GET", "/admin/v1/calls/"+first+"/capture", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(capBody), "[redacted]") {
		t.Fatalf("capture route: %d %s", resp.StatusCode, capBody)
	}
	firstRows, rows := captureAttempts(t, srv, first)
	if !rows[len(rows)-1].HasCapture {
		t.Fatalf("the first call's row says has_capture false: %s", firstRows)
	}
	secondRows, rows := captureAttempts(t, srv, second)
	if rows[len(rows)-1].Status != "error" {
		t.Fatalf("the second call did not fail: %s", secondRows)
	}
	anyKey := regexp.MustCompile(`bobr_[0-9A-Za-z]{40}`)
	for name, text := range map[string]string{
		"the capture": string(capBody), "the first call's rows": firstRows, "the second call's rows": secondRows, "the log": logs.String(),
	} {
		if strings.Contains(text, vendorKey) || strings.Contains(text, srv.AdminKey) || anyKey.MatchString(text) {
			t.Fatalf("%s holds a key:\n%s", name, text)
		}
	}
}

func TestCaptureRouteAndCLI(t *testing.T) {
	logs := &captureLog{}
	srv := servertest.Start(t, func(p *api.Parts) {
		// A writer with a small size limit in place of the wired one, which is closed.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.Capturer.(*capture.Writer).Close(ctx)
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		box, err := secretbox.New(key, capture.BoxPurpose)
		if err != nil {
			t.Fatal(err)
		}
		p.Log = slog.New(slog.NewJSONHandler(logs, nil))
		p.Capturer = capture.New(p.Store, box, p.Registry, p.Clock, p.Log, capture.Options{MaxTextBytes: 60})
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Parts.Capturer.(*capture.Writer).Close(ctx)
	})
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeA.SetDefault(fakevendor.Reply{Text: "ok"})
	id := captureCall(t, srv, "support.reply", strings.Repeat("long question ", 20))

	// The route says the texts were cut, and keeps their start.
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+id+"/capture", "")
	var got struct {
		Request   string `json:"request"`
		Response  string `json:"response"`
		Truncated *bool  `json:"truncated"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil || got.Truncated == nil || !*got.Truncated ||
		len(got.Request) > 60 || !strings.HasPrefix(got.Request, "{") {
		t.Fatalf("capture route: %d %s", resp.StatusCode, body)
	}
	// The call id in upper case finds the same capture.
	if resp, upper := srv.Do(t, "GET", "/admin/v1/calls/"+strings.ToUpper(id)+"/capture", ""); resp.StatusCode != http.StatusOK ||
		!bytes.Equal(upper, body) {
		t.Fatalf("capture route with the id in upper case: %d %s", resp.StatusCode, upper)
	}

	// The CLI prints both texts and the cut; --json prints the route's answer.
	out := srv.MustCLI(t, "calls", "capture", id)
	if !strings.HasPrefix(out, "request:\n"+got.Request+"\n\nresponse:\n") ||
		!strings.HasSuffix(out, "\ntruncated: the texts were cut to the capture size limit\n") {
		t.Fatalf("bobr calls capture:\n%s", out)
	}
	if out := srv.MustCLI(t, "calls", "capture", id, "--json"); !strings.Contains(out, `"truncated": true`) {
		t.Fatalf("bobr calls capture --json:\n%s", out)
	}

	// No capture: a call id that is not a UUID, or one nobody captured.
	for _, missing := range []string{"not-a-uuid", core.NewID()} {
		if resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+missing+"/capture", ""); resp.StatusCode != http.StatusNotFound ||
			!strings.Contains(string(body), "no capture for this call") {
			t.Fatalf("capture of %s: %d %s", missing, resp.StatusCode, body)
		}
	}
	if _, errOut, code := srv.CLI(t, "calls", "capture", core.NewID()); code == 0 ||
		!strings.Contains(errOut, "error: not_found: no capture for this call") {
		t.Fatalf("bobr calls capture of no capture: exit %d, %s", code, errOut)
	}

	// A stored capture that does not open is a 500, and the log names only the call.
	if _, err := srv.Store.Pool().Exec(context.Background(),
		`UPDATE captures SET request = response WHERE call_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+id+"/capture", "")
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "the capture cannot be decrypted") {
		t.Fatalf("capture that does not open: %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(logs.String(), `"msg":"capture cannot be decrypted","call_id":"`+id+`"`) {
		t.Fatalf("log:\n%s", logs.String())
	}
}

func TestCaptureRouteWithoutReader(t *testing.T) {
	// A capturer that keeps nothing has no Read: the route answers 404.
	srv := servertest.Start(t, func(p *api.Parts) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.Capturer.(*capture.Writer).Close(ctx)
		p.Capturer = simple.Capturer{}
	})
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	id := captureCall(t, srv, "support.reply", captureAsk)
	if resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+id+"/capture", ""); resp.StatusCode != http.StatusNotFound ||
		!strings.Contains(string(body), "no capture for this call") {
		t.Fatalf("capture route without a reader: %d %s", resp.StatusCode, body)
	}
}
