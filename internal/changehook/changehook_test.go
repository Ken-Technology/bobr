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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/store"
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

// hookDB is a fresh database with project demo, and a secret box.
func hookDB(t *testing.T) (*store.PG, core.SecretBox) {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	box, err := secretbox.New(key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	pg := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_aaaaaaa"}
	if _, err := pg.CreateProject(context.Background(), "demo", admin, fmt.Sprintf("%064x", 1), false); err != nil {
		t.Fatal(err)
	}
	return pg, box
}

// hookWrap wraps st with a backoff of 10 ms doubling up to 50 ms.
func hookWrap(st core.Store, box core.SecretBox, client *http.Client, log *slog.Logger) *Store {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := Wrap(st, box, client, log)
	s.backoffBase, s.backoffCap = 10*time.Millisecond, 50*time.Millisecond
	return s
}

// hookStore is a wrapped store on a fresh database with project demo, its project creation already
// handled, so the webhook a test sets sends only what the test writes after it.
func hookStore(t *testing.T, client *http.Client, log *slog.Logger) (*Store, core.SecretBox) {
	t.Helper()
	pg, box := hookDB(t)
	st := hookWrap(pg, box, client, log)
	st.Wait()
	return st, box
}

// run runs st's delivery loop until the test ends, or until the returned stop is called.
func run(t *testing.T, st *Store) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); st.Run(ctx) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-done }) }
	t.Cleanup(stop)
	return stop
}

// eventually fails the test when cond is not true within 5 seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 5 seconds: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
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

// distinct is ids with each run of one id cut to one: a change tried again shows once.
func distinct(ids []string) []string { return slices.Compact(slices.Clone(ids)) }

func idsOf(changes ...*core.Change) []string {
	var out []string
	for _, ch := range changes {
		out = append(out, fmt.Sprint(ch.ID))
	}
	return out
}

func TestChangehook(t *testing.T) {
	ctx := context.Background()
	st, box := hookStore(t, &http.Client{}, nil)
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

	// A secret and the settings that name it. The settings are read when the changes are sent, so the
	// secret's change, made just before, goes with the settings change, both signed.
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	sealed, _ := box.Seal([]byte("s3cret"), secretbox.SecretAAD("demo", "hook-secret"))
	secretCh, err := st.PutSecret(ctx, "demo", "hook-secret", sealed, audit)
	if err != nil {
		t.Fatal(err)
	}
	settings := put(core.KindSettings, "project",
		fmt.Sprintf(`{"change_webhook_url":%q,"webhook_secret_ref":"hook-secret"}`, hooks.URL), false)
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
	// The secret's change was answered 503 once, then delivered after the backoff: 5 requests for 4 changes,
	// and both tries of the secret's change carry its id in X-Bobr-Delivery.
	wantIDs := []int64{secretCh.ID, secretCh.ID, settings.ID, many[0].ID, many[1].ID}
	eventually(t, "5 deliveries", func() bool {
		st.Wait()
		bodies, _, _ := hooks.got()
		return len(bodies) >= len(wantIDs)
	})
	bodies, sigs, ids := hooks.got()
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

// TestDeliversAfterReceiverRecovers: a receiver that fails for a while gets every change once it answers
// 2xx, in change order, with none missing.
func TestDeliversAfterReceiverRecovers(t *testing.T) {
	st, _ := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t, 503, 503, 503, 503, 503)
	run(t, st)
	settings := hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	a := hookPut(t, st, core.KindGroup, "a", `{}`)
	b := hookPut(t, st, core.KindGroup, "b", `{}`)
	c := hookPut(t, st, core.KindGroup, "c", `{}`)
	want := idsOf(settings, a, b, c)
	eventually(t, "every change delivered", func() bool {
		_, _, ids := hooks.got()
		return len(ids) >= 5+len(want)
	})
	_, _, ids := hooks.got()
	if len(ids) != 5+len(want) || !slices.Equal(distinct(ids), want) {
		t.Fatalf("X-Bobr-Delivery in order: %q, want 5 failed tries of %s, then %q", ids, want[0], want)
	}
}

// TestResumesAfterRestart: changes a stopped process could not deliver are sent by the next one.
func TestResumesAfterRestart(t *testing.T) {
	pg, box := hookDB(t)
	var mu sync.Mutex
	up := false
	var ids []string
	hooks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !up {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		ids = append(ids, r.Header.Get(HeaderDelivery))
	}))
	defer hooks.Close()

	first := hookWrap(pg, box, &http.Client{}, nil)
	first.Wait() // the project's creation, skipped
	stop := run(t, first)
	settings := hookPut(t, first, core.KindSettings, "project", hookURL(hooks.URL))
	group := hookPut(t, first, core.KindGroup, "support", `{}`)
	time.Sleep(100 * time.Millisecond) // a few failed tries
	stop()

	mu.Lock()
	up = true
	mu.Unlock()
	second := hookWrap(pg, box, &http.Client{}, nil)
	run(t, second)
	want := idsOf(settings, group)
	eventually(t, "both changes delivered after the restart", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ids) >= len(want)
	})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(ids, want) {
		t.Fatalf("delivered %q, want %q", ids, want)
	}
}

// TestTwoProcessesDeliverOnce: two processes on one database deliver each change once between them.
func TestTwoProcessesDeliverOnce(t *testing.T) {
	ctx := context.Background()
	u := testdb.New(t)
	open := func() *store.PG {
		pg, err := store.Open(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pg.Close)
		return pg
	}
	pg1, pg2 := open(), open()
	key := make([]byte, 32)
	rand.Read(key)
	box, err := secretbox.New(key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_aaaaaaa"}
	if _, err := pg1.CreateProject(ctx, "demo", admin, fmt.Sprintf("%064x", 1), false); err != nil {
		t.Fatal(err)
	}
	hooks := newHookReceiver(t)
	one, two := hookWrap(pg1, box, &http.Client{}, nil), hookWrap(pg2, box, &http.Client{}, nil)
	one.Wait()
	run(t, one)
	run(t, two)

	want := idsOf(hookPut(t, one, core.KindSettings, "project", hookURL(hooks.URL)))
	for i := range 10 {
		w := one
		if i%2 == 1 {
			w = two
		}
		want = append(want, idsOf(hookPut(t, w, core.KindGroup, fmt.Sprintf("g%d", i), `{}`))...)
	}
	eventually(t, "every change delivered", func() bool {
		_, _, ids := hooks.got()
		return len(ids) >= len(want)
	})
	one.Wait()
	two.Wait()
	time.Sleep(50 * time.Millisecond) // a repeat in flight would land now
	if _, _, ids := hooks.got(); !slices.Equal(ids, want) {
		t.Fatalf("delivered %q, want each of %q once, in order", ids, want)
	}
}

// TestLargeWriteIsNotHeldPerBatch: 200 changes, ten batches, reach the receiver within 3 seconds, in
// order. A one-second wait between batches would take about eight.
func TestLargeWriteIsNotHeldPerBatch(t *testing.T) {
	st, _ := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t)
	want := idsOf(hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL)))
	puts := make([]core.PutObject, 10*batch-1)
	for i := range puts {
		puts[i] = core.PutObject{Project: "demo", Kind: core.KindGroup, Name: fmt.Sprintf("g%d", i), Spec: json.RawMessage(`{}`),
			Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	_, changes, err := st.PutMany(context.Background(), puts)
	if err != nil {
		t.Fatal(err)
	}
	for i := range changes {
		want = append(want, idsOf(&changes[i])...)
	}

	start := time.Now()
	run(t, st)
	for {
		_, _, ids := hooks.got()
		if len(ids) >= len(want) {
			if !slices.Equal(ids, want) {
				t.Fatalf("delivered %d changes out of order or repeated, want each of %d once", len(ids), len(want))
			}
			break
		}
		if time.Since(start) > 3*time.Second {
			t.Fatalf("%d of %d changes delivered after 3 seconds", len(ids), len(want))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestNoURLSkips: changes made while no webhook URL is set are never sent; the change that sets it is.
func TestNoURLSkips(t *testing.T) {
	st, _ := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t)
	hookPut(t, st, core.KindGroup, "a", `{}`)
	hookPut(t, st, core.KindSettings, "project", `{}`) // settings with no URL
	hookPut(t, st, core.KindGroup, "b", `{}`)
	st.Wait()
	set := hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	last := hookPut(t, st, core.KindGroup, "c", `{}`)
	st.Wait()
	if _, _, ids := hooks.got(); !slices.Equal(ids, idsOf(set, last)) {
		t.Fatalf("delivered %q, want %q", ids, idsOf(set, last))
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

// TestRetryWarningNamesHostOnly: the warning names the host, never the URL's token, and comes at most
// once a minute per project however often the delivery fails.
func TestRetryWarningNamesHostOnly(t *testing.T) {
	logs := &hookLog{}
	st, _ := hookStore(t, &http.Client{}, slog.New(slog.NewTextHandler(logs, nil)))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens there now

	run(t, st)
	hookPut(t, st, core.KindSettings, "project", hookURL("http://"+addr+"/hook?token=x"))
	eventually(t, "a warning", func() bool { return strings.Contains(logs.String(), "change webhook: not delivered; will retry") })
	time.Sleep(200 * time.Millisecond) // with a 10 to 50 ms backoff, many more tries fail meanwhile
	got := logs.String()
	if n := strings.Count(got, "change webhook: not delivered; will retry"); n != 1 || !strings.Contains(got, "host="+addr) ||
		!strings.Contains(got, "project=demo") || strings.Contains(got, "token") {
		t.Fatalf("want one warning with host=%s and project=demo, and no token, got %d:\n%s", addr, n, got)
	}
}

// TestRetriesEveryFailure: a 4xx, a 429, a 5xx and a redirect are each tried again, with the same
// X-Bobr-Delivery, until a 2xx; a redirect is never followed.
func TestRetriesEveryFailure(t *testing.T) {
	st, _ := hookStore(t, outbound.NewClient(false), nil)
	target := newHookReceiver(t)
	var mu sync.Mutex
	var codes []int
	var ids []string
	answers := []int{400, 429, 500, 302}
	hooks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		ids = append(ids, r.Header.Get(HeaderDelivery))
		code := 200
		if n := len(codes); n < len(answers) {
			code = answers[n]
		}
		codes = append(codes, code)
		if code == 302 {
			http.Redirect(w, r, target.URL, code)
			return
		}
		w.WriteHeader(code)
	}))
	defer hooks.Close()
	run(t, st)
	ch := hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	eventually(t, "a 2xx", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(codes) == len(answers)+1
	})
	st.Wait()
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(codes, []int{400, 429, 500, 302, 200}) || !slices.Equal(distinct(ids), idsOf(ch)) {
		t.Fatalf("answers %v with X-Bobr-Delivery %q, want each failure tried again with %d", codes, ids, ch.ID)
	}
	if bodies, _, _ := target.got(); len(bodies) != 0 {
		t.Fatalf("%d requests at the redirect's Location, want 0", len(bodies))
	}
}

// TestChangehookMissingSecret: while the signing secret is missing or does not open, nothing is sent
// and nothing is skipped; once an admin fixes it, every change held meanwhile goes out, signed.
func TestChangehookMissingSecret(t *testing.T) {
	ctx := context.Background()
	logs := &hookLog{}
	st, box := hookStore(t, &http.Client{}, slog.New(slog.NewTextHandler(logs, nil)))
	hooks := newHookReceiver(t)
	run(t, st)

	// The secret does not exist.
	settings := hookPut(t, st, core.KindSettings, "project", fmt.Sprintf(`{"change_webhook_url":%q,"webhook_secret_ref":"nope"}`, hooks.URL))
	group := hookPut(t, st, core.KindGroup, "support", `{}`)
	eventually(t, "the warning", func() bool { return strings.Contains(logs.String(), "signing secret is missing or does not open") })
	// The secret exists but was sealed for another name, so it does not open.
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	sealed, _ := box.Seal([]byte("s3cret"), secretbox.SecretAAD("demo", "other"))
	wrong, err := st.PutSecret(ctx, "demo", "nope", sealed, audit)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // a few more tries
	if bodies, _, _ := hooks.got(); len(bodies) != 0 {
		t.Fatalf("%d deliveries without the signing secret, want 0", len(bodies))
	}
	out := logs.String()
	if n := strings.Count(out, "signing secret is missing or does not open"); n != 1 || !strings.Contains(out, "secret=nope") ||
		!strings.Contains(out, "project=demo") {
		t.Fatalf("want one warning naming the project and the secret, got %d:\n%s", n, out)
	}

	// Fixed: everything held is sent, in order, signed with the secret.
	sealed, _ = box.Seal([]byte("s3cret"), secretbox.SecretAAD("demo", "nope"))
	fixed, err := st.PutSecret(ctx, "demo", "nope", sealed, audit)
	if err != nil {
		t.Fatal(err)
	}
	want := idsOf(settings, group, wrong, fixed)
	eventually(t, "the held changes", func() bool {
		_, _, ids := hooks.got()
		return len(ids) >= len(want)
	})
	bodies, sigs, ids := hooks.got()
	if !slices.Equal(ids, want) {
		t.Fatalf("delivered %q, want %q", ids, want)
	}
	for i, b := range bodies {
		if sigs[i] != Sign([]byte("s3cret"), b) {
			t.Fatalf("delivery %d: signature %q", i, sigs[i])
		}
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

// TestChangehookKeyBatches: revoking many keys and changing the role of many send each change, in order, and a dry
// run sends nothing.
func TestChangehookKeyBatches(t *testing.T) {
	ctx := context.Background()
	st, _ := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t)
	hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	st.Wait()

	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	var ids []string
	for i, name := range []string{"bot-1", "bot-2"} {
		key := core.APIKey{ID: core.NewID(), Project: "demo", Name: name, Role: core.RoleChange, Prefix: "bobr_" + name}
		if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 10+i), audit); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, key.ID)
	}
	st.Wait()
	if _, _, changes, err := st.UpdateKeyRoles(ctx, "demo", ids, core.RoleRead, audit, true); err != nil || len(changes) != 2 {
		t.Fatalf("dry run: %+v %v", changes, err)
	}
	st.Wait()
	if _, _, _, err := st.UpdateKeyRoles(ctx, "demo", ids, core.RoleRead, audit, false); err != nil {
		t.Fatal(err)
	}
	st.Wait()
	if _, _, _, err := st.RevokeKeys(ctx, "demo", ids, audit, false); err != nil {
		t.Fatal(err)
	}
	st.Wait()

	bodies, _, _ := hooks.got()
	want := []string{"settings project", "key bot-1", "key bot-2", "key bot-1 read", "key bot-2 read", "key bot-1 revoke", "key bot-2 revoke"}
	if len(bodies) != len(want) {
		t.Fatalf("%d deliveries, want %d", len(bodies), len(want))
	}
	for i, b := range bodies {
		var ch core.Change
		if err := json.Unmarshal(b, &ch); err != nil {
			t.Fatal(err)
		}
		got := string(ch.Kind) + " " + ch.Name
		switch {
		case i >= 5 && ch.After == nil:
			got += " revoke"
		case i >= 3 && strings.Contains(string(ch.After), `"role":"read"`):
			got += " read"
		}
		if got != want[i] {
			t.Fatalf("delivery %d is %s, want %s", i, got, want[i])
		}
		if i >= 3 && ch.ChangeSet == nil {
			t.Fatalf("delivery %d has no change set", i)
		}
	}
}

// TestChangehookKeyRename: a key rename sends its change under the new name, with the old one in renamed_from, and
// a dry run sends nothing.
func TestChangehookKeyRename(t *testing.T) {
	ctx := context.Background()
	st, _ := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t)
	hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	st.Wait()

	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	key := core.APIKey{ID: core.NewID(), Project: "demo", Name: "bot-1", Role: core.RoleCall, Prefix: "bobr_bot-1"}
	if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 30), audit); err != nil {
		t.Fatal(err)
	}
	st.Wait()
	if _, _, changes, err := st.RenameKey(ctx, "demo", key.ID, "bot-2", audit, true); err != nil || len(changes) != 1 || changes[0].ID != 0 {
		t.Fatalf("dry run: %+v %v", changes, err)
	}
	st.Wait()
	if _, _, _, err := st.RenameKey(ctx, "demo", key.ID, "bot-2", audit, false); err != nil {
		t.Fatal(err)
	}
	st.Wait()

	bodies, _, _ := hooks.got()
	want := []string{"settings project ", "key bot-1 ", "key bot-2 bot-1"}
	if len(bodies) != len(want) {
		t.Fatalf("%d deliveries, want %d", len(bodies), len(want))
	}
	for i, b := range bodies {
		var ch core.Change
		if err := json.Unmarshal(b, &ch); err != nil {
			t.Fatal(err)
		}
		if got := string(ch.Kind) + " " + ch.Name + " " + ch.RenamedFrom; got != want[i] {
			t.Fatalf("delivery %d is %q, want %q", i, got, want[i])
		}
	}
}

// keyBatchStore answers both key batches and a key rename with the changes it is given.
type keyBatchStore struct {
	core.Store
	changes []core.Change
}

func (k keyBatchStore) RevokeKeys(context.Context, string, []string, core.Audit, bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
	return nil, nil, k.changes, nil
}

func (k keyBatchStore) UpdateKeyRoles(context.Context, string, []string, core.Role4Key, core.Audit, bool) (*core.ChangeSet, []core.APIKey, []core.Change, error) {
	return nil, nil, k.changes, nil
}

func (k keyBatchStore) RenameKey(context.Context, string, string, string, core.Audit, bool) (*core.ChangeSet, *core.APIKey, []core.Change, error) {
	return nil, nil, k.changes, nil
}

// TestKeyBatchesWakeDelivery: a key batch or a key rename that wrote a change wakes the delivery right away; a dry
// run, whose changes have ID 0, and a batch that changed nothing do not.
func TestKeyBatchesWakeDelivery(t *testing.T) {
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	for _, c := range []struct {
		name    string
		changes []core.Change
		wake    bool
	}{
		{"written", []core.Change{{ID: 7, Kind: core.KindKey, Name: "bot-1"}, {ID: 8, Kind: core.KindKey, Name: "bot-2"}}, true},
		{"dry run", []core.Change{{Kind: core.KindKey, Name: "bot-1"}, {Kind: core.KindKey, Name: "bot-2"}}, false},
		{"nothing changed", []core.Change{}, false},
	} {
		st := hookWrap(keyBatchStore{changes: c.changes}, nil, &http.Client{}, nil)
		for op, call := range map[string]func() error{
			"revoke": func() error {
				_, _, _, err := st.RevokeKeys(context.Background(), "demo", []string{"k1", "k2"}, audit, false)
				return err
			},
			"set role": func() error {
				_, _, _, err := st.UpdateKeyRoles(context.Background(), "demo", []string{"k1", "k2"}, core.RoleRead, audit, false)
				return err
			},
			"rename": func() error {
				_, _, _, err := st.RenameKey(context.Background(), "demo", "k1", "bot-3", audit, false)
				return err
			},
		} {
			if err := call(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-st.poke:
				if !c.wake {
					t.Errorf("%s, %s: woke the delivery with no change written", c.name, op)
				}
			default:
				if c.wake {
					t.Errorf("%s, %s: wrote changes but did not wake the delivery", c.name, op)
				}
			}
		}
	}
}

// purgeStore answers a cache purge with the change row it is given.
type purgeStore struct {
	core.Store
	change *core.Change
}

func (p purgeStore) PurgeCacheEntries(context.Context, string, core.CachePurgeFilter, bool, core.Audit) (int64, *core.Change, error) {
	return 3, p.change, nil
}

// TestPurgeWakesDelivery: a cache purge that writes a change row wakes the delivery right away, as every
// other audited write does, instead of waiting for the once-a-second pass. A dry run writes none.
func TestPurgeWakesDelivery(t *testing.T) {
	for _, c := range []struct {
		name   string
		change *core.Change
		wake   bool
	}{
		{"purge", &core.Change{ID: 9, Project: "demo", Kind: core.KindCache, Name: "all"}, true},
		{"dry run", nil, false},
	} {
		st := hookWrap(purgeStore{change: c.change}, nil, &http.Client{}, nil)
		deleted, ch, err := st.PurgeCacheEntries(context.Background(), "demo", core.CachePurgeFilter{All: true}, c.change == nil,
			core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"})
		if err != nil || deleted != 3 || ch != c.change {
			t.Fatalf("%s: deleted %d, change %v, err %v; want what the store answered", c.name, deleted, ch, err)
		}
		select {
		case <-st.poke:
			if !c.wake {
				t.Errorf("%s: woke the delivery with no change row", c.name)
			}
		default:
			if c.wake {
				t.Errorf("%s: wrote change %d but did not wake the delivery", c.name, c.change.ID)
			}
		}
	}
}

// TestChangehookCachePurge: the change row a real purge writes reaches the change webhook like any other, and
// a dry run sends nothing.
func TestChangehookCachePurge(t *testing.T) {
	ctx := context.Background()
	st, _ := hookStore(t, &http.Client{}, nil)
	hooks := newHookReceiver(t)
	hookPut(t, st, core.KindSettings, "project", hookURL(hooks.URL))
	st.Wait()
	at := time.Now().UTC()
	entry := core.CacheEntry{Key: bytes.Repeat([]byte{1}, 32), BaseKey: bytes.Repeat([]byte{2}, 32), Project: "demo",
		Scope: core.CacheScopeOfTenant("t1"), Operation: "support.reply", Variant: "default", Answer: []byte("sealed"),
		SizeBytes: 6, SourceCallID: core.NewID(), Vendor: "fake-a", VendorModel: "small-1", CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{entry}); err != nil {
		t.Fatal(err)
	}
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}

	if n, ch, err := st.PurgeCacheEntries(ctx, "demo", core.CachePurgeFilter{All: true}, true, audit); err != nil || n != 1 || ch != nil {
		t.Fatalf("dry run: %d, change %v, %v", n, ch, err)
	}
	st.Wait()
	n, ch, err := st.PurgeCacheEntries(ctx, "demo", core.CachePurgeFilter{All: true}, false, audit)
	if err != nil || n != 1 || ch == nil || ch.ID == 0 {
		t.Fatalf("purge: %d, change %v, %v", n, ch, err)
	}
	st.Wait()

	bodies, _, _ := hooks.got()
	// The first delivery is the settings write that set the webhook.
	if len(bodies) != 2 {
		t.Fatalf("%d deliveries, want the settings write and the purge", len(bodies))
	}
	var got core.Change
	if err := json.Unmarshal(bodies[1], &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != ch.ID || got.Kind != core.KindCache || got.Name != "all" || got.Reason != "test" {
		t.Fatalf("delivered %+v, want change %d of kind cache", got, ch.ID)
	}
}

func TestBackoff(t *testing.T) {
	s := Wrap(nil, nil, nil, nil)
	for tries, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		if got := s.backoff(tries); got != want {
			t.Fatalf("backoff(%d) = %v, want %v", tries, got, want)
		}
	}
	if got := s.backoff(9); got != 5*time.Minute {
		t.Fatalf("backoff(9) = %v, want the 5-minute cap", got)
	}
	if got := s.backoff(1000); got != 5*time.Minute {
		t.Fatalf("backoff(1000) = %v, want the 5-minute cap", got)
	}
}
