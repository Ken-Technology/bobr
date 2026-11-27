// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/store"
)

// capacityPool makes small-1's route one pool tier: fake-a with a ceiling of 8, then fake-b with none,
// each new member starting at 2.
const capacityPool = `{"route":[{"pool":{"initial":2},"vendors":[` +
	`{"vendor":"fake-a","vendor_model":"small-1","limits":{"concurrency":8}},{"vendor":"fake-b","vendor_model":"small-1"}]}]}`

// capacityList runs bobr capacity list with args and --json, and decodes the answer; raw is its text.
func capacityList(t *testing.T, srv *servertest.Server, args ...string) (list core.CapacityList, raw string) {
	t.Helper()
	raw = srv.MustCLI(t, append(append([]string{"capacity", "list"}, args...), "--json")...)
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatalf("capacity list --json: %v: %s", err, raw)
	}
	return list, raw
}

// capacityMember is the member of vendor in list; the test fails when there is none.
func capacityMember(t *testing.T, list core.CapacityList, vendor string) core.CapacityMember {
	t.Helper()
	for _, m := range list.Members {
		if m.Vendor == vendor {
			return m
		}
	}
	t.Fatalf("no member of %s in %+v", vendor, list.Members)
	return core.CapacityMember{}
}

// capacityCall is a trusted gateway row of demo's small-1 at vendor, started ago before now, failed with kind
// when kind is set.
func capacityCall(vendor string, kind core.ErrorKind, ago time.Duration) core.CallRow {
	id := core.NewID()
	r := core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: time.Now().UTC().Add(-ago),
		Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
		Vendor: vendor, VendorModel: "small-1", Status: "ok", CostSource: core.CostNone, CacheStatus: "off",
		Trusted: true, Source: core.SourceGateway}
	if kind != "" {
		r.Status, r.ErrorKind = "error", kind
	}
	return r
}

// saveCapacity heartbeats node and saves one row of (credential, small-1) for demo's vendor from it.
func saveCapacity(t *testing.T, srv *servertest.Server, node string, c core.VendorCapacity) {
	t.Helper()
	ctx := context.Background()
	if err := srv.Store.Heartbeat(ctx, core.NodeInfo{ID: node, Version: "test"}); err != nil {
		t.Fatal(err)
	}
	c.VendorModel, c.Project = "small-1", "demo"
	if err := srv.Store.SaveCapacity(ctx, node, []core.VendorCapacity{c}); err != nil {
		t.Fatal(err)
	}
}

func TestCapacityListPool(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	srv.MustCLI(t, "set", "model", "small-1", "--reason", "pool", "--patch", capacityPool)
	saveCapacity(t, srv, "n-live", core.VendorCapacity{Credential: "c-a", Vendor: "fake-a", Concurrency: 5, RPM: 6000,
		TPM: 1000000, InFlight: 3, LimitsSource: "vendor_header"})
	if _, err := srv.Store.InsertCalls(ctx, []core.CallRow{
		capacityCall("fake-a", "", time.Minute), capacityCall("fake-a", "", 2*time.Minute),
		capacityCall("fake-a", core.ErrRateLimit, 3*time.Minute), capacityCall("fake-b", "", 4*time.Minute),
		// Older than an hour, and bobr's own refusal: neither counts.
		capacityCall("fake-a", core.ErrRateLimit, 2*time.Hour), capacityCall("fake-b", core.ErrLimited, time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	list, raw := capacityList(t, srv, "--model", "small-1")
	if !strings.Contains(raw, `"holds": []`) && !strings.Contains(raw, `"holds":[]`) {
		t.Errorf("holds not an empty list: %s", raw)
	}
	if len(list.Members) != 2 || list.Members[0].Vendor != "fake-a" || list.Members[1].Vendor != "fake-b" {
		t.Fatalf("members %+v, want fake-a then fake-b", list.Members)
	}
	a := list.Members[0]
	if a.Model != "small-1" || a.VendorModel != "small-1" || a.Concurrency != 5 || a.Ceiling != 8 || a.InFlight != 3 ||
		a.RPM != 6000 || a.TPM != 1000000 || a.LimitsSource != "vendor_header" || a.RateLimitsLastHour != 1 ||
		a.ShareLastHour != 0.75 || a.SavedAt == nil {
		t.Errorf("fake-a %+v, want 5 of 8, 3 in flight, 6000 rpm, 1000000 tpm from vendor_header, 1 rate limit, share 0.75, saved", a)
	}
	if a.SavedAt != nil && time.Since(*a.SavedAt) > time.Minute {
		t.Errorf("fake-a saved at %v, want now", a.SavedAt)
	}
	b := list.Members[1]
	if b.Concurrency != 2 || b.Ceiling != 256 || b.InFlight != 0 || b.RPM != 0 || b.TPM != 0 || b.LimitsSource != "config" ||
		b.ShareLastHour != 0.25 || b.RateLimitsLastHour != 0 || b.SavedAt != nil || b.LastRateLimitAt != nil {
		t.Errorf("fake-b %+v, want the pool's start: 2 of 256 from config, share 0.25, not saved", b)
	}

	// The text form.
	text := srv.MustCLI(t, "capacity", "list", "--model", "small-1")
	for _, want := range []string{"MODEL", "429S_1H", "fake-a", "vendor_header", "0.75"} {
		if !strings.Contains(text, want) {
			t.Errorf("capacity list text lacks %q:\n%s", want, text)
		}
	}

	if list, _ := capacityList(t, srv, "--vendor", "fake-b"); len(list.Members) != 1 || list.Members[0].Vendor != "fake-b" {
		t.Errorf("--vendor fake-b: %+v, want only fake-b", list.Members)
	}
	if stdout, _, code := srv.CLI(t, "capacity", "list", "--model", "nope", "--json"); code != 5 || !strings.Contains(stdout, `"not_found"`) {
		t.Errorf("--model nope: exit %d, %s; want 5 and not_found", code, stdout)
	}

	// A model with no pool tier has no members.
	srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	if list, raw := capacityList(t, srv, "--model", "small-2"); len(list.Members) != 0 ||
		(!strings.Contains(raw, `"members": []`) && !strings.Contains(raw, `"members":[]`)) {
		t.Errorf("small-2 with no pool: %s, want members []", raw)
	}

	// No live process: the newest row's limits, nothing in flight.
	if _, err := srv.Store.Pool().Exec(ctx, `UPDATE budget_nodes SET last_seen = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	list, _ = capacityList(t, srv, "--model", "small-1")
	if a := capacityMember(t, list, "fake-a"); a.Concurrency != 5 || a.InFlight != 0 || a.RPM != 6000 {
		t.Errorf("fake-a with no live process %+v, want concurrency 5, rpm 6000, in flight 0", a)
	}

	// Two live processes: their shares add up. A row of an older credential (a key that changed) is left out.
	saveCapacity(t, srv, "n-old", core.VendorCapacity{Credential: "c-old", Vendor: "fake-a", Concurrency: 1, InFlight: 9, LimitsSource: "learned"})
	if _, err := srv.Store.Pool().Exec(ctx, `UPDATE vendor_capacity SET updated_at = now() - interval '1 hour' WHERE credential = 'c-old'`); err != nil {
		t.Fatal(err)
	}
	saveCapacity(t, srv, "n-live", core.VendorCapacity{Credential: "c-a", Vendor: "fake-a", Concurrency: 5, RPM: 3000, TPM: 500000,
		InFlight: 3, LimitsSource: "vendor_header"})
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	saveCapacity(t, srv, "n-two", core.VendorCapacity{Credential: "c-a", Vendor: "fake-a", Concurrency: 2.5, RPM: 3000, TPM: 500000,
		InFlight: 1, LimitsSource: "learned", LastRateLimitAt: &at})
	list, _ = capacityList(t, srv, "--model", "small-1")
	a = capacityMember(t, list, "fake-a")
	if a.Concurrency != 7.5 || a.InFlight != 4 || a.RPM != 6000 || a.TPM != 1000000 || a.LimitsSource != "learned" ||
		a.LastRateLimitAt == nil || !a.LastRateLimitAt.Equal(at) {
		t.Errorf("fake-a with two live processes %+v, want 7.5, 4 in flight, 6000 rpm, 1000000 tpm, source learned (the newest), last 429 %v", a, at)
	}
}

// A member with nothing saved shows where a pool starts it; a tier's flex entry is no member.
func TestCapacityListDefaultsAndLanes(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))

	// No initial: 4, held to fake-a's ceiling of 2. rpm and tpm come from the entry's limits. The tier has no
	// tries in the last hour, so each share is 0.
	srv.MustCLI(t, "set", "model", "small-1", "--reason", "pool", "--patch", `{"route":[{"pool":{},"vendors":[`+
		`{"vendor":"fake-a","vendor_model":"small-1","limits":{"concurrency":2,"rpm":60,"tpm":1000}},`+
		`{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	list, _ := capacityList(t, srv, "--model", "small-1")
	if len(list.Members) != 2 {
		t.Fatalf("members %+v, want fake-a and fake-b", list.Members)
	}
	if a := list.Members[0]; a.Vendor != "fake-a" || a.Concurrency != 2 || a.Ceiling != 2 || a.RPM != 60 || a.TPM != 1000 ||
		a.LimitsSource != "config" || a.ShareLastHour != 0 || a.SavedAt != nil {
		t.Errorf("fake-a %+v, want 2 of 2 (4 held to the ceiling), 60 rpm, 1000 tpm from config, share 0, not saved", a)
	}
	if b := list.Members[1]; b.Vendor != "fake-b" || b.Concurrency != 4 || b.Ceiling != 256 || b.ShareLastHour != 0 {
		t.Errorf("fake-b %+v, want 4 of 256, share 0", b)
	}

	// fake-a also on the flex lane in the same tier: the pool runs only the sync entries, so fake-a is listed
	// once and its tries count once in the tier's total.
	srv.MustCLI(t, "set", "model", "small-1", "--reason", "flex", "--patch", `{"route":[{"pool":{},"vendors":[`+
		`{"vendor":"fake-a","vendor_model":"small-1"},`+
		`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex"},`+
		`{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	if _, err := srv.Store.InsertCalls(ctx, []core.CallRow{
		capacityCall("fake-a", "", time.Minute), capacityCall("fake-a", "", 2*time.Minute),
		capacityCall("fake-a", "", 3*time.Minute), capacityCall("fake-b", "", 4*time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	list, _ = capacityList(t, srv, "--model", "small-1")
	if len(list.Members) != 2 || list.Members[0].Vendor != "fake-a" || list.Members[1].Vendor != "fake-b" ||
		list.Members[0].ShareLastHour != 0.75 || list.Members[1].ShareLastHour != 0.25 {
		t.Errorf("members %+v, want fake-a at share 0.75 then fake-b at 0.25, no flex member", list.Members)
	}
}

// holdsStore answers Holds with holds and err, and passes every other call through.
type holdsStore struct {
	core.Store
	mu    sync.Mutex
	holds []core.VendorHold
	err   error
}

func (h *holdsStore) Holds(ctx context.Context) ([]core.VendorHold, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.holds, h.err
}

func (h *holdsStore) set(holds []core.VendorHold, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holds, h.err = holds, err
}

func TestCapacityListHolds(t *testing.T) {
	hs := &holdsStore{err: store.ErrNotBuilt}
	srv := servertest.Start(t, func(p *api.Parts) { hs.Store, p.Store = p.Store, hs })
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))

	if _, raw := capacityList(t, srv); !strings.Contains(raw, `"holds": []`) && !strings.Contains(raw, `"holds":[]`) {
		t.Errorf("holds while not built: %s, want []", raw)
	}

	until := time.Now().UTC().Add(10 * time.Minute).Truncate(time.Second)
	hs.set([]core.VendorHold{
		{Project: "demo", Vendor: "fake-b", KeyID: "", Reason: "billing", HeldUntil: until, SetAt: until.Add(-10 * time.Minute)},
		{Project: "other", Vendor: "fake-b", Reason: "billing", HeldUntil: until, SetAt: until.Add(-10 * time.Minute)},
	}, nil)
	list, _ := capacityList(t, srv)
	if len(list.Holds) != 1 || list.Holds[0].Project != "demo" || list.Holds[0].Vendor != "fake-b" ||
		list.Holds[0].Reason != "billing" || !list.Holds[0].HeldUntil.Equal(until) {
		t.Fatalf("holds %+v, want only demo's hold of fake-b", list.Holds)
	}
	text := srv.MustCLI(t, "capacity", "list")
	if !strings.Contains(text, "vendor fake-b held until "+until.Format(time.RFC3339)+": billing") {
		t.Errorf("capacity list text lacks the hold:\n%s", text)
	}
	if list, raw := capacityList(t, srv, "--vendor", "fake-a"); len(list.Holds) != 0 ||
		(!strings.Contains(raw, `"holds": []`) && !strings.Contains(raw, `"holds":[]`)) {
		t.Errorf("--vendor fake-a: %s, want holds []", raw)
	}

	hs.set(nil, errors.New("connection refused"))
	if resp, body := srv.Do(t, "GET", "/admin/v1/capacity", ""); resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("Holds failing: %d %s, want 500", resp.StatusCode, body)
	}
}

func TestCapacityReset(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	saveCapacity(t, srv, "n-live", core.VendorCapacity{Credential: "c-a", Vendor: "fake-a", Concurrency: 5, LimitsSource: "learned"})
	saved := func() int {
		t.Helper()
		rows, err := srv.Store.LoadCapacity(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	// A dry run prints the change and deletes nothing.
	var dry struct {
		Change core.Change `json:"change"`
	}
	out := srv.MustCLI(t, "capacity", "reset", "--vendor", "fake-a", "--vendor-model", "small-1", "--reason", "check", "--dry-run", "--json")
	if err := json.Unmarshal([]byte(out), &dry); err != nil || dry.Change.ID != 0 || dry.Change.Kind != core.KindCapacity || dry.Change.Name != "fake-a" {
		t.Fatalf("dry run: %v: %s, want a capacity change of fake-a with id 0", err, out)
	}
	if n := saved(); n != 1 {
		t.Fatalf("%d rows after a dry run, want 1", n)
	}

	// A change key may not.
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "changer", "--role", "change", "--json")), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v", err)
	}
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = created.Key
	stdout, _, code := srv.CLI(t, "capacity", "reset", "--vendor", "fake-a", "--reason", "x", "--json")
	srv.Env["BOBR_KEY"] = admin
	if code != 5 || !strings.Contains(stdout, `"forbidden"`) {
		t.Errorf("a change key: exit %d, %s; want 5 and forbidden", code, stdout)
	}
	if n := saved(); n != 1 {
		t.Fatalf("%d rows after a refused reset, want 1", n)
	}

	srv.MustCLI(t, "capacity", "reset", "--vendor", "fake-a", "--vendor-model", "small-1", "--reason", "vendor raised our limit")
	if n := saved(); n != 0 {
		t.Fatalf("%d rows after the reset, want 0", n)
	}
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "capacity", "--json")), &audit); err != nil {
		t.Fatal(err)
	}
	if len(audit.Changes) != 1 || audit.Changes[0].Name != "fake-a" || audit.Changes[0].Reason != "vendor raised our limit" ||
		audit.Changes[0].Actor != "admin" || !strings.Contains(string(audit.Changes[0].Before), `"c-a"`) {
		t.Fatalf("audit list --kind capacity: %+v, want the reset of fake-a with its reason", audit.Changes)
	}

	for _, c := range []struct {
		vendor, message string
	}{
		{"nope", "vendor nope does not exist"},
		{"fake-b", "vendor fake-b has no saved capacity"},
	} {
		stdout, _, code := srv.CLI(t, "capacity", "reset", "--vendor", c.vendor, "--reason", "x", "--json")
		if code != 5 || !strings.Contains(stdout, `"not_found"`) || !strings.Contains(stdout, c.message) {
			t.Errorf("reset of %s: exit %d, %s; want 5, not_found and %q", c.vendor, code, stdout, c.message)
		}
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/capacity/reset", `{}`, core.HeaderReason, "x")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "vendor is required")
}
