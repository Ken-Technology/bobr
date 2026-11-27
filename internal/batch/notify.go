// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The Announcer step: a job's end is sent to each channel the project setting batch.notify names, through
// Parts.Notifier. Each send is an event notified on the job. bobr never sends one again: the channels retry,
// and a send that failed, a channel the project does not have included, is kept with its error. The sends run
// beside the scheduler's round, never in it, so a slow channel holds no tick and lets no lease lapse; the
// batch's Drain waits for them at stop.

// notifyTimeout is the most one channel's send takes: the notifier's whole time, its own tries included.
// Package-level so tests can shorten it.
var notifyTimeout = core.NotifyTimeout

// eventWriteTimeout is the most the read of the ended job, and the write of one notified event, takes.
const eventWriteTimeout = 5 * time.Second

// eventNotified is the event of one send of a job's end.
const eventNotified = "notified"

// jobAnnouncer sends a job's end to each channel the project's batch.notify names.
type jobAnnouncer struct{}

func init() {
	registerStep(func(s *Steps, _ Deps) { s.Announcer = jobAnnouncer{} })
}

// Announce reads the ended job and its project's batch.notify in the round, then returns: the end of a job that
// completed, or was canceled after it started, is sent in a goroutine of the batch's sends (sendAll). It never
// fails the round: what goes wrong is a Warn line or an event's error.
func (jobAnnouncer) Announce(ctx context.Context, t *Tick, job *core.BatchJob) {
	// The job as stored, so its state, counts, cost and end time are final. Read with its own context, so a stop
	// that came after the job's end still writes the notified events, each send failing at once.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventWriteTimeout)
	fresh, err := t.store().GetBatchJob(rctx, job.Project, job.ID)
	cancel()
	if err != nil {
		t.log().Warn("batch: an ended job could not be read; its end is not announced", "job", job.ID, "err", err)
		return
	}
	if (fresh.State != core.JobCompleted && fresh.State != core.JobCanceled) || fresh.StartedAt == nil {
		return // not ended, or a draft cancelled before its start
	}
	snap, err := t.registry().Snapshot(fresh.Project)
	if err != nil {
		t.log().Warn("batch: the project's settings could not be read; the job's end is not announced", "job", fresh.ID, "err", err)
		return
	}
	if snap.Settings.Batch == nil || len(snap.Settings.Batch.Notify) == 0 {
		return
	}
	channels := snap.Settings.Batch.Notify
	notifier := t.Parts.Notifier
	if notifier == nil {
		t.log().Warn("batch: the server has no notifier; the job's end is not announced", "job", fresh.ID)
		return
	}
	n := jobNotification(fresh, t.Now)
	tk, timeout := *t, notifyTimeout // the goroutine's own, as the round goes on
	t.Env.sends.Go(func() {
		defer func() {
			if recover() != nil { // the stack names the bug; the panic value is never logged
				tk.log().Warn("batch: a job's announce panicked", "job", fresh.ID, "stack", string(debug.Stack()))
			}
		}()
		sendAll(ctx, &tk, fresh, channels, notifier, n, timeout)
	})
}

// sendAll sends n to every channel at once, each under its own timeout, then writes one notified event per
// channel in the order the setting lists them. A send ends when ctx does, as at stop; its event is still written.
func sendAll(ctx context.Context, t *Tick, fresh *core.BatchJob, channels []string, notifier core.Notifier, n core.Notification, timeout time.Duration) {
	errs := make([]error, len(channels))
	var wg sync.WaitGroup
	for i, channel := range channels {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if recover() != nil { // a channel's panic is its send's error, never the process's end
					errs[i] = errors.New("the channel's send panicked")
					// The stack names the bug; the panic value is never logged, as it might hold the job's data.
					t.log().Warn("batch: a channel's send panicked", "job", fresh.ID, "channel", channel, "stack", string(debug.Stack()))
				}
			}()
			sctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			errs[i] = notifier.Notify(sctx, fresh.Project, channel, n)
		}()
	}
	wg.Wait()

	for i, channel := range channels {
		detail := map[string]string{"channel": channel}
		if errs[i] != nil {
			detail["error"] = sendError(errs[i])
		}
		raw, _ := json.Marshal(detail) // a map of strings always encodes
		// Its own context, so a send the stop cut off still gets its event.
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventWriteTimeout)
		err := t.store().AddBatchEvent(ectx, core.BatchEvent{JobID: fresh.ID, At: t.Now, Kind: eventNotified, Detail: raw, Node: t.Node})
		cancel()
		if err != nil {
			t.log().Warn("batch: a notified event was not written", "job", fresh.ID, "channel", channel, "err", err)
		}
	}
}

// jobNotification is the notification of an ended job: its numbers and the job as JSON, never row text.
func jobNotification(job *core.BatchJob, now time.Time) core.Notification {
	canceled := job.State == core.JobCanceled
	verb, severity := "completed", "info"
	if canceled {
		verb = "canceled"
		if job.Counts.Failed > 0 {
			severity = "warning"
		}
	}
	c := job.Counts
	text := fmt.Sprintf("Operation %s: %d succeeded, %d failed, %d canceled of %d rows. Cost %.6f USD.",
		job.Operation, c.Succeeded, c.Failed, c.Canceled, c.Total, job.CostUSD)
	if canceled && job.CancelReason != "" {
		text += " Canceled: " + job.CancelReason + "."
	}
	at := now
	if job.EndedAt != nil {
		at = *job.EndedAt
	}
	data, _ := json.Marshal(job) // a BatchJob always encodes
	return core.Notification{Kind: "batch", Title: "Batch job " + job.ID + " " + verb, Text: text,
		Severity: severity, At: at, Link: "#/batch/" + job.ID, Data: data}
}

// sendError is a send's error as its event keeps it: valid UTF-8 with no NUL byte, which Postgres refuses in
// jsonb, cut to 500 characters.
func sendError(err error) string {
	s := strings.ReplaceAll(strings.ToValidUTF8(err.Error(), "�"), "\x00", "")
	return cut(s, maxMessage)
}

// sends counts the goroutines Announce started that have not returned, for the batch's Drain.
type sends struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n falls to 0
}

// Go runs fn in a goroutine Wait counts.
func (s *sends) Go(fn func()) {
	s.mu.Lock()
	if s.n == 0 {
		s.idle = make(chan struct{})
	}
	s.n++
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.n--
			if s.n == 0 {
				close(s.idle)
			}
			s.mu.Unlock()
		}()
		fn()
	}()
}

// Wait returns when every goroutine Go started has returned, or ctx ended.
func (s *sends) Wait(ctx context.Context) {
	s.mu.Lock()
	n, idle := s.n, s.idle
	s.mu.Unlock()
	if n == 0 {
		return
	}
	select {
	case <-idle:
	case <-ctx.Done():
	}
}
