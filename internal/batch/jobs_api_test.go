// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// jobsServer is a server with the acceptance slice registered: operation support.reply (chat) on small-1.
func jobsServer(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	return srv
}

// keyAuth creates a key of role and answers its Authorization header value.
func keyAuth(t *testing.T, srv *servertest.Server, name string, role core.Role4Key) string {
	t.Helper()
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", string(role), "--json")), &created); err != nil || created.Key == "" {
		t.Fatalf("key create %s: %v", name, err)
	}
	return "Bearer " + created.Key
}

// chatRow is one chat row whose text says "text of <id>".
func chatRow(id string) string {
	return fmt.Sprintf(`{"custom_id":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":"text of %s"}]}]}}`, id, id)
}

func chatRows(ids ...string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = chatRow(id)
	}
	return out
}

// createBody is a create of spec with rows.
func createBody(spec string, rows ...string) string {
	return `{"spec":` + spec + `,"rows":[` + strings.Join(rows, ",") + `]}`
}

const replySpec = `{"operation":"support.reply"}`

// call sends one request as auth ("" for the admin key) and answers the status and body.
func call(t *testing.T, srv *servertest.Server, auth, method, path, body string, header ...string) (int, []byte) {
	t.Helper()
	if auth != "" {
		header = append(header, "Authorization", auth)
	}
	resp, b := srv.Do(t, method, path, body, header...)
	return resp.StatusCode, b
}

// jobOf decodes a job answer, failing unless status is want.
func jobOf(t *testing.T, status int, body []byte, want int) core.BatchJob {
	t.Helper()
	if status != want {
		t.Fatalf("status %d, want %d: %s", status, want, body)
	}
	var j core.BatchJob
	if err := json.Unmarshal(body, &j); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return j
}

// create makes a job as auth and answers it.
func create(t *testing.T, srv *servertest.Server, auth, body string) core.BatchJob {
	t.Helper()
	s, b := call(t, srv, auth, "POST", "/v1/batch/jobs", body)
	return jobOf(t, s, b, http.StatusCreated)
}

// wantErr fails unless the answer is status with the admin error code and, when set, message.
func wantErr(t *testing.T, what string, status int, body []byte, wantStatus int, code, message string) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	if status != wantStatus || e.Error.Code != code || (message != "" && e.Error.Message != message) {
		t.Errorf("%s: %d %s, want %d %s %q", what, status, body, wantStatus, code, message)
	}
}

// sqlInt answers one integer a query reads.
func sqlInt(t *testing.T, srv *servertest.Server, query string, args ...any) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func sqlExec(t *testing.T, srv *servertest.Server, query string, args ...any) {
	t.Helper()
	if _, err := srv.Store.Pool().Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// A create stores a draft with its inline rows, an add skips a repeat, and the stored row text is sealed. A
// security rule: no row text is stored in the clear.
func TestCreateAddAndRead(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(replySpec, chatRows("a", "b", "c")...))
	if job.State != core.JobDraft || job.Counts.Total != 3 || job.Counts.Queued != 3 || !job.Open || job.Source != core.JobSourceNative ||
		job.Bytes <= 0 || job.Operation != "support.reply" || job.CreatedByKind != "key" || job.ByLane == nil || job.Sensitive {
		t.Fatalf("created job: %+v", job)
	}

	s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+strings.Join(chatRows("d", "a", "e"), ",")+`]}`)
	if s != http.StatusOK || !jsonEqual(b, `{"added":2,"skipped":1}`) {
		t.Fatalf("add: %d %s", s, b)
	}
	s, b = call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID, "")
	got := jobOf(t, s, b, http.StatusOK)
	if got.Counts.Total != 5 || got.Counts.Queued != 5 || got.Bytes <= job.Bytes {
		t.Fatalf("job after the add: %+v", got)
	}
	if !strings.Contains(string(b), `"by_lane":{}`) {
		t.Errorf("by_lane is not {}: %s", b)
	}

	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT custom_id, request FROM batch_rows WHERE job_id = $1`, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id string
		var req []byte
		if err := rows.Scan(&id, &req); err != nil {
			t.Fatal(err)
		}
		n++
		if len(req) == 0 || bytes.Contains(req, []byte("text of")) || bytes.Contains(req, []byte("messages")) {
			t.Errorf("row %s: the request is not sealed: %q", id, req)
		}
	}
	if n != 5 {
		t.Fatalf("%d rows stored, want 5", n)
	}
}

func jsonEqual(got []byte, want string) bool {
	var a, b any
	return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && fmt.Sprint(a) == fmt.Sprint(b)
}

// A repeated create with one Idempotency-Key answers the first job, even once the project's job cap is reached.
func TestCreateIdempotencyKey(t *testing.T) {
	srv := jobsServer(t)
	body := createBody(replySpec, chatRows("a")...)
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs", body, core.HeaderIdempotencyKey, "k1")
	first := jobOf(t, s, b, http.StatusCreated)
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs", body, core.HeaderIdempotencyKey, "k1")
	if again := jobOf(t, s, b, http.StatusOK); again.ID != first.ID {
		t.Fatalf("the repeat made job %s, want %s", again.ID, first.ID)
	}
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_jobs`); n != 1 {
		t.Fatalf("%d jobs stored, want 1", n)
	}

	srv.MustCLI(t, "set", "settings", "--patch", `{"batch":{"max_running_jobs":1}}`, "--reason", "r")
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs", body, core.HeaderIdempotencyKey, "k1")
	if again := jobOf(t, s, b, http.StatusOK); again.ID != first.ID {
		t.Fatalf("the repeat at the cap made job %s", again.ID)
	}
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs", body, core.HeaderIdempotencyKey, "k2")
	wantErr(t, "a new key at the cap", s, b, http.StatusConflict, "conflict", "")

	s, b = call(t, srv, "", "POST", "/v1/batch/jobs", body, core.HeaderIdempotencyKey, strings.Repeat("k", 257))
	wantErr(t, "a long key", s, b, http.StatusBadRequest, "invalid", "Idempotency-Key must be 1 to 256 characters of text")
}

// An operation that says no_batch refuses a create and an add with 400 batch_refused, and nothing is stored.
// A security rule.
func TestCreateRefusesNoBatch(t *testing.T) {
	srv := jobsServer(t)
	srv.MustCLI(t, "op", "add", "support.quiet", "--group", "support", "--model", "small-1")
	srv.MustCLI(t, "set", "operation", "support.quiet", "--patch", `{"no_batch":true}`, "--reason", "r")
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs", createBody(`{"operation":"support.quiet"}`, chatRows("a")...))
	wantErr(t, "create", s, b, http.StatusBadRequest, "batch_refused", "operation support.quiet refuses batch jobs (no_batch)")
	if n := sqlInt(t, srv, `SELECT (SELECT count(*) FROM batch_jobs) + (SELECT count(*) FROM batch_rows)`); n != 0 {
		t.Fatalf("a refused create stored %d jobs and rows", n)
	}

	job := create(t, srv, "", createBody(replySpec, chatRows("a")...))
	srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"no_batch":true}`, "--reason", "r")
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+chatRow("b")+`]}`)
	wantErr(t, "add", s, b, http.StatusBadRequest, "batch_refused", "operation support.reply refuses batch jobs (no_batch)")
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, job.ID); n != 1 {
		t.Fatalf("a refused add stored rows: %d", n)
	}
}

// A sensitive operation's job is sensitive and so is every row of it; a row added once the operation turned
// sensitive is too; and each sensitive row's answer is served once. A security rule.
func TestCreateSensitive(t *testing.T) {
	env := batch.KeepEnv(t)
	srv := jobsServer(t)
	srv.MustCLI(t, "op", "add", "support.private", "--group", "support", "--model", "small-1")
	srv.MustCLI(t, "set", "operation", "support.private", "--patch", `{"sensitive":true}`, "--reason", "r")

	job := create(t, srv, "", createBody(`{"operation":"support.private"}`, chatRows("a", "b")...))
	if !job.Sensitive {
		t.Fatalf("the job of a sensitive operation is not sensitive: %+v", job)
	}
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+chatRow("c")+`]}`)
	if s != http.StatusOK {
		t.Fatalf("add: %d %s", s, b)
	}
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND sensitive`, job.ID); n != 3 {
		t.Fatalf("%d of 3 rows are sensitive", n)
	}

	// The operation of a plain job turns sensitive: a row added after is stored sensitive.
	plain := create(t, srv, "", createBody(replySpec, chatRows("a")...))
	srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"sensitive":true}`, "--reason", "r")
	if s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+plain.ID+"/rows", `{"rows":[`+chatRow("late")+`]}`); s != http.StatusOK {
		t.Fatalf("add: %d %s", s, b)
	}
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND sensitive AND custom_id = 'late'`, plain.ID); n != 1 {
		t.Fatal("a row added after the operation turned sensitive is not sensitive")
	}
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND sensitive AND custom_id = 'a'`, plain.ID); n != 0 {
		t.Fatal("a row stored before the operation turned sensitive changed")
	}

	// Each row succeeds with a sealed answer; the first results read answers them, the second has no text.
	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT id::text, custom_id FROM batch_rows WHERE job_id = $1`, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	answers := map[string]string{}
	for rows.Next() {
		var id, custom string
		if err := rows.Scan(&id, &custom); err != nil {
			t.Fatal(err)
		}
		answers[id] = custom
	}
	rows.Close()
	for id, custom := range answers {
		sealed, err := env().SealAnswer(job.ID, id, batch.RowAnswer{Response: &core.Response{ID: "resp-" + custom, FinishReason: "stop",
			Content: []core.ContentPart{{Type: core.PartText, Text: "answer of " + custom}}}})
		if err != nil {
			t.Fatal(err)
		}
		sqlExec(t, srv, `UPDATE batch_rows SET state = 'succeeded', result = $2 WHERE id = $1`, id, sealed)
	}
	results := func() core.BatchResultPage {
		t.Helper()
		s, b := call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID+"/results", "")
		var page core.BatchResultPage
		if s != http.StatusOK || json.Unmarshal(b, &page) != nil || len(page.Results) != 3 {
			t.Fatalf("results: %d %s", s, b)
		}
		return page
	}
	for _, r := range results().Results {
		if r.Response == nil || r.Response.Content[0].Text != "answer of "+r.CustomID || r.TextDeleted {
			t.Errorf("first read of %s: %+v", r.CustomID, r)
		}
	}
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND (request IS NOT NULL OR result IS NOT NULL)`, job.ID); n != 0 {
		t.Errorf("%d sensitive rows keep text after the first read", n)
	}
	// The deleted text no longer counts toward batch.max_stored_bytes.
	if s, b := call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID, ""); jobOf(t, s, b, http.StatusOK).Bytes != 0 {
		t.Errorf("the job still counts its deleted text: %s", b)
	}
	for _, r := range results().Results {
		if r.Response != nil || r.Embedding != nil || !r.TextDeleted {
			t.Errorf("second read of %s: %+v", r.CustomID, r)
		}
	}
}

// A results read whose page holds an answer that does not open fails and deletes no sensitive text: the next
// read still answers every row it did not reach. A security rule: a sensitive answer goes only with a read that
// returned it.
func TestResultsOpenFailureKeepsText(t *testing.T) {
	env := batch.KeepEnv(t)
	srv := jobsServer(t)
	srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"sensitive":true}`, "--reason", "r")
	job := create(t, srv, "", createBody(replySpec, chatRows("good", "bad")...))
	ids := map[string]string{}
	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT custom_id, id::text FROM batch_rows WHERE job_id = $1`, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var custom, id string
		if err := rows.Scan(&custom, &id); err != nil {
			t.Fatal(err)
		}
		ids[custom] = id
	}
	rows.Close()
	// Both answers are sealed for row good: row bad's does not open.
	sealed, err := env().SealAnswer(job.ID, ids["good"], batch.RowAnswer{Response: &core.Response{ID: "resp", FinishReason: "stop",
		Content: []core.ContentPart{{Type: core.PartText, Text: "the good answer"}}}})
	if err != nil {
		t.Fatal(err)
	}
	sqlExec(t, srv, `UPDATE batch_rows SET state = 'succeeded', result = $2 WHERE job_id = $1`, job.ID, sealed)

	if s, b := call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID+"/results", ""); s != http.StatusInternalServerError {
		t.Fatalf("a page with an answer that does not open: %d %s", s, b)
	}
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND request IS NOT NULL AND result IS NOT NULL`, job.ID); n != 2 {
		t.Fatalf("the failed read deleted text: %d of 2 rows keep it", n)
	}
	s, b := call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID+"/results?limit=1", "")
	var page core.BatchResultPage
	if s != http.StatusOK || json.Unmarshal(b, &page) != nil || len(page.Results) != 1 {
		t.Fatalf("the next read: %d %s", s, b)
	}
	if r := page.Results[0]; r.CustomID != "good" || r.TextDeleted || r.Response == nil || r.Response.Content[0].Text != "the good answer" {
		t.Fatalf("the next read of row good: %+v", r)
	}
}

// A create naming an operation the project does not have is 404.
func TestCreateUnknownOperation(t *testing.T) {
	srv := jobsServer(t)
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs", createBody(`{"operation":"support.nope"}`, chatRows("a")...))
	wantErr(t, "create", s, b, http.StatusNotFound, "not_found", "operation support.nope does not exist: a job's operation must be registered")
}

// Each check of a create answers 400 with its message, and nothing is stored.
func TestCreateChecks(t *testing.T) {
	srv := jobsServer(t)
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	many := make([]string, 1001)
	for i := range many {
		many[i] = chatRow(fmt.Sprintf("r%d", i))
	}
	chatMsg := "rows[0] needs a request with at least one message, and no embed: operation support.reply is chat"
	for _, c := range []struct {
		name, body, msg string
	}{
		{"within and deadline", createBody(`{"operation":"support.reply","within":"1h","deadline":"` + at(time.Hour) + `"}`),
			"set spec.within or spec.deadline, not both"},
		{"within 1m", createBody(`{"operation":"support.reply","within":"1m"}`), "spec.within must be a duration from 5m to 168h, like 24h"},
		{"deadline in 1m", createBody(`{"operation":"support.reply","deadline":"` + at(time.Minute) + `"}`),
			"spec.deadline must be from 5 minutes to 168 hours ahead"},
		{"lane fast", createBody(`{"operation":"support.reply","lanes":["fast"]}`), "spec.lanes[0] must be sync, flex or batch, once each"},
		{"lane twice", createBody(`{"operation":"support.reply","lanes":["batch","batch"]}`), "spec.lanes[1] must be sync, flex or batch, once each"},
		{"escalate later", createBody(`{"operation":"support.reply","escalate":"later"}`), "spec.escalate must be never or auto"},
		{"auto with no cap", createBody(`{"operation":"support.reply","escalate":"auto"}`), "escalate auto needs max_cost_usd"},
		{"confidence 0.3", createBody(`{"operation":"support.reply","confidence":0.3}`), "spec.confidence must be from 0.5 to 0.999"},
		{"min_chunk_rows not open", createBody(`{"operation":"support.reply","min_chunk_rows":10}`),
			"spec.min_chunk_rows and spec.max_wait_s apply to open jobs only"},
		{"1001 rows", createBody(replySpec, many...), "a create takes at most 1000 rows; add the rest with POST /v1/batch/jobs/{id}/rows"},
		{"empty custom_id", createBody(replySpec, chatRow("")), "rows[0].custom_id must be 1 to 256 characters of text"},
		{"custom_id 257 bytes", createBody(replySpec, chatRow(strings.Repeat("x", 257))), "rows[0].custom_id must be 1 to 256 characters of text"},
		{"no messages", createBody(replySpec, `{"custom_id":"a","request":{"messages":[]}}`), chatMsg},
		{"chat with embed", createBody(replySpec, `{"custom_id":"a","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]},"embed":{"input":["x"]}}`), chatMsg},
	} {
		s, b := call(t, srv, "", "POST", "/v1/batch/jobs", c.body)
		wantErr(t, c.name, s, b, http.StatusBadRequest, "invalid", c.msg)
	}
	if n := sqlInt(t, srv, `SELECT (SELECT count(*) FROM batch_jobs) + (SELECT count(*) FROM batch_rows)`); n != 0 {
		t.Fatalf("refused creates stored %d jobs and rows", n)
	}
}

// An add of more than 10,000 rows is 400, a create's or an add's body over 32 MiB is 413, and none stores a row.
func TestAddRowsLimits(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(replySpec, chatRows("a")...))
	path := "/v1/batch/jobs/" + job.ID + "/rows"

	bigRow := `{"custom_id":"big","request":{"messages":[{"role":"user","content":[{"type":"text","text":"` +
		strings.Repeat("x", 33<<20) + `"}]}]}}`
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs", createBody(replySpec, bigRow))
	wantErr(t, "a 33 MiB create", s, b, http.StatusRequestEntityTooLarge, "invalid", "the body is larger than 33554432 bytes")
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_jobs`); n != 1 {
		t.Fatalf("a refused create stored a job: %d jobs", n)
	}

	many := make([]string, 10001)
	for i := range many {
		many[i] = chatRow(fmt.Sprintf("r%d", i))
	}
	s, b = call(t, srv, "", "POST", path, `{"rows":[`+strings.Join(many, ",")+`]}`)
	wantErr(t, "10001 rows", s, b, http.StatusBadRequest, "invalid", "an add takes at most 10000 rows")

	s, b = call(t, srv, "", "POST", path, `{"rows":[`+bigRow+`]}`)
	wantErr(t, "33 MiB", s, b, http.StatusRequestEntityTooLarge, "invalid", "the body is larger than 33554432 bytes")

	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, job.ID); n != 1 {
		t.Fatalf("refused adds stored rows: %d", n)
	}
}

// A call key sees and acts on only its own jobs (another's is 404), read sees every job but may not add,
// start or close one, and cancelling another key's job needs change. A security rule.
func TestJobOwnership(t *testing.T) {
	srv := jobsServer(t)
	a := keyAuth(t, srv, "app-a", core.RoleCall)
	other := keyAuth(t, srv, "app-b", core.RoleCall)
	reader := keyAuth(t, srv, "reader", core.RoleRead)
	changer := keyAuth(t, srv, "changer", core.RoleChange)
	job := create(t, srv, a, createBody(`{"operation":"support.reply","open":true}`, chatRows("a")...))
	base := "/v1/batch/jobs/" + job.ID
	acts := []struct{ method, path, body string }{
		{"POST", base + "/rows", `{"rows":[` + chatRow("x") + `]}`},
		{"POST", base + "/start", ""},
		{"POST", base + "/close", ""},
	}

	notFound := "batch job " + job.ID + " does not exist"
	for _, r := range append([]struct{ method, path, body string }{
		{"GET", base, ""}, {"GET", base + "/results", ""}, {"POST", base + "/cancel", ""}}, acts...) {
		s, b := call(t, srv, other, r.method, r.path, r.body)
		wantErr(t, "another call key: "+r.method+" "+r.path, s, b, http.StatusNotFound, "not_found", notFound)
	}
	s, b := call(t, srv, other, "GET", "/v1/batch/jobs", "")
	if s != http.StatusOK || !jsonEqual(b, `{"jobs":[]}`) {
		t.Errorf("another call key's list: %d %s", s, b)
	}

	for _, path := range []string{base, base + "/results", "/v1/batch/jobs"} {
		if s, b := call(t, srv, reader, "GET", path, ""); s != http.StatusOK {
			t.Errorf("read key: GET %s: %d %s", path, s, b)
		}
	}
	s, b = call(t, srv, reader, "GET", "/v1/batch/jobs", "")
	var page core.BatchJobPage
	if json.Unmarshal(b, &page) != nil || len(page.Jobs) != 1 || page.Jobs[0].ID != job.ID {
		t.Errorf("read key's list: %d %s", s, b)
	}
	for _, r := range acts {
		s, b := call(t, srv, reader, r.method, r.path, r.body)
		wantErr(t, "read key: "+r.path, s, b, http.StatusForbidden, "forbidden",
			"only the creator of batch job "+job.ID+" can add rows to it, start it or close it")
	}
	s, b = call(t, srv, reader, "POST", base+"/cancel", "")
	wantErr(t, "read key: cancel", s, b, http.StatusForbidden, "forbidden", "cancelling a batch job another key created needs role change")

	s, b = call(t, srv, changer, "POST", base+"/cancel", `{"reason":"cleanup"}`)
	if got := jobOf(t, s, b, http.StatusOK); got.State != core.JobCanceled || got.CancelReason != "cleanup" {
		t.Errorf("change key's cancel: %+v", got)
	}
}

// The admin job list answers what the /v1 list answers: a read key sees the job a call key made, as the
// creator sees it.
func TestAdminJobListMatches(t *testing.T) {
	srv := jobsServer(t)
	a := keyAuth(t, srv, "app-a", core.RoleCall)
	reader := keyAuth(t, srv, "reader", core.RoleRead)
	create(t, srv, a, createBody(replySpec, chatRows("a")...))
	s1, own := call(t, srv, a, "GET", "/v1/batch/jobs", "")
	s2, admin := call(t, srv, reader, "GET", "/admin/v1/batch/jobs", "")
	if s1 != http.StatusOK || s2 != http.StatusOK || !bytes.Equal(own, admin) || !bytes.Contains(own, []byte(`"created_by":"app-a"`)) {
		t.Fatalf("creator's list %d %s\nadmin list %d %s", s1, own, s2, admin)
	}
	s, b := call(t, srv, a, "GET", "/admin/v1/batch/jobs", "")
	wantErr(t, "a call key on the admin list", s, b, http.StatusForbidden, "forbidden", "")
}

// A start sets the deadline from the spec (24 hours by default), a second start is 409, an open job takes
// rows until its close, and a job that is not open needs rows to start.
func TestStartCloseFlow(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(replySpec, chatRows("a")...))
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", "")
	started := jobOf(t, s, b, http.StatusOK)
	if started.State != core.JobRunning || started.StartedAt == nil || started.DeadlineAt == nil ||
		!started.DeadlineAt.Equal(started.StartedAt.Add(24*time.Hour)) || started.Open {
		t.Fatalf("started: %+v", started)
	}
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", "")
	wantErr(t, "second start", s, b, http.StatusConflict, "conflict", "batch job "+job.ID+" is running, not a draft")

	open := create(t, srv, "", createBody(`{"operation":"support.reply","open":true,"within":"1h"}`))
	base := "/v1/batch/jobs/" + open.ID
	s, b = call(t, srv, "", "POST", base+"/start", "")
	started = jobOf(t, s, b, http.StatusOK)
	if !started.Open || started.StartedAt == nil || started.DeadlineAt == nil || !started.DeadlineAt.Equal(started.StartedAt.Add(time.Hour)) {
		t.Fatalf("open job started: %+v", started)
	}
	if s, b := call(t, srv, "", "POST", base+"/rows", `{"rows":[`+chatRow("a")+`]}`); s != http.StatusOK || !jsonEqual(b, `{"added":1,"skipped":0}`) {
		t.Fatalf("add to a running open job: %d %s", s, b)
	}
	s, b = call(t, srv, "", "POST", base+"/close", "")
	if closed := jobOf(t, s, b, http.StatusOK); closed.Open || closed.State != core.JobRunning {
		t.Fatalf("closed: %+v", closed)
	}
	s, b = call(t, srv, "", "POST", base+"/rows", `{"rows":[`+chatRow("b")+`]}`)
	wantErr(t, "add after the close", s, b, http.StatusConflict, "conflict", "batch job "+open.ID+" takes no more rows: it is closed")
	s, b = call(t, srv, "", "POST", base+"/close", "")
	if again := jobOf(t, s, b, http.StatusOK); again.Open {
		t.Fatalf("second close: %+v", again)
	}

	// Each start and each close that closed appends one event; the start's names its deadline.
	events := jobEvents(t, srv, open.ID)
	if kinds := eventKinds(events); !slices.Equal(kinds, []string{"created", "started", "closed"}) {
		t.Fatalf("events %v, want created, started, closed", kinds)
	}
	if want := `{"deadline_at":"` + started.DeadlineAt.Format(time.RFC3339) + `"}`; !jsonEqual(events[1].Detail, want) {
		t.Errorf("started detail %s, want %s", events[1].Detail, want)
	}

	empty := create(t, srv, "", createBody(replySpec))
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs/"+empty.ID+"/start", "")
	wantErr(t, "start with no rows", s, b, http.StatusBadRequest, "invalid",
		"batch job "+empty.ID+" has no rows: add rows before the start, or create it open")
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs/"+empty.ID+"/close", "")
	wantErr(t, "close a draft", s, b, http.StatusConflict, "conflict", "batch job "+empty.ID+" is a draft: start it or cancel it")
}

// A draft whose operation turned no_batch is cancelled at its start, and its stored row text is deleted. A
// security rule.
func TestStartCancelsJobTurnedNoBatch(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(replySpec, chatRows("a", "b")...))
	srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"no_batch":true}`, "--reason", "r")
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", "")
	wantErr(t, "start", s, b, http.StatusBadRequest, "batch_refused", "operation support.reply refuses batch jobs (no_batch)")

	s, b = call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID, "")
	got := jobOf(t, s, b, http.StatusOK)
	if got.State != core.JobCanceled || got.CancelReason != "batch_refused" || got.Counts.Canceled != 2 || got.Bytes != 0 ||
		got.EndedAt == nil || got.ResultsExpireAt == nil || got.Open {
		t.Fatalf("job after the refused start: %+v", got)
	}
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND (request IS NOT NULL OR state <> 'canceled')`, job.ID); n != 0 {
		t.Fatalf("%d rows keep their text or were not canceled", n)
	}
}

// A draft's cancel ends it at once: its rows canceled, its end and results expiry set, and two events.
func TestCancelDraftAtOnce(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(replySpec, chatRows("a", "b", "c")...))
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/cancel", `{"reason":"test"}`)
	got := jobOf(t, s, b, http.StatusOK)
	if got.State != core.JobCanceled || got.CancelReason != "test" || got.EndedAt == nil || got.ResultsExpireAt == nil ||
		!got.ResultsExpireAt.Equal(got.EndedAt.AddDate(0, 0, 7)) || got.Counts.Canceled != 3 || got.Counts.Queued != 0 || got.Open {
		t.Fatalf("canceled: %+v", got)
	}
	s, b = call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID+"/results", "")
	var page core.BatchResultPage
	if s != http.StatusOK || json.Unmarshal(b, &page) != nil || len(page.Results) != 3 {
		t.Fatalf("results: %d %s", s, b)
	}
	for _, r := range page.Results {
		if r.State != core.RowCanceled || r.Error == nil || r.Error.Kind != core.ErrCanceled || r.Error.Message != "the job was canceled" {
			t.Errorf("row %s: %+v", r.CustomID, r)
		}
	}
	events, err := srv.Store.ListBatchEvents(context.Background(), srv.Project, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	if !slices.Equal(kinds, []string{"created", "canceled"}) {
		t.Fatalf("events %v, want created, canceled", kinds)
	}
	if !jsonEqual(events[1].Detail, `{"reason":"test"}`) || !jsonEqual(events[0].Detail, `{"rows":3,"source":"native"}`) {
		t.Errorf("event details: %s, %s", events[0].Detail, events[1].Detail)
	}
}

// A running job's cancel moves it to canceling, once; an ended job's cancel is 409.
func TestCancelRunning(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(replySpec, chatRows("a")...))
	base := "/v1/batch/jobs/" + job.ID
	if s, b := call(t, srv, "", "POST", base+"/start", ""); s != http.StatusOK {
		t.Fatalf("start: %d %s", s, b)
	}
	for range 2 {
		s, b := call(t, srv, "", "POST", base+"/cancel", `{"reason":"no longer needed"}`)
		if got := jobOf(t, s, b, http.StatusOK); got.State != core.JobCanceling || got.CancelReason != "no longer needed" {
			t.Fatalf("cancel: %+v", got)
		}
	}
	events, err := srv.Store.ListBatchEvents(context.Background(), srv.Project, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Kind == "cancel_requested" {
			n++
			if !jsonEqual(e.Detail, `{"reason":"no longer needed"}`) {
				t.Errorf("cancel_requested detail %s", e.Detail)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d cancel_requested events, want 1", n)
	}

	sqlExec(t, srv, `UPDATE batch_jobs SET state = 'completed' WHERE id = $1`, job.ID)
	s, b := call(t, srv, "", "POST", base+"/cancel", "")
	wantErr(t, "cancel a completed job", s, b, http.StatusConflict, "conflict", "batch job "+job.ID+" already ended: it is completed")
	s, b = call(t, srv, "", "POST", base+"/cancel", `{"reason":"`+strings.Repeat("r", 257)+`"}`)
	wantErr(t, "a long reason", s, b, http.StatusBadRequest, "invalid", "reason must be at most 256 characters of text")
}

// A running open job's cancel ends its open, and a canceling job's close answers it as it is, with no event.
func TestCloseCanceling(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(`{"operation":"support.reply","open":true}`))
	base := "/v1/batch/jobs/" + job.ID
	if s, b := call(t, srv, "", "POST", base+"/start", ""); s != http.StatusOK {
		t.Fatalf("start: %d %s", s, b)
	}
	s, b := call(t, srv, "", "POST", base+"/cancel", "")
	if got := jobOf(t, s, b, http.StatusOK); got.State != core.JobCanceling || got.Open {
		t.Fatalf("cancel: %+v", got)
	}
	// Kept canceling: the scheduler's next round would end it.
	sqlExec(t, srv, `UPDATE batch_jobs SET state = 'canceling', next_tick_at = now() + interval '1 day' WHERE id = $1`, job.ID)
	s, b = call(t, srv, "", "POST", base+"/close", "")
	if got := jobOf(t, s, b, http.StatusOK); got.State != core.JobCanceling || got.Open {
		t.Fatalf("close of a canceling job: %+v", got)
	}
	if kinds := eventKinds(jobEvents(t, srv, job.ID)); slices.Contains(kinds, "closed") {
		t.Fatalf("the close of a canceling job appended an event: %v", kinds)
	}
}

// A start checks the job again: an operation deleted since the create is 404, and a deadline now less than 5
// minutes away is 400. Either way the job stays a draft.
func TestStartChecksAgain(t *testing.T) {
	srv := jobsServer(t)
	srv.MustCLI(t, "op", "add", "support.gone", "--group", "support", "--model", "small-1")
	gone := create(t, srv, "", createBody(`{"operation":"support.gone"}`, chatRows("a")...))
	srv.MustCLI(t, "delete", "operation", "support.gone", "--reason", "gone")
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+gone.ID+"/start", "")
	wantErr(t, "start after the delete", s, b, http.StatusNotFound, "not_found",
		"operation support.gone does not exist: a job's operation must be registered")

	soon := create(t, srv, "", createBody(`{"operation":"support.reply","deadline":"`+
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"}`, chatRows("a")...))
	deadline := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	sqlExec(t, srv, `UPDATE batch_jobs SET spec = jsonb_set(spec, '{deadline}', to_jsonb($2::text)) WHERE id = $1`, soon.ID, deadline)
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs/"+soon.ID+"/start", "")
	wantErr(t, "start 1 minute before the deadline", s, b, http.StatusBadRequest, "invalid",
		"spec.deadline "+deadline+" is less than 5 minutes away; cancel this job and create another")

	for _, id := range []string{gone.ID, soon.ID} {
		s, b := call(t, srv, "", "GET", "/v1/batch/jobs/"+id, "")
		if got := jobOf(t, s, b, http.StatusOK); got.State != core.JobDraft || got.StartedAt != nil {
			t.Errorf("job %s after a refused start: %+v", id, got)
		}
	}
}

// jobEvents answers a job's events.
func jobEvents(t *testing.T, srv *servertest.Server, jobID string) []core.BatchEvent {
	t.Helper()
	events, err := srv.Store.ListBatchEvents(context.Background(), srv.Project, jobID)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// eventKinds answers the kinds of events, in order.
func eventKinds(events []core.BatchEvent) []string {
	kinds := make([]string, len(events))
	for i, e := range events {
		kinds[i] = e.Kind
	}
	return kinds
}

// The project's caps on jobs in draft or running and on stored row text refuse a create with 409, and the
// refused create stores nothing. A money rule.
func TestProjectCaps(t *testing.T) {
	srv := jobsServer(t)
	srv.MustCLI(t, "set", "settings", "--patch", `{"batch":{"max_running_jobs":1}}`, "--reason", "r")
	first := create(t, srv, "", createBody(replySpec))
	s, b := call(t, srv, "", "POST", "/v1/batch/jobs", createBody(replySpec))
	wantErr(t, "a second job", s, b, http.StatusConflict, "conflict",
		"project demo has 1 batch jobs in draft or running, the most batch.max_running_jobs allows")
	if s, b := call(t, srv, "", "POST", "/v1/batch/jobs/"+first.ID+"/cancel", ""); s != http.StatusOK {
		t.Fatalf("cancel: %d %s", s, b)
	}

	srv.MustCLI(t, "set", "settings", "--patch", `{"batch":{"max_stored_bytes":100}}`, "--reason", "r")
	s, b = call(t, srv, "", "POST", "/v1/batch/jobs", createBody(replySpec, chatRows("a", "b")...))
	wantErr(t, "rows past the stored bytes", s, b, http.StatusConflict, "conflict",
		"project demo stores 0 bytes of batch row text; these rows would pass batch.max_stored_bytes (100)")
	if n := sqlInt(t, srv, `SELECT (SELECT count(*) FROM batch_jobs) + (SELECT count(*) FROM batch_rows)`); n != 1 {
		t.Fatalf("the refused create stored something: %d jobs and rows, want the 1 canceled job", n)
	}

	// The stored-bytes cap on an add counts only the rows it keeps: at the cap, a retried add of the same rows
	// skips them, and a new row is refused.
	srv.MustCLI(t, "set", "settings", "--patch", `{"batch":{"max_stored_bytes":1000000}}`, "--reason", "r")
	job := create(t, srv, "", createBody(replySpec, chatRows("a", "b")...))
	full := strconv.FormatInt(job.Bytes, 10)
	srv.MustCLI(t, "set", "settings", "--patch", `{"batch":{"max_stored_bytes":`+full+`}}`, "--reason", "r")
	path := "/v1/batch/jobs/" + job.ID + "/rows"
	if s, b := call(t, srv, "", "POST", path, `{"rows":[`+strings.Join(chatRows("a", "b"), ",")+`]}`); s != http.StatusOK ||
		!jsonEqual(b, `{"added":0,"skipped":2}`) {
		t.Fatalf("a retried add at the cap: %d %s", s, b)
	}
	s, b = call(t, srv, "", "POST", path, `{"rows":[`+strings.Join(chatRows("a", "c"), ",")+`]}`)
	wantErr(t, "an add past the stored bytes", s, b, http.StatusConflict, "conflict",
		"project demo stores "+full+" bytes of batch row text; these rows would pass batch.max_stored_bytes ("+full+")")
	if n := sqlInt(t, srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, job.ID); n != 2 {
		t.Fatalf("the refused add stored rows: %d, want 2", n)
	}
}

// The list and results routes check their queries, and a path id that is not a UUID is 404.
func TestListAndResultsQueries(t *testing.T) {
	srv := jobsServer(t)
	job := create(t, srv, "", createBody(replySpec, chatRows("a")...))
	for _, c := range []struct{ path, msg string }{
		{"/v1/batch/jobs?limit=0", "limit must be a whole number from 1 to 500"},
		{"/v1/batch/jobs?limit=501", "limit must be a whole number from 1 to 500"},
		{"/v1/batch/jobs?state=done", "state must be draft, running, canceling, completed or canceled"},
		{"/v1/batch/jobs?cursor=nope", "cursor must be a cursor from next_cursor"},
		{"/v1/batch/jobs/" + job.ID + "/results?limit=0", "limit must be a whole number from 1 to 1000"},
		{"/v1/batch/jobs/" + job.ID + "/results?limit=1001", "limit must be a whole number from 1 to 1000"},
		{"/v1/batch/jobs/" + job.ID + "/results?state=done", "state must be queued, running, succeeded, failed or canceled"},
		{"/v1/batch/jobs/" + job.ID + "/results?after=x", "after must be a cursor from next_cursor"},
	} {
		s, b := call(t, srv, "", "GET", c.path, "")
		wantErr(t, c.path, s, b, http.StatusBadRequest, "invalid", c.msg)
	}
	s, b := call(t, srv, "", "GET", "/v1/batch/jobs/not-a-uuid", "")
	wantErr(t, "a path id that is not a UUID", s, b, http.StatusNotFound, "not_found", "batch job not-a-uuid does not exist")

	s, b = call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID+"/results?state=queued&limit=1", "")
	var page core.BatchResultPage
	if s != http.StatusOK || json.Unmarshal(b, &page) != nil || len(page.Results) != 1 || page.Results[0].CustomID != "a" ||
		!strings.Contains(string(b), `"attempts":[]`) {
		t.Fatalf("queued results: %d %s", s, b)
	}
	s, b = call(t, srv, "", "GET", "/v1/batch/jobs/"+job.ID+"/results", "")
	if s != http.StatusOK || !jsonEqual(b, `{"results":[]}`) {
		t.Fatalf("terminal results of a draft: %d %s", s, b)
	}
}
