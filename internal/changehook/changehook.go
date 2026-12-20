// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package changehook sends every change bobr writes to the project's change
// webhook. It wraps the store, so every write path wakes the delivery without
// knowing.
//
// Delivery reads the change log (registry_changes), not the writes: each
// project has a cursor in the database, the last change delivered or skipped.
// Every change is delivered at least once, in change order per project, by
// whichever bobr process claims the project's cursor first, and is retried
// until the receiver answers 2xx. A restart resumes where delivery stopped. A
// receiver dedupes by X-Bobr-Delivery, the change id.
package changehook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// HeaderDelivery is on every webhook request: the change id, the same on each try.
const HeaderDelivery = "X-Bobr-Delivery"

// batch is the most changes one delivery pass sends for a project.
const batch = 20

// warnEvery is the least time between two warnings about one project's delivery.
const warnEvery = time.Minute

// Store is a core.Store whose writes wake the change webhook delivery, and Run is that delivery.
//
// Run delivers each project's changes after its cursor, in change order, with
// the project's settings and signing secret as they are when it sends them:
// a change to the settings is sent with the settings it made. While the
// settings have no change_webhook_url, the changes are skipped and never sent
// later. A failed delivery (a network error or any answer but 2xx) stops the
// project's batch and is tried again after a backoff that starts at 1 second
// and doubles up to 5 minutes; so is a signing secret that is missing or does
// not open, until an admin fixes it. Only one process delivers a project at a
// time, so the order holds across processes. A delivery cut off by a stop is
// not counted, and the next start sends it again.
type Store struct {
	core.Store
	box         core.SecretBox
	client      *http.Client
	log         *slog.Logger
	poke        chan struct{} // a write asks Run for a pass now
	backoffBase time.Duration // the wait after the first failed try in a row; it doubles after each one
	backoffCap  time.Duration // the longest wait

	mu     sync.Mutex
	warned map[string]time.Time // project: when its last delivery warning was logged
}

var _ core.Store = (*Store)(nil)

// Wrap takes the client that sends the webhooks: in wire.go, a client of the webhook's own, so a slow
// receiver never holds the vendor adapters' connections. Nothing is sent until Run (or Wait) runs.
func Wrap(st core.Store, box core.SecretBox, client *http.Client, log *slog.Logger) *Store {
	return &Store{Store: st, box: box, client: client, log: log, poke: make(chan struct{}, 1),
		backoffBase: time.Second, backoffCap: 5 * time.Minute, warned: map[string]time.Time{}}
}

// wake asks Run for a pass, without waiting: one poke already waiting covers this write too.
func (s *Store) wake() {
	select {
	case s.poke <- struct{}{}:
	default:
	}
}

// wrote wakes Run after a write that made a change.
func (s *Store) wrote(ch *core.Change, err error) {
	if err == nil && ch != nil && ch.ID > 0 {
		s.wake()
	}
}

func (s *Store) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	obj, ch, err := s.Store.Put(ctx, in)
	s.wrote(ch, err)
	return obj, ch, err
}

// wroteAll wakes Run after a write when any of its changes was written.
func (s *Store) wroteAll(changes []core.Change, err error) {
	for i := range changes {
		s.wrote(&changes[i], err)
	}
}

func (s *Store) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	objs, changes, err := s.Store.PutMany(ctx, puts)
	s.wroteAll(changes, err)
	return objs, changes, err
}

func (s *Store) CreateProject(ctx context.Context, name string, admin core.APIKey, sha256Hex string, onlyIfFirst bool) (*core.Change, error) {
	ch, err := s.Store.CreateProject(ctx, name, admin, sha256Hex, onlyIfFirst)
	s.wrote(ch, err)
	return ch, err
}

func (s *Store) CreateKey(ctx context.Context, key core.APIKey, sha256Hex string, a core.Audit) (*core.Change, error) {
	ch, err := s.Store.CreateKey(ctx, key, sha256Hex, a)
	s.wrote(ch, err)
	return ch, err
}

func (s *Store) RevokeKey(ctx context.Context, project, id string, a core.Audit) (*core.APIKey, *core.Change, error) {
	key, ch, err := s.Store.RevokeKey(ctx, project, id, a)
	s.wrote(ch, err)
	return key, ch, err
}

func (s *Store) RenameKey(ctx context.Context, project, id, to string, a core.Audit, dryRun bool) (*core.ChangeSet, *core.APIKey, []core.Change, error) {
	set, key, changes, err := s.Store.RenameKey(ctx, project, id, to, a, dryRun)
	s.wroteAll(changes, err)
	return set, key, changes, err
}

func (s *Store) RevokeKeys(ctx context.Context, project string, ids []string, a core.Audit, dryRun bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
	set, keys, changes, err := s.Store.RevokeKeys(ctx, project, ids, a, dryRun)
	s.wroteAll(changes, err)
	return set, keys, changes, err
}

func (s *Store) UpdateKeyRoles(ctx context.Context, project string, ids []string, role core.Role4Key, a core.Audit, dryRun bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
	set, keys, changes, err := s.Store.UpdateKeyRoles(ctx, project, ids, role, a, dryRun)
	s.wroteAll(changes, err)
	return set, keys, changes, err
}

func (s *Store) PutSecret(ctx context.Context, project, name string, ciphertext []byte, a core.Audit) (*core.Change, error) {
	ch, err := s.Store.PutSecret(ctx, project, name, ciphertext, a)
	s.wrote(ch, err)
	return ch, err
}

func (s *Store) DeleteSecret(ctx context.Context, project, name string, a core.Audit) (*core.Change, error) {
	ch, err := s.Store.DeleteSecret(ctx, project, name, a)
	s.wrote(ch, err)
	return ch, err
}

func (s *Store) PurgeCacheEntries(ctx context.Context, project string, f core.CachePurgeFilter, dryRun bool, a core.Audit) (int64, *core.Change, error) {
	deleted, ch, err := s.Store.PurgeCacheEntries(ctx, project, f, dryRun, a)
	s.wrote(ch, err)
	return deleted, ch, err
}

// Run delivers until ctx is done: a pass after each write, once a second, sooner when a failed
// delivery's next try is due before that, and again at once after a pass that sent or skipped a
// project's whole batch, so a large write is not held a second per batch.
func (s *Store) Run(ctx context.Context) {
	var retryAt time.Time // the earliest next try a failed delivery set, when it is still ahead
	for {
		_, _, retryIn, full := s.pass(ctx)
		if retryIn > 0 {
			if at := time.Now().Add(retryIn); !retryAt.After(time.Now()) || at.Before(retryAt) {
				retryAt = at
			}
		}
		if full > 0 { // more of those projects' changes may be waiting
			if ctx.Err() != nil {
				return
			}
			continue
		}
		wait := time.Second
		if d := time.Until(retryAt); d > 0 {
			wait = min(wait, d)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.poke:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// Wait runs delivery passes until no project is due, or 10 seconds pass. It is for tests: a project
// whose delivery failed waits for its backoff, so it is not due, and Wait returns.
func (s *Store) Wait() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		due, claimed, _, _ := s.pass(ctx)
		if due == 0 {
			return
		}
		if claimed == 0 { // another process, or Run, is delivering them
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
}

// pass delivers one batch of each project that is due. It returns how many were due, how many it
// claimed, the shortest wait it set for a failed delivery's next try (0 when none failed), and how
// many projects were sent or skipped a whole batch and saved where they stand.
func (s *Store) pass(ctx context.Context) (due, claimed int, retryIn time.Duration, full int) {
	projects, err := s.Store.WebhookDue(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.warn("", "change webhook: cannot read what is due; will retry", "err", err)
		}
		return 0, 0, 0, 0
	}
	for _, project := range projects {
		if ctx.Err() != nil {
			break
		}
		whole := false
		ok, err := s.Store.DeliverWebhook(ctx, project, batch, func(changes []core.Change, tries int) (int, time.Duration) {
			done, wait := s.deliver(ctx, project, changes, tries)
			if wait > 0 && (retryIn == 0 || wait < retryIn) {
				retryIn = wait
			}
			whole = len(changes) == batch && done == batch
			return done, wait
		})
		if err != nil && ctx.Err() == nil {
			s.warn(project, "change webhook: cannot save where delivery stands; will retry", "project", project, "err", err)
		}
		if ok {
			claimed++
		}
		if whole && err == nil {
			full++
		}
	}
	return len(projects), claimed, retryIn, full
}

// deliver sends changes, one project's, in order, and returns how many the receiver took and, when one
// failed, the wait before the next try. It reads the settings and the signing secret now.
func (s *Store) deliver(ctx context.Context, project string, changes []core.Change, tries int) (done int, retryIn time.Duration) {
	obj, err := s.Store.GetObject(ctx, project, core.KindSettings, "project")
	if errors.Is(err, core.ErrNotFound) {
		return len(changes), 0 // no settings, so no webhook: skipped
	}
	var settings core.SettingsSpec
	if err == nil {
		err = json.Unmarshal(obj.Spec, &settings)
	}
	if err != nil {
		if ctx.Err() != nil {
			return 0, 0
		}
		s.warn(project, "change webhook: cannot read the project settings; will retry", "project", project, "err", err)
		return 0, s.backoff(tries)
	}
	if settings.ChangeWebhookURL == "" {
		return len(changes), 0
	}
	var secret []byte // nil: unsigned
	if ref := settings.WebhookSecretRef; ref != "" {
		sealed, err := s.Store.GetSecret(ctx, project, ref)
		if err == nil {
			secret, err = s.box.Open(sealed, secretbox.SecretAAD(project, ref))
		}
		if err != nil {
			if ctx.Err() != nil {
				return 0, 0
			}
			// Waits for an admin to fix the secret: skipping would lose the changes for good.
			s.warn(project, "change webhook: the signing secret is missing or does not open; will retry",
				"project", project, "secret", ref, "err", err)
			return 0, s.backoff(tries)
		}
		if secret == nil {
			secret = []byte{}
		}
	}
	target := settings.ChangeWebhookURL
	for i, ch := range changes {
		body, err := json.Marshal(ch)
		if err == nil {
			err = s.try(ctx, target, secret, body, ch.ID)
		}
		if err != nil {
			if ctx.Err() != nil {
				return i, 0 // stopping: not a failed try
			}
			host := ""
			if u, err := url.Parse(target); err == nil {
				host = u.Host
			}
			// The host only: a webhook URL may carry a token in its path or query.
			s.warn(project, "change webhook: not delivered; will retry", "project", project, "change", ch.ID,
				"tries", tries+1, "host", host, "err", err)
			return i, s.backoff(tries)
		}
	}
	return len(changes), 0
}

// backoff is the wait after tries failed tries in a row and one more: backoffBase, doubled per try, at most backoffCap.
func (s *Store) backoff(tries int) time.Duration {
	d := s.backoffBase
	for i := 0; i < tries && d < s.backoffCap; i++ {
		d *= 2
	}
	return min(d, s.backoffCap)
}

// warn logs msg about project, or about no project for "", at most once per warnEvery.
func (s *Store) warn(project, msg string, attrs ...any) {
	s.mu.Lock()
	now := time.Now()
	last, seen := s.warned[project]
	if !seen || now.Sub(last) >= warnEvery {
		s.warned[project] = now
	} else {
		msg = ""
	}
	s.mu.Unlock()
	if msg != "" {
		s.log.Warn(msg, attrs...)
	}
}

// Sign is the X-Bobr-Signature value of body: "sha256=" and the lowercase hex HMAC-SHA256 keyed with secret.
func Sign(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// try makes one request, with a 10-second timeout, and returns nil once a 2xx answers.
func (s *Store) try(ctx context.Context, target string, secret, body []byte, changeID int64) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return errors.New("the webhook URL is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderDelivery, strconv.FormatInt(changeID, 10))
	if secret != nil {
		req.Header.Set(core.HeaderSignature, Sign(secret, body))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		// A *url.Error prints the whole URL, which may hold a token: keep only its cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if code := resp.StatusCode; code < 200 || code >= 300 {
		return fmt.Errorf("the receiver answered %d", code)
	}
	return nil
}
