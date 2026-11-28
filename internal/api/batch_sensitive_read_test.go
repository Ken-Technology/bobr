// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// finishAs creates a job of op with n chat rows as auth, starts it as auth, and runs rounds, the clock 31 seconds
// on before each, until the job ends.
func (r *runner) finishAs(t *testing.T, auth, op string, n int) *core.BatchJob {
	t.Helper()
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"custom_id":"row-%02d","request":{"messages":[{"role":"user","content":[{"type":"text","text":"text of %d"}]}]}}`, i+1, i+1)
	}
	resp, body := r.srv.Do(t, http.MethodPost, "/v1/batch/jobs", `{"spec":{"operation":"`+op+`"},"rows":[`+strings.Join(rows, ",")+`]}`,
		"Authorization", auth)
	var job core.BatchJob
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &job) != nil {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	return r.startAs(t, auth, job.ID)
}

// startAs starts a job as auth and runs rounds, the clock 31 seconds on before each, until the job ends.
func (r *runner) startAs(t *testing.T, auth, jobID string) *core.BatchJob {
	t.Helper()
	if resp, body := r.srv.Do(t, http.MethodPost, "/v1/batch/jobs/"+jobID+"/start", "", "Authorization", auth); resp.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}
	for range 20 {
		r.clock.off.Add(int64(31 * time.Second))
		if err := r.job.Run(context.Background(), r.api); err != nil {
			t.Fatalf("round: %v", err)
		}
		got, err := r.srv.Store.GetBatchJob(context.Background(), r.srv.Project, jobID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State == core.JobCompleted || got.State == core.JobCanceled {
			return got
		}
	}
	t.Fatal("the job did not end in 20 rounds")
	return nil
}

// resultsAs reads a job's succeeded results as auth: the status and, on a 200, the page.
func resultsAs(t *testing.T, r *runner, auth, jobID string) (int, core.BatchResultPage, []byte) {
	t.Helper()
	resp, body := r.srv.Do(t, http.MethodGet, "/v1/batch/jobs/"+jobID+"/results?state=succeeded", "", "Authorization", auth)
	var page core.BatchResultPage
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
	}
	return resp.StatusCode, page, body
}

// A sensitive job's answers go only to the key that created it: a read key, and even the admin key, get 403
// forbidden on its results, its output file and its error file, and their reads delete nothing, so the creator
// still reads every answer once. A plain job's results stay readable by a read key. A security rule.
func TestSensitiveResultsOnlyForCreator(t *testing.T) {
	r := newRunner(t)
	r.srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1")
	r.srv.MustCLI(t, "set", "operation", "support.secret", "--patch", `{"sensitive":true}`, "--reason", "r")
	app := "Bearer " + tenancyKey(t, r.srv, "app", core.RoleCall)
	reader := "Bearer " + tenancyKey(t, r.srv, "reader", core.RoleRead)
	admin := "Bearer " + r.srv.AdminKey

	// 21 rows: the vendor answers 20 and lets the last expire, so the job has an output file and an error file.
	r.a.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	job := r.finishAs(t, app, "support.secret", 21)
	if !job.Sensitive || job.State != core.JobCompleted || job.Counts.Succeeded != 20 || job.Counts.Failed != 1 {
		t.Fatalf("job %+v", job)
	}
	text := func() int {
		t.Helper()
		var n int
		if err := r.srv.Store.Pool().QueryRow(context.Background(),
			`SELECT count(*) FROM batch_rows WHERE job_id = $1 AND (request IS NOT NULL OR result IS NOT NULL)`, job.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	held := text()
	if held != 21 {
		t.Fatalf("%d of 21 rows hold text before any read", held)
	}

	for who, auth := range map[string]string{"a read key": reader, "the admin key": admin} {
		s, _, body := resultsAs(t, r, auth, job.ID)
		if e := at(decode(t, body), "error", "code"); s != http.StatusForbidden || e != "forbidden" {
			t.Errorf("%s reads the results: %d %s, want 403 forbidden", who, s, body)
		}
		for _, id := range []string{"file-out-" + job.ID, "file-err-" + job.ID} {
			resp, body := r.srv.Do(t, http.MethodGet, "/v1/files/"+id+"/content", "", "Authorization", auth)
			wantFileError(t, who+" reads "+id, resp, body, 403, "forbidden",
				"batch job "+job.ID+" is sensitive: only its creator can read its results")
		}
	}
	if n := text(); n != held {
		t.Fatalf("the refused reads deleted text: %d of %d rows hold text", n, held)
	}

	// The creator reads the 20 answers, and a second read finds their text deleted.
	s, page, body := resultsAs(t, r, app, job.ID)
	if s != http.StatusOK || len(page.Results) != 20 {
		t.Fatalf("the creator's read: %d %s", s, body)
	}
	for _, res := range page.Results {
		if res.Response == nil || res.TextDeleted {
			t.Errorf("the creator's first read of %s: %+v", res.CustomID, res)
		}
	}
	s, page, body = resultsAs(t, r, app, job.ID)
	if s != http.StatusOK || len(page.Results) != 20 {
		t.Fatalf("the creator's second read: %d %s", s, body)
	}
	for _, res := range page.Results {
		if res.Response != nil || !res.TextDeleted {
			t.Errorf("the creator's second read of %s: %+v", res.CustomID, res)
		}
	}

	// A plain job's answers stay readable by a read key.
	plain := r.finishAs(t, app, "support.reply", 2)
	if plain.Sensitive || plain.Counts.Succeeded != 2 {
		t.Fatalf("plain job %+v", plain)
	}
	s, page, body = resultsAs(t, r, reader, plain.ID)
	if s != http.StatusOK || len(page.Results) != 2 || page.Results[0].Response == nil {
		t.Fatalf("a read key reads a plain job's results: %d %s", s, body)
	}
}

// A job made on a plain operation holds sensitive rows once the operation turns sensitive: the row added after
// that, and the row made before it, which the plan marks. Their answers go only to the job's creator, as a
// sensitive job's do: a read key gets 403 forbidden on the results and the output and error files, and nothing is
// deleted, so the creator still reads the answer. A security rule.
func TestSensitiveRowsOfPlainJobOnlyForCreator(t *testing.T) {
	r := newRunner(t)
	r.srv.MustCLI(t, "op", "add", "support.later", "--group", "support", "--model", "small-1")
	app := "Bearer " + tenancyKey(t, r.srv, "app", core.RoleCall)
	reader := "Bearer " + tenancyKey(t, r.srv, "reader", core.RoleRead)
	chat := func(id string) string {
		return fmt.Sprintf(`{"custom_id":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":"text of %s"}]}]}}`, id, id)
	}

	resp, body := r.srv.Do(t, http.MethodPost, "/v1/batch/jobs", `{"spec":{"operation":"support.later"},"rows":[`+chat("a")+`]}`,
		"Authorization", app)
	var job core.BatchJob
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &job) != nil || job.Sensitive {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	r.srv.MustCLI(t, "set", "operation", "support.later", "--patch", `{"sensitive":true}`, "--reason", "r")
	if resp, body := r.srv.Do(t, http.MethodPost, "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+chat("b")+`]}`,
		"Authorization", app); resp.StatusCode != http.StatusOK {
		t.Fatalf("add: %d %s", resp.StatusCode, body)
	}
	// The vendor answers a and lets b expire, so the job has an output file and an error file.
	r.a.ScriptBatch(fakevendor.BatchScript{Expire: 1})
	ended := r.startAs(t, app, job.ID)
	if ended.Sensitive || ended.State != core.JobCompleted || ended.Counts.Succeeded != 1 || ended.Counts.Failed != 1 {
		t.Fatalf("job %+v", ended)
	}
	count := func(where string) int {
		t.Helper()
		var n int
		if err := r.srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND `+where,
			job.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("sensitive"); n != 2 {
		t.Fatalf("%d of 2 rows marked sensitive", n)
	}
	held := count("(request IS NOT NULL OR result IS NOT NULL)")

	s, _, body := resultsAs(t, r, reader, job.ID)
	if e := at(decode(t, body), "error", "code"); s != http.StatusForbidden || e != "forbidden" {
		t.Errorf("a read key reads the results: %d %s, want 403 forbidden", s, body)
	}
	for _, id := range []string{"file-out-" + job.ID, "file-err-" + job.ID} {
		resp, body := r.srv.Do(t, http.MethodGet, "/v1/files/"+id+"/content", "", "Authorization", reader)
		wantFileError(t, "a read key reads "+id, resp, body, 403, "forbidden",
			"batch job "+job.ID+" is sensitive: only its creator can read its results")
	}
	if n := count("(request IS NOT NULL OR result IS NOT NULL)"); n != held {
		t.Fatalf("the refused reads deleted text: %d of %d rows hold text", n, held)
	}
	s, page, body := resultsAs(t, r, app, job.ID)
	if s != http.StatusOK || len(page.Results) != 1 || page.Results[0].Response == nil || page.Results[0].TextDeleted {
		t.Fatalf("the creator's read: %d %s", s, body)
	}
}
