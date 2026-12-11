// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// A chat line and an embeddings line decode to their row; each refusal names the line and what is wrong.
func TestDecodeLine(t *testing.T) {
	chat := `{"custom_id":"req-1","method":"POST","url":"/v1/chat/completions",` +
		`"body":{"model":"gpt-x","messages":[{"role":"user","content":"Hi"}]}}`
	row, err := decodeLine(3, []byte(chat), "support.reply", core.TypeChat)
	if err != nil {
		t.Fatal(err)
	}
	if row.CustomID != "req-1" || row.Request == nil || row.Embed != nil || len(row.Request.Messages) != 1 ||
		row.Request.Messages[0].Content[0].Text != "Hi" {
		t.Fatalf("chat row %+v", row)
	}
	if strings.Contains(string(mustJSON(t, row.Request)), "gpt-x") {
		t.Errorf("the body's model was kept: %s", mustJSON(t, row.Request))
	}

	embed := `{"custom_id":"e-1","method":"POST","url":"/v1/embeddings","body":{"model":"m","input":["a","b"],"dimensions":8}}`
	row, err = decodeLine(1, []byte(embed), "docs.embed", core.TypeEmbedding)
	if err != nil {
		t.Fatal(err)
	}
	if row.CustomID != "e-1" || row.Embed == nil || row.Request != nil || len(row.Embed.Input) != 2 || row.Embed.Dimensions != 8 {
		t.Fatalf("embedding row %+v", row)
	}

	for _, c := range []struct {
		name, line, want string
	}{
		{"method GET", strings.Replace(chat, `"POST"`, `"GET"`, 1), "line 7: method must be POST"},
		{"a completions url", strings.Replace(chat, `/v1/chat/completions`, `/v1/completions`, 1),
			"line 7: url must be /v1/chat/completions or /v1/embeddings"},
		{"no custom_id", strings.Replace(chat, `"custom_id":"req-1",`, ``, 1), "line 7: custom_id is required"},
		{"an unknown key", strings.Replace(chat, `"method"`, `"extra":1,"method"`, 1),
			`line 7: unknown key "extra": a line holds custom_id, method, url and body, and may hold privacy`},
		{"stream", strings.Replace(chat, `"model":"gpt-x"`, `"model":"gpt-x","stream":true`, 1),
			"line 7: body: stream must not be true in a batch line"},
	} {
		_, err := decodeLine(7, []byte(c.line), "support.reply", core.TypeChat)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := decodeLine(2, []byte(embed), "support.reply", core.TypeChat); err == nil ||
		!strings.HasPrefix(err.Error(), "line 2: url /v1/embeddings does not match operation support.reply") {
		t.Errorf("an embeddings line for a chat operation: %v", err)
	}
	// Invalid UTF-8 is refused, not stored as U+FFFD under a custom_id the caller never sent.
	if _, err := decodeLine(4, []byte(strings.Replace(chat, "req-1", "req\xff1", 1)), "support.reply", core.TypeChat); !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "line 4: not valid UTF-8" {
		t.Errorf("a line of invalid UTF-8: %v", err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// line decodes one output or error line.
func line(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return v
}

// A succeeded chat row gives its answer as OpenAI encodes it, under an id that is the same on every read; an
// embedding gives the embeddings list; failed and canceled rows give the table's error lines; a sensitive row
// whose text an earlier read took gives text_deleted.
func TestOutputLines(t *testing.T) {
	const job = "0190a5b2-0000-7000-8000-000000000001"
	resp := &core.Response{ID: "resp-1", VendorModel: "vendor-small", FinishReason: "stop",
		Content: []core.ContentPart{{Type: core.PartText, Text: "hello"}}, Usage: core.Usage{InputTokens: 3, OutputTokens: 2}}
	chat := core.BatchRowResult{CustomID: "req-1", State: core.RowSucceeded, Response: resp}
	first, err := resultLine(job, chat, "small-1", 1764547200)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := resultLine(job, chat, "small-1", 1764547200)
	if !bytes.Equal(first, again) {
		t.Fatalf("two reads differ:\n%s\n%s", first, again)
	}
	got := line(t, first)
	id, _ := got["id"].(string)
	hexID := strings.TrimPrefix(id, "batch_req_")
	if len(hexID) != 24 || hexID != lineID(job, "req-1") || got["custom_id"] != "req-1" || got["error"] != nil {
		t.Fatalf("chat line %s", first)
	}
	r, _ := got["response"].(map[string]any)
	wantBody, _ := openai.EncodeResponse(resp, "small-1", 1764547200)
	body, _ := json.Marshal(r["body"])
	if r["status_code"] != float64(200) || r["request_id"] != hexID || !jsonSame(body, wantBody) {
		t.Fatalf("chat response %s, want body %s", first, wantBody)
	}
	if other, _ := resultLine(job, core.BatchRowResult{CustomID: "req-2", State: core.RowSucceeded, Response: resp}, "small-1", 1); line(t, other)["id"] == id {
		t.Fatal("two custom ids share a line id")
	}

	emb := core.BatchRowResult{CustomID: "e-1", State: core.RowSucceeded,
		Embedding: &core.EmbedResponse{Vectors: [][]float32{{0.5, 1}, {2, 3}}, Usage: core.Usage{InputTokens: 4}}}
	b, err := resultLine(job, emb, "emb-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	r, _ = line(t, b)["response"].(map[string]any)
	body, _ = json.Marshal(r["body"])
	wantEmb := `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5,1]},` +
		`{"object":"embedding","index":1,"embedding":[2,3]}],"model":"emb-1","usage":{"prompt_tokens":4,"total_tokens":4}}`
	if !jsonSame(body, []byte(wantEmb)) {
		t.Fatalf("embedding body %s, want %s", body, wantEmb)
	}

	for _, c := range []struct {
		name string
		r    core.BatchRowResult
		want string
	}{
		{"expired", core.BatchRowResult{CustomID: "x", State: core.RowFailed,
			Error: &core.BatchRowError{Kind: core.ErrExpired, Message: "the vendor batch ended without answering the row"}},
			`{"code":"batch_expired","message":"This request could not be executed before the completion window expired."}`},
		{"canceled", core.BatchRowResult{CustomID: "x", State: core.RowCanceled,
			Error: &core.BatchRowError{Kind: core.ErrCanceled, Message: "the job was canceled"}},
			`{"code":"batch_cancelled","message":"This request was cancelled."}`},
		{"budget", core.BatchRowResult{CustomID: "x", State: core.RowFailed,
			Error: &core.BatchRowError{Kind: core.ErrBudget, Message: "the job's cost cap is spent"}},
			`{"code":"budget","message":"the job's cost cap is spent"}`},
		{"text deleted", core.BatchRowResult{CustomID: "x", State: core.RowSucceeded, TextDeleted: true},
			`{"code":"text_deleted","message":"a sensitive job's answer is served once"}`},
	} {
		b, err := resultLine(job, c.r, "small-1", 1)
		if err != nil {
			t.Fatal(err)
		}
		got := line(t, b)
		e, _ := json.Marshal(got["error"])
		if got["response"] != nil || got["custom_id"] != "x" || got["id"] != "batch_req_"+lineID(job, "x") || !jsonSame(e, []byte(c.want)) {
			t.Errorf("%s: %s, want error %s", c.name, b, c.want)
		}
		if !strings.Contains(string(b), `"response":null`) {
			t.Errorf("%s: response is not null: %s", c.name, b)
		}
	}
}

func jsonSame(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}

// A job's output file exists once it ended with a succeeded row, its error file once it ended with a failed or
// canceled row.
func TestBatchOutputFiles(t *testing.T) {
	const id = "0190a5b2-0000-7000-8000-000000000001"
	for _, c := range []struct {
		name          string
		state         core.BatchJobState
		counts        core.RowCounts
		output, error string
	}{
		{"running", core.JobRunning, core.RowCounts{Total: 3, Succeeded: 2, Failed: 1}, "", ""},
		{"completed with both", core.JobCompleted, core.RowCounts{Total: 3, Succeeded: 2, Failed: 1}, "file-out-" + id, "file-err-" + id},
		{"completed, none failed", core.JobCompleted, core.RowCounts{Total: 2, Succeeded: 2}, "file-out-" + id, ""},
		{"canceled, only canceled rows", core.JobCanceled, core.RowCounts{Total: 2, Canceled: 2}, "", "file-err-" + id},
	} {
		out, errs := batchOutputFiles(core.BatchJob{ID: id, State: c.state, Counts: c.counts})
		if out != c.output || errs != c.error {
			t.Errorf("%s: %q %q, want %q %q", c.name, out, errs, c.output, c.error)
		}
	}
}

// The line reader skips nothing itself, counts every byte, refuses a line past 1 MiB as soon as it passes, and a file
// past its limit with ErrTooLarge.
func TestLineReader(t *testing.T) {
	lr := newLineReader(strings.NewReader("a\n\nbc\r\nd"), 1<<20)
	var got []string
	for {
		l, err := lr.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(l))
	}
	if strings.Join(got, "|") != "a||bc\r|d" || lr.n != 4 || lr.bytes != 8 {
		t.Fatalf("lines %q, n %d, bytes %d", got, lr.n, lr.bytes)
	}

	exact := strings.Repeat("x", maxLineBytes)
	lr = newLineReader(strings.NewReader(exact+"\n"+exact+"x\n"), 10<<20)
	if l, err := lr.next(); err != nil || len(l) != maxLineBytes {
		t.Fatalf("a line of 1 MiB: %d %v", len(l), err)
	}
	if _, err := lr.next(); !errors.Is(err, core.ErrInvalid) || err.Error() != "line 2 is longer than 1 MiB" {
		t.Fatalf("a line of 1 MiB + 1: %v", err)
	}

	lr = newLineReader(strings.NewReader(strings.Repeat("ab\n", 10)), 20)
	var err error
	for err == nil {
		_, err = lr.next()
	}
	if !errors.Is(err, core.ErrTooLarge) {
		t.Fatalf("a file past its limit: %v", err)
	}
}

// A file name keeps its text cut to 255 bytes at a character boundary; nothing left is upload.jsonl.
func TestFileName(t *testing.T) {
	long := strings.Repeat("é", 200) // 400 bytes
	if got := fileName(long); len(got) != 254 || got != strings.Repeat("é", 127) {
		t.Errorf("a long name: %d bytes", len(got))
	}
	for in, want := range map[string]string{"rows.jsonl": "rows.jsonl", "": "upload.jsonl", "a\x00b\n": "ab", "\x01": "upload.jsonl"} {
		if got := fileName(in); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
}

// The output file of a job on an operation that names a family carries the family's current model, the model its
// rows ran; one on a model carries that model.
func TestModelOfFamily(t *testing.T) {
	chat := []core.OperationType{core.TypeChat}
	route := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "swift-2"}}}}
	snap := &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}},
		Models:  map[string]core.ModelSpec{"swift-2": {Types: chat, Route: route}},
		Groups:  map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply":  {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift"}},
			"support.pinned": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift-2"}},
		},
		Families: map[string]core.FamilySpec{"swift": {CatalogFamily: "acme/swift", Current: "swift-2", Follow: "latest"}},
	}
	f := &files{e: &Env{Deps: Deps{Registry: registry.New(snapStore{snap: snap}, time.Hour, slog.New(slog.DiscardHandler))}}}
	for _, op := range []string{"support.reply", "support.pinned"} {
		if got := f.modelOf(&core.BatchJob{Project: "demo", Operation: op}); got != "swift-2" {
			t.Errorf("%s: model %q, want swift-2", op, got)
		}
	}
}
