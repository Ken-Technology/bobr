// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// failingLoads is the test store with LoadSnapshot failing while fail is set, as a database that does not
// answer the registry's reload does.
type failingLoads struct {
	*store.PG
	fail atomic.Bool
}

func (s *failingLoads) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	if s.fail.Load() {
		return nil, errors.New("the database did not answer")
	}
	return s.PG.LoadSnapshot(ctx, project)
}

// startFailingLoads is servertest.Start, with exportSlice's vendors and keys, on a failingLoads store.
func startFailingLoads(t *testing.T) (*servertest.Server, *fakevendor.Vendor, *failingLoads) {
	t.Helper()
	st := &failingLoads{PG: testdb.Store(t)}
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	s, err := server.Build(config.Config{MasterKey: master, Listen: "127.0.0.1:0", LogLevel: "info"}, st, slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	stop := s.Background(context.Background())
	hs := httptest.NewServer(s.Handler)
	t.Cleanup(func() {
		hs.Close()
		stop()
	})
	home := t.TempDir()
	srv := &servertest.Server{URL: hs.URL, Home: home, Env: map[string]string{"BOBR_URL": hs.URL, "HOME": home}, Store: st.PG, Parts: s.Parts}
	resp, body := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"demo"}`, "Authorization", "")
	var out struct {
		Project string `json:"project"`
		Key     string `json:"key"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &out) != nil {
		t.Fatalf("create project: %d %s", resp.StatusCode, body)
	}
	srv.Project, srv.AdminKey, srv.Env["BOBR_KEY"] = out.Project, out.Key, out.Key
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	return srv, fakeA, st
}

// TestStaleRegistryExportsNoText: an admin marks an operation sensitive while this process cannot reload the
// registry. The write answers 200 with the registry_reload warning. The calls made then still resolve on the
// old snapshot, as not sensitive, and their spans carry no text, no reference and no status description.
func TestStaleRegistryExportsNoText(t *testing.T) {
	const secret = "stale secret 5813"
	srv, fakeA, st := startFailingLoads(t)
	rcv := oteltest.Start(t)
	rec := recordBodies(t, rcv)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rec.URL, "--content", "full", "--reason", "test")

	// The check can fail: before the write, the operation's text reaches the exporter.
	ask(t, srv, "support.reply", secret)
	flushNow(t, srv)
	if rec.holding(secret) == 0 {
		t.Fatal("full content: no body holds the text of a call that is not sensitive")
	}
	sent := rec.count()

	resp, body := srv.Do(t, "GET", "/admin/v1/objects/operation/support.reply", "")
	var obj struct {
		Version int64          `json:"version"`
		Spec    map[string]any `json:"spec"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &obj) != nil {
		t.Fatalf("read support.reply: %d %s", resp.StatusCode, body)
	}
	obj.Spec["sensitive"] = true
	put, _ := json.Marshal(map[string]any{"spec": obj.Spec, "expected_version": obj.Version})

	st.fail.Store(true)
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/operation/support.reply", string(put), core.HeaderReason, "test")
	var ans struct {
		Warnings []core.CheckResult `json:"warnings"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &ans) != nil || len(ans.Warnings) != 1 ||
		ans.Warnings[0].Name != "registry_reload" || !strings.Contains(ans.Warnings[0].Message, "registry reload failed") {
		t.Fatalf("the write with the reload failing: %d %s; want 200 with the registry_reload warning", resp.StatusCode, body)
	}
	if snap, err := srv.Parts.Registry.Snapshot("demo"); err != nil || snap.Operations["support.reply"].Sensitive {
		t.Fatalf("the reload did not fail: the held snapshot has support.reply sensitive (%v)", err)
	}

	trace := ask(t, srv, "support.reply", secret)
	// The vendor refuses the next request, quoting it in its error message.
	fakeA.Script(fakevendor.Reply{Status: http.StatusBadRequest,
		Body: `{"error":{"message":"bad request: ` + secret + `","type":"invalid_request_error"}}`})
	body, _ = json.Marshal(map[string]any{"model": "small-1", "messages": []map[string]string{{"role": "user", "content": secret}}})
	resp, out := srv.Do(t, "POST", "/v1/chat/completions", string(body), core.HeaderOperation, "support.reply")
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("the scripted refusal answered 200: %s", out)
	}
	refused := resp.Header.Get(core.HeaderTraceID)
	flushNow(t, srv)

	for _, tr := range []string{trace, refused} {
		for _, s := range waitTrace(t, rcv, tr, 2) {
			for k := range s.Attrs {
				if strings.Contains(k, "messages") || strings.Contains(k, "system_instructions") {
					t.Errorf("trace %s span %s has %s", tr, s.Name, k)
				}
			}
			if s.StatusMessage != "" {
				t.Errorf("trace %s span %s has status message %q", tr, s.Name, s.StatusMessage)
			}
		}
	}
	if n := rec.holding(secret); n != 1 || rec.count() == sent {
		t.Errorf("%d bodies hold %q, want only the one sent before the write (%d of %d bodies came after it)",
			n, secret, rec.count()-sent, rec.count())
	}

	// Once the database answers, the poll reloads the project and it is not stale any more.
	st.fail.Store(false)
	for deadline := time.Now().Add(10 * time.Second); srv.Parts.Registry.Stale("demo"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the project is still stale 10 seconds after the database answers again")
		}
	}
	if snap, err := srv.Parts.Registry.Snapshot("demo"); err != nil || !snap.Operations["support.reply"].Sensitive {
		t.Fatalf("after the poll, support.reply is not sensitive in the held snapshot (%v)", err)
	}
}
