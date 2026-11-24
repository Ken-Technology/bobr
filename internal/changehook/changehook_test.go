// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package changehook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

type hookReceiver struct {
	*httptest.Server
	mu     sync.Mutex
	bodies [][]byte
	sigs   []string
	ids    []string // X-Bobr-Delivery
	types  []string // Content-Type
	status []int    // answered in order; then 200
}

func newHookReceiver(t *testing.T, status ...int) *hookReceiver {
	h := &hookReceiver{status: status}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.bodies = append(h.bodies, b)
		h.sigs = append(h.sigs, r.Header.Get(core.HeaderSignature))
		h.ids = append(h.ids, r.Header.Get(HeaderDelivery))
		h.types = append(h.types, r.Header.Get("Content-Type"))
		code := http.StatusOK
		if len(h.status) > 0 {
			code, h.status = h.status[0], h.status[1:]
		}
		h.mu.Unlock()
		w.WriteHeader(code)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hookReceiver) got() (bodies [][]byte, sigs, ids []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([][]byte(nil), h.bodies...), append([]string(nil), h.sigs...), append([]string(nil), h.ids...)
}

func TestChangehook(t *testing.T) {
	ctx := context.Background()
	pg := testdb.Store(t)
	key := make([]byte, 32)
	rand.Read(key)
	box, err := secretbox.New(key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	st := Wrap(pg, box, &http.Client{}, slog.New(slog.DiscardHandler))
	st.wait = 10 * time.Millisecond
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_aaaaaaa"}
	if _, err := st.CreateProject(ctx, "demo", admin, fmt.Sprintf("%064x", 1), false); err != nil {
		t.Fatal(err)
	}
	put := func(kind core.Kind, name, spec string, dry bool) *core.Change {
		t.Helper()
		_, ch, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
			Reason: "test", Actor: "admin", ActorKind: "key", DryRun: dry})
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}

	// No settings yet: nothing is sent.
	hooks := newHookReceiver(t, http.StatusServiceUnavailable) // the first delivery fails once, then succeeds
	put(core.KindGroup, "support", `{}`, false)
	st.Wait()
	if bodies, _, _ := hooks.got(); len(bodies) != 0 {
		t.Fatalf("%d deliveries before any webhook was set", len(bodies))
	}

	// A secret and the settings that name it. The settings change itself is sent, signed.
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	sealed, _ := box.Seal([]byte("s3cret"), secretbox.SecretAAD("demo", "hook-secret"))
	if _, err := st.PutSecret(ctx, "demo", "hook-secret", sealed, audit); err != nil {
		t.Fatal(err)
	}
	settings := put(core.KindSettings, "project",
		fmt.Sprintf(`{"change_webhook_url":%q,"webhook_secret_ref":"hook-secret"}`, hooks.URL), false)
	st.Wait() // deliveries of different writes may interleave; wait so the order below is fixed
	// A dry run and a write that changes nothing send nothing.
	put(core.KindGroup, "billing", `{}`, true)
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{}`),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err == nil {
		t.Fatal("rewriting the same spec did not answer no change")
	}
	// PutMany sends each change, in order.
	_, many, err := st.PutMany(ctx, []core.PutObject{
		{Project: "demo", Kind: core.KindGroup, Name: "billing", Spec: json.RawMessage(`{}`), Reason: "test", Actor: "admin", ActorKind: "key"},
		{Project: "demo", Kind: core.KindGroup, Name: "sales", Spec: json.RawMessage(`{}`), Reason: "test", Actor: "admin", ActorKind: "key"},
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Wait()

	bodies, sigs, ids := hooks.got()
	// The settings change was answered 503 once, then delivered: 4 requests for 3 changes,
	// and both tries of the settings change carry its id in X-Bobr-Delivery.
	wantIDs := []int64{settings.ID, settings.ID, many[0].ID, many[1].ID}
	if len(bodies) != len(wantIDs) {
		t.Fatalf("%d deliveries, want %d", len(bodies), len(wantIDs))
	}
	for i, b := range bodies {
		var ch core.Change
		if err := json.Unmarshal(b, &ch); err != nil {
			t.Fatal(err)
		}
		if ch.ID != wantIDs[i] || ids[i] != fmt.Sprint(wantIDs[i]) {
			t.Fatalf("delivery %d is change %d with X-Bobr-Delivery %q, want %d", i, ch.ID, ids[i], wantIDs[i])
		}
		mac := hmac.New(sha256.New, []byte("s3cret"))
		mac.Write(b)
		if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); sigs[i] != want || Sign([]byte("s3cret"), b) != want {
			t.Fatalf("delivery %d: signature %q, want %q", i, sigs[i], want)
		}
	}
}

// hookStore is a wrapped store on a fresh database with project demo, its retry wait 10 ms.
func hookStore(t *testing.T, client *http.Client, log *slog.Logger) (*Store, core.SecretBox) {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	box, err := secretbox.New(key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	st := Wrap(testdb.Store(t), box, client, log)
	st.wait = 10 * time.Millisecond
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_aaaaaaa"}
	if _, err := st.CreateProject(context.Background(), "demo", admin, fmt.Sprintf("%064x", 1), false); err != nil {
		t.Fatal(err)
	}
	return st, box
}

// hookPut writes one object through st and fails the test when the write fails.
func hookPut(t *testing.T, st *Store, kind core.Kind, name, spec string) *core.Change {
	t.Helper()
	_, ch, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: kind, Name: name,
		Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func hookURL(url string) string { return fmt.Sprintf(`{"change_webhook_url":%q}`, url) }

func TestChangehookGivesUp(t *testing.T) {
	t.Run("4xx", func(t *testing.T) {
		st, _ := hookStore(t, &http.Client{}, nil)
		hooks := newHookReceiver(t, 400, 400, 400, 400, 400, 400)
		hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
		hookPut(t, st, core.KindGroup, "support", `{}`)
		st.Wait()
		if bodies, _, _ := hooks.got(); len(bodies) != 2 {
			t.Fatalf("%d requests for 2 changes answered 400, want 2", len(bodies))
		}
	})
	t.Run("3xx", func(t *testing.T) {
		st, _ := hookStore(t, outbound.NewClient(false), nil)
		target := newHookReceiver(t)
		var mu sync.Mutex
		redirects := 0
		redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			redirects++
			mu.Unlock()
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		t.Cleanup(redirect.Close)
		hookPut(t, st, core.KindSettings, "project", hookURL(redirect.URL))
		st.Wait()
		mu.Lock()
		defer mu.Unlock()
		if bodies, _, _ := target.got(); redirects != 1 || len(bodies) != 0 {
			t.Fatalf("%d requests at the redirect and %d at its Location, want 1 and 0", redirects, len(bodies))
		}
	})
	t.Run("5xx", func(t *testing.T) {
		st, _ := hookStore(t, &http.Client{}, nil)
		hooks := newHookReceiver(t, 500, 500, 500, 500, 500)
		hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL)) // fails the test if the write failed
		st.Wait()
		bodies, _, ids := hooks.got()
		if len(bodies) != 3 {
			t.Fatalf("%d requests for a change answered 500, want 3", len(bodies))
		}
		if ids[0] != ids[1] || ids[1] != ids[2] {
			t.Fatalf("X-Bobr-Delivery changed between tries: %q", ids)
		}
	})
	t.Run("429", func(t *testing.T) {
		st, _ := hookStore(t, &http.Client{}, nil)
		hooks := newHookReceiver(t, 429, 429, 429)
		hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
		st.Wait()
		if bodies, _, _ := hooks.got(); len(bodies) != 3 {
			t.Fatalf("%d requests for a change answered 429, want 3", len(bodies))
		}
	})
	t.Run("network", func(t *testing.T) {
		var logs bytes.Buffer
		st, _ := hookStore(t, &http.Client{}, slog.New(slog.NewTextHandler(&logs, nil)))
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close() // nothing listens there now

		// hookPut fails the test if the write failed.
		hookPut(t, st, core.KindSettings, "project", hookURL("http://"+addr+"/hook?token=x"))
		st.Wait()
		got := logs.String()
		if !strings.Contains(got, "change webhook: not delivered") || !strings.Contains(got, "host="+addr) || strings.Contains(got, "token") {
			t.Fatalf("the give-up warning, want host=%s and no token:\n%s", addr, got)
		}
	})
}

func TestChangehookRetryAfter(t *testing.T) {
	// retryAfter answers 503 with Retry-After: header once, then 200, and returns the gap between the two requests.
	gap := func(t *testing.T, header string) time.Duration {
		st, _ := hookStore(t, &http.Client{}, nil)
		var mu sync.Mutex
		var times []time.Time
		hooks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			times = append(times, time.Now())
			first := len(times) == 1
			mu.Unlock()
			if first {
				w.Header().Set("Retry-After", header)
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}))
		t.Cleanup(hooks.Close)
		hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
		st.Wait()
		mu.Lock()
		defer mu.Unlock()
		if len(times) != 2 {
			t.Fatalf("%d requests, want 2", len(times))
		}
		return times[1].Sub(times[0])
	}
	if d := gap(t, "1"); d < 900*time.Millisecond {
		t.Fatalf("Retry-After: 1 was followed after %v, want at least 900ms", d)
	}
	// Ten seconds or more is not waited for: the next try comes after the usual wait.
	if d := gap(t, "30"); d < 10*time.Millisecond || d > 900*time.Millisecond {
		t.Fatalf("Retry-After: 30 was followed after %v, want the 10ms wait", d)
	}
}

// hookLog is a slog handler's output, safe to read while it is written.
type hookLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *hookLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *hookLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func TestChangehookMissingSecret(t *testing.T) {
	ctx := context.Background()
	logs := &hookLog{}
	st, box := hookStore(t, &http.Client{}, slog.New(slog.NewTextHandler(logs, nil)))
	hooks := newHookReceiver(t)

	// The secret does not exist.
	hookPut(t, st, core.KindSettings, "project", fmt.Sprintf(`{"change_webhook_url":%q,"webhook_secret_ref":"nope"}`, hooks.URL))
	hookPut(t, st, core.KindGroup, "support", `{}`)
	// The secret exists but was sealed for another name, so it does not open.
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	sealed, _ := box.Seal([]byte("s3cret"), secretbox.SecretAAD("demo", "other"))
	if _, err := st.PutSecret(ctx, "demo", "nope", sealed, audit); err != nil {
		t.Fatal(err)
	}
	hookPut(t, st, core.KindGroup, "billing", `{}`)
	st.Wait()

	if bodies, _, _ := hooks.got(); len(bodies) != 0 {
		t.Fatalf("%d deliveries without the signing secret, want 0", len(bodies))
	}
	out := logs.String()
	if n := strings.Count(out, "signing secret is missing or does not open"); n != 4 || !strings.Contains(out, "secret=nope") ||
		!strings.Contains(out, "project=demo") {
		t.Fatalf("want one warning naming the project and the secret per write, got:\n%s", out)
	}
}

func TestChangehookUnsigned(t *testing.T) {
	st, _ := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t)
	ch := hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	st.Wait()
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	if len(hooks.bodies) != 1 || hooks.ids[0] != fmt.Sprint(ch.ID) {
		t.Fatalf("%d deliveries (ids %q), want change %d once", len(hooks.bodies), hooks.ids, ch.ID)
	}
	if hooks.sigs[0] != "" || hooks.types[0] != "application/json" {
		t.Fatalf("signature %q and Content-Type %q, want none and application/json", hooks.sigs[0], hooks.types[0])
	}
}

func TestChangehookKeysAndSecrets(t *testing.T) {
	ctx := context.Background()
	st, box := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t)
	hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	st.Wait()

	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	caller := core.APIKey{ID: core.NewID(), Project: "demo", Name: "caller", Role: core.RoleCall, Prefix: "bobr_bbbbbbb"}
	if _, err := st.CreateKey(ctx, caller, fmt.Sprintf("%064x", 2), audit); err != nil {
		t.Fatal(err)
	}
	st.Wait()
	if _, _, err := st.RevokeKey(ctx, "demo", caller.ID, audit); err != nil {
		t.Fatal(err)
	}
	st.Wait()
	sealed, _ := box.Seal([]byte("sk-test"), secretbox.SecretAAD("demo", "vendor-key"))
	if _, err := st.PutSecret(ctx, "demo", "vendor-key", sealed, audit); err != nil {
		t.Fatal(err)
	}
	st.Wait()
	// Revoking a revoked key writes nothing, so it sends nothing.
	if _, ch, err := st.RevokeKey(ctx, "demo", caller.ID, audit); err != nil || ch != nil {
		t.Fatalf("revoke again: change %v, err %v", ch, err)
	}
	st.Wait()

	bodies, _, _ := hooks.got()
	want := []string{"settings project", "key caller", "key caller", "secret vendor-key"}
	if len(bodies) != len(want) {
		t.Fatalf("%d deliveries, want %d", len(bodies), len(want))
	}
	for i, b := range bodies {
		var ch core.Change
		if err := json.Unmarshal(b, &ch); err != nil {
			t.Fatal(err)
		}
		if got := string(ch.Kind) + " " + ch.Name; got != want[i] {
			t.Fatalf("delivery %d is %s, want %s", i, got, want[i])
		}
	}
}
