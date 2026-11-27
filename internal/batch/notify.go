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
// and a send that failed, a channel the project does not have included, is kept with its error.

// notifyTimeout is the most one channel's send takes; package-level so tests can shorten it.
var notifyTimeout = 10 * time.Second

// eventWriteTimeout is the most the read of the ended job, and the write of one notified event, takes.
const eventWriteTimeout = 5 * time.Second

// eventNotified is the event of one send of a job's end.
const eventNotified = "notified"

// jobAnnouncer sends a job's end to each channel the project's batch.notify names.
type jobAnnouncer struct{}

func init() {
	registerStep(func(s *Steps, _ Deps) { s.Announcer = jobAnnouncer{} })
}

// Announce sends the end of a job that completed, or was canceled after it started, to every channel of
// batch.notify at once, each under its own notifyTimeout, then writes one notified event per channel in the
// order the setting lists them. It never fails the round: what goes wrong is a Warn line or an event's error.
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
			sctx, cancel := context.WithTimeout(ctx, notifyTimeout)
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
