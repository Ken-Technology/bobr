// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// annNotifier records each send and answers the error set for its channel. A channel in block waits until its
// context ends and answers the context's error.
//
// With together above 0, a send to a channel in block first waits, at most annTogetherWait and whatever its context
// says, until that many sends have come, and records in annSend.together whether they did. Sends that run at the same
// time all come at once, however slow the machine; sends made one after another never do, since the first one waits
// for the rest.
type annNotifier struct {
	mu       sync.Mutex
	sends    []annSend
	errs     map[string]error
	block    map[string]bool
	together int
	all      chan struct{} // closed when the together-th send comes
}

// annTogetherWait is the most a blocked send waits for annNotifier.together sends: far more than goroutines that
// start at once take on a loaded machine, so only sends made one after another miss it.
const annTogetherWait = 10 * time.Second

// annSend is one send annNotifier got.
type annSend struct {
	project, channel string
	n                core.Notification
	left             time.Duration // the time its context had left when it came; 0 with no deadline
	together         bool          // annNotifier.together sends came while this blocked one waited
}

// String is the send in one line, its data as text.
func (s annSend) String() string {
	n := s.n
	return fmt.Sprintf("%s/%s: kind %s, severity %s, at %s, title %q, text %q, link %q, data %s",
		s.project, s.channel, n.Kind, n.Severity, n.At.Format(time.RFC3339Nano), n.Title, n.Text, n.Link, n.Data)
}

func (r *annNotifier) Notify(ctx context.Context, project, channel string, n core.Notification) error {
	var left time.Duration
	if dl, ok := ctx.Deadline(); ok {
		left = time.Until(dl)
	}
	r.mu.Lock()
	i := len(r.sends)
	r.sends = append(r.sends, annSend{project: project, channel: channel, n: n, left: left})
	err, block := r.errs[channel], r.block[channel]
	if r.together > 0 && r.all == nil {
		r.all = make(chan struct{})
	}
	if r.together > 0 && len(r.sends) == r.together {
		close(r.all)
	}
	all := r.all
	r.mu.Unlock()
	if block {
		if all != nil {
			select {
			case <-all:
				r.mu.Lock()
				r.sends[i].together = true
				r.mu.Unlock()
			case <-time.After(annTogetherWait):
			}
		}
		<-ctx.Done()
		return ctx.Err()
	}
	return err
}

func (r *annNotifier) sent() []annSend {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.sends)
}

// annSpec is a job of operation support.summarize, which annSetup adds to the slice.
const annSpec = `{"operation":"support.summarize"}`

// annSched is a sched with operation support.summarize, n as the server's notifier when it is set, and the
// project's batch.notify set to channels (no batch settings when there are none).
func annSched(t *testing.T, n core.Notifier, channels ...string) *sched {
	t.Helper()
	var tweaks []func(*api.Parts)
	if n != nil {
		tweaks = append(tweaks, func(p *api.Parts) { p.Notifier = n })
	}
	h := newSched(t, `{}`, tweaks...)
	annSetup(t, h.srv, channels)
	return h
}

// annVendorSched is annSched with the server's own notifier, whose vendor batches go through the openai batch
// adapter to fake-a, the fake vendor, in place of memAdapter.
func annVendorSched(t *testing.T, channels ...string) *sched {
	t.Helper()
	h := &sched{mem: &memAdapter{}, clock: &shiftClock{}}
	h.startServer(t, `{}`)
	annSetup(t, h.srv, channels)
	return h
}

// annSetup adds operation support.summarize and sets batch.notify to channels, when there are any.
func annSetup(t *testing.T, srv *servertest.Server, channels []string) {
	t.Helper()
	srv.MustCLI(t, "op", "add", "support.summarize", "--group", "support", "--model", "small-1", "--max-tokens", "512")
	if len(channels) > 0 {
		annNotify(t, srv, channels...)
	}
}

// annNotify sets the project's batch.notify.
func annNotify(t *testing.T, srv *servertest.Server, channels ...string) {
	t.Helper()
	list, err := json.Marshal(channels)
	if err != nil {
		t.Fatal(err)
	}
	srv.MustCLI(t, "set", "settings", "--patch", `{"batch":{"notify":`+string(list)+`}}`, "--reason", "r")
}

// annRows are n chat rows, r0 to r<n-1>.
func annRows(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("r%d", i)
	}
	return chatRows(ids...)
}

// annRun runs rounds, each followed by the batch's Drain and the clock moved past the next poll after it, until
// the job is in state; at most 10.
func (h *sched) annRun(t *testing.T, jobID string, state core.BatchJobState) *core.BatchJob {
	t.Helper()
	for range 10 {
		h.round(t)
		h.annDrain(t)
		if j := h.getJob(t, jobID); j.State == state {
			return j
		}
		h.clock.add(31 * time.Second)
	}
	t.Fatalf("job %s never reached %s: %+v", jobID, state, h.getJob(t, jobID))
	return nil
}

// annDrain runs the batch's Drain, as a stop does once the last round returned: the job-end sends run beside the
// round, so their events are written only once it returns.
func (h *sched) annDrain(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h.job.Drain(ctx)
	if ctx.Err() != nil {
		t.Fatal("Drain did not return in 10 seconds")
	}
}

// annCancel asks for the job's cancel with reason through the API.
func annCancel(t *testing.T, h *sched, jobID, reason string) core.BatchJob {
	t.Helper()
	s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+jobID+"/cancel", `{"reason":`+strconv.Quote(reason)+`}`)
	return jobOf(t, s, b, http.StatusOK)
}

// annCanceled starts a job of 100 rows, which go to one vendor batch, cancels it with reason test, and runs rounds
// until it is canceled. The cancelled vendor batch answers every row canceled.
func annCanceled(t *testing.T, h *sched) *core.BatchJob {
	t.Helper()
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 100}})
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 100}}}
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := make([]core.BatchResult, len(b.Items))
		for i, it := range b.Items {
			out[i] = core.BatchResult{CustomID: it.CustomID, Status: "canceled"}
		}
		return out, nil
	})
	job := h.start(t, annSpec, annRows(100)...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning || c.Rows != 100 {
		t.Fatalf("chunk %+v", c)
	}
	annCancel(t, h, job.ID, "test")
	return h.annRun(t, job.ID, core.JobCanceled)
}

// annEvents are the details of the job's notified events, in order.
func annEvents(t *testing.T, h *sched, jobID string) []map[string]string {
	t.Helper()
	var out []map[string]string
	for _, e := range h.events(t, jobID) {
		if e.Kind != "notified" {
			continue
		}
		var d map[string]string
		if err := json.Unmarshal(e.Detail, &d); err != nil {
			t.Fatalf("notified detail %s: %v", e.Detail, err)
		}
		for k := range d {
			if k != "channel" && k != "error" {
				t.Errorf("notified detail %s has key %s", e.Detail, k)
			}
		}
		out = append(out, d)
	}
	return out
}

// A job that completed with 98 rows succeeded and 2 failed is sent to both channels batch.notify names, each
// send an event notified in the order the setting lists them.
func TestAnnounceCompletedJob(t *testing.T) {
	rec := &annNotifier{}
	h := annSched(t, rec, "ops", "team")
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := memAnswers(b)
		for i := range 2 {
			out[i] = core.BatchResult{CustomID: b.Items[i].CustomID, Status: "errored", Err: &core.VendorError{Kind: core.ErrBadRequest, Message: "bad row"}}
		}
		return out, nil
	})
	job := h.start(t, annSpec, annRows(100)...)
	j := h.annRun(t, job.ID, core.JobCompleted)
	if c := j.Counts; c.Total != 100 || c.Succeeded != 98 || c.Failed != 2 || j.EndedAt == nil || j.CostUSD <= 0 {
		t.Fatalf("job %+v", j)
	}
	sends := rec.sent()
	if len(sends) != 2 {
		t.Fatalf("%d sends, want 2", len(sends))
	}
	text := fmt.Sprintf("Operation support.summarize: 98 succeeded, 2 failed, 0 canceled of 100 rows. Cost %.6f USD.", j.CostUSD)
	var channels []string
	for _, s := range sends {
		channels = append(channels, s.channel)
		n := s.n
		if s.project != "demo" || n.Kind != "batch" || n.Title != "Batch job "+job.ID+" completed" || n.Severity != "info" ||
			!n.At.Equal(*j.EndedAt) || n.Link != "#/batch/"+job.ID || n.Text != text {
			t.Errorf("send %v", s)
		}
		var data core.BatchJob
		if err := json.Unmarshal(n.Data, &data); err != nil || data.ID != job.ID || data.State != core.JobCompleted {
			t.Errorf("data %s: %v", n.Data, err)
		}
	}
	slices.Sort(channels)
	if !slices.Equal(channels, []string{"ops", "team"}) {
		t.Fatalf("sent to %v", channels)
	}
	ev := annEvents(t, h, job.ID)
	if len(ev) != 2 || ev[0]["channel"] != "ops" || ev[1]["channel"] != "team" {
		t.Fatalf("notified events %v", ev)
	}
	for _, d := range ev {
		if _, ok := d["error"]; ok {
			t.Errorf("notified event %v has an error", d)
		}
	}
}

// A canceled job with failed rows is a warning, its text with the cancel reason. Vendor batches take 3 rows, one
// at a time: the first ends with its 3 rows errored, the job is cancelled while the second runs, and the other 97
// rows end canceled.
func TestAnnounceCanceledWithFailedRows(t *testing.T) {
	rec := &annNotifier{}
	h := annSched(t, rec, "ops")
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"max_active":1,"max_rows":3}}`, "--reason", "r")
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := make([]core.BatchResult, len(b.Items))
		for i, it := range b.Items {
			out[i] = core.BatchResult{CustomID: it.CustomID, Status: "canceled"}
			if b.Items[0].CustomID == "r0-1" { // the first vendor batch: rows 0 to 2
				out[i] = core.BatchResult{CustomID: it.CustomID, Status: "errored", Err: &core.VendorError{Kind: core.ErrBadRequest, Message: "bad row"}}
			}
		}
		return out, nil
	})
	job := h.start(t, annSpec, annRows(100)...)
	h.round(t) // the first vendor batch is sent
	h.clock.add(31 * time.Second)
	h.round(t) // it ends at its first status read, and the second is sent
	if j := h.getJob(t, job.ID); j.Counts.Failed != 3 || j.State != core.JobRunning {
		t.Fatalf("job before the cancel %+v", j)
	}
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 3}})
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 3}}}
	annCancel(t, h, job.ID, "test")
	j := h.annRun(t, job.ID, core.JobCanceled)
	if c := j.Counts; c.Total != 100 || c.Failed != 3 || c.Canceled != 97 || j.CancelReason != "test" {
		t.Fatalf("job %+v", j)
	}
	if len(h.mem.submitted()) != 2 {
		t.Fatalf("%d vendor batches, want 2", len(h.mem.submitted()))
	}
	sends := rec.sent()
	if len(sends) != 1 {
		t.Fatalf("%d sends, want 1", len(sends))
	}
	n := sends[0].n
	text := fmt.Sprintf("Operation support.summarize: 0 succeeded, 3 failed, 97 canceled of 100 rows. Cost %.6f USD. Canceled: test.", j.CostUSD)
	if n.Severity != "warning" || n.Title != "Batch job "+j.ID+" canceled" || n.Text != text || !strings.HasSuffix(n.Text, " Canceled: test.") ||
		!n.At.Equal(*j.EndedAt) {
		t.Fatalf("send %v", sends[0])
	}
	var data core.BatchJob
	if err := json.Unmarshal(n.Data, &data); err != nil || data.State != core.JobCanceled || data.CancelReason != "test" {
		t.Fatalf("data %s: %v", n.Data, err)
	}
}

// A canceled job with no failed rows is info.
func TestAnnounceCanceledWithoutFailures(t *testing.T) {
	rec := &annNotifier{}
	h := annSched(t, rec, "ops")
	j := annCanceled(t, h)
	if c := j.Counts; c.Failed != 0 || c.Canceled != 100 {
		t.Fatalf("job %+v", j)
	}
	sends := rec.sent()
	if len(sends) != 1 {
		t.Fatalf("%d sends, want 1", len(sends))
	}
	n := sends[0].n
	if n.Severity != "info" || n.Title != "Batch job "+j.ID+" canceled" ||
		n.Text != "Operation support.summarize: 0 succeeded, 0 failed, 100 canceled of 100 rows. Cost 0.000000 USD. Canceled: test." {
		t.Fatalf("send %v", sends[0])
	}
}

// With the foundation's notifier every channel is missing: the send's error is kept on its event.
func TestAnnounceKeepsNotFoundError(t *testing.T) {
	h := annSched(t, simple.Notifier{}, "ops")
	job := h.start(t, annSpec, annRows(2)...)
	h.annRun(t, job.ID, core.JobCompleted)
	ev := annEvents(t, h, job.ID)
	if len(ev) != 1 || ev[0]["channel"] != "ops" || ev[0]["error"] != "channel ops does not exist: this server has no notification channels" {
		t.Fatalf("notified events %v", ev)
	}
}

// A project with no batch settings, or with an empty batch.notify, sends nothing and writes no event.
func TestAnnounceNothingWithoutSettings(t *testing.T) {
	rec := &annNotifier{}
	h := annSched(t, rec)
	first := h.start(t, annSpec, annRows(2)...)
	h.annRun(t, first.ID, core.JobCompleted)
	// results_days keeps the batch settings set, with an empty list.
	h.srv.MustCLI(t, "set", "settings", "--patch", `{"batch":{"notify":[],"results_days":7}}`, "--reason", "r")
	second := h.start(t, annSpec, annRows(2)...)
	h.annRun(t, second.ID, core.JobCompleted)
	if sends := rec.sent(); len(sends) != 0 {
		t.Fatalf("sends %v", sends)
	}
	for _, id := range []string{first.ID, second.ID} {
		if ev := annEvents(t, h, id); len(ev) != 0 {
			t.Fatalf("notified events of %s: %v", id, ev)
		}
	}
}

// A draft cancelled before its start has no start time: nothing is sent. Nor is a job that has not ended.
func TestAnnounceNothingForDraft(t *testing.T) {
	rec := &annNotifier{}
	h := annSched(t, rec, "ops")
	draft := create(t, h.srv, "", createBody(annSpec, annRows(2)...))
	canceled := annCancel(t, h, draft.ID, "test")
	if canceled.State != core.JobCanceled || canceled.StartedAt != nil {
		t.Fatalf("job %+v", canceled)
	}
	batch.Announce(context.Background(), h.srv.Parts.Batch, &canceled)
	running := h.start(t, annSpec, annRows(2)...)
	batch.Announce(context.Background(), h.srv.Parts.Batch, &running)
	if sends := rec.sent(); len(sends) != 0 {
		t.Fatalf("sends %v", sends)
	}
	for _, id := range []string{draft.ID, running.ID} {
		if ev := annEvents(t, h, id); len(ev) != 0 {
			t.Fatalf("notified events of %s: %v", id, ev)
		}
	}
}

// Rows whose text holds a marker, one failed with a vendor message that quotes it: no field of the notification
// and no notified event holds the marker. A security rule.
func TestAnnounceDataHoldsNoRowText(t *testing.T) {
	const marker = "MARKER-ROW-TEXT"
	rec := &annNotifier{}
	h := annSched(t, rec, "ops")
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := memAnswers(b)
		out[0] = core.BatchResult{CustomID: b.Items[0].CustomID, Status: "errored", Err: &core.VendorError{Kind: core.ErrBadRequest,
			HTTPStatus: 400, Message: "invalid content: " + textOf(b.Items[0].Request)}}
		return out, nil
	})
	job := h.start(t, annSpec, rowText("a", "", "", marker+" one"), rowText("b", "", "", marker+" two"))
	h.annRun(t, job.ID, core.JobCompleted)
	sends := rec.sent()
	if len(sends) != 1 {
		t.Fatalf("%d sends, want 1", len(sends))
	}
	all, err := json.Marshal(sends[0].n)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(all), marker) {
		t.Fatalf("the notification holds the row text: %s", all)
	}
	for _, e := range h.events(t, job.ID) {
		if strings.Contains(string(e.Detail), marker) {
			t.Errorf("event %s holds the row text", e.Kind)
		}
	}
}

// Four channels that block are each cut off by notifyTimeout while a fifth answers at once. The sends run at the
// same time, so one slow channel never holds up the others: every blocked send sees all five sends come before its
// own deadline ends it, which sends made one after another never would. Each send's deadline is notifyTimeout at
// most, and every send has an event, each slow one's error naming the deadline. Nothing here reads the wall clock:
// on a loaded machine the job's read and the five event writes, which notifyTimeout does not bound, can take
// seconds.
func TestAnnounceSlowChannelIsBounded(t *testing.T) {
	const timeout = 300 * time.Millisecond
	batch.SetNotifyTimeout(t, timeout)
	slow := []string{"slow1", "slow2", "slow3", "slow4"}
	rec := &annNotifier{block: map[string]bool{}, together: 5}
	for _, c := range slow {
		rec.block[c] = true
	}
	h := annSched(t, rec) // no batch.notify yet: the job ends unannounced
	job := h.start(t, annSpec, annRows(2)...)
	j := h.annRun(t, job.ID, core.JobCompleted)
	annNotify(t, h.srv, append(slices.Clone(slow), "ops")...)
	batch.Announce(context.Background(), h.srv.Parts.Batch, j)
	sends := rec.sent()
	if len(sends) != 5 {
		t.Fatalf("%d sends, want 5", len(sends))
	}
	for _, s := range sends {
		if rec.block[s.channel] && (!s.together || s.left > timeout) {
			t.Errorf("the send to %s: saw all five sends at once %v, its context had %s left; want true, at most %s",
				s.channel, s.together, s.left, timeout)
		}
	}
	ev := annEvents(t, h, job.ID)
	if len(ev) != 5 || ev[4]["channel"] != "ops" {
		t.Fatalf("notified events %v", ev)
	}
	for i, c := range slow {
		if ev[i]["channel"] != c || !strings.Contains(ev[i]["error"], "deadline") {
			t.Errorf("notified event %d %v", i, ev[i])
		}
	}
	if _, ok := ev[4]["error"]; ok {
		t.Fatalf("the fast channel's event has an error: %v", ev[4])
	}
}

// A channel's error of 2,000 characters is kept cut to 500, and one with a NUL byte and a byte that is not UTF-8
// is kept cleaned: Postgres refuses a NUL in jsonb, so the event would not be written.
func TestAnnounceErrorIsCut(t *testing.T) {
	rec := &annNotifier{errs: map[string]error{"ops": errors.New(strings.Repeat("é", 2000)), "team": errors.New("bad\x00byte\xff")}}
	h := annSched(t, rec, "ops", "team")
	job := h.start(t, annSpec, annRows(2)...)
	h.annRun(t, job.ID, core.JobCompleted)
	ev := annEvents(t, h, job.ID)
	if len(ev) != 2 || ev[0]["error"] != strings.Repeat("é", 500) || ev[1]["channel"] != "team" || ev[1]["error"] != "badbyte\uFFFD" {
		t.Fatalf("notified events %q", ev)
	}
}

// A stop that comes between the job's end and its announce still leaves the channel's event: the job is read
// with its own context, and the send, cut off at once, keeps the context's error.
func TestAnnounceAfterStopKeepsEvent(t *testing.T) {
	rec := &annNotifier{block: map[string]bool{"ops": true}}
	h := annSched(t, rec) // no batch.notify yet: the job ends unannounced
	job := h.start(t, annSpec, annRows(2)...)
	j := h.annRun(t, job.ID, core.JobCompleted)
	annNotify(t, h.srv, "ops")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	batch.Announce(ctx, h.srv.Parts.Batch, j)
	ev := annEvents(t, h, job.ID)
	if len(ev) != 1 || ev[0]["channel"] != "ops" || ev[0]["error"] != context.Canceled.Error() {
		t.Fatalf("notified events %v", ev)
	}
}

// annPanics is a notifier whose every send panics with marker.
type annPanics struct{ marker string }

func (p annPanics) Notify(context.Context, string, string, core.Notification) error { panic(p.marker) }

// annLog is a log's text, safe for the server's goroutines to write at once.
type annLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *annLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *annLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// A channel whose send panics: its event keeps the error, and one Warn line names the job, the channel and the
// stack for whoever finds the bug, never the panic's value.
func TestAnnounceChannelPanicIsLogged(t *testing.T) {
	const marker = "MARKER-PANIC-VALUE"
	logs := &annLog{}
	h := newSched(t, `{}`, func(p *api.Parts) {
		p.Notifier = annPanics{marker: marker}
		p.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	})
	annSetup(t, h.srv, []string{"ops"})
	job := h.start(t, annSpec, annRows(2)...)
	h.annRun(t, job.ID, core.JobCompleted)
	ev := annEvents(t, h, job.ID)
	if len(ev) != 1 || ev[0]["channel"] != "ops" || ev[0]["error"] != "the channel's send panicked" {
		t.Fatalf("notified events %v", ev)
	}
	var lines []string
	for line := range strings.Lines(logs.String()) {
		if strings.Contains(line, "a channel's send panicked") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "level=WARN") || !strings.Contains(lines[0], "job="+job.ID) ||
		!strings.Contains(lines[0], "channel=ops") || !strings.Contains(lines[0], "stack=") {
		t.Fatalf("Warn lines %q", lines)
	}
	if strings.Contains(logs.String(), marker) {
		t.Fatal("the log holds the panic's value")
	}
}

// Acceptance step 13: a running job of 100 rows whose vendor batch would run a minute is cancelled with reason
// test; once it is canceled, it has one notified event for channel ops, with the server's notifier's error for
// a channel the project does not have.
func TestCancelSendsNotifiedEvent(t *testing.T) {
	h := annVendorSched(t, "ops")
	h.a.ScriptBatch(fakevendor.BatchScript{DelayS: 60})
	job := h.start(t, annSpec, annRows(100)...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning || c.Lane != core.LaneBatch || c.Rows != 100 {
		t.Fatalf("chunk %+v", c)
	}
	if j := annCancel(t, h, job.ID, "test"); j.State != core.JobCanceling {
		t.Fatalf("cancel: %+v", j)
	}
	j := h.annRun(t, job.ID, core.JobCanceled)
	if j.Counts.Canceled != 100 || j.CancelReason != "test" {
		t.Fatalf("job %+v", j)
	}
	ev := annEvents(t, h, job.ID)
	if len(ev) != 1 || ev[0]["channel"] != "ops" || !strings.HasPrefix(ev[0]["error"], "channel ops does not exist") {
		t.Fatalf("notified events %v", ev)
	}
}

// A job run to completed through rounds, then two more rounds: one send per channel.
func TestCompletedJobSendsOnce(t *testing.T) {
	rec := &annNotifier{}
	h := annSched(t, rec, "ops", "team")
	job := h.start(t, annSpec, annRows(3)...)
	h.annRun(t, job.ID, core.JobCompleted)
	for range 2 {
		h.nextTick()
		h.round(t)
		h.annDrain(t)
	}
	per := map[string]int{}
	for _, s := range rec.sent() {
		per[s.channel]++
	}
	if len(per) != 2 || per["ops"] != 1 || per["team"] != 1 {
		t.Fatalf("sends per channel %v", per)
	}
	if ev := annEvents(t, h, job.ID); len(ev) != 2 {
		t.Fatalf("notified events %v", ev)
	}
}

// Twenty jobs end in one round against channels that block until their send's context ends. The sends run beside
// the round: it returns while they still block, with every job's lease renewed, and each send is allowed the
// notifier's whole time, core.NotifyTimeout. At stop the sends' context ends, and after Drain each job has one
// notified event per channel, with the context's error.
func TestAnnounceRunsBesideRound(t *testing.T) {
	rec := &annNotifier{block: map[string]bool{"ops": true, "team": true}}
	h := annSched(t, rec, "ops", "team")
	ids := make([]string, 20)
	for i := range ids {
		ids[i] = h.start(t, annSpec, annRows(2)...).ID
	}
	h.round(t) // every job's vendor batch is sent
	h.annDrain(t)
	h.clock.add(31 * time.Second) // past each vendor batch's first status read, which ends it
	before := h.clock.Now()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- h.job.Run(ctx, h.api) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("round: %v", err)
		}
	case <-time.After(10 * time.Second): // a round that waits for the sends takes a send's whole time per job
		stop()
		<-done
		t.Fatal("the round waited for the job-end sends")
	}
	t.Logf("the round took %s", time.Since(start))
	for _, id := range ids {
		if j := h.getJob(t, id); j.State != core.JobCompleted {
			t.Fatalf("job %s is %s after the round", id, j.State)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_jobs WHERE next_tick_at > $1`, before); n != len(ids) {
		t.Fatalf("%d of %d jobs had their lease renewed", n, len(ids))
	}

	stop() // the server stops: every send's context ends
	h.annDrain(t)
	sends := rec.sent()
	if len(sends) != 2*len(ids) {
		t.Fatalf("%d sends, want %d", len(sends), 2*len(ids))
	}
	for _, s := range sends {
		if s.left < core.NotifyTimeout-5*time.Second || s.left > core.NotifyTimeout {
			t.Errorf("a send to %s was allowed %s, want core.NotifyTimeout, %s", s.channel, s.left, core.NotifyTimeout)
		}
	}
	for _, id := range ids {
		ev := annEvents(t, h, id)
		if len(ev) != 2 || ev[0]["channel"] != "ops" || ev[1]["channel"] != "team" ||
			ev[0]["error"] != context.Canceled.Error() || ev[1]["error"] != context.Canceled.Error() {
			t.Fatalf("notified events of %s: %v", id, ev)
		}
	}
}
