// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// rvChat is a chat call of support.reply, whose model small-1 is routed fake-a, then fake-b.
const rvChat = `{"model":"small-1","messages":[{"role":"user","content":"Where is my order?"}]}`

// tkAudit is the audit of a tenant key write a test makes through the store, as another process's write lands.
var tkAudit = core.Audit{Actor: "admin", ActorKind: "key", Reason: "test"}

// rvWorld is two bobr processes on one database, as two replicas behind one load balancer: srv answers the tenant
// key writes, and other serves the calls. other's registry polls once an hour, so it never reloads during a test:
// only its tenant key check can learn of a write srv made. fake-a takes the operator's key sk-fake-a and the tenant
// keys acme-1, acme-2 and beta-1; fake-b does not answer. tweaks change other's parts after that.
type rvWorld struct {
	srv, other *servertest.Server
	a          *fakevendor.Vendor
}

func startRvWorld(t *testing.T, tweaks ...func(*api.Parts)) *rvWorld {
	t.Helper()
	w := &rvWorld{a: fakevendor.Start(t)}
	w.a.Keys = []string{"acme-1", "acme-2", "beta-1"}
	w.srv = servertest.Start(t, func(p *api.Parts) { p.KeyVerifier = &tkVerifier{} })
	w.srv.RegisterSlice(t, w.a, nil)
	w.other = w.srv.Second(t, append([]func(*api.Parts){func(p *api.Parts) {
		p.Registry = registry.New(p.Store, time.Hour, slog.New(slog.DiscardHandler))
	}}, tweaks...)...)
	return w
}

// setMode sets the mode of tenant's live key for fake-a through srv.
func (w *rvWorld) setMode(t *testing.T, tenant string, mode core.TenantKeyMode) {
	t.Helper()
	if resp, body := tkDo(t, w.srv, "PATCH", tkPath(tenant, "fake-a"), `{"mode":"`+string(mode)+`"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("mode: %d %s", resp.StatusCode, body)
	}
}

// sync loads the project on other now, as its poll would, so it holds what srv wrote.
func (w *rvWorld) sync(t *testing.T) *core.Snapshot {
	t.Helper()
	if err := w.other.Parts.Registry.Refresh(context.Background(), w.srv.Project); err != nil {
		t.Fatal(err)
	}
	snap, err := w.other.Parts.Registry.Snapshot(w.srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// call makes one call of support.reply for tenant on other.
func (w *rvWorld) call(t *testing.T, tenant string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return w.other.Do(t, "POST", "/v1/chat/completions", rvChat,
		append([]string{core.HeaderOperation, "support.reply", core.HeaderTenant, tenant}, header...)...)
}

// wantServed fails the test unless the answer is 200, paid by payer, and fake-a's last request carried key.
func (w *rvWorld) wantServed(t *testing.T, resp *http.Response, body []byte, key, payer string) {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the call: %d %s", resp.StatusCode, body)
	}
	if got := lastAuth(t, w.a); got != "Bearer "+key {
		t.Fatalf("fake-a got %q, want the key %s", got, key)
	}
	if got := resp.Header.Get(core.HeaderPayer); got != payer {
		t.Fatalf("X-Bobr-Payer %q, want %s", got, payer)
	}
}

// A tenant key revoked on one process stops on every other process on the same database from the moment the revoke
// answers, with no wait for a poll: the very next call on the other process does not use the key and goes where the
// route's rules send a call of a tenant with no key for that vendor. A key in fallback mode, and one in exclusive
// mode, move the call to the operator's key; under tenant_keys required the call is refused, as on the process that
// answered the revoke. The other process's snapshot does not move, so only the database can have stopped the key;
// that read also drops it from the other process's memory.
func TestTenantKeyRevokeStopsTheKeyOnEveryProcess(t *testing.T) {
	for _, c := range []struct {
		name     string
		mode     core.TenantKeyMode
		required bool
	}{
		{"fallback", core.KeyModeFallback, false},
		{"exclusive", core.KeyModeExclusive, false},
		{"required", core.KeyModeFallback, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := startRvWorld(t)
			id := tkSet(t, w.srv, "acme", "fake-a", "acme-1").TenantKey.ID
			if c.mode != core.KeyModeFallback {
				w.setMode(t, "acme", c.mode)
			}
			if c.required {
				w.srv.MustCLI(t, "op", "set", "support.reply", "--tenant-keys", "required", "--reason", "test")
			}
			before := w.sync(t)
			if _, ok := before.TenantKeys[id]; !ok {
				t.Fatal("the other process does not hold the key before the revoke")
			}
			resp, body := w.call(t, "acme")
			w.wantServed(t, resp, body, "acme-1", core.PayerTenant)

			resp, body = tkDo(t, w.srv, "DELETE", tkPath("acme", "fake-a"), "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("revoke: %d %s", resp.StatusCode, body)
			}

			// The very next call on the other process, then the one after it.
			for range 2 {
				sent := len(w.a.Requests())
				resp, body := w.call(t, "acme")
				if c.required {
					wantError(t, resp, body, http.StatusBadRequest, core.CodeTenantKeyRequired,
						"operation support.reply requires the tenant's own key, and the tenant has none for fake-a, fake-b")
					if n := len(w.a.Requests()) - sent; n != 0 {
						t.Fatalf("the refused call sent %d requests", n)
					}
					continue
				}
				w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)
				for _, r := range w.a.Requests()[sent:] {
					if auth := r.Header.Get("Authorization"); auth != "Bearer sk-fake-a" {
						t.Fatalf("the call sent %q after the revoke", auth)
					}
				}
			}
			now, err := w.other.Parts.Registry.Snapshot(w.srv.Project)
			if err != nil || now.LastChangeID != before.LastChangeID {
				t.Fatal("the other process reloaded its registry: the test no longer shows that the database stopped the key")
			}
			if _, ok := now.TenantKeys[id]; ok || now.TenantKeyIDs["acme\x00fake-a"] != "" {
				t.Fatal("the read that found the key revoked left it in the other process's memory")
			}
		})
	}
}

// A tenant key replaced on one process is replaced on every other process at once: the very next call there runs on
// the new key, with its mode, never on the old one and never on the operator's key, before the other process has
// reloaded. GET /admin/v1/resolve there answers the new key too.
func TestTenantKeyReplaceReachesEveryProcess(t *testing.T) {
	w := startRvWorld(t)
	first := tkSet(t, w.srv, "acme", "fake-a", "acme-1").TenantKey.ID
	w.setMode(t, "acme", core.KeyModeExclusive)
	before := w.sync(t)
	resp, body := w.call(t, "acme")
	w.wantServed(t, resp, body, "acme-1", core.PayerTenant)

	second := tkSet(t, w.srv, "acme", "fake-a", "acme-2").TenantKey.ID
	sent := len(w.a.Requests())
	resp, body = w.call(t, "acme")
	w.wantServed(t, resp, body, "acme-2", core.PayerTenant)
	if n := len(w.a.Requests()) - sent; n != 1 {
		t.Fatalf("the call sent %d requests; want one, on the new key", n)
	}

	resp, body = w.other.Do(t, "GET", "/admin/v1/resolve?operation=support.reply&tenant=acme", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), second) || strings.Contains(string(body), first) {
		t.Fatalf("resolve on the other process: %d %s", resp.StatusCode, body)
	}
	now, _ := w.other.Parts.Registry.Snapshot(w.srv.Project)
	if now.LastChangeID != before.LastChangeID {
		t.Fatal("the other process reloaded its registry")
	}
	if k, ok := now.TenantKeys[second]; !ok || k.Mode != core.KeyModeExclusive || now.TenantKeyIDs["acme\x00fake-a"] != second {
		t.Fatalf("the other process's memory after the replace: %v", now.TenantKeyIDs)
	}
}

// heldLoads is the other process's store. While hold is set, its next snapshot load reads the database, then waits
// for release before it answers, as a poll that is slow to finish; while down is set, the tenant key check's query
// fails at once, and while noLoads is set, so do snapshot loads. It counts the tenant key check's queries.
type heldLoads struct {
	core.Store
	hold          atomic.Bool
	read, release chan struct{} // read closes once the held load has read the database
	down, noLoads atomic.Bool
	checks        atomic.Int64
}

func (s *heldLoads) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	if s.noLoads.Load() {
		return nil, errors.New("connection refused")
	}
	snap, err := s.Store.LoadSnapshot(ctx, project)
	if s.hold.CompareAndSwap(true, false) {
		close(s.read)
		<-s.release
	}
	return snap, err
}

func (s *heldLoads) TenantKeyStates(ctx context.Context, ids []string) (map[string]core.TenantKeyState, error) {
	s.checks.Add(1)
	if s.down.Load() {
		return nil, errors.New("connection refused")
	}
	return s.Store.TenantKeyStates(ctx, ids)
}

// startHeldWorld is startRvWorld with heldLoads as the other process's store, under its registry too, then tweaks.
// The returned func releases a held load, once; the test's cleanup calls it too, so a test that fails first never
// leaves one waiting.
func startHeldWorld(t *testing.T, tweaks ...func(*api.Parts)) (*rvWorld, *heldLoads, func()) {
	st := &heldLoads{read: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(st.release) })
	t.Cleanup(release)
	w := startRvWorld(t, append([]func(*api.Parts){func(p *api.Parts) {
		st.Store = p.Store
		p.Store = st
		p.Registry = registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	}}, tweaks...)...)
	return w, st, release
}

// landOnAdmit is an admitter that runs land once, before the first attempt on a tenant key after armed is set: a
// test lands a held registry load there, between a call's resolve and its attempt.
type landOnAdmit struct {
	core.Admitter
	land  func() // set before armed
	armed atomic.Bool
}

func (l *landOnAdmit) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	if in.Target.Route.Credential != "" && l.armed.CompareAndSwap(true, false) {
		l.land()
	}
	return l.Admitter.Admit(ctx, in)
}

// A registry load on the other process that read the database just before a replace, and lands after that process's
// tenant key check found the replace, keeps the new key: the tenant's slot holds the new key, with its mode, never
// the old key and never no key. So the tenant's calls keep running on the new key, also while the check cannot reach
// the database: an exclusive tenant's calls never move to the operator's key, and a fallback tenant keeps the
// operator's entries behind its key. A call already resolved on the new key when that load lands still runs on it.
func TestTenantKeyReplaceRacingAReload(t *testing.T) {
	for _, mode := range []core.TenantKeyMode{core.KeyModeExclusive, core.KeyModeFallback} {
		for _, c := range []struct {
			name          string
			down, midCall bool
		}{
			{"the check answers", false, false},
			{"the check fails", true, false},
			{"during a call on the new key", false, true},
		} {
			t.Run(string(mode)+"/"+c.name, func(t *testing.T) {
				adm := &landOnAdmit{}
				w, st, release := startHeldWorld(t, func(p *api.Parts) {
					adm.Admitter = p.Admitter
					p.Admitter = adm
				})
				tkSet(t, w.srv, "acme", "fake-a", "acme-1")
				w.setMode(t, "acme", mode)
				w.sync(t)

				st.hold.Store(true)
				loaded := make(chan error, 1)
				go func() { loaded <- w.other.Parts.Registry.Refresh(context.Background(), w.srv.Project) }()
				<-st.read // the load has read acme-1 as live

				second := tkSet(t, w.srv, "acme", "fake-a", "acme-2").TenantKey.ID
				land := func() {
					release()
					if err := <-loaded; err != nil {
						t.Error(err)
					}
				}
				if c.midCall {
					// The call's check finds the replace and resolves on acme-2; the load lands before the attempt.
					adm.land = land
					adm.armed.Store(true)
				}
				sent := len(w.a.Requests())
				resp, body := w.call(t, "acme")
				w.wantServed(t, resp, body, "acme-2", core.PayerTenant)
				if n := len(w.a.Requests()) - sent; n != 1 {
					t.Fatalf("the call sent %d requests; want one, on the new key", n)
				}
				if c.midCall {
					if adm.armed.Load() {
						t.Fatal("the load did not land during the call")
					}
				} else {
					land()
				}

				now, err := w.other.Parts.Registry.Snapshot(w.srv.Project)
				if err != nil {
					t.Fatal(err)
				}
				if k, ok := now.TenantKeys[second]; !ok || k.Mode != mode || now.TenantKeyIDs["acme\x00fake-a"] != second || len(now.TenantKeys) != 1 {
					t.Fatalf("the other process's memory after the load: keys %v, slots %q", now.TenantKeys, now.TenantKeyIDs)
				}

				st.down.Store(c.down)
				sent = len(w.a.Requests())
				resp, body = w.call(t, "acme")
				w.wantServed(t, resp, body, "acme-2", core.PayerTenant)
				if n := len(w.a.Requests()) - sent; n != 1 {
					t.Fatalf("the next call sent %d requests; want one, on the new key", n)
				}
				want := [][]string{{"fake-a/" + second}}
				if mode == core.KeyModeFallback {
					want = append(want, []string{"fake-a/"}, []string{"fake-b/"})
				}
				resp, body, res := resolveFor(t, w.other, "acme")
				if res == nil || !sameRoute(routeOf(res), want) {
					t.Fatalf("resolve on the other process: %d %s; want the route %v", resp.StatusCode, body, want)
				}
			})
		}
	}
}

// The process that answers a revoke stops using the key even when its reload after the write fails and its tenant key
// check cannot reach the database: the revoke drops the key from its memory first.
func TestTenantKeyRevokeHereWhenTheReloadFails(t *testing.T) {
	w, st, _ := startHeldWorld(t)
	tkSet(t, w.srv, "acme", "fake-a", "acme-1")
	w.sync(t)
	st.noLoads.Store(true)
	st.down.Store(true)
	resp, body := tkDo(t, w.other, "DELETE", tkPath("acme", "fake-a"), "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "the registry reload failed") {
		t.Fatalf("revoke: %d %s; want 200 with the reload's warning", resp.StatusCode, body)
	}
	resp, body = w.call(t, "acme")
	w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)
}

// The process that answers a replace runs the tenant's next call on the new key, with the old key's mode, even when
// its reload after the write fails and its tenant key check cannot reach the database: the replace drops the old key
// from its memory first, with the new key in its place, as a revoke does.
func TestTenantKeyReplaceHereWhenTheReloadFails(t *testing.T) {
	w, st, _ := startHeldWorld(t)
	first := tkSet(t, w.srv, "acme", "fake-a", "acme-1").TenantKey.ID
	w.setMode(t, "acme", core.KeyModeExclusive)
	w.sync(t)
	st.noLoads.Store(true)
	st.down.Store(true)
	resp, body := tkDo(t, w.other, "PUT", tkPath("acme", "fake-a"), `{"key":"acme-2"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "the registry reload failed") {
		t.Fatalf("replace: %d %s; want 200 with the reload's warning", resp.StatusCode, body)
	}
	second := tkDecode[tkWrite](t, body).TenantKey.ID
	resp, body = w.call(t, "acme")
	w.wantServed(t, resp, body, "acme-2", core.PayerTenant)
	now, _ := w.other.Parts.Registry.Snapshot(w.srv.Project)
	if _, ok := now.TenantKeys[first]; ok || now.TenantKeys[second].Mode != core.KeyModeExclusive || now.TenantKeyIDs["acme\x00fake-a"] != second {
		t.Fatalf("the answering process's memory after the replace: keys %v, slots %q", now.TenantKeys, now.TenantKeyIDs)
	}
}

// A call that does not run on a tenant key makes no tenant key check query: no tenant, a tenant with no key, a tenant
// whose key is for a vendor the route does not use, and an operation with tenant_keys off. A call on a tenant key
// makes one.
func TestTenantKeyCheckOnlyForCallsOnTenantKeys(t *testing.T) {
	w, st, _ := startHeldWorld(t)
	w.srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", "http://127.0.0.1:9")
	tkSet(t, w.srv, "acme", "fake-a", "acme-1")
	tkSet(t, w.srv, "beta", "fake-c", "beta-c") // small-1 routes fake-a, then fake-b: never fake-c
	w.sync(t)
	for _, tenant := range []string{"", "gamma", "beta"} {
		resp, body := w.call(t, tenant)
		w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)
	}
	if n := st.checks.Load(); n != 0 {
		t.Fatalf("calls on the operator's key made %d tenant key check queries", n)
	}
	resp, body := w.call(t, "acme")
	w.wantServed(t, resp, body, "acme-1", core.PayerTenant)
	if n := st.checks.Load(); n != 1 {
		t.Fatalf("a call on a tenant key made %d tenant key check queries; want 1", n)
	}

	w.srv.MustCLI(t, "op", "set", "support.reply", "--tenant-keys", "off", "--reason", "test")
	w.sync(t)
	resp, body = w.call(t, "acme")
	w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)
	if n := st.checks.Load(); n != 1 {
		t.Fatalf("a call with tenant_keys off made %d more tenant key check queries", n-1)
	}
}

// tenantKeysDown is a store whose TenantKeyStates, the tenant key check's query, fails at once while down is set, as
// a database the process cannot reach does. It counts the calls and remembers the deadline of the last one's context.
type tenantKeysDown struct {
	core.Store
	down  atomic.Bool
	calls atomic.Int64

	mu       sync.Mutex
	deadline time.Time
}

func (s *tenantKeysDown) TenantKeyStates(ctx context.Context, ids []string) (map[string]core.TenantKeyState, error) {
	s.calls.Add(1)
	d, _ := ctx.Deadline()
	s.mu.Lock()
	s.deadline = d
	s.mu.Unlock()
	if s.down.Load() {
		return nil, errors.New("connection refused")
	}
	return s.Store.TenantKeyStates(ctx, ids)
}

// While the database does not answer the tenant key check, a call runs on the tenant keys the process holds, so an
// outage does not stop calls; a key the process has already found revoked is never used again, and costs no lookup.
// The check waits at most a second for the database, pauses its lookups after one fails, and warns once.
func TestTenantKeyCheckWhenTheDatabaseIsDown(t *testing.T) {
	log := servertest.CaptureLog(t)
	var keys *tenantKeysDown
	a := fakevendor.Start(t)
	a.Keys = []string{"acme-1", "beta-1"}
	srv := servertest.Start(t, func(p *api.Parts) {
		keys = &tenantKeysDown{Store: p.Store}
		p.Store = keys
		p.Registry = registry.New(p.Store, time.Hour, slog.New(slog.DiscardHandler))
		p.KeyVerifier = &tkVerifier{}
	})
	srv.RegisterSlice(t, a, nil)
	w := &rvWorld{srv: srv, other: srv, a: a}
	tkSet(t, srv, "acme", "fake-a", "acme-1")
	tkSet(t, srv, "beta", "fake-a", "beta-1")
	resp, body := w.call(t, "acme")
	w.wantServed(t, resp, body, "acme-1", core.PayerTenant)

	// Revoked in the database only, as another process's revoke is: this process still holds the key.
	if _, _, err := srv.Store.RevokeTenantKey(context.Background(), srv.Project, "acme", "fake-a", tkAudit); err != nil {
		t.Fatal(err)
	}
	resp, body = w.call(t, "acme")
	w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)

	keys.down.Store(true)
	calls := keys.calls.Load()
	resp, body = w.call(t, "acme")
	w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)
	if n := keys.calls.Load() - calls; n != 0 {
		t.Fatalf("a call on a key the process found revoked made %d lookups; want none", n)
	}

	// The limit of an outage: beta's key, revoked on another process while this one cannot check it, still serves here.
	if _, _, err := srv.Store.RevokeTenantKey(context.Background(), srv.Project, "beta", "fake-a", tkAudit); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		resp, body = w.call(t, "beta")
		w.wantServed(t, resp, body, "beta-1", core.PayerTenant)
	}
	if n := keys.calls.Load() - calls; n != 1 {
		t.Fatalf("%d lookups with the database down; want one, then a pause", n)
	}
	keys.mu.Lock()
	deadline := keys.deadline
	keys.mu.Unlock()
	if left := time.Until(deadline); deadline.IsZero() || left > time.Second {
		t.Fatalf("the tenant key check's deadline is %v away; want at most a second", left)
	}
	const warning = "tenant key check: the database did not answer"
	if n := strings.Count(log.String(), warning); n != 1 {
		t.Fatalf("the warning is logged %d times; want once:\n%s", n, log)
	}
	resp, body = w.call(t, "acme")
	w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)
}

// revokeOnAdmit is an admitter that, before the first attempt on a tenant key, has the process learn that the key
// was revoked, as a revoke it answers, another call's tenant key check, or a poll would tell it.
type revokeOnAdmit struct {
	core.Admitter
	srv  **servertest.Server
	done atomic.Bool
}

func (r *revokeOnAdmit) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	if in.Target.Route.Credential != "" && r.done.CompareAndSwap(false, true) {
		srv := *r.srv
		if _, _, err := srv.Store.RevokeTenantKey(ctx, srv.Project, in.Tenant, in.Target.Vendor, tkAudit); err != nil {
			panic(err)
		}
		if err := srv.Parts.Registry.Refresh(ctx, srv.Project); err != nil {
			panic(err)
		}
	}
	return r.Admitter.Admit(ctx, in)
}

// A call already past its tenant key check when the key is revoked sends nothing on the key once the process knows
// of the revoke: that attempt fails with server_error, "bobr: the tenant key was revoked", and the call follows the
// key's mode, as the call resolved it. A fallback key moves it to the operator's key; an exclusive key ends it, with
// nothing sent, since the resolve left the operator's entries out.
func TestTenantKeyRevokedDuringACallIsNotSent(t *testing.T) {
	for _, mode := range []core.TenantKeyMode{core.KeyModeFallback, core.KeyModeExclusive} {
		t.Run(string(mode), func(t *testing.T) {
			var srv *servertest.Server
			a := fakevendor.Start(t)
			a.Keys = []string{"acme-1"}
			srv = servertest.Start(t, func(p *api.Parts) {
				p.Admitter = &revokeOnAdmit{Admitter: p.Admitter, srv: &srv}
				p.KeyVerifier = &tkVerifier{}
			})
			srv.RegisterSlice(t, a, nil)
			w := &rvWorld{srv: srv, other: srv, a: a}
			tkSet(t, srv, "acme", "fake-a", "acme-1")
			if mode != core.KeyModeFallback {
				w.setMode(t, "acme", mode)
			}

			resp, body := w.call(t, "acme", core.HeaderAttempts, "1")
			if mode == core.KeyModeExclusive {
				if resp.StatusCode < 500 || !strings.Contains(string(body), "the tenant key was revoked") || len(a.Requests()) != 0 {
					t.Fatalf("answer %d %s with %d requests sent; want a server error that says the key was revoked, with nothing sent",
						resp.StatusCode, body, len(a.Requests()))
				}
				return
			}
			w.wantServed(t, resp, body, "sk-fake-a", core.PayerOperator)
			if n := len(a.Requests()); n != 1 {
				t.Fatalf("fake-a got %d requests; want one, on the operator's key", n)
			}
			attempts := attemptsOf(t, resp)
			if len(attempts) != 2 || attempts[0]["payer"] != core.PayerTenant || attempts[0]["error_kind"] != string(core.ErrServer) ||
				attempts[1]["payer"] != core.PayerOperator || attempts[1]["status"] != "ok" {
				t.Fatalf("attempts %v", attempts)
			}
		})
	}
}

// BenchmarkTenantKeyCheck measures what the tenant key check adds to a call. call: one chat call in process, without
// the network to bobr, on a fake vendor, on the operator's key (no check) and on a tenant key (one check). resolve:
// the resolve alone, without the check; check: the resolve with it (resolveLive), one at a time and then at least
// 64 at once, whose checks share queries. On the operator's key the check makes no lookup.
func BenchmarkTenantKeyCheck(b *testing.B) {
	a := fakevendor.Start(b)
	a.Keys = []string{"acme-1"}
	srv := servertest.Start(b, func(p *api.Parts) { p.KeyVerifier = &tkVerifier{} })
	srv.RegisterSlice(b, a, nil)
	resp, body := srv.Do(b, "PUT", tkPath("acme", "fake-a"), `{"key":"acme-1"}`, core.HeaderReason, "bench")
	if resp.StatusCode != http.StatusOK {
		b.Fatalf("set: %d %s", resp.StatusCode, body)
	}
	call := func(tenant string) int {
		req, _ := http.NewRequest("POST", "/v1/chat/completions", strings.NewReader(rvChat))
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		req.Header.Set(core.HeaderOperation, "support.reply")
		req.Header.Set(core.HeaderTenant, tenant)
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		return rec.Code
	}
	checker := api.New(srv.Parts) // its own tenant key check
	ctx := context.Background()
	snap, err := srv.Parts.Registry.Snapshot(srv.Project)
	if err != nil {
		b.Fatal(err)
	}
	input := func(tenant string) core.ResolveInput {
		return core.ResolveInput{Project: srv.Project, Operation: "support.reply", Type: core.TypeChat, Tenant: tenant}
	}
	onKey := func(res *core.Resolved) bool { return res.Model.Route[0].Vendors[0].Credential != "" }
	for _, c := range []struct{ name, tenant string }{{"operator-key", "nobody"}, {"tenant-key", "acme"}} {
		b.Run("call/"+c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if got := call(c.tenant); got != http.StatusOK {
					b.Fatalf("status %d", got)
				}
			}
		})
		b.Run("resolve/"+c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if res, err := srv.Parts.Resolver.Resolve(ctx, snap, input(c.tenant)); err != nil || onKey(res) != (c.tenant == "acme") {
					b.Fatalf("resolve: %v", err)
				}
			}
		})
		b.Run("check/"+c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if res, err := api.ResolveLive(checker, ctx, snap, input(c.tenant)); err != nil || onKey(res) != (c.tenant == "acme") {
					b.Fatalf("resolve: %v", err)
				}
			}
		})
	}
	b.Run("check/tenant-key-parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.SetParallelism(max(1, 64/runtime.GOMAXPROCS(0)))
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if res, err := api.ResolveLive(checker, ctx, snap, input("acme")); err != nil || !onKey(res) {
					b.Errorf("resolve: %v", err) // never Fatal off the benchmark's goroutine
					return
				}
			}
		})
	})
}
