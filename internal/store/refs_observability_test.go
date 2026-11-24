// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// putObs writes one object of project p through the store's write path, or deletes it when spec is "".
func putObs(st *store.PG, p string, kind core.Kind, name, spec string) error {
	in := core.PutObject{Project: p, Kind: kind, Name: name, Reason: "test", Actor: "admin", ActorKind: "key"}
	if spec == "" {
		in.Delete = true
	} else {
		in.Spec = json.RawMessage(spec)
	}
	_, _, err := st.Put(context.Background(), in)
	return err
}

// An alert names only channels the settings have, and a settings write that drops a channel an alert names is refused.
func TestChannelRule(t *testing.T) {
	st := testdb.Store(t)
	newProject(t, st, "demo")
	alert := func(channel string) string {
		return `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["` + channel + `"]}`
	}
	if err := putObs(st, "demo", core.KindSettings, "project",
		`{"observability":{"channels":{"hook":{"type":"webhook","url":"http://127.0.0.1:9/hook"}}}}`); err != nil {
		t.Fatal(err)
	}
	if err := putObs(st, "demo", core.KindAlert, "ok-alert", alert("hook")); err != nil {
		t.Fatalf("an alert that names channel hook: %v", err)
	}
	err := putObs(st, "demo", core.KindAlert, "bad", alert("nope"))
	if want := "alert bad names channel nope, which does not exist in the settings"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("an alert that names channel nope: got %v, want invalid %q", err, want)
	}

	err = putObs(st, "demo", core.KindSettings, "project", `{"capture_days":7}`)
	if want := "alert ok-alert names channel hook, which does not exist in the settings"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("a settings write that drops channel hook: got %v, want invalid %q", err, want)
	}
	if err := putObs(st, "demo", core.KindAlert, "ok-alert", ""); err != nil {
		t.Fatal(err)
	}
	if err := putObs(st, "demo", core.KindSettings, "project", `{"capture_days":7}`); err != nil {
		t.Fatalf("the settings write once no alert names hook: %v", err)
	}

	// With no settings object at all, the alert names an object that does not exist.
	newProject(t, st, "bare")
	err = putObs(st, "bare", core.KindAlert, "bad", alert("nope"))
	if !errors.Is(err, core.ErrInvalid) ||
		err.Error() != "this change names objects that do not exist: alert bad names channel nope, which does not exist in the settings" {
		t.Fatalf("an alert with no settings object: %v", err)
	}
}

// A secret an exporter's headers_ref or a channel's secret_ref names is kept until the settings stop naming it.
func TestSecretRefsRule(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for _, name := range []string{"otel-headers", "hook-key"} {
		if _, err := st.PutSecret(ctx, "demo", name, []byte("sealed"), audit); err != nil {
			t.Fatal(err)
		}
	}
	const hook = `"hook":{"type":"webhook","url":"http://127.0.0.1:9/hook","secret_ref":"hook-key"}`
	if err := putObs(st, "demo", core.KindSettings, "project", `{"observability":{
		"exporters":{"local":{"endpoint":"http://127.0.0.1:4318/v1/traces","headers_ref":"otel-headers"}},
		"channels":{`+hook+`}}}`); err != nil {
		t.Fatal(err)
	}
	for secret, user := range map[string]string{
		"otel-headers": "settings project (observability.exporters.local.headers_ref)",
		"hook-key":     "settings project (observability.channels.hook.secret_ref)",
	} {
		_, err := st.DeleteSecret(ctx, "demo", secret, audit)
		if want := "secret " + secret + " is still used by " + user; !errors.Is(err, core.ErrConflict) || err.Error() != want {
			t.Fatalf("delete %s: got %v, want conflict %q", secret, err, want)
		}
	}
	if err := putObs(st, "demo", core.KindSettings, "project", `{"observability":{"channels":{`+hook+`}}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteSecret(ctx, "demo", "otel-headers", audit); err != nil {
		t.Fatalf("delete otel-headers once no exporter names it: %v", err)
	}
}

// The rule reads only the ref fields, in order: exporters, then channels, each by name, url_ref before secret_ref.
func TestSecretRefsRuleOrder(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	if _, err := st.PutSecret(ctx, "demo", "shared", []byte("sealed"), audit); err != nil {
		t.Fatal(err)
	}
	if err := putObs(st, "demo", core.KindSettings, "project", `{"observability":{
		"exporters":{"zeta":{"endpoint":"http://127.0.0.1:4318/v1/traces","headers_ref":"shared"},
			"alpha":{"endpoint":"http://127.0.0.1:4318/v1/traces","headers_ref":"shared"}},
		"channels":{"hook":{"type":"webhook","url_ref":"shared","secret_ref":"shared"},"team":{"type":"slack","url_ref":"shared"}}}}`); err != nil {
		t.Fatal(err)
	}
	users, err := st.SecretUsers(ctx, "demo", "shared")
	want := []string{
		"settings project (observability.exporters.alpha.headers_ref)",
		"settings project (observability.exporters.zeta.headers_ref)",
		"settings project (observability.channels.hook.url_ref)",
		"settings project (observability.channels.hook.secret_ref)",
		"settings project (observability.channels.team.url_ref)",
	}
	if err != nil || strings.Join(users, "\n") != strings.Join(want, "\n") {
		t.Fatalf("SecretUsers(shared):\n got  %q %v\n want %q", users, err, want)
	}
}
