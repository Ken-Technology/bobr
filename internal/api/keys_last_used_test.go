// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/signin"
)

// A key that authenticates a request gets its last use written by the job keys.last_used: GET /admin/v1/keys
// answers it as last_used_at and `bobr key list` prints it as LAST USED. A key not used since has neither.
func TestKeyLastUsed(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "key", "create", "support-bot", "--role", "call") // never used
	before := time.Now().UTC().Truncate(time.Second)
	if resp, body := srv.Do(t, "GET", "/admin/v1/status", ""); resp.StatusCode != http.StatusOK { // a use of the admin key
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	if err := keyUseJob(t, srv).Run(context.Background(), srv.API); err != nil {
		t.Fatal(err)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/keys", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("key list: %d %s", resp.StatusCode, body)
	}
	var keys []map[string]any
	if err := json.Unmarshal(body, &keys); err != nil {
		t.Fatalf("key list: %v %s", err, body)
	}
	var used time.Time
	for _, k := range keys {
		prefix, _ := k["prefix"].(string)
		switch {
		case prefix != "" && strings.HasPrefix(srv.AdminKey, prefix):
			s, _ := k["last_used_at"].(string)
			at, err := time.Parse(time.RFC3339Nano, s)
			if err != nil || at.Before(before) || at.After(time.Now().Add(time.Minute)) {
				t.Fatalf("the admin key's last_used_at %q (%v), want a time from %v to a minute from now: %s", s, err, before, body)
			}
			used = at
		case k["name"] == "support-bot":
			if _, ok := k["last_used_at"]; ok {
				t.Errorf("support-bot was never used, yet has last_used_at: %s", body)
			}
		}
	}
	if used.IsZero() {
		t.Fatalf("key list has no admin key: %s", body)
	}

	out := srv.MustCLI(t, "key", "list")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if head := strings.Fields(lines[0]); len(head) < 2 || strings.Join(head[len(head)-2:], " ") != "LAST USED" {
		t.Fatalf("key list header:\n%s", out)
	}
	want := map[string]string{"admin": used.UTC().Format(time.RFC3339), "support-bot": "-"}
	for _, l := range lines[1:] {
		f := strings.Fields(l)
		if w, ok := want[f[1]]; ok {
			if f[len(f)-1] != w {
				t.Errorf("key list: %s's LAST USED %q, want %q", f[1], f[len(f)-1], w)
			}
			delete(want, f[1])
		}
	}
	if len(want) > 0 {
		t.Fatalf("key list has no row for %v:\n%s", want, out)
	}
}

// A person signed in to the app is not a key: a request on their session leaves every key's last use as it was.
func TestKeyLastUsedNotBySession(t *testing.T) {
	srv, idp := signInServer(t, "example.com")
	session := cookieNamed(signIn(t, srv, idp, "bo@example.com"), signin.SessionCookie)
	if session == nil {
		t.Fatal("sign-in gave no session cookie")
	}
	job := keyUseJob(t, srv)
	if err := job.Run(context.Background(), srv.API); err != nil { // the admin key's uses while the test set up
		t.Fatal(err)
	}
	before := keysLastUsed(t, srv)
	resp, body := srv.Do(t, "GET", "/admin/v1/status", "", "Authorization", "", "Cookie", signin.SessionCookie+"="+session.Value)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status with a session: %d %s", resp.StatusCode, body)
	}
	if err := job.Run(context.Background(), srv.API); err != nil {
		t.Fatal(err)
	}
	if after := keysLastUsed(t, srv); after != before {
		t.Errorf("a session's request changed the keys' last use:\n before %s\n after  %s", before, after)
	}
}

// keysLastUsed is each key of srv's project with its last use, as the store has them.
func keysLastUsed(t *testing.T, srv *servertest.Server) string {
	t.Helper()
	keys, err := srv.Store.ListKeys(context.Background(), srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, k := range keys {
		used := "-"
		if k.LastUsedAt != nil {
			used = k.LastUsedAt.Format(time.RFC3339Nano)
		}
		b.WriteString(k.Name + "=" + used + " ")
	}
	return b.String()
}

// keyUseJob is the job keys.last_used of srv.
func keyUseJob(t *testing.T, srv *servertest.Server) api.Job {
	t.Helper()
	for _, j := range srv.Parts.Jobs {
		if j.Name == "keys.last_used" {
			return j
		}
	}
	t.Fatal("the server runs no job keys.last_used")
	return api.Job{}
}
