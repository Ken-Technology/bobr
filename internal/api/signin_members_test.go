// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/signin"
	"github.com/Ken-Technology/bobr/internal/signin/fakeidp"
)

// lockedBuffer is a log's output, safe to read while it is written.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// noMembersServer boots bobr with sign-in against a fake provider allowing example.com, with no members
// anywhere, and its log in logs.
func noMembersServer(t *testing.T) (*servertest.Server, *fakeidp.IdP, *lockedBuffer) {
	t.Helper()
	idp := fakeidp.Start(t, "client-1", "secret-1")
	key := make([]byte, 32)
	rand.Read(key)
	logs := &lockedBuffer{}
	srv := servertest.Start(t, func(p *api.Parts) {
		o, err := signin.New(signin.Config{Issuer: idp.URL, ClientID: "client-1", ClientSecret: "secret-1",
			PublicURL: publicURL, AllowedDomains: []string{"example.com"}, MasterKey: key, Clock: p.Clock})
		if err != nil {
			t.Fatal(err)
		}
		p.OIDC, p.SignIn = o, "oidc"
		p.Log = slog.New(slog.NewTextHandler(logs, nil))
	})
	return srv, idp, logs
}

func TestSignInNoMembers(t *testing.T) {
	srv, idp, logs := noMembersServer(t)
	if !api.NoMembers(context.Background(), srv.Parts) {
		t.Fatal("NoMembers is false on an install with no settings")
	}
	setMembers(t, srv, `{}`) // settings with an empty members list count as none
	if !api.NoMembers(context.Background(), srv.Parts) {
		t.Fatal("NoMembers is false on an install whose settings have no members")
	}
	cb := signIn(t, srv, idp, "ana@example.com")
	if cb.Header.Get("Location") != publicURL+"/?error=no_members" || cookieNamed(cb, signin.SessionCookie) != nil {
		t.Fatalf("no members anywhere: %q %v", cb.Header.Get("Location"), cb.Cookies())
	}
	if out := logs.String(); !strings.Contains(out, "sign-in refused") ||
		!strings.Contains(out, "no project has members yet; run: bobr member set <email or @domain> --role admin") {
		t.Fatalf("the refusal's log line does not say what to run:\n%s", out)
	}
	// A domain that is not allowed is still forbidden: adding members would not let it in.
	if cb := signIn(t, srv, idp, "eve@other.test"); cb.Header.Get("Location") != publicURL+"/?error=forbidden" {
		t.Fatalf("outside the allowed domains: %q", cb.Header.Get("Location"))
	}
}

func TestSignInMembersElsewhere(t *testing.T) {
	srv, idp, _ := noMembersServer(t)
	// Project other has members, none of them ana; demo has none.
	ctx := context.Background()
	admin := core.APIKey{ID: core.NewID(), Project: "other", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_zzzzzzz"}
	if _, err := srv.Store.CreateProject(ctx, "other", admin, fmt.Sprintf("%064x", 99), false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.Store.Put(ctx, core.PutObject{Project: "other", Kind: core.KindSettings, Name: "project",
		Spec: json.RawMessage(`{"members":{"bob@example.com":"admin"}}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if api.NoMembers(ctx, srv.Parts) {
		t.Fatal("NoMembers is true while project other has members")
	}
	if cb := signIn(t, srv, idp, "ana@example.com"); cb.Header.Get("Location") != publicURL+"/?error=forbidden" {
		t.Fatalf("members elsewhere that do not match: %q", cb.Header.Get("Location"))
	}
}

// failingProjects is a store that cannot list its projects.
type failingProjects struct{ core.Store }

func (failingProjects) ListProjects(context.Context) ([]string, error) {
	return nil, errors.New("down")
}

func TestNoMembersReadErrorCountsAsMembers(t *testing.T) {
	if api.NoMembers(context.Background(), api.Parts{Store: failingProjects{}}) {
		t.Fatal("NoMembers is true when the projects cannot be read")
	}
}
