// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/sdk/testcases/runner"
)

func TestResolveStandIn(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	h := runner.ResolveStandIn(srv)
	get := func(query, key string) (int, []byte) {
		r := httptest.NewRequest("GET", "/admin/v1/resolve"+query, nil)
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code, w.Body.Bytes()
	}

	code, body := get("?operation=support.reply&tenant=t1", srv.AdminKey)
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var res core.Resolved
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if res.Operation != "support.reply" || res.Group != "support" || res.Variant != "default" ||
		res.ModelName != "small-1" || res.Settings.MaxTokens != 512 || res.Settings.Thinking != core.ThinkingLow {
		t.Fatalf("resolved = %+v", res)
	}
	a, b := res.Vendors["fake-a"], res.Vendors["fake-b"]
	if len(res.Vendors) != 2 || a.Adapter != "openai" || a.BaseURL != fakeA.URL+"/v1" || b.Adapter != "anthropic" {
		t.Fatalf("vendors = %+v", res.Vendors)
	}

	// Once task 04's route is on main, the stand-in must answer exactly what it answers.
	if resp, real := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&tenant=t1", ""); resp.StatusCode == http.StatusOK {
		var want, got any
		_ = json.Unmarshal(real, &want)
		_ = json.Unmarshal(body, &got)
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("stand-in answers %s, bobr answers %s", body, real)
		}
	}

	for _, c := range []struct {
		query, key string
		status     int
	}{
		{"?operation=support.nope&model=nope", srv.AdminKey, 404},
		{"?operation=support.reply&type=nope", srv.AdminKey, 400},
		{"?operation=support.reply", "", 401},
		{"?operation=support.reply", "bobr_0000000000000000000000000000000000000000", 401},
	} {
		if code, body := get(c.query, c.key); code != c.status {
			t.Errorf("%s with key %q: status %d, want %d: %s", c.query, c.key, code, c.status, body)
		}
	}

	// Like the real route, the stand-in resolves an unknown operation without registering it.
	if code, body := get("?operation=support.other&model=small-1", srv.AdminKey); code != http.StatusOK {
		t.Fatalf("unknown operation with a model: status %d: %s", code, body)
	}
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Operations["support.other"]; ok {
		t.Error("the stand-in registered operation support.other")
	}
}
