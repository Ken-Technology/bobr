// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// repollFixture is a draft job of the server's project with one chunk per state given, each of one row. A chunk
// in abandoned, canceling or running gets a vendor batch id. A draft job is never taken by the scheduler, so the
// chunks stay as the test leaves them.
func repollFixture(t *testing.T, srv *servertest.Server, states ...core.ChunkState) (jobID string, chunks []string) {
	t.Helper()
	ctx := context.Background()
	rows := make([]core.BatchRow, len(states))
	for i := range rows {
		rows[i] = core.BatchRow{ID: core.NewID(), CustomID: string(rune('a' + i)), Bytes: 10, Request: []byte("sealed text")}
	}
	job, _, err := srv.Store.CreateBatchJob(ctx, core.BatchJob{ID: core.NewID(), Project: srv.Project, Operation: "support.reply",
		State: core.JobDraft, Source: core.JobSourceNative, Spec: core.BatchJobSpec{Operation: "support.reply"}, Open: true,
		CreatedBy: "admin", CreatedByKind: "key"}, "", rows, core.BatchCaps{})
	if err != nil {
		t.Fatal(err)
	}
	for i, st := range states {
		c, err := srv.Store.CreateChunk(ctx, core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: srv.Project, Lane: core.LaneBatch,
			Model: "small-1", Vendor: "fake-a", VendorModel: "small-1"}, []int64{int64(i)})
		if err != nil || c == nil {
			t.Fatalf("CreateChunk: %v, %v", c, err)
		}
		batchID := ""
		if st == core.ChunkAbandoned || st == core.ChunkCanceling || st == core.ChunkRunning {
			batchID = "batch_" + c.ID
		}
		if _, err := srv.Store.Pool().Exec(ctx, `UPDATE batch_chunks SET state = $2, vendor_batch_id = $3, ended_at = now(),
			next_poll_at = now() + interval '1 day' WHERE id = $1`, c.ID, string(st), batchID); err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, c.ID)
	}
	return job.ID, chunks
}

// repollEvents are the job's repoll events.
func repollEvents(t *testing.T, srv *servertest.Server, jobID string) []core.BatchEvent {
	t.Helper()
	es, err := srv.Store.ListBatchEvents(context.Background(), srv.Project, jobID)
	if err != nil {
		t.Fatal(err)
	}
	var out []core.BatchEvent
	for _, e := range es {
		if e.Kind == "repoll" {
			out = append(out, e)
		}
	}
	return out
}

// chunkState reads one chunk's state.
func chunkState(t *testing.T, srv *servertest.Server, chunkID string) string {
	t.Helper()
	var st string
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT state FROM batch_chunks WHERE id = $1`, chunkID).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// POST /admin/v1/batch/chunks/{id}/repoll: an audited write of role change that moves an abandoned vendor batch to
// canceling with an event naming who and why; a dry run changes nothing; another state is 409, an unknown id 404.
func TestRepollRoute(t *testing.T) {
	srv := servertest.Start(t)
	jobID, chunks := repollFixture(t, srv, core.ChunkAbandoned, core.ChunkAbandoned, core.ChunkRunning)
	abandoned, dry, running := chunks[0], chunks[1], chunks[2]
	path := func(id string) string { return "/admin/v1/batch/chunks/" + id + "/repoll" }
	changeKey := "Bearer " + tenancyKey(t, srv, "ops-1", core.RoleChange)
	readKey := "Bearer " + tenancyKey(t, srv, "reader-1", core.RoleRead)

	// The note is optional, but a change key still names who the repoll is for.
	resp, body := srv.Do(t, "POST", path(abandoned), "", "Authorization", changeKey)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", core.HeaderOnBehalf+" is required for a change key: name the person or issue the change is for")
	resp, body = srv.Do(t, "POST", path(abandoned), "", "Authorization", readKey, core.HeaderReason, "late answers")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	if st := chunkState(t, srv, abandoned); st != string(core.ChunkAbandoned) {
		t.Fatalf("a refused repoll moved the chunk to %s", st)
	}

	resp, body = srv.Do(t, "POST", path(abandoned), "", "Authorization", changeKey, core.HeaderReason, "late answers",
		core.HeaderOnBehalf, "ISSUE-7")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("repoll: %d %s", resp.StatusCode, body)
	}
	var c core.BatchChunk
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatal(err)
	}
	if c.ID != abandoned || c.State != core.ChunkCanceling || c.NextPollAt == nil || c.EndedAt != nil || c.PollLeaseUntil != nil {
		t.Fatalf("repolled chunk %s", body)
	}
	if v := decode(t, body); v["dry_run"] != nil {
		t.Fatalf("a repoll that ran says dry_run: %s", body)
	}
	es := repollEvents(t, srv, jobID)
	if len(es) != 1 || es[0].ChunkID != abandoned || es[0].Node != "" ||
		!jsonSame(t, es[0].Detail, `{"actor":"ops-1","reason":"late answers","on_behalf_of":"ISSUE-7"}`) {
		t.Fatalf("repoll events %+v", es)
	}

	resp, body = srv.Do(t, "POST", path(dry)+"?dry_run=true", "", "Authorization", changeKey, core.HeaderReason, "check first", core.HeaderOnBehalf, "OPS-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	if v := decode(t, body); v["dry_run"] != true || v["state"] != string(core.ChunkAbandoned) || v["id"] != dry {
		t.Fatalf("dry run answer %s", body)
	}
	if st := chunkState(t, srv, dry); st != string(core.ChunkAbandoned) {
		t.Fatalf("a dry run moved the chunk to %s", st)
	}
	if es := repollEvents(t, srv, jobID); len(es) != 1 {
		t.Fatalf("a dry run wrote an event: %+v", es)
	}

	resp, body = srv.Do(t, "POST", path(running), "", "Authorization", changeKey, core.HeaderReason, "r", core.HeaderOnBehalf, "OPS-1")
	wantError(t, resp, body, http.StatusConflict, "conflict",
		"chunk "+running+" is running; only an abandoned or canceling chunk with a vendor batch can be polled again")
	resp, body = srv.Do(t, "POST", path(core.NewID()), "", "Authorization", changeKey, core.HeaderReason, "r", core.HeaderOnBehalf, "OPS-1")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
}

// bobr batch repoll CHUNK --reason R: exit 0 with the chunk's new state; no reason is a usage error; --dry-run
// changes nothing.
func TestRepollCommand(t *testing.T) {
	srv := servertest.Start(t)
	_, chunks := repollFixture(t, srv, core.ChunkAbandoned, core.ChunkAbandoned)
	out, errOut, code := srv.CLI(t, "batch", "repoll", chunks[0], "--reason", "test")
	if code != 0 || !strings.Contains(out, "chunk "+chunks[0]+": canceling, next poll ") || strings.Contains(out, "dry run") {
		t.Fatalf("repoll: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if st := chunkState(t, srv, chunks[0]); st != string(core.ChunkCanceling) {
		t.Fatalf("the chunk is %s", st)
	}

	if out, errOut, code := srv.CLI(t, "batch", "repoll", chunks[1], "--dry-run"); code != 0 || !strings.Contains(out, "(dry run)") {
		t.Fatalf("repoll --dry-run with no note: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	out, errOut, code = srv.CLI(t, "batch", "repoll", chunks[1], "--reason", "test", "--dry-run")
	if code != 0 || !strings.Contains(out, "chunk "+chunks[1]+": abandoned") || !strings.Contains(out, "(dry run)") {
		t.Fatalf("dry run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if st := chunkState(t, srv, chunks[1]); st != string(core.ChunkAbandoned) {
		t.Fatalf("a dry run moved the chunk to %s", st)
	}
}

// jsonSame reports whether got and want hold the same JSON value.
func jsonSame(t *testing.T, got []byte, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}
