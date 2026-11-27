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
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// batchCreateBody is the body the OpenAI client sends to POST /v1/batches for file fileID.
func batchCreateBody(fileID, endpoint, window, metadata string) string {
	body := fmt.Sprintf(`{"input_file_id":%q,"endpoint":%q,"completion_window":%q`, fileID, endpoint, window)
	if metadata != "" {
		body += `,"metadata":` + metadata
	}
	return body + "}"
}

// postBatch sends POST /v1/batches as auth ("" for the admin key) with operation op ("" sends no header).
func postBatch(t *testing.T, srv *servertest.Server, auth, op, body string) (*http.Response, []byte) {
	t.Helper()
	var header []string
	if op != "" {
		header = append(header, core.HeaderOperation, op)
	}
	if auth != "" {
		header = append(header, "Authorization", auth)
	}
	return srv.Do(t, http.MethodPost, "/v1/batches", body, header...)
}

// wantBatch checks a 200 answer and decodes the batch object.
func wantBatch(t *testing.T, what string, resp *http.Response, body []byte) core.OpenAIBatch {
	t.Helper()
	var b core.OpenAIBatch
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", what, resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &b); err != nil || b.Object != "batch" {
		t.Fatalf("%s: %v: %s", what, err, body)
	}
	return b
}

// createOK creates a chat batch over file fileID for 24 hours as auth, with no header and no metadata.
func createOK(t *testing.T, srv *servertest.Server, auth, fileID string) core.OpenAIBatch {
	t.Helper()
	resp, body := postBatch(t, srv, auth, "", batchCreateBody(fileID, "/v1/chat/completions", "24h", ""))
	return wantBatch(t, "create over "+fileID, resp, body)
}

// getBatch reads GET /v1/batches/{id} as the admin key.
func getBatch(t *testing.T, srv *servertest.Server, id string) core.OpenAIBatch {
	t.Helper()
	resp, body := srv.Do(t, http.MethodGet, "/v1/batches/"+id, "")
	return wantBatch(t, "get "+id, resp, body)
}

// rounds runs scheduler rounds, the clock 31 seconds on before each, until done holds for the batch.
func (r *runner) rounds(t *testing.T, id string, done func(core.OpenAIBatch) bool) core.OpenAIBatch {
	t.Helper()
	for range 30 {
		r.clock.off.Add(int64(31 * time.Second))
		if err := r.job.Run(context.Background(), r.api); err != nil {
			t.Fatalf("round: %v", err)
		}
		if b := getBatch(t, r.srv, id); done(b) {
			return b
		}
	}
	t.Fatalf("batch %s did not get there in 30 rounds: %+v", id, getBatch(t, r.srv, id))
	return core.OpenAIBatch{}
}

func ended(b core.OpenAIBatch) bool {
	return b.Status == "completed" || b.Status == "expired" || b.Status == "cancelled"
}

// nativeJob reads GET /v1/batch/jobs/{id} as the admin key.
func nativeJob(t *testing.T, srv *servertest.Server, id string) core.BatchJob {
	t.Helper()
	resp, body := srv.Do(t, http.MethodGet, "/v1/batch/jobs/"+id, "")
	var job core.BatchJob
	if err := json.Unmarshal(body, &job); resp.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("native job %s: %d %s", id, resp.StatusCode, body)
	}
	return job
}

// What the Python example does, over HTTP: upload, create, poll until the end, download the output.
func TestOpenAIClientRoundTrip(t *testing.T) {
	r := newRunner(t)
	f := uploadOK(t, r.srv, "", "support.reply", chatFile("req-1", "req-2", "req-3"))
	jobID := jobOfFile(t, r.srv, f.ID).ID
	resp, body := postBatch(t, r.srv, "", "support.reply", batchCreateBody(f.ID, "/v1/chat/completions", "24h", ""))
	b := wantBatch(t, "create", resp, body)
	if b.ID != jobID || b.Bobr.JobID != jobID || b.Status != "in_progress" || b.Metadata["bobr_operation"] != "support.reply" ||
		len(b.Metadata) != 1 || b.Endpoint != "/v1/chat/completions" || b.InputFileID != f.ID || b.CompletionWindow != "24h" ||
		b.InProgressAt == nil || b.ExpiresAt == nil || *b.ExpiresAt-b.CreatedAt < 24*3600-5 || *b.ExpiresAt-b.CreatedAt > 24*3600+5 ||
		b.OutputFileID != nil || b.ErrorFileID != nil || b.CompletedAt != nil || b.RequestCounts != (core.OpenAIRequestCounts{Total: 3}) {
		t.Fatalf("created batch: %s", body)
	}

	done := r.rounds(t, jobID, ended)
	if done.Status != "completed" || done.RequestCounts != (core.OpenAIRequestCounts{Total: 3, Completed: 3}) ||
		done.OutputFileID == nil || *done.OutputFileID != "file-out-"+jobID || done.ErrorFileID != nil ||
		done.CompletedAt == nil || done.ExpiredAt != nil || done.CancelledAt != nil || done.FinalizingAt != nil || done.FailedAt != nil {
		t.Fatalf("ended batch: %+v", done)
	}
	native := nativeJob(t, r.srv, jobID)
	if done.Bobr.CostUSD <= 0 || done.Bobr.CostUSD != native.CostUSD || done.Bobr.SavingsUSD != native.SavingsUSD ||
		done.Bobr.SupersededUSD != native.SupersededUSD || !jsonEq(mustMarshal(t, done.Bobr.ByLane), string(mustMarshal(t, native.ByLane))) {
		t.Fatalf("bobr %+v, native job %+v", done.Bobr, native)
	}
	_, raw := r.srv.Do(t, http.MethodGet, "/v1/batches/"+jobID, "")
	if v, has := decode(t, raw)["error_file_id"]; !has || v != nil {
		t.Fatalf("error_file_id is not null: %s", raw)
	}
	var ids []string
	for _, l := range contentLines(t, r.srv, *done.OutputFileID) {
		ids = append(ids, l["custom_id"].(string))
	}
	if !slices.Equal(ids, []string{"req-1", "req-2", "req-3"}) {
		t.Fatalf("output lines of %v", ids)
	}

	// Deleting the input file leaves the batch, which then names no input file.
	if resp, body := r.srv.Do(t, http.MethodDelete, "/v1/files/"+f.ID, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("delete the input file: %d %s", resp.StatusCode, body)
	}
	if got := getBatch(t, r.srv, jobID); got.InputFileID != "" || got.Status != "completed" {
		t.Fatalf("the batch after its input file was deleted: %+v", got)
	}
	if l := listBatches(t, r.srv); len(l.Data) != 1 || l.Data[0].InputFileID != "" {
		t.Fatalf("the list after the input file was deleted: %+v", l)
	}
}

// listBatches reads GET /v1/batches as the admin key.
func listBatches(t *testing.T, srv *servertest.Server) core.OpenAIBatchList {
	t.Helper()
	resp, body := srv.Do(t, http.MethodGet, "/v1/batches", "")
	var l core.OpenAIBatchList
	if err := json.Unmarshal(body, &l); resp.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	return l
}

// A completed job with a row that failed expired is an expired batch, ended at expired_at, with an error file.
func TestExpiredBatch(t *testing.T) {
	r := newRunner(t)
	r.a.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	f := uploadOK(t, r.srv, "", "support.reply", chatFile("req-1", "req-2", "req-3"))
	b := createOK(t, r.srv, "", f.ID)
	done := r.rounds(t, b.ID, ended)
	if done.Status != "expired" || done.ExpiredAt == nil || done.CompletedAt != nil || done.CancelledAt != nil ||
		done.RequestCounts != (core.OpenAIRequestCounts{Total: 3, Completed: 2, Failed: 1}) ||
		done.ErrorFileID == nil || *done.ErrorFileID != "file-err-"+b.ID || done.OutputFileID == nil || *done.OutputFileID != "file-out-"+b.ID {
		t.Fatalf("ended batch: %+v", done)
	}
	if l := listBatches(t, r.srv); len(l.Data) != 1 || l.Data[0].Status != "expired" || l.Data[0].InputFileID != f.ID ||
		l.Data[0].ExpiredAt == nil {
		t.Fatalf("the list: %+v", l)
	}
}

// Each refused create answers in OpenAI's error shape and leaves the draft as it was.
func TestCreateBatchRefusals(t *testing.T) {
	srv, _ := filesServer(t)
	f := uploadOK(t, srv, "", "support.reply", chatFile("req-1", "req-2"))
	keys := make([]string, 17)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"k%d":"v"`, i)
	}
	seventeen := "{" + strings.Join(keys, ",") + "}"
	long := func(n int) string { return strings.Repeat("é", n) } // characters, not bytes, count
	padded := strings.TrimSuffix(batchCreateBody(f.ID, "/v1/chat/completions", "24h", ""), "}") +
		`,"pad":"` + strings.Repeat("x", 64<<10) + `"}`
	for _, c := range []struct {
		name, body    string
		status        int
		code, message string
	}{
		{"an unknown file", batchCreateBody("file-nope", "/v1/chat/completions", "24h", ""), 404, "not_found",
			"No such File object: file-nope"},
		{"a 4m window", batchCreateBody(f.ID, "/v1/chat/completions", "4m", ""), 400, "invalid",
			"completion_window must be 24h, or <n>m or <n>h from 5m to 168h"},
		{"the embeddings endpoint for a chat operation", batchCreateBody(f.ID, "/v1/embeddings", "24h", ""), 400, "invalid",
			"endpoint /v1/embeddings does not match operation support.reply..."},
		{"metadata with 17 keys", batchCreateBody(f.ID, "/v1/chat/completions", "24h", seventeen), 400, "invalid",
			"metadata holds at most 16 keys"},
		{"a metadata key of 65 characters", batchCreateBody(f.ID, "/v1/chat/completions", "24h", `{"`+long(65)+`":"v"}`), 400,
			"invalid", "metadata keys are at most 64 characters"},
		{"a metadata value of 513 characters", batchCreateBody(f.ID, "/v1/chat/completions", "24h", `{"k":"`+long(513)+`"}`), 400,
			"invalid", "metadata values are at most 512 characters"},
		{"a body over 64 KiB", padded, 413, "invalid", "the body is larger than 65536 bytes"},
		{"a file id with a NUL byte", `{"input_file_id":"file-\u0000x","endpoint":"/v1/chat/completions","completion_window":"24h"}`,
			404, "not_found", "No such File object: file-\x00x"},
		{"a completions endpoint", batchCreateBody(f.ID, "/v1/completions", "24h", ""), 400, "invalid", ""},
		{"a body that is not an object", `["` + f.ID + `"]`, 400, "invalid", "the body must be a JSON object"},
		{"metadata that is not text", batchCreateBody(f.ID, "/v1/chat/completions", "24h", `{"a":1}`), 400, "invalid", ""},
	} {
		resp, body := postBatch(t, srv, "", "", c.body)
		wantFileError(t, c.name, resp, body, c.status, c.code, c.message)
		if job := jobOfFile(t, srv, f.ID); job.State != core.JobDraft || job.Operation != "support.reply" || job.DeadlineAt != nil {
			t.Fatalf("%s: the draft changed: %+v", c.name, job)
		}
	}

	// A second create over a started file is 409; the first ignores a key it does not know.
	g := uploadOK(t, srv, "", "support.reply", chatFile("req-1"))
	resp, body := postBatch(t, srv, "", "", strings.TrimSuffix(batchCreateBody(g.ID, "/v1/chat/completions", "24h", ""), "}")+
		`,"output_expires_after":{"anchor":"created_at","seconds":3600}}`)
	first := wantBatch(t, "the first create", resp, body)
	resp, body = postBatch(t, srv, "", "", batchCreateBody(g.ID, "/v1/chat/completions", "90m", ""))
	wantFileError(t, "a second create", resp, body, 409, "conflict", "file "+g.ID+" already has batch "+first.ID)
	if again := getBatch(t, srv, first.ID); again.Status != "in_progress" || again.CompletionWindow != "24h" {
		t.Fatalf("the batch after a second create: %+v", again)
	}
}

// A file id with a NUL byte is a file that does not exist on every file route, not a fault of the store.
func TestFileIDWithNUL(t *testing.T) {
	srv, _ := filesServer(t)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		for _, path := range []string{"/v1/files/file-%00x", "/v1/files/file-%00x/content"} {
			if method == http.MethodDelete && strings.HasSuffix(path, "/content") {
				continue
			}
			resp, body := srv.Do(t, method, path, "")
			wantFileError(t, method+" "+path, resp, body, 404, "not_found", "file file-\x00x does not exist")
		}
	}
}

// The operation is X-Bobr-Operation, else metadata.bobr_operation, else the upload's; a new one is checked as a
// job's is before anything changes, and a sensitive one marks the job and its rows sensitive.
func TestCreateBatchChangesTheOperation(t *testing.T) {
	srv, _ := filesServer(t)
	srv.MustCLI(t, "op", "add", "support.summarize", "--group", "support", "--model", "small-1")
	meta := func(op string) string { return `{"bobr_operation":"` + op + `","team":"north"}` }
	chat := func(fileID, metadata string) string {
		return batchCreateBody(fileID, "/v1/chat/completions", "24h", metadata)
	}

	f := uploadOK(t, srv, "", "support.reply", chatFile("req-1"))
	resp, body := postBatch(t, srv, "", "", chat(f.ID, meta("support.summarize")))
	b := wantBatch(t, "metadata names the operation", resp, body)
	if b.Metadata["bobr_operation"] != "support.summarize" || len(b.Metadata) != 1 {
		t.Fatalf("metadata %v", b.Metadata)
	}
	if job := nativeJob(t, srv, b.ID); job.Operation != "support.summarize" || job.Spec.Operation != "support.summarize" ||
		job.State != core.JobRunning || job.Sensitive {
		t.Fatalf("native job %+v", job)
	}

	f = uploadOK(t, srv, "", "support.reply", chatFile("req-1"))
	resp, body = postBatch(t, srv, "", "support.reply", chat(f.ID, meta("support.summarize")))
	if b := wantBatch(t, "the header wins", resp, body); b.Metadata["bobr_operation"] != "support.reply" ||
		nativeJob(t, srv, b.ID).Operation != "support.reply" {
		t.Fatalf("the header did not win: %s", body)
	}

	srv.MustCLI(t, "op", "add", "support.bulk", "--group", "support", "--model", "small-1")
	srv.MustCLI(t, "set", "operation", "support.bulk", "--patch", `{"no_batch":true}`, "--reason", "r")
	srv.MustCLI(t, "model", "add", "emb-1", "--tier", "fake-a", "--type", "embedding", "--price-input", "0.1")
	srv.MustCLI(t, "op", "add", "docs.embed", "--group", "support", "--type", "embedding", "--model", "emb-1")
	f = uploadOK(t, srv, "", "support.reply", chatFile("req-1"))
	for _, c := range []struct {
		name, op      string
		status        int
		code, message string
	}{
		{"an unregistered operation", "nope.op", 404, "not_found", "operation nope.op does not exist..."},
		{"a no_batch operation", "support.bulk", 400, "batch_refused", "operation support.bulk refuses batch jobs (no_batch)"},
		{"an embedding operation", "docs.embed", 400, "invalid", "operation docs.embed is embedding..."},
	} {
		resp, body := postBatch(t, srv, "", "", chat(f.ID, meta(c.op)))
		wantFileError(t, c.name, resp, body, c.status, c.code, c.message)
		if job := jobOfFile(t, srv, f.ID); job.State != core.JobDraft || job.Operation != "support.reply" || job.DeadlineAt != nil {
			t.Fatalf("%s: the draft changed: %+v", c.name, job)
		}
	}

	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1")
	srv.MustCLI(t, "set", "operation", "support.secret", "--patch", `{"sensitive":true}`, "--reason", "r")
	resp, body = postBatch(t, srv, "", "support.secret", chat(f.ID, ""))
	b = wantBatch(t, "a sensitive operation", resp, body)
	if job := nativeJob(t, srv, b.ID); !job.Sensitive || job.Operation != "support.secret" {
		t.Fatalf("native job %+v", job)
	}
	wantAllSensitive := func(jobID string) {
		t.Helper()
		var plain int
		if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND NOT sensitive`,
			jobID).Scan(&plain); err != nil || plain != 0 {
			t.Fatalf("%d rows not sensitive: %v", plain, err)
		}
	}
	wantAllSensitive(b.ID)

	// An upload under a sensitive operation stays sensitive, job and rows, when its create names one that is not.
	f = uploadOK(t, srv, "", "support.secret", chatFile("req-1", "req-2"))
	resp, body = postBatch(t, srv, "", "support.reply", chat(f.ID, ""))
	b = wantBatch(t, "a sensitive upload created under a plain operation", resp, body)
	if job := nativeJob(t, srv, b.ID); !job.Sensitive || job.Operation != "support.reply" {
		t.Fatalf("native job %+v", job)
	}
	wantAllSensitive(b.ID)
}

// A call key sees and cancels only its own batches; a read key sees every batch, and needs change to cancel one.
func TestBatchOwnership(t *testing.T) {
	srv, _ := filesServer(t)
	owner := "Bearer " + tenancyKey(t, srv, "app-1", core.RoleCall)
	other := "Bearer " + tenancyKey(t, srv, "app-2", core.RoleCall)
	reader := "Bearer " + tenancyKey(t, srv, "reader-1", core.RoleRead)
	f := uploadOK(t, srv, owner, "support.reply", chatFile("req-1"))
	b := createOK(t, srv, owner, f.ID)

	for _, req := range []struct{ method, path string }{{"GET", "/v1/batches/" + b.ID}, {"POST", "/v1/batches/" + b.ID + "/cancel"}} {
		resp, body := srv.Do(t, req.method, req.path, "", "Authorization", other)
		wantFileError(t, "another call key: "+req.method, resp, body, 404, "not_found", "No such Batch object: "+b.ID)
	}
	resp, body := srv.Do(t, http.MethodGet, "/v1/batches", "", "Authorization", other)
	if resp.StatusCode != http.StatusOK || !jsonEq(body, `{"object":"list","data":[],"first_id":null,"last_id":null,"has_more":false}`) {
		t.Fatalf("another call key's list: %d %s", resp.StatusCode, body)
	}
	resp, body = postBatch(t, srv, other, "", batchCreateBody(f.ID, "/v1/chat/completions", "24h", ""))
	wantFileError(t, "another call key's create", resp, body, 404, "not_found", "No such File object: "+f.ID)

	resp, body = srv.Do(t, http.MethodGet, "/v1/batches/"+b.ID, "", "Authorization", reader)
	if got := wantBatch(t, "a read key's get", resp, body); got.ID != b.ID {
		t.Fatalf("a read key's get: %s", body)
	}
	resp, body = srv.Do(t, http.MethodGet, "/v1/batches", "", "Authorization", reader)
	var list core.OpenAIBatchList
	if err := json.Unmarshal(body, &list); resp.StatusCode != http.StatusOK || err != nil || len(list.Data) != 1 || list.Data[0].ID != b.ID {
		t.Fatalf("a read key's list: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, http.MethodPost, "/v1/batches/"+b.ID+"/cancel", "", "Authorization", reader)
	wantFileError(t, "a read key's cancel", resp, body, 403, "forbidden", "")

	// A read key sees the owner's upload, but only its creator starts the draft.
	g := uploadOK(t, srv, owner, "support.reply", chatFile("req-1"))
	resp, body = postBatch(t, srv, reader, "support.reply", batchCreateBody(g.ID, "/v1/chat/completions", "2h", ""))
	wantFileError(t, "a read key's create", resp, body, 403, "forbidden", "")
	if job := jobOfFile(t, srv, g.ID); job.State != core.JobDraft || job.Operation != "support.reply" || job.DeadlineAt != nil ||
		job.Spec.Within != "" {
		t.Fatalf("a read key's create changed the draft: %+v", job)
	}

	resp, body = srv.Do(t, http.MethodPost, "/v1/batches/"+b.ID+"/cancel", "", "Authorization", owner)
	if got := wantBatch(t, "the owner's cancel", resp, body); got.Status != "cancelling" {
		t.Fatalf("the owner's cancel: %s", body)
	}
}

// The list pages newest first by after and limit; drafts and native jobs are not listed, and no id but an OpenAI
// batch's is found.
func TestListBatches(t *testing.T) {
	srv, _ := filesServer(t)
	var ids []string
	for i := range 3 {
		f := uploadOK(t, srv, "", "support.reply", chatFile(fmt.Sprintf("req-%d", i)))
		ids = append(ids, createOK(t, srv, "", f.ID).ID)
	}
	uploadOK(t, srv, "", "support.reply", chatFile("draft-1")) // a draft: not listed
	resp, body := srv.Do(t, http.MethodPost, "/v1/batch/jobs", `{"spec":{"operation":"support.reply"},"rows":[`+
		`{"custom_id":"r1","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}}]}`)
	var native core.BatchJob
	if err := json.Unmarshal(body, &native); resp.StatusCode != http.StatusCreated || err != nil {
		t.Fatalf("native create: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, http.MethodPost, "/v1/batch/jobs/"+native.ID+"/start", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("native start: %d %s", resp.StatusCode, body)
	}

	list := func(query string) core.OpenAIBatchList {
		t.Helper()
		resp, body := srv.Do(t, http.MethodGet, "/v1/batches"+query, "")
		var l core.OpenAIBatchList
		if err := json.Unmarshal(body, &l); resp.StatusCode != http.StatusOK || err != nil || l.Object != "list" {
			t.Fatalf("list %s: %d %s", query, resp.StatusCode, body)
		}
		return l
	}
	idsOf := func(l core.OpenAIBatchList) []string {
		var out []string
		for _, b := range l.Data {
			out = append(out, b.ID)
		}
		return out
	}
	page := list("?limit=2")
	if !slices.Equal(idsOf(page), []string{ids[2], ids[1]}) || !page.HasMore || page.FirstID == nil || *page.FirstID != ids[2] ||
		page.LastID == nil || *page.LastID != ids[1] {
		t.Fatalf("first page %v %+v", idsOf(page), page)
	}
	page = list("?after=" + *page.LastID)
	if !slices.Equal(idsOf(page), []string{ids[0]}) || page.HasMore || *page.FirstID != ids[0] || *page.LastID != ids[0] {
		t.Fatalf("second page %v %+v", idsOf(page), page)
	}
	if all := list(""); !slices.Equal(idsOf(all), []string{ids[2], ids[1], ids[0]}) || all.HasMore {
		t.Fatalf("the whole list %v", idsOf(all))
	}

	for _, q := range []string{"?limit=0", "?limit=101", "?limit=x", "?after=nope"} {
		resp, body := srv.Do(t, http.MethodGet, "/v1/batches"+q, "")
		wantFileError(t, "list "+q, resp, body, 400, "invalid", "")
	}
	for _, id := range []string{native.ID, "nope"} {
		resp, body := srv.Do(t, http.MethodGet, "/v1/batches/"+id, "")
		wantFileError(t, "get "+id, resp, body, 404, "not_found", "No such Batch object: "+id)
	}
}

// A cancel of a batch whose vendor batch is in flight answers cancelling; the vendor batch is cancelled once and
// the batch ends cancelled.
func TestCancelBatch(t *testing.T) {
	r := newRunner(t)
	r.a.ScriptBatch(fakevendor.BatchScript{Hang: true})
	f := uploadOK(t, r.srv, "", "support.reply", chatFile("req-1", "req-2", "req-3"))
	b := createOK(t, r.srv, "", f.ID)
	r.rounds(t, b.ID, func(core.OpenAIBatch) bool { return len(r.a.Batches()) == 1 })

	resp, body := r.srv.Do(t, http.MethodPost, "/v1/batches/"+b.ID+"/cancel", "")
	if got := wantBatch(t, "cancel", resp, body); got.Status != "cancelling" || got.CancelledAt != nil {
		t.Fatalf("cancel: %s", body)
	}
	if job := nativeJob(t, r.srv, b.ID); job.CancelReason != "cancelled through the OpenAI batch API" {
		t.Fatalf("cancel reason %q", job.CancelReason)
	}
	done := r.rounds(t, b.ID, ended)
	if done.Status != "cancelled" || done.CancelledAt == nil || done.CompletedAt != nil || done.ExpiredAt != nil ||
		done.RequestCounts.Total != 3 || done.RequestCounts.Completed != 0 {
		t.Fatalf("ended batch: %+v", done)
	}
	if recs := r.a.Batches(); len(recs) != 1 || recs[0].Cancels != 1 {
		t.Fatalf("vendor batches %+v", recs)
	}
}
