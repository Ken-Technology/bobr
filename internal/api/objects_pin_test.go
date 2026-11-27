// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/signin"
)

// pinRaceStore plays an admin who marks operation support.reply sensitive while a write below admin is in flight:
// once armed with n, the n-th read of support.reply returns what it read, then the admin's write lands.
type pinRaceStore struct {
	core.Store
	mu   sync.Mutex
	left int   // reads of support.reply until the admin's write; 0 is disarmed
	err  error // the admin's write failed
}

func (s *pinRaceStore) arm(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left, s.err = n, nil
}

func (s *pinRaceStore) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := s.Store.GetObject(ctx, project, kind, name)
	if kind != core.KindOperation || name != "support.reply" {
		return obj, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.left == 0 {
		return obj, err
	}
	if s.left--; s.left == 0 {
		s.err = s.markSensitive(ctx, project)
	}
	return obj, err
}

func (s *pinRaceStore) markSensitive(ctx context.Context, project string) error {
	live, err := s.Store.GetObject(ctx, project, core.KindOperation, "support.reply")
	if err != nil {
		return err
	}
	var spec map[string]any
	if err := json.Unmarshal(live.Spec, &spec); err != nil {
		return err
	}
	spec["sensitive"] = true
	raw, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	_, _, err = s.Store.Put(ctx, core.PutObject{Project: project, Kind: core.KindOperation, Name: "support.reply", Spec: raw,
		Reason: "an admin marks it sensitive", Actor: "admin", ActorKind: "key", ActorRole: core.RoleAdmin})
	return err
}

func (s *pinRaceStore) failed() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// pinChangeKey makes a change key in the store directly and returns its plaintext.
func pinChangeKey(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	ctx := context.Background()
	plaintext := core.KeyPrefix + strings.Repeat("v", 40)
	sum := sha256.Sum256([]byte(plaintext))
	key := core.APIKey{ID: core.NewID(), Project: "demo", Name: "changer", Role: core.RoleChange, Prefix: plaintext[:12]}
	if _, err := srv.Store.CreateKey(ctx, key, hex.EncodeToString(sum[:]), core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	return plaintext
}

// pinOperation reads support.reply from the store: its version and whether it is sensitive.
func pinOperation(t *testing.T, srv *servertest.Server) (version int64, sensitive bool) {
	t.Helper()
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindOperation, "support.reply")
	if err != nil {
		t.Fatalf("support.reply: %v", err)
	}
	var op core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &op); err != nil {
		t.Fatal(err)
	}
	return obj.Version, op.Sensitive
}

// A change key that sends expected_version cannot aim past the version the role check read: an admin's write
// that lands between the check and the write (sensitive turned on) stands, and the change key's write answers
// conflict. The pin holds for PUT, PATCH and DELETE.
func TestChangeKeyExpectedVersionCannotSkipThePin(t *testing.T) {
	race := &pinRaceStore{}
	srv := servertest.Start(t, func(p *api.Parts) { race.Store, p.Store = p.Store, race })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := pinChangeKey(t, srv)
	const path = "/admin/v1/objects/operation/support.reply"
	const spec = `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low","max_tokens":300}}`

	for _, w := range []struct {
		method, query, body string
		reads               int // the role check's read of support.reply: a PATCH reads the object first
	}{
		{"PUT", "", `{"spec":` + spec + `,"expected_version":%d}`, 1},
		{"PATCH", "", `{"patch":{"settings":{"max_tokens":300}},"expected_version":%d}`, 2},
		{"DELETE", "?expected_version=%d", "", 1},
	} {
		t.Run(w.method, func(t *testing.T) {
			version, sensitive := pinOperation(t, srv)
			if sensitive {
				t.Fatal("support.reply is sensitive before the write")
			}
			next := version + 1 // the version the admin's write is about to make
			query, body := w.query, w.body
			if query != "" {
				query = fmt.Sprintf(query, next)
			}
			if body != "" {
				body = fmt.Sprintf(body, next)
			}
			race.arm(w.reads)
			resp, b := srv.Do(t, w.method, path+query, body, "Authorization", "Bearer "+key,
				core.HeaderReason, "agent write", core.HeaderOnBehalf, "OPS-1")
			if err := race.failed(); err != nil {
				t.Fatalf("the admin's write: %v", err)
			}
			wantError(t, resp, b, http.StatusConflict, "conflict",
				fmt.Sprintf("operation support.reply is at version %d; the write expected version %d", version, next))
			if got, sensitive := pinOperation(t, srv); got != next || !sensitive {
				t.Fatalf("support.reply is at version %d, sensitive %v: want the admin's version %d, sensitive", got, sensitive, next)
			}

			// The admin turns it back off for the next case.
			resp, b = srv.Do(t, "PATCH", path, `{"patch":{"sensitive":null}}`, core.HeaderReason, "reset")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("reset: %d %s", resp.StatusCode, b)
			}
		})
	}
}

// A PATCH below admin that races an admin's write answers conflict, so the caller reads again and retries,
// not forbidden: the role check compares versions before it judges a merge made from the older read.
func TestPatchRacingAnAdminAnswersConflict(t *testing.T) {
	race := &pinRaceStore{}
	srv := servertest.Start(t, func(p *api.Parts) { race.Store, p.Store = p.Store, race })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key := pinChangeKey(t, srv)
	version, _ := pinOperation(t, srv)

	race.arm(1) // right after the PATCH's own read
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"max_tokens":300}}}`,
		"Authorization", "Bearer "+key, core.HeaderReason, "agent write", core.HeaderOnBehalf, "OPS-1")
	if err := race.failed(); err != nil {
		t.Fatalf("the admin's write: %v", err)
	}
	wantError(t, resp, body, http.StatusConflict, "conflict",
		fmt.Sprintf("operation support.reply is at version %d; the write expected version %d", version+1, version))
	if got, sensitive := pinOperation(t, srv); got != version+1 || !sensitive {
		t.Fatalf("support.reply is at version %d, sensitive %v: want the admin's write to stand", got, sensitive)
	}
}

// A change key's write names who it is for: without X-Bobr-On-Behalf-Of it is refused, with it the change row
// carries it. An admin's write may leave it out.
func TestChangeKeyWriteNeedsOnBehalfOf(t *testing.T) {
	srv := servertest.Start(t)
	key := pinChangeKey(t, srv)
	last := changesLast(t, srv)
	for _, w := range []struct{ method, path, body string }{
		{"PUT", "/admin/v1/objects/group/support", `{"spec":{}}`},
		{"PATCH", "/admin/v1/objects/settings/project", `{"patch":{"members":{}}}`},
		{"DELETE", "/admin/v1/objects/group/support", ""},
		{"POST", "/admin/v1/objects/group/support/revert", ""},
		{"POST", fmt.Sprintf("/admin/v1/changes/%d/revert", last), ""},
	} {
		resp, body := srv.Do(t, w.method, w.path, w.body, "Authorization", "Bearer "+key, core.HeaderReason, "agent write")
		wantError(t, resp, body, http.StatusBadRequest, "invalid",
			core.HeaderOnBehalf+" is required for a change key: name the person or issue the change is for")
	}
	if changesLast(t, srv) != last {
		t.Fatal("a refused write wrote a change")
	}

	_, ch := changesWritten(t)(srv.Do(t, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`,
		"Authorization", "Bearer "+key, core.HeaderReason, "agent write", core.HeaderOnBehalf, "OPS-1"))
	if ch.Actor != "changer" || ch.OnBehalfOf != "OPS-1" {
		t.Fatalf("change key's change: %+v", ch)
	}
	_, ch = changesWritten(t)(changesWrite(t, srv, "PUT", "/admin/v1/objects/group/billing", `{"spec":{}}`))
	if ch.Actor != "admin" || ch.OnBehalfOf != "" {
		t.Fatalf("admin's change: %+v", ch)
	}
}

// A person signed in to the web app with the change role who names no one makes the change for themselves.
func TestSignedInChangeMemberActsForThemselves(t *testing.T) {
	srv, idp := signInServer(t, "example.com") // ana@example.com has the change role
	session := cookieNamed(signIn(t, srv, idp, "ana@example.com"), signin.SessionCookie)
	if session == nil {
		t.Fatal("sign-in gave no session cookie")
	}
	withSession := []string{"Authorization", "", "Cookie", signin.SessionCookie + "=" + session.Value,
		"Sec-Fetch-Site", "same-origin", core.HeaderReason, "made in the app"}

	_, ch := changesWritten(t)(srv.Do(t, "PUT", "/admin/v1/objects/group/web", `{"spec":{}}`, withSession...))
	if ch.Actor != "ana@example.com" || ch.ActorKind != "user" || ch.OnBehalfOf != "ana@example.com" {
		t.Fatalf("a member's change with no one named: %+v", ch)
	}
	_, ch = changesWritten(t)(srv.Do(t, "PUT", "/admin/v1/objects/group/web2", `{"spec":{}}`,
		append(withSession, core.HeaderOnBehalf, "OPS-7")...))
	if ch.OnBehalfOf != "OPS-7" {
		t.Fatalf("a member's change for OPS-7: %+v", ch)
	}
}
