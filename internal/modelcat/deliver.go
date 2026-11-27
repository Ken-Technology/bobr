// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Notice delivery: the job catalog.notices sends each notice to the channels the project's catalog.notify named
// when the notice was made, through the server's notifier, and keeps each channel's result on the notice.

const (
	noticeBatch     = 20               // notices taken at a time
	noticeBatches   = 5                // at most this many batches a round
	noticeSendLimit = 30 * time.Second // one Notify call
	noticeFirstWait = time.Minute
	noticeMaxWait   = time.Hour
	noticeRetryFor  = 24 * time.Hour
	noticeErrorMax  = 500 // bytes of last_error kept
	noticeTitleMax  = 200 // bytes of a notification's title
	noticeMarkLimit = 5 * time.Second
)

// noticeWarnings are the notice types whose notification is a warning; every other type is info.
var noticeWarnings = map[string]bool{
	"family.held": true, "price.drift": true, "model.retiring": true, "model.gone": true,
	"catalog.guarded": true, "catalog.stale": true,
}

// Deliver sends every due notice to each of its pending channels and records the results.
//
// A round takes at most noticeBatches batches of noticeBatch notices. A channel that does not exist (an error
// wrapping core.ErrNotFound) is failed and never retried. Any other error is retried after noticeFirstWait, then at
// doubling waits up to noticeMaxWait, until noticeRetryFor after the notice was made. When ctx ends, the channel
// being sent and the notice's other pending channels stay as they were, what the round did is recorded, and the
// round ends. A store whose notices are not built yet is not an error.
func (s *Service) Deliver(ctx context.Context, notifier core.Notifier) error {
	for range noticeBatches {
		now := s.clock.Now() // read for each batch: a batch's lease starts when it is taken
		notices, err := s.store.NextNotices(ctx, now, noticeBatch)
		if errors.Is(err, store.ErrNotBuilt) {
			s.log.Debug("catalog notices not delivered: not built yet", "err", err)
			return nil
		}
		if err != nil {
			return err
		}
		for _, n := range notices {
			if ctx.Err() != nil || !s.deliverNotice(ctx, notifier, n, now) {
				return nil // stopping; a notice taken and not sent comes back when its lease ends
			}
		}
		if len(notices) < noticeBatch {
			return nil
		}
	}
	return nil
}

// deliverNotice sends n to each of its pending channels, in name order, and records the result with MarkNotice. It
// answers false when ctx ended during a send, so the round ends.
func (s *Service) deliverNotice(ctx context.Context, notifier core.Notifier, n core.Notice, now time.Time) bool {
	msg := noticeNotification(n, s.cfg.PublicURL)
	retries := map[string]time.Time{} // the next try of each channel sent this round that stays pending
	stopped := false
	for _, ch := range slices.Sorted(maps.Keys(n.Deliveries)) {
		d := n.Deliveries[ch]
		if d.State != "pending" {
			continue
		}
		sendCtx, cancel := context.WithTimeout(ctx, noticeSendLimit)
		err := notifier.Notify(sendCtx, n.Project, ch, msg)
		cancel()
		switch {
		case err == nil:
			d = core.NoticeDelivery{State: "sent", Attempts: d.Attempts + 1, SentAt: now}
		case ctx.Err() != nil:
			stopped = true
		case errors.Is(err, core.ErrNotFound):
			d.State, d.Attempts, d.LastError = "failed", d.Attempts+1, noticeError(err)
		default:
			d.Attempts, d.LastError = d.Attempts+1, noticeError(err)
			next := now.Add(noticeWait(d.Attempts))
			if next.After(n.CreatedAt.Add(noticeRetryFor)) {
				d.State = "failed"
			} else {
				retries[ch] = next
			}
		}
		if stopped {
			break
		}
		n.Deliveries[ch] = d
	}

	pending, failed := false, false
	var next time.Time
	for ch, d := range n.Deliveries {
		switch d.State {
		case "pending":
			at, ok := retries[ch]
			if !ok {
				at = now // not tried this round, because of a stop: due now
			}
			if !pending || at.Before(next) {
				next = at
			}
			pending = true
		case "failed":
			failed = true
		}
	}
	switch {
	case len(n.Deliveries) == 0:
		n.Delivery, n.NextAttemptAt = "off", time.Time{}
	case pending:
		n.Delivery, n.NextAttemptAt = "pending", next
	case failed:
		n.Delivery, n.NextAttemptAt = "failed", time.Time{}
	default:
		n.Delivery, n.NextAttemptAt = "sent", time.Time{}
	}

	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), noticeMarkLimit)
	defer cancel()
	if err := s.store.MarkNotice(markCtx, n); err != nil {
		s.log.Warn("catalog notice delivery not recorded; the notice comes back when its lease ends",
			"notice", n.ID, "project", n.Project, "err", err)
	}
	return !stopped
}

// noticeWait is the wait after a channel's attempts-th failed attempt: noticeFirstWait after the first, doubling
// after each next one, never above noticeMaxWait.
func noticeWait(attempts int) time.Duration {
	wait := noticeFirstWait
	for i := 1; i < attempts && wait < noticeMaxWait; i++ {
		wait *= 2
	}
	return min(wait, noticeMaxWait)
}

// noticeNotification is the notification of a notice. It carries only the notice: its text, type, subject and data.
func noticeNotification(n core.Notice, publicURL string) core.Notification {
	title, _, _ := strings.Cut(n.Text, "\n")
	severity := "info"
	if noticeWarnings[n.Type] {
		severity = "warning"
	}
	data := n.Data
	if !json.Valid(data) {
		data = json.RawMessage("null")
	}
	raw, _ := json.Marshal(struct {
		ID      int64           `json:"id"`
		Type    string          `json:"type"`
		Subject string          `json:"subject"`
		Data    json.RawMessage `json:"data"`
	}{n.ID, n.Type, n.Subject, data}) // it cannot fail: data is valid JSON
	return core.Notification{
		Kind:     "catalog",
		Title:    noticeCut(strings.TrimSpace(title), noticeTitleMax),
		Text:     n.Text,
		Severity: severity,
		At:       n.CreatedAt,
		Link:     noticeLink(n.Type, n.Subject, publicURL),
		Data:     raw,
	}
}

// noticeLink is the app page of a notice's subject under publicURL: the family for a family.* notice, the review
// list for review.opened and catalog.guarded, and the catalog for the rest. Empty when publicURL is.
func noticeLink(typ, subject, publicURL string) string {
	if publicURL == "" {
		return ""
	}
	base := strings.TrimRight(publicURL, "/")
	switch {
	case strings.HasPrefix(typ, "family."):
		// The subject is family:<name>, or family:<name>:<identity> for a waiting or held family.
		name, _, _ := strings.Cut(strings.TrimPrefix(subject, "family:"), ":")
		return base + "/#/families/" + url.PathEscape(name)
	case typ == "review.opened" || typ == "catalog.guarded":
		return base + "/#/review"
	default:
		return base + "/#/catalog"
	}
}

// noticeError is the last_error kept for err: at most noticeErrorMax bytes, without NUL bytes, which Postgres jsonb
// refuses and which would make every MarkNotice of the notice fail.
func noticeError(err error) string {
	return noticeCut(strings.ReplaceAll(err.Error(), "\x00", ""), noticeErrorMax)
}

// noticeCut cuts s to at most limit bytes, on a rune boundary.
func noticeCut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
