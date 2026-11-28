// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// sweepServer is a server whose scheduler rounds the test runs itself: the slice registered, fake-a with the batch
// block {"api":"openai","expected_minutes":1}, small-1 with a batch entry for fake-a (batchRoute), the openai
// batch adapter in place, so the fake vendor holds real files, and a clock the test moves. Its Cleaner is the
// registered one, wrapped to record what each Clean answered, and its log lines are kept.
type sweepServer struct {
	srv     *servertest.Server
	clock   *shiftClock
	job     api.Job
	api     *api.API
	a       *fakevendor.Vendor
	cleaner *recCleaner
	logs    *sweepLogs
}

// sweepLogs is what a JSON slog handler wrote, one record per line; the rounds write it from their goroutines.
type sweepLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *sweepLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *sweepLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// records answers the records whose msg is msg, each as its JSON fields.
func (l *sweepLogs) records(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["msg"] == msg {
			out = append(out, rec)
		}
	}
	return out
}

// recCleaner is the registered Cleaner, with what each of its Clean calls answered.
type recCleaner struct {
	inner batch.Cleaner
	mu    sync.Mutex
	errs  []error
}

func (c *recCleaner) Clean(ctx context.Context, t *batch.Tick) error {
	err := c.inner.Clean(ctx, t)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.errs = append(c.errs, err)
	return err
}

func newSweepServer(t *testing.T) *sweepServer {
	t.Helper()
	h := &sweepServer{clock: &shiftClock{}, cleaner: &recCleaner{}, logs: &sweepLogs{}}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) {
		h.cleaner.inner = s.Cleaner
		s.Cleaner = h.cleaner
	})
	h.srv = servertest.Start(t, func(p *api.Parts) {
		p.Clock = h.clock
		p.Log = slog.New(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		p.Bind = append(p.Bind, func(a *api.API) { h.api = a })
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == batch.JobName {
				h.job = j
				return true
			}
			return false
		})
	})
	if h.job.Run == nil || h.api == nil {
		t.Fatal("the server has no batch.scheduler job")
	}
	h.a = fakevendor.Start(t)
	h.srv.RegisterSlice(t, h.a, nil)
	// A one-minute expected turnaround lets the planner send rows to the vendor batch within the default
	// 24-hour deadline; the completion window the sweep reads stays 24 hours.
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"api":"openai","expected_minutes":1}}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", batchRoute, "--reason", "r")
	return h
}

// clean runs one scheduler round, as the server's runner would, and answers what its Clean answered.
func (h *sweepServer) clean(t *testing.T) error {
	t.Helper()
	h.cleaner.mu.Lock()
	before := len(h.cleaner.errs)
	h.cleaner.mu.Unlock()
	if err := h.job.Run(context.Background(), h.api); err != nil {
		t.Fatalf("round: %v", err)
	}
	h.cleaner.mu.Lock()
	defer h.cleaner.mu.Unlock()
	if len(h.cleaner.errs) != before+1 {
		t.Fatalf("the round ran Clean %d times, want once", len(h.cleaner.errs)-before)
	}
	return h.cleaner.errs[before]
}

// mustClean is clean, failing the test unless Clean answered nil.
func (h *sweepServer) mustClean(t *testing.T) {
	t.Helper()
	if err := h.clean(t); err != nil {
		t.Fatalf("Clean = %v, want nil", err)
	}
}

// endedJob creates a job with one row per id through the API and ends it by SQL: completed at ended, with no
// results expiry, so the sweep sets one from the project's results_days.
func (h *sweepServer) endedJob(t *testing.T, ended time.Time, ids ...string) string {
	t.Helper()
	job := create(t, h.srv, "", createBody(replySpec, chatRows(ids...)...))
	sqlExec(t, h.srv, `UPDATE batch_jobs SET state = 'completed', open = false, ended_at = $2, results_expire_at = NULL
		WHERE id = $1`, job.ID, ended)
	return job.ID
}

func (h *sweepServer) rows(t *testing.T, jobID string) int {
	t.Helper()
	return sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, jobID)
}

// sentChunks starts one job of two rows per time in submitted and runs a round, which sends each job as one
// vendor batch to the fake through the openai batch adapter. Then it ends every job and moves the chunk of job i
// to abandoned, submitted at submitted[i]: a vendor batch bobr gave up on. It answers the chunks in that order,
// and moves the clock past the round's sweep, so the next round sweeps again.
func (h *sweepServer) sentChunks(t *testing.T, submitted ...time.Duration) []core.BatchChunk {
	t.Helper()
	var jobs []string
	for i := range submitted {
		job := create(t, h.srv, "", createBody(replySpec, chatRows(fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i))...))
		s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", "")
		jobOf(t, s, b, http.StatusOK)
		jobs = append(jobs, job.ID)
	}
	h.mustClean(t)
	now := h.clock.Now()
	out := make([]core.BatchChunk, len(jobs))
	for i, jobID := range jobs {
		cs, err := h.srv.Store.ListChunks(context.Background(), jobID)
		if err != nil || len(cs) != 1 || cs[0].Lane != core.LaneBatch || cs[0].State != core.ChunkRunning || cs[0].VendorBatchID == "" ||
			len(cs[0].VendorFiles) == 0 {
			t.Fatalf("job %d: chunks %+v, %v", i, cs, err)
		}
		sqlExec(t, h.srv, `UPDATE batch_jobs SET state = 'canceled', open = false, ended_at = $2 WHERE id = $1`, jobID, now)
		sqlExec(t, h.srv, `UPDATE batch_chunks SET state = 'abandoned', ended_at = $2, submitted_at = $3 WHERE id = $1`,
			cs[0].ID, now, now.Add(-submitted[i]))
		out[i] = cs[0]
	}
	h.clock.add(11 * time.Minute)
	return out
}

// addVendor registers name: an openai-shaped vendor on the same fake as fake-a, with its key and the batch block
// {"api":"openai"}. It sorts after fake-a, so a pass sweeps it after fake-a.
func (h *sweepServer) addVendor(t *testing.T, name string) {
	t.Helper()
	h.srv.MustCLI(t, "vendor", "add", name, "--adapter", "openai", "--base-url", h.a.URL+"/v1")
	h.srv.MustCLI(t, "vendor", "key", "set", name, "--value", h.a.Key)
	h.srv.MustCLI(t, "set", "vendor", name, "--patch", `{"batch":{"api":"openai"}}`, "--reason", "r")
}

// getsOf counts the GET requests the fake got for the vendor batch id.
func (h *sweepServer) getsOf(id string) int {
	n := 0
	for _, r := range h.a.Requests() {
		if r.Method == http.MethodGet && r.Path == "/v1/batches/"+id {
			n++
		}
	}
	return n
}

// filesOf is the chunk's vendor_files now.
func (h *sweepServer) filesOf(t *testing.T, chunkID string) []string {
	t.Helper()
	var files []string
	if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT vendor_files FROM batch_chunks WHERE id = $1`, chunkID).
		Scan(&files); err != nil {
		t.Fatal(err)
	}
	return files
}

// vendorBatch is the fake's record of the vendor batch id.
func (h *sweepServer) vendorBatch(t *testing.T, id string) fakevendor.BatchRecord {
	t.Helper()
	for _, b := range h.a.Batches() {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("the fake has no vendor batch %s", id)
	return fakevendor.BatchRecord{}
}

// deletesOf counts the DELETE requests the fake got for any of files.
func (h *sweepServer) deletesOf(files []string) int {
	n := 0
	for _, r := range h.a.Requests() {
		for _, f := range files {
			if r.Method == http.MethodDelete && strings.HasSuffix(r.Path, "/files/"+f) {
				n++
			}
		}
	}
	return n
}

// With no batch settings a job's results are kept 7 days: the rows of a job that ended 8 days ago are deleted, the
// job stays readable with its counts, and a job that ended 6 days ago keeps its rows. A security rule: row text
// does not outlive results_days.
func TestCleanerDeletesExpiredRows(t *testing.T) {
	h := newSweepServer(t)
	now := h.clock.Now()
	old := h.endedJob(t, now.AddDate(0, 0, -8), "a", "b", "c")
	young := h.endedJob(t, now.AddDate(0, 0, -6), "d", "e")

	h.mustClean(t)
	if n := h.rows(t, old); n != 0 {
		t.Errorf("the job that ended 8 days ago has %d rows, want 0", n)
	}
	if n := h.rows(t, young); n != 2 {
		t.Errorf("the job that ended 6 days ago has %d rows, want 2", n)
	}
	s, b := call(t, h.srv, "", "GET", "/v1/batch/jobs/"+old, "")
	j := jobOf(t, s, b, http.StatusOK)
	if j.Counts.Total != 3 || j.ResultsExpireAt == nil || j.ResultsExpireAt.Sub(now.AddDate(0, 0, -1)).Abs() > time.Millisecond {
		t.Fatalf("the swept job reads %+v", j)
	}
	if _, stored, err := h.srv.Store.BatchUsage(context.Background(), h.srv.Project); err != nil ||
		stored != int64(sqlInt(t, h.srv, `SELECT bytes FROM batch_jobs WHERE id = $1`, young)) {
		t.Errorf("the project stores %d bytes, %v; want only the young job's", stored, err)
	}
}

// The project setting batch.results_days decides how long results are kept.
func TestCleanerReadsResultsDays(t *testing.T) {
	h := newSweepServer(t)
	h.srv.MustCLI(t, "set", "settings", "project", "--patch", `{"batch":{"results_days":1}}`, "--reason", "r")
	now := h.clock.Now()
	old := h.endedJob(t, now.AddDate(0, 0, -2), "a", "b")
	young := h.endedJob(t, now.Add(-12*time.Hour), "c")

	h.mustClean(t)
	if n := h.rows(t, old); n != 0 {
		t.Errorf("the job that ended 2 days ago has %d rows, want 0", n)
	}
	if n := h.rows(t, young); n != 1 {
		t.Errorf("the job that ended 12 hours ago has %d rows, want 1", n)
	}
}

// The files of a vendor batch bobr gave up on are deleted at the vendor once its window plus 6 hours passed, and
// the chunk's vendor_files emptied; a younger one keeps its files and the vendor gets no delete for them. A
// security rule: request and answer text do not stay at the vendor.
func TestCleanerDeletesAbandonedVendorFiles(t *testing.T) {
	h := newSweepServer(t)
	cs := h.sentChunks(t, 31*time.Hour, 2*time.Hour)
	old, young := cs[0], cs[1]

	h.mustClean(t)
	if files := h.filesOf(t, old.ID); len(files) != 0 {
		t.Errorf("the abandoned chunk still lists %v", files)
	}
	deleted := h.vendorBatch(t, old.VendorBatchID).DeletedFiles
	for _, f := range old.VendorFiles {
		if !slices.Contains(deleted, f) {
			t.Errorf("the fake did not delete %s: deleted %v", f, deleted)
		}
	}
	if files := h.filesOf(t, young.ID); !slices.Equal(files, young.VendorFiles) {
		t.Errorf("the young chunk lists %v, want %v", files, young.VendorFiles)
	}
	if b := h.vendorBatch(t, young.VendorBatchID); len(b.DeletedFiles) != 0 || h.deletesOf(young.VendorFiles) != 0 {
		t.Errorf("the young chunk's files got deletes: %v", b.DeletedFiles)
	}
	for _, c := range cs {
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_chunks WHERE id = $1 AND state = 'abandoned'`, c.ID); n != 1 {
			t.Errorf("chunk %s moved from abandoned", c.ID)
		}
	}
}

// A delete the vendor answers 500 keeps the chunk's files for the next pass and fails nothing: Clean answers nil,
// and the next chunk of the pass is still cleared.
func TestCleanerKeepsFilesWhenDeleteFails(t *testing.T) {
	h := newSweepServer(t)
	cs := h.sentChunks(t, 32*time.Hour, 31*time.Hour)
	failing, cleared := cs[0], cs[1]
	h.a.Script(fakevendor.Reply{Status: http.StatusInternalServerError, Path: "/v1/files/" + failing.VendorFiles[0]})

	h.mustClean(t)
	if files := h.filesOf(t, failing.ID); !slices.Equal(files, failing.VendorFiles) {
		t.Errorf("the chunk whose delete failed lists %v, want %v", files, failing.VendorFiles)
	}
	if h.deletesOf(failing.VendorFiles[:1]) != 1 {
		t.Errorf("the failing delete was not sent once")
	}
	if files := h.filesOf(t, cleared.ID); len(files) != 0 {
		t.Errorf("the second chunk still lists %v", files)
	}
	// One Warn line names the chunk, the vendor and the error kind, and nothing else; no line holds the key.
	warns := h.logs.records(t, "batch: a vendor batch's files were not deleted; the next pass tries again")
	if len(warns) != 1 || warns[0]["level"] != "WARN" || warns[0]["chunk"] != failing.ID || warns[0]["vendor"] != "fake-a" ||
		warns[0]["kind"] != string(core.ErrServer) || len(warns[0]) != 6 {
		t.Errorf("the Warn lines of the failed delete: %v", warns)
	}
	if logs := h.logs.String(); strings.Contains(logs, h.a.Key) {
		t.Errorf("a log line holds the vendor key: %s", logs)
	}

	// The next pass tries again, and the delete now goes through.
	h.clock.add(11 * time.Minute)
	h.mustClean(t)
	if files := h.filesOf(t, failing.ID); len(files) != 0 {
		t.Errorf("the next pass left %v", files)
	}
}

// A pass runs at most once every 10 minutes in a process: a job that expired after a pass keeps its rows a minute
// later, and loses them after the interval.
func TestCleanerRunsOncePerInterval(t *testing.T) {
	h := newSweepServer(t)
	h.mustClean(t)
	job := h.endedJob(t, h.clock.Now().AddDate(0, 0, -8), "a", "b")

	h.clock.add(time.Minute)
	h.mustClean(t)
	if n := h.rows(t, job); n != 2 {
		t.Fatalf("a round a minute after a pass deleted rows: %d left, want 2", n)
	}
	h.clock.add(10 * time.Minute)
	h.mustClean(t)
	if n := h.rows(t, job); n != 0 {
		t.Fatalf("a round after the interval left %d rows", n)
	}
}

// A process that cannot take the batch.sweep lock does nothing and fails nothing, and tries again after the
// interval.
func TestCleanerSkipsWhenLocked(t *testing.T) {
	h := newSweepServer(t)
	job := h.endedJob(t, h.clock.Now().AddDate(0, 0, -8), "a", "b")
	unlock, ok, err := h.srv.Store.TryLock(context.Background(), "batch.sweep")
	if err != nil || !ok {
		t.Fatalf("TryLock: %v, %v", ok, err)
	}
	h.mustClean(t)
	if n := h.rows(t, job); n != 2 {
		t.Fatalf("a pass without the lock deleted rows: %d left, want 2", n)
	}
	unlock()
	h.clock.add(11 * time.Minute)
	h.mustClean(t)
	if n := h.rows(t, job); n != 0 {
		t.Fatalf("the pass after the lock was let go left %d rows", n)
	}
}

// Files the vendor no longer has (deleted at the vendor while the chunk still lists them) count as deleted: the
// vendor's 404s still empty the chunk's vendor_files, and the chunk keeps its state.
func TestCleanerClearsFilesAlreadyGone(t *testing.T) {
	h := newSweepServer(t)
	c := h.sentChunks(t, 31*time.Hour)[0]
	for _, f := range c.VendorFiles {
		req, err := http.NewRequest(http.MethodDelete, h.a.URL+"/v1/files/"+f, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+h.a.Key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("delete %s at the fake: %v, %v", f, resp, err)
		}
		_ = resp.Body.Close()
	}

	h.mustClean(t)
	if files := h.filesOf(t, c.ID); len(files) != 0 {
		t.Errorf("the chunk whose files are gone still lists %v", files)
	}
	if h.deletesOf(c.VendorFiles) != 2*len(c.VendorFiles) {
		t.Errorf("the sweep sent no delete for the files already gone")
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_chunks WHERE id = $1 AND state = 'abandoned'`, c.ID); n != 1 {
		t.Errorf("chunk %s moved from abandoned", c.ID)
	}
}

// A vendor that does not answer a delete holds a pass for at most the delete wait, and only once: its other chunks
// are skipped this pass and keep their files, the next vendor's chunk is still cleared, and Clean answers nil well
// inside its budget. One Warn line names the chunk, the vendor and the kind timeout.
func TestCleanerSkipsSlowVendor(t *testing.T) {
	const wait, budget = time.Second, 2500 * time.Millisecond // three waits do not fit the budget
	batch.SetSweepTimes(t, 10*time.Minute, budget, wait)
	h := newSweepServer(t)
	h.addVendor(t, "fake-c")
	cs := h.sentChunks(t, 34*time.Hour, 33*time.Hour, 32*time.Hour, 31*time.Hour)
	slow, other := cs[:3], cs[3]
	sqlExec(t, h.srv, `UPDATE batch_chunks SET vendor = 'fake-c' WHERE id = $1`, other.ID)
	gets := make([]int, len(slow))
	for i, c := range slow {
		h.a.Script(fakevendor.Reply{Path: "/v1/batches/" + c.VendorBatchID, Delay: 10 * time.Second})
		gets[i] = h.getsOf(c.VendorBatchID)
	}

	start := time.Now()
	h.mustClean(t)
	if took := time.Since(start); took >= budget {
		t.Errorf("the round took %v, the whole budget of %v", took, budget)
	}
	if files := h.filesOf(t, other.ID); len(files) != 0 {
		t.Errorf("the next vendor's chunk still lists %v", files)
	}
	for i, c := range slow {
		if files := h.filesOf(t, c.ID); !slices.Equal(files, c.VendorFiles) {
			t.Errorf("slow chunk %d lists %v, want %v", i, files, c.VendorFiles)
		}
	}
	for i, c := range slow[1:] {
		if n := h.getsOf(c.VendorBatchID); n != gets[i+1] {
			t.Errorf("the pass asked the slow vendor about chunk %d after it timed out", i+1)
		}
	}
	warns := h.logs.records(t, "batch: a vendor did not answer a batch file delete in time; retention skips its other chunks this pass")
	if len(warns) != 1 || warns[0]["chunk"] != slow[0].ID || warns[0]["vendor"] != "fake-a" ||
		warns[0]["kind"] != string(core.ErrTimeout) {
		t.Errorf("the Warn lines of the slow vendor: %v", warns)
	}
}

// A pass that runs out of its budget stops, fails nothing and logs one Warn line, and the next tick goes on at
// once instead of waiting the interval.
func TestCleanerGoesOnAfterBudget(t *testing.T) {
	batch.SetSweepTimes(t, 10*time.Minute, 500*time.Millisecond, time.Minute)
	const outOfBudget = "batch: a retention pass ran out of its budget; the next tick goes on"
	h := newSweepServer(t)
	c := h.sentChunks(t, 31*time.Hour)[0]
	h.a.Script(fakevendor.Reply{Path: "/v1/batches/" + c.VendorBatchID, Delay: 10 * time.Second})
	before := len(h.logs.records(t, outOfBudget))

	h.mustClean(t)
	if files := h.filesOf(t, c.ID); !slices.Equal(files, c.VendorFiles) {
		t.Errorf("the chunk lists %v after a pass out of budget, want %v", files, c.VendorFiles)
	}
	if n := len(h.logs.records(t, outOfBudget)) - before; n != 1 {
		t.Errorf("%d Warn lines for the pass out of budget, want 1", n)
	}

	// The clock does not move: the next round runs a pass at once and finishes it. That pass gets a minute: on a
	// busy machine its statements and its vendor delete can take more than the 500 ms the first pass ran out of.
	job := h.endedJob(t, h.clock.Now().AddDate(0, 0, -8), "a", "b")
	batch.SetSweepTimes(t, 10*time.Minute, time.Minute, time.Minute)
	h.mustClean(t)
	if n := h.rows(t, job); n != 0 {
		t.Errorf("the round after a pass out of budget left %d expired rows", n)
	}
	if files := h.filesOf(t, c.ID); len(files) != 0 {
		t.Errorf("the round after a pass out of budget left the chunk's files %v", files)
	}
}
