// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// filesServer is a server with the acceptance slice on two fake vendors: operation support.reply (chat) on small-1.
func filesServer(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, fakevendor.Start(t))
	return srv, a
}

// formPart is one part of a multipart body: a field, or a file when filename is set.
type formPart struct{ name, filename, value string }

func purposePart(v string) formPart { return formPart{name: "purpose", value: v} }

func filePart(content string) formPart {
	return formPart{name: "file", filename: "rows.jsonl", value: content}
}

// multipartBody writes parts in order, as the OpenAI client does, and answers the body and its content type.
func multipartBody(t *testing.T, parts ...formPart) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		var err error
		if p.filename != "" {
			w, e := mw.CreateFormFile(p.name, p.filename)
			if e == nil {
				_, e = w.Write([]byte(p.value))
			}
			err = e
		} else {
			err = mw.WriteField(p.name, p.value)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String(), mw.FormDataContentType()
}

// upload posts parts to POST /v1/files as auth ("" for the admin key) with operation op ("" sends no header).
func upload(t *testing.T, srv *servertest.Server, auth, op string, parts ...formPart) (*http.Response, []byte) {
	t.Helper()
	body, ct := multipartBody(t, parts...)
	header := []string{"Content-Type", ct}
	if op != "" {
		header = append(header, core.HeaderOperation, op)
	}
	if auth != "" {
		header = append(header, "Authorization", auth)
	}
	return srv.Do(t, http.MethodPost, "/v1/files", body, header...)
}

// uploadOK uploads content for op as auth and answers the file object.
func uploadOK(t *testing.T, srv *servertest.Server, auth, op, content string) core.BatchFile {
	t.Helper()
	resp, body := upload(t, srv, auth, op, purposePart("batch"), filePart(content))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: %d %s", resp.StatusCode, body)
	}
	var f core.BatchFile
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return f
}

// chatLine is one batch input line for the chat url whose text says "text of <id>".
func chatLine(id string) string {
	return fmt.Sprintf(`{"custom_id":%q,"method":"POST","url":"/v1/chat/completions",`+
		`"body":{"model":"gpt-x","messages":[{"role":"user","content":"text of %s"}]}}`, id, id)
}

func embedLine(id string) string {
	return fmt.Sprintf(`{"custom_id":%q,"method":"POST","url":"/v1/embeddings","body":{"model":"m","input":"text of %s"}}`, id, id)
}

func jsonl(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

func chatFile(ids ...string) string {
	lines := make([]string, len(ids))
	for i, id := range ids {
		lines[i] = chatLine(id)
	}
	return jsonl(lines...)
}

// wantFileError checks an answer in OpenAI's error shape: the status, the code, and the message when message is
// not "" (a prefix when it ends with "...").
func wantFileError(t *testing.T, what string, resp *http.Response, body []byte, status int, code, message string) {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Errorf("%s: not JSON: %s", what, body)
		return
	}
	e, _ := v["error"].(map[string]any)
	msg, _ := e["message"].(string)
	okMsg := message == "" || msg == message ||
		strings.HasSuffix(message, "...") && strings.HasPrefix(msg, strings.TrimSuffix(message, "..."))
	if p, has := e["param"]; resp.StatusCode != status || e["code"] != code || !okMsg || !has || p != nil || e["type"] == nil {
		t.Errorf("%s: %d %s, want %d %s %q in OpenAI's error shape", what, resp.StatusCode, body, status, code, message)
	}
}

// projectCount answers how many rows of table belong to the server's project (batch_rows through their job).
func projectCount(t *testing.T, srv *servertest.Server, table string) int {
	t.Helper()
	q := `SELECT count(*) FROM batch_jobs WHERE project = $1`
	if table == "batch_rows" {
		q = `SELECT count(*) FROM batch_rows r JOIN batch_jobs j ON j.id = r.job_id WHERE j.project = $1`
	}
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), q, srv.Project).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// jobOfFile answers the job an uploaded file names.
func jobOfFile(t *testing.T, srv *servertest.Server, fileID string) *core.BatchJob {
	t.Helper()
	f, err := srv.Store.GetBatchFile(context.Background(), srv.Project, fileID)
	if err != nil {
		t.Fatal(err)
	}
	job, err := srv.Store.GetBatchJob(context.Background(), srv.Project, f.JobID)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func customIDs(t *testing.T, srv *servertest.Server, jobID string) []string {
	t.Helper()
	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT custom_id FROM batch_rows WHERE job_id = $1 ORDER BY seq`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

// An upload of 3 chat lines answers the file object and leaves one draft of source openai with the file's 3 rows.
func TestUploadMakesADraft(t *testing.T) {
	srv, _ := filesServer(t)
	content := chatFile("req-1", "req-2", "req-3")
	f := uploadOK(t, srv, "", "support.reply", content)
	if !strings.HasPrefix(f.ID, "file-") || f.Object != "file" || f.Purpose != "batch" || f.Bytes != int64(len(content)) ||
		f.Filename != "rows.jsonl" || f.ExpiresAt == nil || *f.ExpiresAt != f.CreatedAt+30*24*3600 ||
		f.CreatedAt < time.Now().Add(-time.Minute).Unix() {
		t.Fatalf("file %+v", f)
	}
	job := jobOfFile(t, srv, f.ID)
	byJob, err := srv.Store.BatchFileByJob(context.Background(), srv.Project, job.ID)
	if err != nil || byJob.ID != f.ID {
		t.Fatalf("BatchFileByJob: %+v %v", byJob, err)
	}
	if job.State != core.JobDraft || job.Source != core.JobSourceOpenAI || job.Operation != "support.reply" || job.Counts.Total != 3 {
		t.Fatalf("job %+v", job)
	}
	if ids := customIDs(t, srv, job.ID); !slices.Equal(ids, []string{"req-1", "req-2", "req-3"}) {
		t.Fatalf("rows %v", ids)
	}
	if n := projectCount(t, srv, "batch_jobs"); n != 1 {
		t.Fatalf("%d jobs, want 1", n)
	}
}

// An upload refused before or at its first line answers in OpenAI's error shape and leaves no job.
func TestUploadRefusals(t *testing.T) {
	srv, _ := filesServer(t)
	srv.MustCLI(t, "op", "add", "support.bulk", "--group", "support", "--model", "small-1")
	srv.MustCLI(t, "set", "operation", "support.bulk", "--patch", `{"no_batch":true}`, "--reason", "r")
	good := filePart(chatFile("req-1"))
	for _, c := range []struct {
		name    string
		op      string
		parts   []formPart
		status  int
		code    string
		message string
	}{
		{"no operation", "", []formPart{purposePart("batch"), good}, 400, "invalid",
			"name the operation in the X-Bobr-Operation header: a batch job runs one registered operation"},
		{"an unregistered operation", "nope.op", []formPart{purposePart("batch"), good}, 404, "not_found", ""},
		{"no_batch", "support.bulk", []formPart{purposePart("batch"), good}, 400, "batch_refused", ""},
		{"purpose fine-tune", "support.reply", []formPart{purposePart("fine-tune"), good}, 400, "invalid", "purpose must be batch"},
		{"the file first", "support.reply", []formPart{good, purposePart("batch")}, 400, "invalid", "send the purpose field before the file"},
		{"no file", "support.reply", []formPart{purposePart("batch")}, 400, "invalid", "the body has no file part"},
		{"an empty file", "support.reply", []formPart{purposePart("batch"), filePart("\n\n")}, 400, "invalid",
			"the file has no lines: send one request per line"},
	} {
		resp, body := upload(t, srv, "", c.op, c.parts...)
		wantFileError(t, c.name, resp, body, c.status, c.code, c.message)
		if n := projectCount(t, srv, "batch_jobs"); n != 0 {
			t.Fatalf("%s: %d jobs left", c.name, n)
		}
	}
	resp, body := srv.Do(t, http.MethodPost, "/v1/files", `{"purpose":"batch"}`, core.HeaderOperation, "support.reply")
	wantFileError(t, "a JSON body", resp, body, 400, "invalid", "the body must be multipart/form-data with the fields purpose and file")
	if n := projectCount(t, srv, "batch_jobs"); n != 0 {
		t.Fatalf("a JSON body: %d jobs left", n)
	}
}

// A refused line anywhere in the file fails the upload with its line number, and the draft and every row stored
// before it are gone.
func TestUploadRefusesABadLineAndCleansUp(t *testing.T) {
	srv, _ := filesServer(t)
	lines := strings.Split(strings.TrimSpace(chatFile("req-1", "req-2", "req-3", "req-4", "req-5")), "\n")
	withLine := func(n int, line string) string {
		out := slices.Clone(lines)
		out[n-1] = line
		return jsonl(out...)
	}
	long := chatLine("req-2")
	pad := (1 << 20) + 1 - len(long)
	long = strings.Replace(long, "text of req-2", "text of req-2"+strings.Repeat("x", pad), 1)
	if len(long) != 1<<20+1 {
		t.Fatalf("the long line is %d bytes", len(long))
	}
	for _, c := range []struct {
		name, content, message string
	}{
		{"a completions url", withLine(4, strings.Replace(lines[3], "/v1/chat/completions", "/v1/completions", 1)),
			"line 4: url must be /v1/chat/completions or /v1/embeddings"},
		{"a line of 1 MiB + 1 byte", withLine(2, long), "line 2 is longer than 1 MiB"},
		{"a repeated custom_id", withLine(5, chatLine("req-2")),
			"line 5: custom_id req-2 appears more than once in the file (first on line 2)"},
		{"an embeddings line", withLine(3, embedLine("req-3")), "line 3: url /v1/embeddings does not match operation support.reply..."},
	} {
		resp, body := upload(t, srv, "", "support.reply", purposePart("batch"), filePart(c.content))
		wantFileError(t, c.name, resp, body, 400, "invalid", c.message)
		if jobs, rows := projectCount(t, srv, "batch_jobs"), projectCount(t, srv, "batch_rows"); jobs != 0 || rows != 0 {
			t.Fatalf("%s: %d jobs and %d rows left", c.name, jobs, rows)
		}
	}
}

// A repeated custom_id or a refused line on the second page, after the first 1,000 rows were stored, fails the upload
// the same way, and the stored rows go with the draft.
func TestUploadRefusesALineOnTheSecondPage(t *testing.T) {
	srv, _ := filesServer(t)
	ids := make([]string, 1000)
	for i := range ids {
		ids[i] = fmt.Sprintf("req-%d", i+1)
	}
	firstPage := strings.TrimSuffix(chatFile(ids...), "\n")
	for _, c := range []struct {
		name, last, message string
	}{
		{"line 1001 repeats line 1's custom_id", chatLine("req-1"), "a custom_id appears more than once in the file"},
		{"line 1001 has a completions url", strings.Replace(chatLine("req-1001"), "/v1/chat/completions", "/v1/completions", 1),
			"line 1001: url must be /v1/chat/completions or /v1/embeddings"},
	} {
		resp, body := upload(t, srv, "", "support.reply", purposePart("batch"), filePart(jsonl(firstPage, c.last)))
		wantFileError(t, c.name, resp, body, 400, "invalid", c.message)
		if jobs, rows := projectCount(t, srv, "batch_jobs"), projectCount(t, srv, "batch_rows"); jobs != 0 || rows != 0 {
			t.Fatalf("%s: %d jobs and %d rows left", c.name, jobs, rows)
		}
	}
}

// The draft is visible to its key while the file is read. A draft given another row meanwhile is no longer the job
// the file holds: the upload answers 409, and the draft goes with every row in it.
func TestUploadRefusesADraftChangedMidUpload(t *testing.T) {
	srv, _ := filesServer(t)
	pr, pw := io.Pipe()
	t.Cleanup(func() { pw.CloseWithError(errors.New("the test ended")) })
	mw := multipart.NewWriter(pw)
	type answer struct {
		status int
		body   []byte
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/files", pr)
		if err != nil {
			done <- answer{err: err}
			return
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		req.Header.Set(core.HeaderOperation, "support.reply")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- answer{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		done <- answer{resp.StatusCode, body, err}
	}()
	// The purpose and the file's first two lines: the draft is made, and the two rows wait for the end of their page.
	fw, err := mw.CreateFormField("purpose")
	if err == nil {
		_, err = io.WriteString(fw, "batch")
	}
	if err == nil {
		fw, err = mw.CreateFormFile("file", "rows.jsonl")
	}
	if err == nil {
		_, err = io.WriteString(fw, chatFile("req-1", "req-2"))
	}
	if err != nil {
		t.Fatal(err)
	}
	var jobID string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := srv.Store.Pool().QueryRow(context.Background(), `SELECT id FROM batch_jobs WHERE project = $1`, srv.Project).Scan(&jobID)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the upload made no draft: %v", err)
		}
	}
	resp, body := srv.Do(t, http.MethodPost, "/v1/batch/jobs/"+jobID+"/rows",
		`{"rows":[{"custom_id":"other-1","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("another row: %d %s", resp.StatusCode, body)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	wantFileError(t, "a draft given another row mid-upload", &http.Response{StatusCode: got.status}, got.body, http.StatusConflict, "conflict",
		"batch job "+jobID+" was started, canceled or given other rows while the file was read")
	var files int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM batch_files WHERE project = $1`, srv.Project).Scan(&files); err != nil {
		t.Fatal(err)
	}
	if jobs, rows := projectCount(t, srv, "batch_jobs"), projectCount(t, srv, "batch_rows"); jobs != 0 || rows != 0 || files != 0 {
		t.Fatalf("%d jobs, %d rows and %d files left", jobs, rows, files)
	}
}

// A file past the upload limit answers 413 and leaves no job; the limit is lowered to 4 KiB to reach it.
func TestUploadTooLarge(t *testing.T) {
	t.Cleanup(api.SetMaxUploadBytes(4 << 10))
	srv, _ := filesServer(t)
	var ids []string
	for i := range 60 {
		ids = append(ids, fmt.Sprintf("req-%d", i))
	}
	content := chatFile(ids...)
	if len(content) < 8<<10 {
		t.Fatalf("the file is %d bytes, want 8 KiB or more", len(content))
	}
	resp, body := upload(t, srv, "", "support.reply", purposePart("batch"), filePart(content))
	wantFileError(t, "8 KiB over 4 KiB", resp, body, http.StatusRequestEntityTooLarge, "invalid", "the file is larger than 4096 bytes")
	if jobs, rows := projectCount(t, srv, "batch_jobs"), projectCount(t, srv, "batch_rows"); jobs != 0 || rows != 0 {
		t.Fatalf("%d jobs and %d rows left", jobs, rows)
	}
}

// A call key reads only the files it uploaded: another call key gets 404 for the object, its content and its
// delete; a read key reads every file and needs change to delete another's; an input file's content is refused as
// OpenAI refuses it.
func TestFileReadsAndOwnership(t *testing.T) {
	srv, _ := filesServer(t)
	owner := "Bearer " + tenancyKey(t, srv, "app-1", core.RoleCall)
	other := "Bearer " + tenancyKey(t, srv, "app-2", core.RoleCall)
	reader := "Bearer " + tenancyKey(t, srv, "reader-1", core.RoleRead)
	f := uploadOK(t, srv, owner, "support.reply", chatFile("req-1"))
	path := "/v1/files/" + f.ID

	resp, body := srv.Do(t, http.MethodGet, path, "", "Authorization", owner)
	var got core.BatchFile
	if err := json.Unmarshal(body, &got); resp.StatusCode != http.StatusOK || err != nil || !jsonEq(body, string(mustMarshal(t, f))) {
		t.Fatalf("the uploader's read: %d %s", resp.StatusCode, body)
	}
	for _, req := range []struct{ method, path string }{{"GET", path}, {"GET", path + "/content"}, {"DELETE", path}} {
		resp, body := srv.Do(t, req.method, req.path, "", "Authorization", other)
		wantFileError(t, "another call key: "+req.method+" "+req.path, resp, body, 404, "not_found", "file "+f.ID+" does not exist")
	}
	resp, body = srv.Do(t, http.MethodGet, path, "", "Authorization", reader)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a read key's read: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, http.MethodDelete, path, "", "Authorization", reader)
	wantFileError(t, "a read key's delete", resp, body, 403, "forbidden", "")
	resp, body = srv.Do(t, http.MethodGet, path+"/content", "", "Authorization", owner)
	wantFileError(t, "an input file's content", resp, body, 400, "invalid", "Not allowed to download files of purpose: batch.")
	resp, body = srv.Do(t, http.MethodGet, "/v1/files/file-nope", "", "Authorization", owner)
	wantFileError(t, "an unknown file", resp, body, 404, "not_found", "")

	changer := "Bearer " + tenancyKey(t, srv, "changer-1", core.RoleChange)
	resp, body = srv.Do(t, http.MethodDelete, path, "", "Authorization", changer)
	if resp.StatusCode != http.StatusOK || !jsonEq(body, `{"id":"`+f.ID+`","object":"file","deleted":true}`) {
		t.Fatalf("a change key's delete of another key's file: %d %s", resp.StatusCode, body)
	}
	if jobs, rows := projectCount(t, srv, "batch_jobs"), projectCount(t, srv, "batch_rows"); jobs != 0 || rows != 0 {
		t.Fatalf("after a change key's delete: %d jobs and %d rows left", jobs, rows)
	}
}

// Deleting an unstarted upload's file deletes its draft; deleting a started one's leaves the job running; an output
// file cannot be deleted.
func TestDeleteFile(t *testing.T) {
	srv, _ := filesServer(t)
	f := uploadOK(t, srv, "", "support.reply", chatFile("req-1", "req-2"))
	job := jobOfFile(t, srv, f.ID)
	resp, body := srv.Do(t, http.MethodDelete, "/v1/files/"+f.ID, "")
	if resp.StatusCode != http.StatusOK || !jsonEq(body, `{"id":"`+f.ID+`","object":"file","deleted":true}`) {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, http.MethodGet, "/v1/batch/jobs/"+job.ID, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the draft after its file's delete: %d %s", resp.StatusCode, body)
	}
	if n := projectCount(t, srv, "batch_rows"); n != 0 {
		t.Fatalf("%d rows left", n)
	}

	f = uploadOK(t, srv, "", "support.reply", chatFile("req-1", "req-2"))
	job = jobOfFile(t, srv, f.ID)
	resp, body = srv.Do(t, http.MethodPost, "/v1/batch/jobs/"+job.ID+"/start", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, http.MethodDelete, "/v1/files/"+f.ID, "")
	if resp.StatusCode != http.StatusOK || !jsonEq(body, `{"id":"`+f.ID+`","object":"file","deleted":true}`) {
		t.Fatalf("delete of a started job's file: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, http.MethodGet, "/v1/files/"+f.ID, "")
	wantFileError(t, "the file after its delete", resp, body, 404, "not_found", "")
	resp, body = srv.Do(t, http.MethodGet, "/v1/batch/jobs/"+job.ID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the started job after its file's delete: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, http.MethodDelete, "/v1/files/file-out-"+job.ID, "")
	wantFileError(t, "an output file's delete", resp, body, 400, "invalid",
		"output and error files are built from the job's results; they are deleted with them")
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jsonEq(got []byte, want string) bool {
	var a, b any
	if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(want), &b) != nil {
		return false
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// shiftClock is the real clock moved forward by an offset the test adds.
type shiftClock struct{ off atomic.Int64 }

func (c *shiftClock) Now() time.Time { return time.Now().UTC().Add(time.Duration(c.off.Load())) }

// runner is a files server whose scheduler rounds the test runs itself, on a clock it moves: fake-a has a batch
// block, and small-1 a batch entry on fake-a at half the sync price whose expired rows stop there.
type runner struct {
	srv   *servertest.Server
	a     *fakevendor.Vendor
	clock *shiftClock
	job   api.Job
	api   *api.API
}

func newRunner(t *testing.T) *runner {
	t.Helper()
	r := &runner{clock: &shiftClock{}}
	r.srv, r.a = filesServer(t, func(p *api.Parts) {
		p.Clock = r.clock
		p.Bind = append(p.Bind, func(a *api.API) { r.api = a })
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == batch.JobName {
				r.job = j
				return true
			}
			return false
		})
	})
	if r.job.Run == nil || r.api == nil {
		t.Fatal("the server has no batch.scheduler job")
	}
	// The planner sends rows to a vendor batch only when its turnaround fits the job's deadline: without
	// expected_minutes the prior is the 24-hour window, which never fits the default 24-hour deadline.
	r.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"expected_minutes":1}}`, "--reason", "r")
	r.srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},`+
		`{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1},"on":{"expired":"stop"}}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`, "--reason", "r")
	return r
}

// finish starts the job and runs rounds, the clock 31 seconds on before each, until the job ends.
func (r *runner) finish(t *testing.T, jobID string) *core.BatchJob {
	t.Helper()
	resp, body := r.srv.Do(t, http.MethodPost, "/v1/batch/jobs/"+jobID+"/start", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}
	for range 20 {
		r.clock.off.Add(int64(31 * time.Second))
		if err := r.job.Run(context.Background(), r.api); err != nil {
			t.Fatalf("round: %v", err)
		}
		job, err := r.srv.Store.GetBatchJob(context.Background(), r.srv.Project, jobID)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == core.JobCompleted || job.State == core.JobCanceled {
			return job
		}
	}
	t.Fatal("the job did not end in 20 rounds")
	return nil
}

// contentLines reads a file's content and decodes its lines.
func contentLines(t *testing.T, srv *servertest.Server, fileID string) []map[string]any {
	t.Helper()
	resp, body := srv.Do(t, http.MethodGet, "/v1/files/"+fileID+"/content", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/jsonl" {
		t.Fatalf("content of %s: %d %q %s", fileID, resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSuffix(string(body), "\n"), "\n") {
		out = append(out, decode(t, []byte(l)))
	}
	return out
}

// A finished job's output file holds the answered rows and its error file the expired one, in OpenAI's batch output
// shape; before the job ends neither exists.
func TestOutputAndErrorFiles(t *testing.T) {
	r := newRunner(t)
	r.a.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	f := uploadOK(t, r.srv, "", "support.reply", chatFile("req-1", "req-2", "req-3"))
	jobID := jobOfFile(t, r.srv, f.ID).ID
	out, errs := "file-out-"+jobID, "file-err-"+jobID
	for _, id := range []string{out, errs} {
		resp, body := r.srv.Do(t, http.MethodGet, "/v1/files/"+id, "")
		wantFileError(t, id+" before the job ended", resp, body, 404, "not_found", "")
	}
	job := r.finish(t, jobID)
	if job.State != core.JobCompleted || job.Counts.Succeeded != 2 || job.Counts.Failed != 1 {
		t.Fatalf("job %+v", job)
	}

	resp, body := r.srv.Do(t, http.MethodGet, "/v1/files/"+out, "")
	var obj core.BatchFile
	if err := json.Unmarshal(body, &obj); resp.StatusCode != http.StatusOK || err != nil || obj.ID != out || obj.Object != "file" ||
		obj.Purpose != "batch_output" || obj.Bytes != 0 || obj.Filename != "batch_"+jobID+"_output.jsonl" ||
		obj.CreatedAt != job.EndedAt.Unix() || obj.ExpiresAt == nil || *obj.ExpiresAt != job.ResultsExpireAt.Unix() {
		t.Fatalf("output file object: %d %s", resp.StatusCode, body)
	}
	lines := contentLines(t, r.srv, out)
	if len(lines) != 2 {
		t.Fatalf("%d output lines, want 2", len(lines))
	}
	for i, l := range lines {
		id := fmt.Sprintf("req-%d", i+1)
		resp, _ := l["response"].(map[string]any)
		text := at(resp, "body", "choices")
		choices, _ := text.([]any)
		content := ""
		if len(choices) == 1 {
			content, _ = at(choices[0], "message", "content").(string)
		}
		if l["custom_id"] != id || !strings.HasPrefix(l["id"].(string), "batch_req_") || l["error"] != nil ||
			resp["status_code"] != float64(200) || content != "Hello from the fake vendor." || at(resp, "body", "model") != "small-1" {
			t.Errorf("output line %d: %v", i, l)
		}
	}
	again := contentLines(t, r.srv, out)
	if fmt.Sprint(again) != fmt.Sprint(lines) {
		t.Errorf("a second read differs:\n%v\n%v", again, lines)
	}

	resp, body = r.srv.Do(t, http.MethodGet, "/v1/files/"+errs, "")
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "filename") != "batch_"+jobID+"_error.jsonl" {
		t.Fatalf("error file object: %d %s", resp.StatusCode, body)
	}
	lines = contentLines(t, r.srv, errs)
	if len(lines) != 1 || lines[0]["custom_id"] != "req-3" || lines[0]["response"] != nil || at(lines[0], "error", "code") != "batch_expired" ||
		at(lines[0], "error", "message") != "This request could not be executed before the completion window expired." {
		t.Fatalf("error lines %v", lines)
	}

	// Another call key cannot see the job, so it cannot see its files.
	other := "Bearer " + tenancyKey(t, r.srv, "app-2", core.RoleCall)
	for _, id := range []string{out, errs} {
		for _, path := range []string{"/v1/files/" + id, "/v1/files/" + id + "/content"} {
			resp, body := r.srv.Do(t, http.MethodGet, path, "", "Authorization", other)
			wantFileError(t, "another call key: "+path, resp, body, 404, "not_found", "file "+id+" does not exist")
		}
	}
}

// A sensitive job's output file is a results read: the first read answers the rows, a second gives each the
// text_deleted line in its place.
func TestSensitiveOutputFileReadOnce(t *testing.T) {
	r := newRunner(t)
	r.srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1")
	r.srv.MustCLI(t, "set", "operation", "support.secret", "--patch", `{"sensitive":true}`, "--reason", "r")
	f := uploadOK(t, r.srv, "", "support.secret", chatFile("req-1", "req-2"))
	jobID := jobOfFile(t, r.srv, f.ID).ID
	if job := r.finish(t, jobID); !job.Sensitive || job.Counts.Succeeded != 2 {
		t.Fatalf("job %+v", job)
	}
	first := contentLines(t, r.srv, "file-out-"+jobID)
	second := contentLines(t, r.srv, "file-out-"+jobID)
	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("%d and %d lines, want 2 and 2", len(first), len(second))
	}
	for i := range first {
		if first[i]["response"] == nil || first[i]["error"] != nil {
			t.Errorf("first read, line %d: %v", i, first[i])
		}
		if second[i]["id"] != first[i]["id"] || second[i]["custom_id"] != first[i]["custom_id"] || second[i]["response"] != nil ||
			at(second[i], "error", "code") != "text_deleted" || at(second[i], "error", "message") != "a sensitive job's answer is served once" {
			t.Errorf("second read, line %d: %v", i, second[i])
		}
	}
}

// An embedding operation's file takes embeddings lines into a draft, and refuses a chat line.
func TestUploadEmbeddings(t *testing.T) {
	srv, _ := filesServer(t)
	srv.MustCLI(t, "model", "add", "emb-1", "--tier", "fake-a", "--type", "embedding", "--price-input", "0.1")
	srv.MustCLI(t, "op", "add", "docs.embed", "--group", "support", "--type", "embedding", "--model", "emb-1")
	f := uploadOK(t, srv, "", "docs.embed", jsonl(embedLine("e-1"), embedLine("e-2")))
	job := jobOfFile(t, srv, f.ID)
	if job.State != core.JobDraft || job.Operation != "docs.embed" || job.Counts.Total != 2 {
		t.Fatalf("job %+v", job)
	}
	resp, body := upload(t, srv, "", "docs.embed", purposePart("batch"), filePart(jsonl(embedLine("e-1"), chatLine("c-1"))))
	wantFileError(t, "a chat line for an embedding operation", resp, body, 400, "invalid",
		"line 2: url /v1/chat/completions does not match operation docs.embed...")
	if n := projectCount(t, srv, "batch_jobs"); n != 1 {
		t.Fatalf("%d jobs, want the first upload's only", n)
	}
}
