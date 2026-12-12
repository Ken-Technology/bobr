// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Tenant key ids, "tk_" and 26 letters, one per tenant: a tenant holds one live key per vendor.
const (
	byokKeyAcme  = "tk_abcdefghijklmnopqrstuvwxyz"
	byokKeyBeta  = "tk_bcdefghijklmnopqrstuvwxyza"
	byokKeyGamma = "tk_cdefghijklmnopqrstuvwxyzab"
	byokKeyGone  = "tk_zzzzzzzzzzzzzzzzzzzzzzzzzz" // never stored
)

const (
	byokChat   = `{"model":"byok-1","messages":[{"role":"user","content":"Where is my order?"}]}`
	byokNative = `{"operation":"support.byok","tenant":"t-other",` +
		`"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Where is my order?"}]}]}}`
	byokRejectedAuth = "the tenant's key for fake-k was refused by the vendor (auth)"
	byokUnreadable   = "bobr: the tenant key could not be read"
)

// byokSlice is acceptance steps 11 and 12 without the tenant key store and the key step: vendor fake-k (openai,
// the operator's key op-k, accepting op-k and acme-1), model byok-1 routed fake-k then fake-a, and operation
// support.byok. A test stores a sealed key itself, and the resolver tweak puts its id on fake-k's entry, as the
// key step will. Calls name tenant t-other, which holds no key, so the call path's own tenant key step leaves
// the route alone.
type byokSlice struct {
	srv  *servertest.Server
	a, k *fakevendor.Vendor
	logs *lockedBuffer
	box  core.SecretBox // the tenant key box, kept when the server runs without one

	mu    sync.Mutex
	cred  string // the tenant key id the tweak puts on fake-k's entry; "" for none
	onlyK bool   // the tweak drops every entry but fake-k's, so the call ends on it
}

// newByokSlice starts the slice; noBox runs the server with no tenant key box.
func newByokSlice(t *testing.T, noBox bool) *byokSlice {
	t.Helper()
	s := &byokSlice{logs: &lockedBuffer{}, a: fakevendor.Start(t), k: fakevendor.Start(t)}
	s.srv = servertest.Start(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewTextHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		p.Resolver = byokResolver{inner: p.Resolver, s: s}
		s.box = p.TenantKeyBox
		if noBox {
			p.TenantKeyBox = nil
		}
	})
	s.srv.RegisterSlice(t, s.a, nil)
	s.srv.MustCLI(t, "vendor", "add", "fake-k", "--adapter", "openai", "--base-url", s.k.URL+"/v1")
	s.srv.MustCLI(t, "vendor", "key", "set", "fake-k", "--value", "op-k")
	s.k.Key, s.k.Keys = "op-k", []string{"acme-1"}
	s.srv.MustCLI(t, "model", "add", "byok-1", "--tier", "fake-k", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	s.srv.MustCLI(t, "op", "add", "support.byok", "--group", "support", "--model", "byok-1")
	return s
}

// use sets what the tweak does to the next calls.
func (s *byokSlice) use(cred string, onlyK bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cred, s.onlyK = cred, onlyK
}

// putKey stores tenant's key id for fake-k, sealed from value as the store seals it, and reloads the snapshot.
func (s *byokSlice) putKey(t *testing.T, id, tenant, value string) {
	t.Helper()
	s.putVendorKey(t, id, tenant, "fake-k", value)
}

// putVendorKey stores tenant's key id for vendor, sealed from value as the store seals it, and reloads the snapshot.
func (s *byokSlice) putVendorKey(t *testing.T, id, tenant, vendor, value string) {
	t.Helper()
	sealed, err := s.box.Seal([]byte(value), secretbox.TenantKeyAAD("demo", tenant, vendor, id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.srv.Store.Pool().Exec(context.Background(), `INSERT INTO tenant_keys
		(id, project, tenant, vendor, sealed, hint, verified, mode, created_by)
		VALUES ($1, 'demo', $2, $3, $4, $5, 'unverified', 'exclusive', 'test')`,
		id, tenant, vendor, sealed, value[max(len(value)-4, 0):]); err != nil {
		t.Fatal(err)
	}
	s.reload(t)
}

// reload reloads the snapshot: a row written with SQL moves no change id.
func (s *byokSlice) reload(t *testing.T) {
	t.Helper()
	if err := s.srv.Parts.Registry.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
}

// call posts a chat call of support.byok for tenant t-other.
func (s *byokSlice) call(t *testing.T, header ...string) (*http.Response, []byte) {
	t.Helper()
	return s.srv.Do(t, "POST", "/v1/chat/completions", byokChat,
		append([]string{core.HeaderOperation, "support.byok", core.HeaderTenant, "t-other"}, header...)...)
}

// byokResolver is the resolver tweak: the key step's stand-in.
type byokResolver struct {
	inner core.Resolver
	s     *byokSlice
}

func (r byokResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := r.inner.Resolve(ctx, snap, in)
	r.s.mu.Lock()
	cred, onlyK := r.s.cred, r.s.onlyK
	r.s.mu.Unlock()
	if err != nil || (cred == "" && !onlyK) {
		return res, err
	}
	cp := *res
	cp.Model.Route = nil
	for _, tier := range res.Model.Route {
		var vs []core.RouteVendor
		for _, rv := range tier.Vendors { // rv is a copy: the inner answer is never written
			switch {
			case rv.Vendor != "fake-k" && onlyK:
				continue
			case rv.Vendor == "fake-k":
				rv.Credential = cred
			}
			vs = append(vs, rv)
		}
		if len(vs) > 0 {
			cp.Model.Route = append(cp.Model.Route, core.Tier{Vendors: vs})
		}
	}
	return &cp, nil
}

// lastAuth is the Authorization header of the last request v received.
func lastAuth(t *testing.T, v *fakevendor.Vendor) string {
	t.Helper()
	reqs := v.Requests()
	if len(reqs) == 0 {
		t.Fatal("the fake vendor got no request")
	}
	return reqs[len(reqs)-1].Header.Get("Authorization")
}

// openAIErr decodes an OpenAI-format error body.
func openAIErr(t *testing.T, body []byte) (code, msg string) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("not an error body: %v: %s", err, body)
	}
	return e.Error.Code, e.Error.Message
}

// wantRejected fails the test unless the answer is 502 tenant_key_rejected for kind, never retried.
func wantRejected(t *testing.T, resp *http.Response, body []byte, kind core.ErrorKind) {
	t.Helper()
	code, msg := openAIErr(t, body)
	want := "the tenant's key for fake-k was refused by the vendor (" + string(kind) + ")"
	if resp.StatusCode != http.StatusBadGateway || code != core.CodeTenantKeyRejected || msg != want {
		t.Fatalf("answer = %d %s, want 502 %s %q", resp.StatusCode, body, core.CodeTenantKeyRejected, want)
	}
	if resp.Header.Get(core.HeaderShouldRetry) != "false" || resp.Header.Get("Retry-After") != "" {
		t.Fatalf("x-should-retry %q, Retry-After %q", resp.Header.Get(core.HeaderShouldRetry), resp.Header.Get("Retry-After"))
	}
	if resp.Header.Get(core.HeaderPayer) != core.PayerTenant {
		t.Fatalf("X-Bobr-Payer = %q, want tenant", resp.Header.Get(core.HeaderPayer))
	}
}

// TestTenantKeyServesCall is acceptance step 11.
func TestTenantKeyServesCall(t *testing.T) {
	s := newByokSlice(t, false)
	s.putKey(t, byokKeyAcme, "acme", "acme-1")

	s.use(byokKeyAcme, false)
	resp, body := s.call(t)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-k" || resp.Header.Get(core.HeaderPayer) != core.PayerTenant {
		t.Fatalf("on the tenant key: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if got := lastAuth(t, s.k); got != "Bearer acme-1" {
		t.Fatalf("fake-k got %q, want the tenant's key", got)
	}
	row := onlyRow(t, s.srv, resp)
	if row.Payer != core.PayerTenant || row.TenantKeyID != byokKeyAcme || row.CostUSD <= 0 || row.Vendor != "fake-k" {
		t.Fatalf("row: payer %q, tenant key %q, cost %v, vendor %q", row.Payer, row.TenantKeyID, row.CostUSD, row.Vendor)
	}

	s.use("", false)
	resp, body = s.call(t)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-k" || resp.Header.Get(core.HeaderPayer) != core.PayerOperator {
		t.Fatalf("on the operator's key: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if got := lastAuth(t, s.k); got != "Bearer op-k" {
		t.Fatalf("fake-k got %q, want the operator's key", got)
	}
	row = onlyRow(t, s.srv, resp)
	if row.Payer != core.PayerOperator || row.TenantKeyID != "" {
		t.Fatalf("row: payer %q, tenant key %q", row.Payer, row.TenantKeyID)
	}
	if strings.Contains(s.logs.String(), "acme-1") {
		t.Fatal("the log holds the tenant's key")
	}
}

// TestTenantKeyRejected is acceptance step 12: a dead tenant key answers tenant_key_rejected, then its own
// circuit refuses it without a request, and the operator's key keeps working on the same vendor.
func TestTenantKeyRejected(t *testing.T) {
	s := newByokSlice(t, false)
	s.putKey(t, byokKeyAcme, "acme", "acme-dead")
	s.use(byokKeyAcme, true)

	seenK, seenA := len(s.k.Requests()), len(s.a.Requests())
	resp, body := s.call(t)
	wantRejected(t, resp, body, core.ErrAuth)
	if strings.Contains(string(body), "acme-dead") {
		t.Fatalf("the answer holds the key: %s", body)
	}
	row := onlyRow(t, s.srv, resp)
	if row.ErrorKind != core.ErrAuth || row.Payer != core.PayerTenant || row.TenantKeyID != byokKeyAcme {
		t.Fatalf("row: kind %q, payer %q, tenant key %q", row.ErrorKind, row.Payer, row.TenantKeyID)
	}
	if strings.Contains(row.ErrorMessage, "acme-dead") {
		t.Fatalf("the row holds the key: %q", row.ErrorMessage)
	}
	if k, a := len(s.k.Requests())-seenK, len(s.a.Requests())-seenA; k != 1 || a != 0 {
		t.Fatalf("fake-k got %d requests and fake-a %d, want 1 and 0", k, a)
	}

	// The key's circuit opens: a later call is refused before it reaches the vendor.
	open := false
	for i := 0; i < 5 && !open; i++ {
		seenK = len(s.k.Requests())
		resp, body = s.call(t)
		row = onlyRow(t, s.srv, resp)
		if row.ErrorKind != core.ErrCircuitOpen {
			continue
		}
		open = true
		wantRejected(t, resp, body, core.ErrCircuitOpen)
		if row.Payer != core.PayerTenant || row.TenantKeyID != byokKeyAcme {
			t.Fatalf("circuit_open row: payer %q, tenant key %q", row.Payer, row.TenantKeyID)
		}
		if got := len(s.k.Requests()); got != seenK {
			t.Fatalf("fake-k got %d requests while the key's circuit was open", got-seenK)
		}
	}
	if !open {
		t.Fatal("the key's circuit never opened")
	}

	// The operator's key on the same vendor is not tripped.
	s.use("", true)
	resp, body = s.call(t)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-k" || resp.Header.Get(core.HeaderPayer) != core.PayerOperator {
		t.Fatalf("on the operator's key: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if got := lastAuth(t, s.k); got != "Bearer op-k" {
		t.Fatalf("fake-k got %q, want op-k", got)
	}

	// The native route carries the kind.
	s.putKey(t, byokKeyBeta, "beta", "beta-dead")
	s.use(byokKeyBeta, true)
	resp, body = s.srv.Do(t, "POST", "/v1/calls", byokNative)
	var ne nativeError
	if err := json.Unmarshal(body, &ne); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadGateway || ne.Error.Code != core.CodeTenantKeyRejected || ne.Error.Kind != core.ErrAuth ||
		ne.Error.Message != byokRejectedAuth || resp.Header.Get(core.HeaderShouldRetry) != "false" {
		t.Fatalf("native: %d %v %s", resp.StatusCode, resp.Header, body)
	}

	// The Anthropic route answers in its own error shape.
	s.putKey(t, byokKeyGamma, "gamma", "gamma-dead")
	s.use(byokKeyGamma, true)
	resp, body = s.srv.Do(t, "POST", "/v1/messages",
		`{"model":"byok-1","max_tokens":100,"messages":[{"role":"user","content":[{"type":"text","text":"Where is my order?"}]}]}`,
		"Authorization", "", "x-api-key", s.srv.AdminKey, "anthropic-version", "2023-06-01",
		core.HeaderOperation, "support.byok", core.HeaderTenant, "t-other")
	var ae struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &ae); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadGateway || ae.Type != "error" || ae.Error.Type != "api_error" ||
		ae.Error.Message != byokRejectedAuth || resp.Header.Get(core.HeaderShouldRetry) != "false" {
		t.Fatalf("messages: %d %v %s", resp.StatusCode, resp.Header, body)
	}

	if logs := s.logs.String(); strings.Contains(logs, "-dead") {
		t.Fatal("the log holds a tenant key")
	}
}

// TestTenantKeyOutOfCredits: a tenant's OpenAI key whose account has no credits answers 502 tenant_key_rejected
// naming billing, never a retryable rate_limit, whether the 429 names it by its code or only by its message.
func TestTenantKeyOutOfCredits(t *testing.T) {
	s := newByokSlice(t, false)
	s.k.Keys = []string{"acme-1", "beta-1"}
	s.putKey(t, byokKeyAcme, "acme", "acme-1")
	s.putKey(t, byokKeyBeta, "beta", "beta-1")
	const msg = "You have no credits remaining. Add credits to continue using the API."
	for _, c := range []struct{ id, body string }{
		{byokKeyAcme, `{"error":{"message":"` + msg + `","type":"insufficient_quota","param":null,"code":"credit_balance_exhausted"}}`},
		{byokKeyBeta, `{"error":{"message":"` + msg + `","type":null,"param":null,"code":null}}`},
	} {
		s.use(c.id, true)
		s.k.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, RetryAfter: "2", Body: c.body})
		seenK, seenA := len(s.k.Requests()), len(s.a.Requests())
		resp, body := s.call(t)
		wantRejected(t, resp, body, core.ErrBilling)
		row := onlyRow(t, s.srv, resp)
		if row.ErrorKind != core.ErrBilling || row.Payer != core.PayerTenant || row.TenantKeyID != c.id {
			t.Fatalf("%s row: kind %q, payer %q, tenant key %q", c.id, row.ErrorKind, row.Payer, row.TenantKeyID)
		}
		if k, a := len(s.k.Requests())-seenK, len(s.a.Requests())-seenA; k != 1 || a != 0 {
			t.Fatalf("%s: fake-k got %d requests and fake-a %d, want 1 and 0", c.id, k, a)
		}
	}
}

// TestTenantKeyOutageIsNotRejected: during a vendor outage on a good tenant key, server errors open the key's
// route breaker, and its refusal answers circuit_open, retryable, as on the operator's key: tenant_key_rejected is
// only for the account circuit an auth or billing answer opened (TestTenantKeyRejected).
func TestTenantKeyOutageIsNotRejected(t *testing.T) {
	s := newByokSlice(t, false)
	s.putKey(t, byokKeyAcme, "acme", "acme-1")
	s.use(byokKeyAcme, true)
	s.k.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})

	open := false
	for i := 0; i < 10 && !open; i++ {
		seenK := len(s.k.Requests())
		resp, body := s.call(t)
		row := onlyRow(t, s.srv, resp)
		if row.TenantKeyID != byokKeyAcme {
			t.Fatalf("row: tenant key %q, want %s", row.TenantKeyID, byokKeyAcme)
		}
		code, _ := openAIErr(t, body)
		if row.ErrorKind == core.ErrServer {
			if resp.StatusCode != http.StatusBadGateway || code != string(core.ErrServer) {
				t.Fatalf("server error: %d %s, want 502 server_error", resp.StatusCode, body)
			}
			continue
		}
		open = true
		if row.ErrorKind != core.ErrCircuitOpen {
			t.Fatalf("row: kind %q, want server_error or circuit_open", row.ErrorKind)
		}
		if resp.StatusCode != http.StatusServiceUnavailable || code != string(core.ErrCircuitOpen) {
			t.Fatalf("breaker open: %d %s, want 503 circuit_open", resp.StatusCode, body)
		}
		if resp.Header.Get(core.HeaderShouldRetry) != "true" || resp.Header.Get("Retry-After") == "" {
			t.Fatalf("x-should-retry %q, Retry-After %q", resp.Header.Get(core.HeaderShouldRetry), resp.Header.Get("Retry-After"))
		}
		if got := len(s.k.Requests()); got != seenK {
			t.Fatalf("fake-k got %d requests while the key's breaker was open", got-seenK)
		}
	}
	if !open {
		t.Fatal("the key's breaker never opened")
	}
}

// TestTenantKeyNotForOperatorErrors: the operator's own key refused answers as before, never tenant_key_rejected.
func TestTenantKeyNotForOperatorErrors(t *testing.T) {
	s := newByokSlice(t, false)
	req, err := http.NewRequest("PUT", s.k.URL+"/_fake/keys", strings.NewReader(`["acme-1"]`))
	if err != nil {
		t.Fatal(err)
	}
	put, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	put.Body.Close()
	if put.StatusCode/100 != 2 {
		t.Fatalf("PUT /_fake/keys: %d", put.StatusCode)
	}
	s.use("", true)
	resp, body := s.call(t)
	code, _ := openAIErr(t, body)
	if resp.StatusCode != http.StatusBadGateway || code != string(core.ErrAuth) || resp.Header.Get(core.HeaderPayer) != core.PayerOperator {
		t.Fatalf("the operator's key refused: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	row := onlyRow(t, s.srv, resp)
	if row.ErrorKind != core.ErrAuth || row.Payer != core.PayerOperator || row.TenantKeyID != "" {
		t.Fatalf("row: kind %q, payer %q, tenant key %q", row.ErrorKind, row.Payer, row.TenantKeyID)
	}
}

// TestTenantKeyUnreadable: a key that does not open fails its attempt with fixed text, sends nothing, and is
// logged by id only.
func TestTenantKeyUnreadable(t *testing.T) {
	s := newByokSlice(t, false)
	s.putKey(t, byokKeyAcme, "acme", "acme-1")
	if _, err := s.srv.Store.Pool().Exec(context.Background(),
		`UPDATE tenant_keys SET sealed = set_byte(sealed, 20, get_byte(sealed, 20) # 1) WHERE id = $1`, byokKeyAcme); err != nil {
		t.Fatal(err)
	}
	s.reload(t)

	for _, id := range []string{byokKeyAcme, byokKeyGone} {
		s.use(id, true)
		seenK := len(s.k.Requests())
		resp, body := s.call(t)
		wantUnreadable(t, s, resp, body, id)
		if got := len(s.k.Requests()); got != seenK {
			t.Fatalf("%s: fake-k got %d requests", id, got-seenK)
		}
	}
	if logs := s.logs.String(); strings.Contains(logs, "acme-1") {
		t.Fatal("the log holds the tenant's key")
	}

	// A server with no tenant key box opens no tenant key.
	nb := newByokSlice(t, true)
	nb.putKey(t, byokKeyAcme, "acme", "acme-1")
	nb.use(byokKeyAcme, true)
	resp, body := nb.call(t)
	wantUnreadable(t, nb, resp, body, byokKeyAcme)
	if n := len(nb.k.Requests()); n != 0 {
		t.Fatalf("no box: fake-k got %d requests", n)
	}
}

// TestTenantKeyWrongVendorOrEmpty: a key filed under another vendor never goes to this one, even one this vendor
// would accept, and a key that opens empty is no key. Each fails its attempt as unreadable and sends nothing.
func TestTenantKeyWrongVendorOrEmpty(t *testing.T) {
	s := newByokSlice(t, false)
	s.putVendorKey(t, byokKeyBeta, "acme", "fake-a", "acme-1") // fake-k accepts acme-1, but this key is fake-a's
	s.putVendorKey(t, byokKeyGamma, "acme", "fake-k", "")
	for _, id := range []string{byokKeyBeta, byokKeyGamma} {
		s.use(id, true)
		seenK := len(s.k.Requests())
		resp, body := s.call(t)
		wantUnreadable(t, s, resp, body, id)
		if got := len(s.k.Requests()); got != seenK {
			t.Fatalf("%s: fake-k got %d requests", id, got-seenK)
		}
	}
	if logs := s.logs.String(); strings.Contains(logs, "acme-1") {
		t.Fatal("the log holds the tenant's key")
	}
}

// wantUnreadable fails the test unless the call's one attempt failed with the unreadable key's fixed text and
// the log names the key id.
func wantUnreadable(t *testing.T, s *byokSlice, resp *http.Response, body []byte, id string) {
	t.Helper()
	code, msg := openAIErr(t, body)
	if resp.StatusCode != http.StatusBadGateway || code != string(core.ErrServer) || !strings.Contains(msg, byokUnreadable) {
		t.Fatalf("%s: %d %s", id, resp.StatusCode, body)
	}
	row := onlyRow(t, s.srv, resp)
	if row.ErrorKind != core.ErrServer || row.ErrorMessage != byokUnreadable || row.Payer != core.PayerTenant || row.TenantKeyID != id {
		t.Fatalf("%s: row kind %q, message %q, payer %q, tenant key %q", id, row.ErrorKind, row.ErrorMessage, row.Payer, row.TenantKeyID)
	}
	if logs := s.logs.String(); !strings.Contains(logs, "tenant key not readable") || !strings.Contains(logs, id) {
		t.Fatalf("%s: the log does not name the key: %s", id, logs)
	}
}

// TestNativeAttemptsCarryPayer: each attempt of the native answer has its row's payer and tenant key.
func TestNativeAttemptsCarryPayer(t *testing.T) {
	s := newByokSlice(t, false)
	s.putKey(t, byokKeyAcme, "acme", "acme-1")
	s.putKey(t, byokKeyBeta, "beta", "beta-dead")

	type attempt struct {
		Attempt     int     `json:"attempt"`
		Vendor      string  `json:"vendor"`
		Status      string  `json:"status"`
		Payer       string  `json:"payer"`
		TenantKeyID *string `json:"tenant_key_id"`
	}
	native := func(t *testing.T) ([]attempt, *http.Response) {
		t.Helper()
		resp, body := s.srv.Do(t, "POST", "/v1/calls", byokNative)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("native: %d %s", resp.StatusCode, body)
		}
		var out struct {
			Attempts []attempt `json:"attempts"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		rows := map[int]core.CallRow{} // the store lists them newest first
		for _, r := range rowsOf(t, s.srv, resp) {
			rows[r.Attempt] = r
		}
		if len(rows) != len(out.Attempts) {
			t.Fatalf("%d attempts, %d rows", len(out.Attempts), len(rows))
		}
		for _, a := range out.Attempts {
			id, row := "", rows[a.Attempt]
			if a.TenantKeyID != nil {
				id = *a.TenantKeyID
			}
			if a.Payer != row.Payer || id != row.TenantKeyID || (a.TenantKeyID != nil && id == "") {
				t.Fatalf("attempt %d: payer %q, tenant key %v; row: %q, %q", a.Attempt, a.Payer, a.TenantKeyID, row.Payer, row.TenantKeyID)
			}
		}
		return out.Attempts, resp
	}

	s.use(byokKeyAcme, false)
	atts, resp := native(t)
	if len(atts) != 1 || atts[0].Payer != core.PayerTenant || atts[0].TenantKeyID == nil || *atts[0].TenantKeyID != byokKeyAcme ||
		resp.Header.Get(core.HeaderPayer) != core.PayerTenant {
		t.Fatalf("on the tenant key: %+v, X-Bobr-Payer %q", atts, resp.Header.Get(core.HeaderPayer))
	}

	s.use("", false)
	atts, resp = native(t)
	if len(atts) != 1 || atts[0].Payer != core.PayerOperator || atts[0].TenantKeyID != nil ||
		resp.Header.Get(core.HeaderPayer) != core.PayerOperator {
		t.Fatalf("on the operator's key: %+v, X-Bobr-Payer %q", atts, resp.Header.Get(core.HeaderPayer))
	}

	// A dead tenant key followed by the operator's entry: one attempt each, and the header is the last one's.
	s.use(byokKeyBeta, false)
	atts, resp = native(t)
	if len(atts) != 2 || atts[0].Payer != core.PayerTenant || atts[0].Status != "error" || atts[1].Payer != core.PayerOperator ||
		atts[1].Vendor != "fake-a" || resp.Header.Get(core.HeaderPayer) != core.PayerOperator {
		t.Fatalf("after a dead tenant key: %+v, X-Bobr-Payer %q", atts, resp.Header.Get(core.HeaderPayer))
	}
}

// TestStreamHasNoPayerHeader: a streamed answer's headers go out before its attempt ends, so they leave
// X-Bobr-Payer out; the row still has it.
func TestStreamHasNoPayerHeader(t *testing.T) {
	s := newByokSlice(t, false)
	s.putKey(t, byokKeyAcme, "acme", "acme-1")
	s.use(byokKeyAcme, false)
	resp, body := s.srv.Do(t, "POST", "/v1/chat/completions",
		`{"model":"byok-1","stream":true,"messages":[{"role":"user","content":"Where is my order?"}]}`,
		core.HeaderOperation, "support.byok", core.HeaderTenant, "t-other")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") ||
		!strings.Contains(string(body), "[DONE]") {
		t.Fatalf("stream: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if v := resp.Header.Values(core.HeaderPayer); len(v) != 0 {
		t.Fatalf("a streamed answer has X-Bobr-Payer %v", v)
	}
	if got := lastAuth(t, s.k); got != "Bearer acme-1" {
		t.Fatalf("fake-k got %q, want the tenant's key", got)
	}
	row := onlyRow(t, s.srv, resp)
	if row.Payer != core.PayerTenant || row.TenantKeyID != byokKeyAcme || !row.Stream {
		t.Fatalf("row: payer %q, tenant key %q, stream %v", row.Payer, row.TenantKeyID, row.Stream)
	}
}
