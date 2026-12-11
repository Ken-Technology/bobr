// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/wire"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/wire/conformance"
)

// wireAllTypes are the protocol's eight types in the order it lists them.
var wireAllTypes = []string{"chat", "embedding", "rerank", "transcription", "speech", "ocr", "image", "evaluation"}

// wireReport is the JSON of bobr wire check, decoded strictly.
type wireReport struct {
	BaseURL string           `json:"base_url"`
	Passed  int              `json:"passed"`
	Total   int              `json:"total"`
	Types   []string         `json:"types"`
	Cases   []wireCaseReport `json:"cases"`
}

type wireCaseReport struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Passed  bool   `json:"passed"`
	Message string `json:"message"`
	MS      int64  `json:"ms"`
}

// wireRun runs bobr with stdin on standard input and no environment.
func wireRun(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return wireRunContext(context.Background(), t, stdin, args...)
}

// wireRunContext is wireRun with the context bobr's main would cancel on Ctrl-C.
func wireRunContext(ctx context.Context, t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = cli.Main(ctx, cli.Env{Args: args, Getenv: func(string) string { return "" },
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut, Version: "test"})
	return out.String(), errOut.String(), code
}

// wireJSON runs a check with --json and decodes its report strictly.
func wireJSON(t *testing.T, stdin string, args ...string) (wireReport, int) {
	t.Helper()
	out, errOut, code := wireRun(t, stdin, append(args, "--json")...)
	var rep wireReport
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("stdout is not the report: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	return rep, code
}

// byName returns the report's case of that name.
func (r wireReport) byName(t *testing.T, name string) wireCaseReport {
	t.Helper()
	for _, c := range r.Cases {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no case %s in %+v", name, r.Cases)
	return wireCaseReport{}
}

// wireFakeCheck runs the check against the fake vendor's wire paths with the key k-w, and returns the vendor.
func wireFakeCheck(t *testing.T) (*fakevendor.Vendor, wireReport, int) {
	t.Helper()
	v := fakevendor.Start(t)
	v.Key = "k-w"
	rep, code := wireJSON(t, "k-w\n", "wire", "check", v.URL+"/wire", "--key", "-")
	return v, rep, code
}

func TestWireCheckFakePasses(t *testing.T) {
	t.Parallel()
	_, rep, code := wireFakeCheck(t)
	if code != cli.ExitOK || rep.Passed != rep.Total || rep.Total != 14 {
		t.Fatalf("exit %d, %d of %d passed; want 0 and 14 of 14: %+v", code, rep.Passed, rep.Total, rep.Cases)
	}
	if !slices.Equal(rep.Types, wireAllTypes) {
		t.Errorf("types %q, want %q", rep.Types, wireAllTypes)
	}
	var protocol []string
	for typ := range wire.Paths {
		protocol = append(protocol, string(typ))
	}
	if slices.Sort(protocol); !slices.Equal(protocol, slices.Sorted(slices.Values(wireAllTypes))) {
		t.Errorf("wire.Paths serves %q, the check runs %q", protocol, wireAllTypes)
	}
	var names []string
	for _, c := range rep.Cases {
		names = append(names, c.Name)
		if !c.Passed || c.Message != "" {
			t.Errorf("%s failed: %s", c.Name, c.Message)
		}
	}
	want := []string{"types", "chat_ok", "chat_stream_ok", "embedding_ok", "rerank_ok", "transcription_ok", "speech_ok",
		"ocr_ok", "image_ok", "evaluation_ok", "error_envelope", "rate_limit", "slow", "usage_form"}
	if !slices.Equal(names, want) {
		t.Errorf("cases %q, want %q", names, want)
	}
	if c := rep.byName(t, "slow"); c.MS < 1000 {
		t.Errorf("slow took %d ms, want at least 1000", c.MS)
	}
	if c := rep.byName(t, "chat_stream_ok"); c.Type != "chat" {
		t.Errorf("chat_stream_ok has type %q, want chat", c.Type)
	}
}

func TestWireCheckOpenAIServerFails(t *testing.T) {
	t.Parallel()
	v := fakevendor.Start(t)
	v.Key = "sk-fake-a"
	rep, code := wireJSON(t, "sk-fake-a\n", "wire", "check", v.URL+"/v1", "--key", "-")
	if code != cli.ExitCheckFailed || rep.Passed != 0 || rep.Total != 14 || !slices.Equal(rep.Types, wireAllTypes) {
		t.Fatalf("exit %d, %d of %d passed, types %q; want 7, 0 of 14 and every type", code, rep.Passed, rep.Total, rep.Types)
	}
	for _, c := range rep.Cases {
		if c.Passed || c.Message == "" {
			t.Errorf("%s passed against an OpenAI-format server", c.Name)
		}
	}
	for name, want := range map[string]string{
		"types":      "status 404, want 200",
		"rerank_ok":  "does not match the protocol",
		"ocr_ok":     "usage_info",
		"usage_form": "no answer had a usage to check",
	} {
		if c := rep.byName(t, name); !strings.Contains(c.Message, want) {
			t.Errorf("%s: message %q, want it to contain %q", name, c.Message, want)
		}
	}
	for _, r := range v.Requests() {
		if r.Path == "/v1/rerank" || r.Path == "/v1/ocr" {
			if r.Header.Get("Authorization") != "Bearer sk-fake-a" {
				t.Errorf("%s was sent without the key", r.Path)
			}
		}
	}
}

func TestWireCheckNoAnswer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + ln.Addr().String() + "/wire"
	_ = ln.Close()

	out, errOut, code := wireRun(t, "", "wire", "check", base)
	if code != cli.ExitUndecided || strings.Contains(out, "PASS") || strings.Contains(out, "FAIL") ||
		!strings.HasPrefix(errOut, "error: no HTTP answer from "+base+"/types: ") {
		t.Fatalf("exit %d\nstdout %q\nstderr %q; want 8, no case line, and the error on stderr", code, out, errOut)
	}
	out, _, code = wireRun(t, "", "wire", "check", base, "--json")
	var got struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != cli.ExitUndecided || got.Error.Code != "unreachable" ||
		!strings.Contains(got.Error.Message, base+"/types") {
		t.Fatalf("--json: exit %d, stdout %q; want 8 and error code unreachable", code, out)
	}
}

// wireServer is a small conforming server for chat and evaluation, with one fault, or none for "". The fault
// speech_only makes it a conforming server for speech alone, whose answer carries no usage header.
func wireServer(t *testing.T, fault string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envelope := func(status int, kind string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error": {"kind": %q, "message": "test"}}`, kind)
		}
		answer := func(body string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		}
		switch r.Header.Get(wire.TestHeader) {
		case "rate_limit":
			if fault != "retry_after" {
				w.Header().Set("Retry-After", "1")
			}
			envelope(http.StatusTooManyRequests, "rate_limit")
			return
		case "slow":
			if fault != "slow" {
				select {
				case <-time.After(time.Second):
				case <-r.Context().Done():
					return
				}
			}
		}
		body, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost && !json.Valid(body) {
			switch fault {
			case "error_envelope":
				w.WriteHeader(http.StatusInternalServerError)
			case "error_kind":
				envelope(http.StatusBadRequest, "budget") // bobr's own kind, which a server may not claim
			default:
				envelope(http.StatusBadRequest, "bad_request")
			}
			return
		}
		usage := `{"input_tokens": 3, "output_tokens": 2}`
		switch r.URL.Path {
		case "/types":
			switch fault {
			case "speech_only":
				answer(`{"types": ["speech"]}`)
			case "transcription_only", "transcribe_channels":
				answer(`{"types": ["transcription"]}`)
			case "types_invalid":
				answer(`{"types": ["chat", "video"]}`)
			default:
				answer(`{"types": ["evaluation", "chat"]}`)
			}
		case "/chat":
			extra := ""
			switch fault {
			case "chat_extra":
				extra = `"extra_field": 1, `
			case "chat_usage":
				usage = `{"input_tokens": -1, "output_tokens": 2}`
			case "units_counted":
				usage = `{"input_tokens": 3, "output_tokens": 2, "units_counted": true}`
			case "unit_kind":
				usage = `{"units": 1, "unit_kind": "furlong"}`
			case "facts":
				usage = `{"input_tokens": 3, "facts": {"": "x"}}`
			case "chat_drop":
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.Close()
				return
			case "chat_large":
				answer(`{"id": "` + strings.Repeat("x", 17<<20) + `"}`)
				return
			}
			answer(`{` + extra + `"id": "c1", "vendor_model": "m", "content": [{"type": "text", "text": "hello"}], "finish_reason": "stop", "usage": ` + usage + `}`)
		case "/chat/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			first, done := `"id": "c1", `, "data: [DONE]\n\n"
			switch fault {
			case "stream_usage": // a bad usage on an early chunk, a good one on the last
				first += `"usage": {"input_tokens": -1}, `
			case "stream_no_blank": // no blank line after [DONE]: bobr reads the stream as ended early
				done = "data: [DONE]\n"
			}
			_, _ = io.WriteString(w, "data: {"+first+"\"content\": [{\"type\": \"text\", \"text\": \"hel\"}]}\n\n"+
				": a comment\n\ndata: {\"content\": [{\"type\": \"text\", \"text\": \"lo\"}]}\n\n"+
				"data: {\"finish_reason\": \"stop\", \"usage\": "+usage+"}\n\n"+done)
		case "/speak":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, "ID3")
		case "/transcribe":
			segment := `{"id": 0, "start": 0, "end": 1, "text": "hi"}`
			if fault == "transcribe_channels" { // multichannel is not part of the protocol
				segment = `{"id": 0, "start": 0, "end": 1, "text": "hi", "channel": 0}`
			}
			answer(`{"text": "hi", "duration": 1, "segments": [` + segment + `], "usage": {"units": 1, "unit_kind": "second"}}`)
		case "/evaluate":
			verdicts := `[{"item": "i1", "answers": [{"question": "q1", "kind": "boolean", "boolean": true, "probability": 0.9}]}]`
			if fault == "eval_pair" {
				verdicts = `[]`
			}
			answer(`{"verdicts": ` + verdicts + `, "usage": {"units": 1, "unit_kind": "vendor_unit"}}`)
		default:
			envelope(http.StatusNotFound, "unavailable")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWireCheckCatchesBadAnswers(t *testing.T) {
	t.Parallel()
	cases, err := conformance.Load()
	if err != nil {
		t.Fatal(err)
	}
	var evalReq struct {
		Model string `json:"model"`
		core.EvalRequest
	}
	for _, c := range cases {
		if c.Name == "evaluation_ok" {
			_ = json.Unmarshal(c.Body, &evalReq)
		}
	}
	pairErr := core.CheckEval(&evalReq.EvalRequest, &core.EvalResponse{})
	if pairErr == nil {
		t.Fatal("CheckEval accepts no verdict")
	}

	for _, row := range []struct{ fault, failed, message string }{
		{"eval_pair", "evaluation_ok", pairErr.Error()},
		{"chat_extra", "chat_ok", `unknown field "extra_field"`},
		{"chat_usage", "usage_form", "chat: "},
		{"units_counted", "usage_form", "chat: units_counted is set"},
		{"unit_kind", "usage_form", `chat: unit_kind "furlong"`},
		{"facts", "usage_form", "facts: a key must be"},
		{"stream_usage", "usage_form", "chat_stream event 1: input_tokens is -1"},
		{"stream_no_blank", "chat_stream_ok", "ended before data: [DONE]"},
		{"error_kind", "error_envelope", `kind "budget" is not an error kind`},
		{"retry_after", "rate_limit", "Retry-After"},
		{"error_envelope", "error_envelope", "status 500, want 400"},
		{"slow", "slow", "want at least 1000 ms"},
		{"chat_drop", "chat_ok", "no HTTP answer"},
		{"chat_large", "chat_ok", "larger than 16 MiB"},
	} {
		t.Run(row.fault, func(t *testing.T) {
			t.Parallel()
			rep, code := wireJSON(t, "", "wire", "check", wireServer(t, row.fault).URL)
			if code != cli.ExitCheckFailed || rep.Total != 8 || rep.Passed != 7 {
				t.Fatalf("exit %d, %d of %d passed; want 7 and 7 of 8: %+v", code, rep.Passed, rep.Total, rep.Cases)
			}
			if c := rep.byName(t, row.failed); c.Passed || !strings.Contains(c.Message, row.message) {
				t.Errorf("%s: passed %v, message %q; want it failed naming %q", row.failed, c.Passed, c.Message, row.message)
			}
		})
	}
	t.Run("no fault", func(t *testing.T) {
		t.Parallel()
		rep, code := wireJSON(t, "", "wire", "check", wireServer(t, "").URL)
		if code != cli.ExitOK || rep.Total != 8 || rep.Passed != 8 || !slices.Equal(rep.Types, []string{"chat", "evaluation"}) {
			t.Fatalf("exit %d, %d of %d passed, types %q; want 0, 8 of 8 and chat, evaluation: %+v", code, rep.Passed, rep.Total, rep.Types, rep.Cases)
		}
	})
	// bobr counts a speech answer's characters when it has no usage header, so a speech-only server passes.
	t.Run("speech only", func(t *testing.T) {
		t.Parallel()
		rep, code := wireJSON(t, "", "wire", "check", wireServer(t, "speech_only").URL)
		if code != cli.ExitOK || rep.Total != 6 || rep.Passed != 6 || !slices.Equal(rep.Types, []string{"speech"}) {
			t.Fatalf("exit %d, %d of %d passed, types %q; want 0, 6 of 6 and speech: %+v", code, rep.Passed, rep.Total, rep.Types, rep.Cases)
		}
	})
	// A transcript passes; one whose segment names a channel, which the protocol does not have, fails.
	t.Run("transcribe_channels", func(t *testing.T) {
		t.Parallel()
		rep, code := wireJSON(t, "", "wire", "check", wireServer(t, "transcription_only").URL)
		if code != cli.ExitOK || rep.Passed != rep.Total || !slices.Equal(rep.Types, []string{"transcription"}) {
			t.Fatalf("transcription only: exit %d, %d of %d passed, types %q: %+v", code, rep.Passed, rep.Total, rep.Types, rep.Cases)
		}
		rep, code = wireJSON(t, "", "wire", "check", wireServer(t, "transcribe_channels").URL)
		if c := rep.byName(t, "transcription_ok"); code != cli.ExitCheckFailed || c.Passed || !strings.Contains(c.Message, "holds channels") {
			t.Fatalf("channels: exit %d, transcription_ok passed %v, message %q", code, c.Passed, c.Message)
		}
	})
	// A types answer of 200 that is not a valid list fails, and the check runs every type's cases.
	t.Run("types_invalid", func(t *testing.T) {
		t.Parallel()
		rep, code := wireJSON(t, "", "wire", "check", wireServer(t, "types_invalid").URL)
		if code != cli.ExitCheckFailed || rep.Total != 14 || !slices.Equal(rep.Types, wireAllTypes) {
			t.Fatalf("exit %d, %d cases, types %q; want 7, 14 and every type: %+v", code, rep.Total, rep.Types, rep.Cases)
		}
		if c := rep.byName(t, "types"); c.Passed || !strings.Contains(c.Message, `does not define: "video"`) {
			t.Errorf("types: passed %v, message %q; want it failed naming video", c.Passed, c.Message)
		}
		if c, e := rep.byName(t, "chat_ok"), rep.byName(t, "embedding_ok"); !c.Passed || e.Passed {
			t.Errorf("chat_ok passed %v, embedding_ok passed %v; want the served type to pass and the other to fail", c.Passed, e.Passed)
		}
	})
}

// Ctrl-C cancels bobr's context: the check stops as a local error, not as the server's failure.
func TestWireCheckInterrupted(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/types", "/chat"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == path {
					cancel()
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"types": ["chat"]}`)
			}))
			defer srv.Close()
			out, errOut, code := wireRunContext(ctx, t, "", "wire", "check", srv.URL)
			if code != cli.ExitError || out != "" || !strings.Contains(errOut, "interrupted") {
				t.Errorf("exit %d, stdout %q, stderr %q; want 1, no case line and interrupted", code, out, errOut)
			}
		})
	}
}

func TestWireCheckSendsHeaders(t *testing.T) {
	t.Parallel()
	v, _, code := wireFakeCheck(t)
	reqs := v.Requests()
	if code != cli.ExitOK || len(reqs) != 13 {
		t.Fatalf("exit %d, %d requests; want 0 and 13 (every case but usage_form)", code, len(reqs))
	}
	for _, r := range reqs {
		if r.Header.Get("X-Bobr-Wire") != "1" || r.Header.Get("Authorization") != "Bearer k-w" {
			t.Errorf("%s %s: X-Bobr-Wire %q, Authorization %q", r.Method, r.Path, r.Header.Get("X-Bobr-Wire"), r.Header.Get("Authorization"))
		}
		if ct := r.Header.Get("Content-Type"); (r.Method == "POST") != (ct == "application/json") {
			t.Errorf("%s %s: Content-Type %q", r.Method, r.Path, ct)
		}
		accept := "application/json"
		switch r.Path {
		case "/wire/chat/stream":
			accept = "text/event-stream"
		case "/wire/speak":
			accept = "*/*"
		}
		if got := r.Header.Get("Accept"); got != accept {
			t.Errorf("%s %s: Accept %q, want %q", r.Method, r.Path, got, accept)
		}
	}

	// No --key: no Authorization header. A trailing / of the base URL is dropped.
	var mu sync.Mutex
	var seen []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r)
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer srv.Close()
	if _, _, code := wireRun(t, "", "wire", "check", srv.URL+"/"); code != cli.ExitCheckFailed {
		t.Fatalf("exit %d, want 7", code)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || seen[0].URL.Path != "/types" {
		t.Fatalf("first request %v, want GET /types", seen)
	}
	for _, r := range seen {
		if _, ok := r.Header["Authorization"]; ok {
			t.Errorf("%s %s carries Authorization with no --key", r.Method, r.URL.Path)
		}
	}
}

func TestWireCheckNoRedirect(t *testing.T) {
	t.Parallel()
	var other atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Add(1) }))
	defer second.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL+r.URL.Path, http.StatusFound)
	}))
	defer first.Close()
	rep, code := wireJSON(t, "k-r\n", "wire", "check", first.URL, "--key", "-")
	if code != cli.ExitCheckFailed || rep.Passed != 0 {
		t.Fatalf("exit %d, %d passed; want 7 and none", code, rep.Passed)
	}
	if c := rep.byName(t, "types"); !strings.Contains(c.Message, "status 302, want 200") {
		t.Errorf("types: %q, want it to name status 302", c.Message)
	}
	if n := other.Load(); n != 0 {
		t.Errorf("the redirect target got %d requests, want 0: the key left the first server", n)
	}
}

func TestWireCheckArguments(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, stdin string
		args        []string
		code        int
		stderr      string
	}{
		{"key on the command line", "", []string{"http://127.0.0.1:1", "--key", "abc"}, cli.ExitUsage, "--key takes - and reads the key from standard input"},
		{"empty key", "  \n", []string{"http://127.0.0.1:1", "--key", "-"}, cli.ExitError, "error: the key on standard input is empty"},
		{"no base URL", "", nil, cli.ExitUsage, "base URL"},
		{"two base URLs", "", []string{"http://a.example", "http://b.example"}, cli.ExitUsage, "base URL"},
		{"ftp", "", []string{"ftp://example.com"}, cli.ExitUsage, "http or https"},
		{"no host", "", []string{"http:///wire"}, cli.ExitUsage, "http or https"},
		{"a key in the URL", "", []string{"http://user:secret@example.com"}, cli.ExitUsage, "--key -"},
		{"a key in a bad URL", "", []string{"http://user:secret@exa mple.com"}, cli.ExitUsage, "http or https"},
		{"a query", "", []string{"http://example.com/wire?x=1"}, cli.ExitUsage, "no query"},
		{"an empty fragment", "", []string{"http://127.0.0.1:1/wire#"}, cli.ExitUsage, "no fragment"},
	} {
		out, errOut, code := wireRun(t, row.stdin, append([]string{"wire", "check"}, row.args...)...)
		if code != row.code || !strings.Contains(errOut, row.stderr) || out != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want %d and %q", row.name, code, out, errOut, row.code, row.stderr)
		}
		if strings.Contains(errOut, "secret") {
			t.Errorf("%s: the key is printed: %q", row.name, errOut)
		}
	}

	// A server's text is quoted: no escape byte reaches the terminal.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "\x1b[31mred\x1b[0m "+strings.Repeat("y", 300))
	}))
	defer srv.Close()
	out, _, code := wireRun(t, "k-secret\n", "wire", "check", srv.URL, "--key", "-")
	if code != cli.ExitCheckFailed || strings.Contains(out, "\x1b") || !strings.Contains(out, `FAIL  types  status 404, want 200: "\x1b[31mred`) {
		t.Errorf("exit %d, stdout %q; want 7 and the server's text quoted", code, out)
	}
	if strings.Contains(out, strings.Repeat("y", 200)) || strings.Contains(out, "k-secret") || !strings.HasSuffix(out, "0 of 14 cases passed\n") {
		t.Errorf("stdout %q: want the text cut to 200 bytes, no key, and the count line", out)
	}
}

func TestWireCheckIsLocal(t *testing.T) {
	out, _, code := wireRun(t, "", "help", "--json")
	var doc struct {
		Commands []struct {
			Words   []string `json:"words"`
			MCP     bool     `json:"mcp"`
			Summary string   `json:"summary"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != cli.ExitOK {
		t.Fatalf("help --json: exit %d, %v", code, err)
	}
	found := false
	for _, c := range doc.Commands {
		if slices.Equal(c.Words, []string{"wire", "check"}) {
			found = true
			if c.MCP {
				t.Error("wire check is an MCP tool; want CLI-only")
			}
			for _, exit := range []string{"0", "7", "8"} {
				if !strings.Contains(c.Summary, exit) {
					t.Errorf("the summary %q does not name exit %s", c.Summary, exit)
				}
			}
		}
	}
	if !found {
		t.Fatal("help --json does not list wire check")
	}
	if out, _, code := wireRun(t, "", "wire", "check", "--help"); code != cli.ExitOK || !strings.Contains(out, "--key") {
		t.Errorf("wire check --help: exit %d, stdout %q", code, out)
	}
}
