// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// jobRecorder wraps the server's Jobs part and records every create, add and start it is asked for, in
// order, with the rows each one carried, before it passes the call on.
type jobRecorder struct {
	core.Jobs
	mu    sync.Mutex
	calls []string // "create <rows>", "add <rows>", "start"
	rows  []core.BatchRowIn
	onAdd func() // when set, runs at each add before it is passed on
}

// setOnAdd sets the function each add runs.
func (r *jobRecorder) setOnAdd(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onAdd = f
}

func (r *jobRecorder) record(call string, rows []core.BatchRowIn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
	r.rows = append(r.rows, rows...)
}

func (r *jobRecorder) seen() ([]string, []core.BatchRowIn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls), slices.Clone(r.rows)
}

func (r *jobRecorder) Create(ctx context.Context, p core.Principal, in core.BatchJobCreate, o core.CreateOptions) (*core.BatchJob, bool, error) {
	r.record(fmt.Sprintf("create %d", len(in.Rows)), in.Rows)
	return r.Jobs.Create(ctx, p, in, o)
}

func (r *jobRecorder) AddRows(ctx context.Context, p core.Principal, jobID string, rows []core.BatchRowIn) (core.BatchRowsAdded, error) {
	r.record(fmt.Sprintf("add %d", len(rows)), rows)
	r.mu.Lock()
	onAdd := r.onAdd
	r.mu.Unlock()
	if onAdd != nil {
		onAdd()
	}
	return r.Jobs.AddRows(ctx, p, jobID, rows)
}

func (r *jobRecorder) Start(ctx context.Context, p core.Principal, jobID string) (*core.BatchJob, error) {
	r.record("start", nil)
	return r.Jobs.Start(ctx, p, jobID)
}

// submitExtra adds to the acceptance slice an embedding model and operation, docs.embed, and an operation
// that refuses batch jobs, support.quiet. Every name is invented.
const submitExtra = `kind: model
name: emb-1
spec:
  types: [embedding]
  price: {input: 0.1}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: e1}
---
kind: operation
name: docs.embed
spec: {group: support, type: embedding, settings: {model: emb-1}}
---
kind: operation
name: support.quiet
spec: {group: support, type: chat, no_batch: true, settings: {model: small-1}}
`

// submitServer is a test server with the acceptance slice, submitExtra and a recorder on its Jobs part.
func submitServer(t *testing.T) (*servertest.Server, *jobRecorder) {
	t.Helper()
	rec := &jobRecorder{}
	srv := servertest.Start(t, func(p *api.Parts) {
		rec.Jobs = p.Batch.Jobs
		p.Batch.Jobs = rec
	})
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "apply", submitFile(t, "extra.yaml", submitExtra), "--reason", "test")
	return srv, rec
}

// submitFile writes content to a new file named name and answers its path.
func submitFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// nativeRow is one native chat row with a short invented text.
func nativeRow(id string) string {
	return fmt.Sprintf(`{"custom_id":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Summarize note %s."}]}],"max_tokens":64}}`, id, id)
}

// nativeRows is n native chat rows, r-1 to r-n, one per line.
func nativeRows(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString(nativeRow(fmt.Sprintf("r-%d", i)) + "\n")
	}
	return b.String()
}

// submitJobs is the project's jobs, newest first.
func submitJobs(t *testing.T, srv *servertest.Server) []core.BatchJob {
	t.Helper()
	jobs, _, err := srv.Store.ListBatchJobs(context.Background(), srv.Project, core.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

// oneJob decodes stdout, which must be exactly one JSON value: a job.
func oneJob(t *testing.T, stdout string) core.BatchJob {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var job core.BatchJob
	if err := dec.Decode(&job); err != nil {
		t.Fatalf("stdout is not a job: %v\n%s", err, stdout)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		t.Fatalf("stdout holds more than one JSON value: %s", stdout)
	}
	return job
}

// submitErrorCode is error.code of a JSON answer on stdout.
func submitErrorCode(t *testing.T, stdout string) string {
	t.Helper()
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &e); err != nil {
		t.Fatalf("stdout is not one JSON value: %v\n%s", err, stdout)
	}
	return e.Error.Code
}

// TestSubmitCreatesAddsStarts proves submit creates the job with no rows, adds the file in pages of at
// most 10000 rows, starts it, and under --json prints one JSON value: the started job.
func TestSubmitCreatesAddsStarts(t *testing.T) {
	srv, rec := submitServer(t)
	path := submitFile(t, "rows.jsonl", nativeRows(25_000))
	out, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply", "--within", "4h", "--lanes", "batch,sync", "--json")
	if code != cli.ExitOK {
		t.Fatalf("submit: exit %d\nstderr: %s\nstdout: %s", code, errOut, out)
	}
	job := oneJob(t, out)
	if job.State != core.JobRunning || job.Counts.Total != 25_000 || job.Operation != "support.reply" ||
		job.Spec.Within != "4h" || !slices.Equal(job.Spec.Lanes, []string{"batch", "sync"}) {
		t.Errorf("job: state %s, total %d, operation %s, spec %+v; want running, 25000, support.reply, within 4h, lanes batch,sync",
			job.State, job.Counts.Total, job.Operation, job.Spec)
	}
	calls, rows := rec.seen()
	if want := []string{"create 0", "add 10000", "add 10000", "add 5000", "start"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
	if len(rows) != 25_000 || rows[0].CustomID != "r-1" || rows[24_999].CustomID != "r-25000" {
		t.Errorf("%d rows sent, want 25000 from r-1 to r-25000", len(rows))
	}
	if errOut != "" {
		t.Errorf("stderr %q, want nothing without --wait", errOut)
	}
}

// smallPages makes one add of submit carry at most 30 KiB of JSON for the test, not 30 MiB.
func smallPages(t *testing.T) {
	old := *cli.SubmitPageBytes
	*cli.SubmitPageBytes = 30 << 10
	t.Cleanup(func() { *cli.SubmitPageBytes = old })
}

// TestSubmitPagesByBytes proves a page is also cut at its byte cap (30 MiB of JSON, under the add route's
// 32 MiB body cap; 30 KiB here).
func TestSubmitPagesByBytes(t *testing.T) {
	srv, rec := submitServer(t)
	smallPages(t)
	// 50 rows of 701 bytes each: 43 make a page of 30,196 bytes, and a 44th would pass 30 KiB.
	const size = 700
	var b strings.Builder
	for i := 1; i <= 50; i++ {
		row := nativeRow(fmt.Sprintf("big-%02d", i))
		pad := strings.Repeat("x", size-len(row))
		b.WriteString(strings.Replace(row, "Summarize note", "Summarize note "+pad, 1) + "\n")
	}
	out, errOut, code := srv.CLI(t, "batch", "submit", submitFile(t, "big.jsonl", b.String()), "--op", "support.reply", "--json")
	if code != cli.ExitOK {
		t.Fatalf("submit: exit %d\nstderr: %s\nstdout: %s", code, errOut, out)
	}
	if job := oneJob(t, out); job.Counts.Total != 50 {
		t.Errorf("job total %d, want 50", job.Counts.Total)
	}
	calls, _ := rec.seen()
	if want := []string{"create 0", "add 43", "add 7", "start"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

// TestSubmitRowTooLarge proves a row that grows past the page cap when an OpenAI line is turned into it
// is a bad line: exit 2 naming the line, and nothing is sent.
func TestSubmitRowTooLarge(t *testing.T) {
	srv, rec := submitServer(t)
	smallPages(t)
	// 6,000 bytes of "<" in the line become 36,000 in the row, which writes each one as \u003c.
	line := fmt.Sprintf(`{"custom_id": "big-1", "method": "POST", "url": "/v1/chat/completions", "body": {"messages": [{"role": "user", "content": %q}]}}`,
		strings.Repeat("<", 6000))
	path := submitFile(t, "big.jsonl", line+"\n")
	if _, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply", "--format", "openai"); code != cli.ExitUsage ||
		!strings.Contains(errOut, path+":1: the row is larger than") {
		t.Errorf("submit of a line whose row passes the page cap: exit %d, stderr %q; want 2 naming line 1", code, errOut)
	}
	if calls, _ := rec.seen(); len(calls) != 0 {
		t.Errorf("calls %q, want none", calls)
	}
}

// TestSubmitBadLineSendsNothing proves the whole file is checked before anything is sent: a bad line, or
// a file with no rows, exits 2 naming the file and line, and no job exists.
func TestSubmitBadLineSendsNothing(t *testing.T) {
	srv, rec := submitServer(t)
	lines := strings.Split(strings.TrimSuffix(nativeRows(8), "\n"), "\n")
	lines[6] = "this is not JSON"
	path := submitFile(t, "rows.jsonl", strings.Join(lines, "\n")+"\n")
	out, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply")
	if code != cli.ExitUsage || !strings.Contains(errOut, path+":7: ") || out != "" {
		t.Errorf("submit of a bad line 7: exit %d, stdout %q, stderr %q; want 2 and %s:7:", code, out, errOut, path)
	}
	out, _, code = srv.CLI(t, "batch", "submit", path, "--op", "support.reply", "--json")
	if got := submitErrorCode(t, out); code != cli.ExitUsage || got != cli.CodeUsage || !strings.Contains(out, path+":7: ") {
		t.Errorf("submit --json of a bad line 7: exit %d, %s", code, out)
	}
	for _, c := range []struct{ name, content, want string }{
		{"empty.jsonl", "\n\n", "holds no rows"},
		{"array.jsonl", nativeRow("a") + "\n[1]\n", ":2: "},
		{"noid.jsonl", `{"request": {"messages": []}}` + "\n", ":1: "},
		{"unknown.jsonl", `{"custom_id": "a", "reqest": {}}` + "\n", ":1: "},
		{"both.jsonl", `{"custom_id": "a", "request": {"messages": []}, "embed": {"input": ["x"]}}` + "\n", ":1: "},
		{"region.jsonl", nativeRow("a") + "\n" + strings.Replace(nativeRow("b"), `"custom_id"`, `"privacy": {"regions": ["EU"]}, "custom_id"`, 1) + "\n",
			":2: privacy.regions"},
	} {
		_, errOut, code = srv.CLI(t, "batch", "submit", submitFile(t, c.name, c.content), "--op", "support.reply")
		if code != cli.ExitUsage || !strings.Contains(errOut, c.want) {
			t.Errorf("submit of %s: exit %d, stderr %q; want 2 and %q", c.name, code, errOut, c.want)
		}
	}
	// Bad flags are usage errors too, before the file is read.
	for _, args := range [][]string{
		{path},
		{path, "--op", "support.reply", "--within", "4h", "--deadline", "2026-12-01T09:00:00Z"},
		{path, "--op", "support.reply", "--format", "csv"},
		{"-", "--op", "support.reply"},
		{path, "--op", "support.reply", "extra"},
	} {
		if _, errOut, code = srv.CLI(t, append([]string{"batch", "submit"}, args...)...); code != cli.ExitUsage {
			t.Errorf("submit %q: exit %d, stderr %q; want 2", args, code, errOut)
		}
	}
	if _, _, code = srv.CLI(t, "batch", "submit", filepath.Join(t.TempDir(), "missing.jsonl"), "--op", "support.reply"); code != cli.ExitError {
		t.Errorf("submit of a missing file: exit %d, want 1", code)
	}
	if calls, _ := rec.seen(); len(calls) != 0 {
		t.Errorf("calls %q, want none", calls)
	}
	if jobs := submitJobs(t, srv); len(jobs) != 0 {
		t.Errorf("%d jobs stored, want none", len(jobs))
	}
}

// TestSubmitOpenAIFormat proves --format openai turns each OpenAI batch line into a native row: the chat
// body through openai.DecodeRequest, the embeddings body's input and dimensions into embed, a privacy object
// into the row's privacy; and that a line with another URL, or a privacy that is not that object, exits 2.
func TestSubmitOpenAIFormat(t *testing.T) {
	srv, rec := submitServer(t)
	bodies := []string{
		`{"model": "any", "messages": [{"role": "user", "content": "Summarize: the bus came early."}], "max_tokens": 64}`,
		`{"model": "any", "messages": [{"role": "system", "content": "Be brief."}, {"role": "user", "content": "Summarize: rain all week."}], "temperature": 0.2}`,
		`{"model": "any", "messages": [{"role": "user", "content": [{"type": "text", "text": "Summarize: a quiet street."}]}], "max_completion_tokens": 32}`,
	}
	var file strings.Builder
	for i, body := range bodies {
		privacy := ""
		if i == 0 {
			privacy = `"privacy": {"zdr": true}, `
		}
		fmt.Fprintf(&file, `{"custom_id": "q-%d", "method": "POST", "url": "/v1/chat/completions", %s"body": %s}`+"\n", i+1, privacy, body)
	}
	out, errOut, code := srv.CLI(t, "batch", "submit", submitFile(t, "openai.jsonl", file.String()), "--op", "support.reply", "--format", "openai", "--json")
	if code != cli.ExitOK {
		t.Fatalf("submit --format openai: exit %d\nstderr: %s\nstdout: %s", code, errOut, out)
	}
	if job := oneJob(t, out); job.Counts.Total != 3 || job.State != core.JobRunning {
		t.Errorf("job: total %d, state %s; want 3, running", job.Counts.Total, job.State)
	}
	_, rows := rec.seen()
	if len(rows) != 3 {
		t.Fatalf("%d rows sent, want 3", len(rows))
	}
	for i, body := range bodies {
		want, _, err := openai.DecodeRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(rows[i].Request)
		exp, _ := json.Marshal(want)
		if rows[i].CustomID != fmt.Sprintf("q-%d", i+1) || rows[i].Embed != nil || !bytes.Equal(got, exp) {
			t.Errorf("row %d: custom_id %q, request %s; want q-%d and %s", i, rows[i].CustomID, got, i+1, exp)
		}
	}
	if rows[0].Privacy == nil || !rows[0].Privacy.ZDR || rows[1].Privacy != nil {
		t.Errorf("privacy %+v and %+v, want zdr on the first row only", rows[0].Privacy, rows[1].Privacy)
	}

	// Embedding lines: input as a string or a list, and dimensions.
	emb := `{"custom_id": "v-1", "method": "POST", "url": "/v1/embeddings", "body": {"model": "any", "input": "a short note"}}` + "\n" +
		`{"custom_id": "v-2", "method": "POST", "url": "/v1/embeddings", "body": {"model": "any", "input": ["one", "two"], "dimensions": 4}}` + "\n"
	out, errOut, code = srv.CLI(t, "batch", "submit", submitFile(t, "emb.jsonl", emb), "--op", "docs.embed", "--format", "openai", "--json")
	if code != cli.ExitOK {
		t.Fatalf("submit of embedding lines: exit %d\nstderr: %s\nstdout: %s", code, errOut, out)
	}
	_, rows = rec.seen()
	if len(rows) != 5 {
		t.Fatalf("%d rows sent, want 5", len(rows))
	}
	for i, want := range []core.EmbedRequest{{Input: []string{"a short note"}}, {Input: []string{"one", "two"}, Dimensions: 4}} {
		r := rows[3+i]
		if r.CustomID != fmt.Sprintf("v-%d", i+1) || r.Request != nil || r.Embed == nil || !slices.Equal(r.Embed.Input, want.Input) || r.Embed.Dimensions != want.Dimensions {
			t.Errorf("embedding row %d: %+v, want embed %+v", i, r, want)
		}
	}

	// A line with another URL, or one that is not an OpenAI batch line, sends nothing.
	before := len(submitJobs(t, srv))
	for _, line := range []string{
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/other", "body": {}}`,
		`{"custom_id": "x-1", "method": "GET", "url": "/v1/chat/completions", "body": {}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/chat/completions", "body": {"messages": "nope"}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/embeddings", "body": {"input": [1, 2]}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/embeddings", "body": {"input": null}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/embeddings", "body": {"input": ""}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/embeddings", "body": {"input": ["one", ""]}}`,
		`{"method": "POST", "url": "/v1/chat/completions", "body": {"messages": [{"role": "user", "content": "x"}]}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/chat/completions", "privacy": "zdr", "body": {"messages": [{"role": "user", "content": "x"}]}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/chat/completions", "privacy": {"zdr": true, "color": 1}, "body": {"messages": [{"role": "user", "content": "x"}]}}`,
		`{"custom_id": "x-1", "method": "POST", "url": "/v1/chat/completions", "privacy": {"regions": ["EU"]}, "body": {"messages": [{"role": "user", "content": "x"}]}}`,
	} {
		good := `{"custom_id": "ok-1", "method": "POST", "url": "/v1/chat/completions", "body": ` + bodies[0] + `}`
		path := submitFile(t, "bad.jsonl", good+"\n"+line+"\n")
		if _, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply", "--format", "openai"); code != cli.ExitUsage ||
			!strings.Contains(errOut, path+":2: ") {
			t.Errorf("submit of %s: exit %d, stderr %q; want 2 naming line 2", line, code, errOut)
		}
	}
	if after := len(submitJobs(t, srv)); after != before {
		t.Errorf("bad OpenAI lines stored %d jobs, want none", after-before)
	}
}

// TestSubmitOpenAIPrivacyNotObject proves that an OpenAI batch line whose privacy is not a requirement object, null
// and a null field included, exits 2 with the server's message and sends nothing: a line that fills privacy from a
// template and leaves it unset never loses the requirement quietly.
func TestSubmitOpenAIPrivacyNotObject(t *testing.T) {
	srv, _ := submitServer(t)
	before := len(submitJobs(t, srv))
	body := `"body": {"messages": [{"role": "user", "content": "x"}]}`
	good := `{"custom_id": "ok-1", "method": "POST", "url": "/v1/chat/completions", ` + body + `}`
	for _, privacy := range []string{`null`, `"zdr"`, `[]`, `{"zdr": null}`, `{"zdr": true, "no_training": null}`, `{"regions": null}`,
		`{"zdr": true, "color": 1}`} {
		line := `{"custom_id": "x-1", "method": "POST", "url": "/v1/chat/completions", "privacy": ` + privacy + `, ` + body + `}`
		path := submitFile(t, "bad.jsonl", good+"\n"+line+"\n")
		want := path + ":2: privacy must be an object of zdr, no_training and regions, as a call's privacy"
		if _, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply", "--format", "openai"); code != cli.ExitUsage ||
			!strings.Contains(errOut, want) {
			t.Errorf("privacy %s: exit %d, stderr %q; want 2 and %q", privacy, code, errOut, want)
		}
	}
	if after := len(submitJobs(t, srv)); after != before {
		t.Errorf("bad privacy lines stored %d jobs, want none", after-before)
	}
}

// TestSubmitNativePrivacyNotObject is TestSubmitOpenAIPrivacyNotObject for native lines: a row whose privacy is null
// or holds a null field exits 2 and sends nothing, the same as an OpenAI line, so the row cannot go to flex or a
// vendor batch with no requirement.
func TestSubmitNativePrivacyNotObject(t *testing.T) {
	srv, _ := submitServer(t)
	before := len(submitJobs(t, srv))
	for _, privacy := range []string{`null`, `"zdr"`, `[]`, `{"zdr": null}`, `{"zdr": true, "no_training": null}`, `{"regions": null}`,
		`{"zdr": true, "color": 1}`} {
		line := strings.Replace(nativeRow("x-1"), `"custom_id"`, `"privacy": `+privacy+`, "custom_id"`, 1)
		path := submitFile(t, "bad.jsonl", nativeRow("ok-1")+"\n"+line+"\n")
		want := path + ":2: not a row: privacy must be an object of zdr, no_training and regions, as a call's privacy"
		if _, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply"); code != cli.ExitUsage ||
			!strings.Contains(errOut, want) {
			t.Errorf("privacy %s: exit %d, stderr %q; want 2 and %q", privacy, code, errOut, want)
		}
	}
	if after := len(submitJobs(t, srv)); after != before {
		t.Errorf("bad privacy lines stored %d jobs, want none", after-before)
	}
	// A row with a privacy object still goes in.
	path := submitFile(t, "zdr.jsonl", strings.Replace(nativeRow("z-1"), `"custom_id"`, `"privacy": {"zdr": true}, "custom_id"`, 1)+"\n")
	if _, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply"); code != cli.ExitOK {
		t.Errorf("a zdr row: exit %d, stderr %q", code, errOut)
	}
}

// submitRun is one run of the CLI that ends on its own goroutine.
type submitRun struct {
	stdout, stderr string
	code           int
}

// submitStart runs bobr with args against srv on its own goroutine, with ctx, and answers the channel its
// result comes on.
func submitStart(ctx context.Context, srv *servertest.Server, args ...string) <-chan submitRun {
	done := make(chan submitRun, 1)
	go func() {
		var out, errOut bytes.Buffer
		code := cli.Main(ctx, cli.Env{Args: args, Getenv: func(k string) string { return srv.Env[k] },
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Version: "test"})
		done <- submitRun{out.String(), errOut.String(), code}
	}()
	return done
}

// runningJob waits until the project has one running job and answers it.
func runningJob(t *testing.T, srv *servertest.Server) core.BatchJob {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		jobs, _, err := srv.Store.ListBatchJobs(context.Background(), srv.Project, core.JobFilter{State: core.JobRunning})
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) == 1 {
			return jobs[0]
		}
	}
	t.Fatal("no running job after 30 seconds")
	return core.BatchJob{}
}

// shortPolls makes submit --wait read the job every 50 ms for the test.
func shortPolls(t *testing.T) {
	old := *cli.SubmitPollEvery
	*cli.SubmitPollEvery = 50 * time.Millisecond
	t.Cleanup(func() { *cli.SubmitPollEvery = old })
}

// TestSubmitWait proves --wait reads the job until it ends, showing one progress line per read on stderr,
// then prints the ended job and exits 0.
func TestSubmitWait(t *testing.T) {
	srv, _ := submitServer(t)
	shortPolls(t)
	path := submitFile(t, "rows.jsonl", nativeRows(3))
	done := submitStart(context.Background(), srv, "batch", "submit", path, "--op", "support.reply", "--wait")

	job := runningJob(t, srv)
	time.Sleep(200 * time.Millisecond) // a few reads while it runs
	now := time.Now().UTC()
	if _, err := srv.Store.MoveBatchJob(context.Background(), srv.Project, job.ID, core.JobRunning, core.JobCompleted, core.JobMove{EndedAt: &now}); err != nil {
		t.Fatal(err)
	}
	var run submitRun
	select {
	case run = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("submit --wait did not end 30 seconds after the job completed")
	}
	if run.code != cli.ExitOK {
		t.Fatalf("submit --wait: exit %d\nstderr: %s\nstdout: %s", run.code, run.stderr, run.stdout)
	}
	if got := oneJob(t, run.stdout); got.ID != job.ID || got.State != core.JobCompleted {
		t.Errorf("printed job %s in state %s, want %s completed", got.ID, got.State, job.ID)
	}
	lines := strings.Split(strings.TrimSpace(run.stderr), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "job "+job.ID+": running") || !strings.HasPrefix(lines[len(lines)-1], "job "+job.ID+": completed") {
		t.Errorf("stderr %q, want a progress line per read, running then completed", run.stderr)
	}

	// Under --json, stderr stays empty and stdout holds the one job.
	done = submitStart(context.Background(), srv, "batch", "submit", path, "--op", "support.reply", "--wait", "--json")
	job = runningJob(t, srv)
	now = time.Now().UTC()
	if _, err := srv.Store.MoveBatchJob(context.Background(), srv.Project, job.ID, core.JobRunning, core.JobCanceled, core.JobMove{EndedAt: &now}); err != nil {
		t.Fatal(err)
	}
	run = <-done
	if got := oneJob(t, run.stdout); run.code != cli.ExitOK || got.State != core.JobCanceled || run.stderr != "" {
		t.Errorf("submit --wait --json: exit %d, state %s, stderr %q; want 0, canceled and no stderr", run.code, got.State, run.stderr)
	}
}

// TestSubmitWaitInterrupted proves Ctrl-C while waiting exits 1, names the job on stderr, and leaves it running.
func TestSubmitWaitInterrupted(t *testing.T) {
	srv, _ := submitServer(t)
	shortPolls(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := submitStart(ctx, srv, "batch", "submit", submitFile(t, "rows.jsonl", nativeRows(3)), "--op", "support.reply", "--wait")
	job := runningJob(t, srv)
	cancel()
	run := <-done
	if run.code != cli.ExitError || !strings.Contains(run.stderr, "bobr batch cancel "+job.ID) {
		t.Errorf("submit --wait interrupted: exit %d, stderr %q; want 1 and bobr batch cancel %s", run.code, run.stderr, job.ID)
	}
	if jobs := submitJobs(t, srv); len(jobs) != 1 || jobs[0].State != core.JobRunning {
		t.Errorf("jobs %+v, want the one job still running", jobs)
	}
}

// TestSubmitInterruptedWhileAdding proves Ctrl-C while the rows are being added exits 1, not 4 (bobr not
// reached, which a caller may retry), and names the job it leaves.
func TestSubmitInterruptedWhileAdding(t *testing.T) {
	srv, rec := submitServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec.setOnAdd(cancel)
	run := <-submitStart(ctx, srv, "batch", "submit", submitFile(t, "rows.jsonl", nativeRows(3)), "--op", "support.reply")
	jobs := submitJobs(t, srv)
	if len(jobs) != 1 {
		t.Fatalf("%d jobs stored, want 1", len(jobs))
	}
	id := jobs[0].ID
	if run.code != cli.ExitError || !strings.Contains(run.stderr, "job "+id+" is left as it is; cancel it with: bobr batch cancel "+id) {
		t.Errorf("submit interrupted while adding: exit %d, stderr %q; want 1 and the cancel line for %s", run.code, run.stderr, id)
	}
	if jobs[0].State != core.JobDraft {
		t.Errorf("job state %s, want draft: the start was never sent", jobs[0].State)
	}
}

// TestSubmitReportsSkipped proves submit says on stderr how many rows the server skipped for a custom_id
// already in the job or repeated in the file, and keeps stderr empty under --json.
func TestSubmitReportsSkipped(t *testing.T) {
	srv, _ := submitServer(t)
	path := submitFile(t, "rows.jsonl", nativeRows(3)+nativeRow("r-2")+"\n")
	out, errOut, code := srv.CLI(t, "batch", "submit", path, "--op", "support.reply")
	if code != cli.ExitOK || !strings.Contains(errOut, "1 of 4 rows skipped: custom_id already in the job or repeated in the file") {
		t.Errorf("submit of a repeated custom_id: exit %d, stderr %q; want 0 and 1 of 4 rows skipped", code, errOut)
	}
	if job := oneJob(t, out); job.Counts.Total != 3 {
		t.Errorf("job total %d, want 3", job.Counts.Total)
	}
	if _, errOut, code = srv.CLI(t, "batch", "submit", path, "--op", "support.reply", "--json"); code != cli.ExitOK || errOut != "" {
		t.Errorf("submit --json of a repeated custom_id: exit %d, stderr %q; want 0 and no stderr", code, errOut)
	}
}

// TestSubmitFailureNamesJob proves a request that fails after the create exits with its code and tells
// how to cancel the job it leaves.
func TestSubmitFailureNamesJob(t *testing.T) {
	srv, rec := submitServer(t)
	var file strings.Builder
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(&file, `{"custom_id": "e-%d", "embed": {"input": ["x"]}}`+"\n", i)
	}
	out, errOut, code := srv.CLI(t, "batch", "submit", submitFile(t, "emb.jsonl", file.String()), "--op", "support.reply")
	jobs := submitJobs(t, srv)
	if len(jobs) != 1 {
		t.Fatalf("%d jobs stored, want 1", len(jobs))
	}
	id := jobs[0].ID
	if code != cli.ExitAPI || !strings.Contains(errOut, "error: invalid: ") ||
		!strings.Contains(errOut, "job "+id+" is left as it is; cancel it with: bobr batch cancel "+id) || out != "" {
		t.Errorf("submit of embed rows to a chat operation: exit %d, stdout %q, stderr %q; want 5 and the cancel line for %s", code, out, errOut, id)
	}
	if jobs[0].State != core.JobDraft {
		t.Errorf("job state %s, want draft", jobs[0].State)
	}
	if calls, _ := rec.seen(); !slices.Equal(calls, []string{"create 0", "add 3"}) {
		t.Errorf("calls %q, want create 0, add 3 and no start", calls)
	}
}

// TestSubmitRefusesNoBatch proves an operation that refuses batch jobs is refused at the create, with
// batch_refused, and nothing is stored.
func TestSubmitRefusesNoBatch(t *testing.T) {
	srv, rec := submitServer(t)
	out, errOut, code := srv.CLI(t, "batch", "submit", submitFile(t, "rows.jsonl", nativeRows(3)), "--op", "support.quiet", "--json")
	if got := submitErrorCode(t, out); code != cli.ExitAPI || got != "batch_refused" {
		t.Errorf("submit to a no_batch operation: exit %d, error code %q, stderr %q; want 5 and batch_refused", code, got, errOut)
	}
	if strings.Contains(errOut, "bobr batch cancel") {
		t.Errorf("stderr %q names a job, but none was created", errOut)
	}
	if jobs := submitJobs(t, srv); len(jobs) != 0 {
		t.Errorf("%d jobs stored, want none", len(jobs))
	}
	if calls, _ := rec.seen(); !slices.Equal(calls, []string{"create 0"}) {
		t.Errorf("calls %q, want only the refused create", calls)
	}
}

// The usage line names every flag batch submit takes, so bobr help and the docs lint (which reads a local
// command's flags from its usage line) know them all.
func TestSubmitUsageNamesEveryFlag(t *testing.T) {
	out, _, code := run(map[string]string{"HOME": t.TempDir()}, "", "batch", "submit", "--help")
	usage, flags, _ := strings.Cut(out, "\n")
	if code != cli.ExitOK || !strings.HasPrefix(usage, "Usage: bobr batch submit <file> --op <operation> ") {
		t.Fatalf("batch submit --help: exit %d, first line %q", code, usage)
	}
	var names []string
	for line := range strings.Lines(flags) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "--"); ok {
			names = append(names, strings.Fields(name)[0])
		}
	}
	if len(names) < 10 {
		t.Fatalf("batch submit --help lists %d flags, want 10: %q", len(names), out)
	}
	for _, name := range names {
		if !strings.Contains(usage+" ", "--"+name+" ") && !strings.Contains(usage, "--"+name+"]") {
			t.Errorf("the usage line %q does not name --%s", usage, name)
		}
	}
}
