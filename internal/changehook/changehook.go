// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package changehook sends every change bobr writes to the project's change
// webhook. It wraps the store, so every write path sends it without knowing.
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

// Store is a core.Store that POSTs every change it writes to the project's change webhook.
//
// It reads the project's settings, and the signing secret they name, before
// the write method returns, so a change is sent with the settings in force
// right after it, a change to the settings themselves included. It then POSTs
// the changes of that write in one goroutine, one after the other: the changes
// of one write arrive in order, while those of different writes may arrive in
// any order, and the change id orders them. Delivery is best effort: it never
// blocks or fails the write, and a delivery in flight when the process exits
// is lost.
type Store struct {
	core.Store
	box    core.SecretBox
	client *http.Client
	log    *slog.Logger
	tries  int           // tries per change, the first one included
	wait   time.Duration // the wait before the second try; the third waits twice as long
	wg     sync.WaitGroup
}

var _ core.Store = (*Store)(nil)

// Wrap takes the client that sends the webhooks: in wire.go, the shared outbound client.
func Wrap(st core.Store, box core.SecretBox, client *http.Client, log *slog.Logger) *Store {
	return &Store{Store: st, box: box, client: client, log: log, tries: 3, wait: time.Second}
}

func (s *Store) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	obj, ch, err := s.Store.Put(ctx, in)
	if err == nil && ch != nil && ch.ID > 0 {
		s.send(ctx, ch.Project, []core.Change{*ch})
	}
	return obj, ch, err
}

func (s *Store) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	objs, changes, err := s.Store.PutMany(ctx, puts)
	if err == nil {
		// A batch may span projects: each project's changes go to its own webhook, in order.
		var projects []string
		byProject := map[string][]core.Change{}
		for _, ch := range changes {
			if ch.ID <= 0 {
				continue
			}
			if _, ok := byProject[ch.Project]; !ok {
				projects = append(projects, ch.Project)
			}
			byProject[ch.Project] = append(byProject[ch.Project], ch)
		}
		for _, p := range projects {
			s.send(ctx, p, byProject[p])
		}
	}
	return objs, changes, err
}

func (s *Store) CreateProject(ctx context.Context, name string, admin core.APIKey, sha256Hex string, onlyIfFirst bool) (*core.Change, error) {
	ch, err := s.Store.CreateProject(ctx, name, admin, sha256Hex, onlyIfFirst)
	if err == nil && ch != nil && ch.ID > 0 {
		s.send(ctx, ch.Project, []core.Change{*ch})
	}
	return ch, err
}

func (s *Store) CreateKey(ctx context.Context, key core.APIKey, sha256Hex string, a core.Audit) (*core.Change, error) {
	ch, err := s.Store.CreateKey(ctx, key, sha256Hex, a)
	if err == nil && ch != nil && ch.ID > 0 {
		s.send(ctx, ch.Project, []core.Change{*ch})
	}
	return ch, err
}

func (s *Store) RevokeKey(ctx context.Context, project, id string, a core.Audit) (*core.APIKey, *core.Change, error) {
	key, ch, err := s.Store.RevokeKey(ctx, project, id, a)
	if err == nil && ch != nil && ch.ID > 0 {
		s.send(ctx, ch.Project, []core.Change{*ch})
	}
	return key, ch, err
}

func (s *Store) PutSecret(ctx context.Context, project, name string, ciphertext []byte, a core.Audit) (*core.Change, error) {
	ch, err := s.Store.PutSecret(ctx, project, name, ciphertext, a)
	if err == nil && ch != nil && ch.ID > 0 {
		s.send(ctx, ch.Project, []core.Change{*ch})
	}
	return ch, err
}

func (s *Store) DeleteSecret(ctx context.Context, project, name string, a core.Audit) (*core.Change, error) {
	ch, err := s.Store.DeleteSecret(ctx, project, name, a)
	if err == nil && ch != nil && ch.ID > 0 {
		s.send(ctx, ch.Project, []core.Change{*ch})
	}
	return ch, err
}

// Wait blocks until every delivery started so far has finished.
func (s *Store) Wait() { s.wg.Wait() }

// Sign is the X-Bobr-Signature value of body: "sha256=" and the lowercase hex HMAC-SHA256 keyed with secret.
func Sign(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// send reads the project's webhook settings and its signing secret now, then
// POSTs the changes in one goroutine, in order. It sends nothing when the
// project has no webhook, or when the secret it names is missing or does not open.
func (s *Store) send(ctx context.Context, project string, changes []core.Change) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	obj, err := s.Store.GetObject(ctx, project, core.KindSettings, "project")
	if errors.Is(err, core.ErrNotFound) {
		return
	}
	var settings core.SettingsSpec
	if err == nil {
		err = json.Unmarshal(obj.Spec, &settings)
	}
	if err != nil {
		s.log.Warn("change webhook: cannot read the project settings; nothing sent", "project", project, "err", err)
		return
	}
	if settings.ChangeWebhookURL == "" {
		return
	}
	var secret []byte // nil: unsigned
	if ref := settings.WebhookSecretRef; ref != "" {
		sealed, err := s.Store.GetSecret(ctx, project, ref)
		if err == nil {
			secret, err = s.box.Open(sealed, secretbox.SecretAAD(project, ref))
		}
		if err != nil {
			s.log.Warn("change webhook: the signing secret is missing or does not open; nothing sent",
				"project", project, "secret", ref, "err", err)
			return
		}
		if secret == nil {
			secret = []byte{}
		}
	}
	bodies := make([][]byte, len(changes))
	for i, ch := range changes {
		if bodies[i], err = json.Marshal(ch); err != nil {
			s.log.Warn("change webhook: cannot encode a change; nothing sent", "project", project, "change", ch.ID, "err", err)
			return
		}
	}
	target := settings.ChangeWebhookURL
	host := ""
	if u, err := url.Parse(target); err == nil {
		host = u.Host
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for i, body := range bodies {
			if err := s.deliver(target, secret, body, changes[i].ID); err != nil {
				// The host only: a webhook URL may carry a token in its path or query.
				s.log.Warn("change webhook: not delivered", "project", project, "change", changes[i].ID,
					"err", err, "host", host)
			}
		}
	}()
}

// deliver POSTs one change, trying again on a network error, a 429 or a 5xx,
// up to s.tries tries in all. It returns why it gave up, or nil once a 2xx answers.
func (s *Store) deliver(target string, secret, body []byte, changeID int64) error {
	for try := 1; ; try++ {
		retry, wait, err := s.try(target, secret, body, changeID)
		if err == nil || !retry || try >= s.tries {
			return err
		}
		if wait < 0 {
			wait = s.wait * time.Duration(try)
		}
		time.Sleep(wait)
	}
}

// try makes one request. On a failure that may be tried again it returns
// retry true, with the wait the receiver asked for, or -1 when it asked for none
// this side of 10 seconds.
func (s *Store) try(target string, secret, body []byte, changeID int64) (retry bool, wait time.Duration, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, 0, errors.New("the webhook URL is not valid")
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
		return true, -1, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		return false, 0, nil
	case code == http.StatusTooManyRequests || code >= 500:
		wait = -1
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n >= 0 && n < 10 {
			wait = time.Duration(n) * time.Second
		}
		return true, wait, fmt.Errorf("the receiver answered %d", code)
	default:
		return false, 0, fmt.Errorf("the receiver answered %d", code)
	}
}
