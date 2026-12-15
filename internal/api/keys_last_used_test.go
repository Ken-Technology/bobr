// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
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

// A use on the call API of a second process counts as a use, and the key list shows it. A request the key check
// refuses does not: once the key is revoked, the second process, which still holds it in memory and reads the
// revoke from the database, leaves its last use as it was, and so does a key no one has.
func TestKeyLastUsedOnlyWhenAccepted(t *testing.T) {
	srv := servertest.Start(t)
	other := srv.Second(t, func(p *api.Parts) {
		p.Registry = registry.New(p.Store, time.Hour, slog.New(slog.DiscardHandler))
	})
	ctx := context.Background()
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"support-bot","role":"call"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key: %d %s", resp.StatusCode, body)
	}
	key, id := at(decode(t, body), "key").(string), at(decode(t, body), "api_key", "id").(string)
	if err := other.Parts.Registry.Refresh(ctx, srv.Project); err != nil {
		t.Fatal(err)
	}
	if resp, body := other.Do(t, "GET", "/v1/models", "", rolesAs(key)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("models with the key on the other process: %d %s", resp.StatusCode, body)
	}
	job := keyUseJob(t, other)
	if err := job.Run(ctx, other.API); err != nil {
		t.Fatal(err)
	}
	used := supportBotLastUsed(t, srv)
	if used == nil {
		t.Fatal("support-bot's call on the other process left no last use")
	}

	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+id, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	if _, found, _ := other.Parts.Registry.Key(keySum(key)); !found {
		t.Fatal("the other process does not hold the key after the revoke, so the database never refuses it there")
	}
	for _, k := range []string{key, core.KeyPrefix + strings.Repeat("x", 40)} {
		if resp, body := other.Do(t, "GET", "/v1/models", "", rolesAs(k)...); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("models with a refused key on the other process: %d %s", resp.StatusCode, body)
		}
	}
	if err := job.Run(ctx, other.API); err != nil {
		t.Fatal(err)
	}
	if after := supportBotLastUsed(t, srv); after == nil || !after.Equal(*used) {
		t.Errorf("refused requests moved support-bot's last use from %v to %v", used, after)
	}
}

// supportBotLastUsed is the last use of srv's key support-bot, as the store has it.
func supportBotLastUsed(t *testing.T, srv *servertest.Server) *time.Time {
	t.Helper()
	keys, err := srv.Store.ListKeys(context.Background(), srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Name == "support-bot" {
			return k.LastUsedAt
		}
	}
	t.Fatal("no key support-bot")
	return nil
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
