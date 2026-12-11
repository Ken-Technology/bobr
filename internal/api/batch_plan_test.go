// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bpClock answers one time: plans made by one test at different moments are the same JSON. The server's jobs
// wait on real timers, so none of them waits on it.
type bpClock struct{ at time.Time }

func (c bpClock) Now() time.Time { return c.at }

// bpPrivate is the tenant whose resolve carries a privacy requirement; bpRefused the tenant whose resolve fails.
const (
	bpPrivate = "t-private"
	bpRefused = "t-refused"
)

// bpPrivacyResolver sets a no-training requirement on the resolve of tenant t-private, as tenancy's wrapper does
// for a tenant whose override requires one, and refuses the resolve of tenant t-refused.
type bpPrivacyResolver struct{ inner core.Resolver }

func (r bpPrivacyResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	if in.Tenant == bpRefused {
		return nil, core.Errorf(core.ErrInvalid, "tenant %s is blocked", in.Tenant)
	}
	res, err := r.inner.Resolve(ctx, snap, in)
	if err != nil || in.Tenant != bpPrivate {
		return res, err
	}
	out := *res
	out.Privacy = &core.PrivacyNeed{NoTraining: true}
	return &out, nil
}

// bpStore is the server's store, whose count of the vendor batches in flight fails while down is set.
type bpStore struct {
	core.Store
	down atomic.Bool
}

func (s *bpStore) ActiveChunks(ctx context.Context, project string) (map[string]int, error) {
	if s.down.Load() {
		return nil, errors.New("connection refused")
	}
	return s.Store.ActiveChunks(ctx, project)
}

// bpServer is a server with the batch demo registry, its vendors the two fake vendors a and b.
type bpServer struct {
	*servertest.Server
	a, b  *fakevendor.Vendor
	now   time.Time
	store *bpStore
}

// bpStart boots a server whose clock is pinned and whose resolver is wrapped by bpPrivacyResolver, and applies
// examples/batch/demo.yaml with the CLI: small-1 with tier 0 fake-a on sync, flex and batch and tier 1 fake-b on
// sync and batch, flex and batch at half the sync price, both batch blocks expected_minutes 1 and cancel_minutes 1;
// support.summarize (max tokens 256) and support.private (sensitive). Then support.private gets max tokens 256 too,
// so the two differ only in being sensitive, and support.quiet says no_batch.
func bpStart(t *testing.T) *bpServer {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	st := &bpStore{}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Clock = bpClock{at: now}
		p.Resolver = bpPrivacyResolver{inner: p.Resolver}
		st.Store, p.Store = p.Store, st
	})
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.MustCLI(t, "apply", "../../examples/batch/demo.yaml", "--reason", "batch demo")
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"base_url":"`+a.URL+`/v1"}`, "--reason", "test")
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"base_url":"`+b.URL+`"}`, "--reason", "test")
	srv.MustCLI(t, "op", "set", "support.private", "--max-tokens", "256", "--reason", "test")
	srv.MustCLI(t, "op", "add", "support.quiet", "--group", "support", "--model", "small-1")
	srv.MustCLI(t, "set", "operation", "support.quiet", "--patch", `{"no_batch":true}`, "--reason", "test")
	return &bpServer{Server: srv, a: a, b: b, now: now, store: st}
}

// bpText is the request text of row id: no plan may hold it.
func bpText(id string) string { return "Summarize: note " + id + " about a late parcel." }

// bpRow is one chat row of tenant ("" for none) with the text bpText(id).
func bpRow(id, tenant string) string {
	return fmt.Sprintf(`{"custom_id":%q,"tenant":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":%q}]}]}}`,
		id, tenant, bpText(id))
}

// bpRows is n rows with no tenant, custom ids r000, r001 and on.
func bpRows(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = bpRow(fmt.Sprintf("r%03d", i), "")
	}
	return out
}

// bpBody is a plan request: spec (JSON) and rows.
func bpBody(spec string, rows []string) string {
	return `{"spec":` + spec + `,"rows":[` + strings.Join(rows, ",") + `]}`
}

// post sends body to POST /v1/batch/plan with key ("" for the admin key).
func (s *bpServer) post(t *testing.T, key, body string) (*http.Response, []byte) {
	t.Helper()
	var header []string
	if key != "" {
		header = []string{"Authorization", "Bearer " + key}
	}
	return s.Do(t, http.MethodPost, "/v1/batch/plan", body, header...)
}

// plan posts body with key and decodes the plan, failing unless the answer is 200.
func (s *bpServer) plan(t *testing.T, key, body string) (core.BatchPlan, []byte) {
	t.Helper()
	resp, b := s.post(t, key, body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("plan: %d %s", resp.StatusCode, b)
	}
	var p core.BatchPlan
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("plan: %v: %s", err, b)
	}
	return p, b
}

// bpOn is each target's rows in the plan's assignments by vendor@lane, and the at-risk ones.
func bpOn(p core.BatchPlan) (rows, atRisk map[string]int) {
	rows, atRisk = map[string]int{}, map[string]int{}
	for _, a := range p.Assignments {
		rows[a.Target.String()] += len(a.Rows)
		if a.AtRisk {
			atRisk[a.Target.String()] += len(a.Rows)
		}
	}
	return rows, atRisk
}

// bpNoted is the targets of the plan's notes of code, as vendor@lane, sorted.
func bpNoted(p core.BatchPlan, code string) []string {
	var out []string
	for _, n := range p.Notes {
		if n.Code == code && n.Target != nil {
			out = append(out, n.Target.String())
		}
	}
	slices.Sort(out)
	return out
}

// bpJSON is a body decoded as a JSON value, for comparing an indented body with a compact one.
func bpJSON(t *testing.T, what string, body []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s: not JSON: %v: %s", what, err, body)
	}
	return v
}

// TestPlanRoute runs the route's cases on one server: a plan stores nothing, so they share it and the package
// starts fewer servers.
func TestPlanRoute(t *testing.T) {
	srv := bpStart(t)
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *bpServer)
	}{
		{"DeadlinePicksLane", bpDeadlinePicksLane},
		{"NoBatch", bpNoBatch},
		{"Privacy", bpPrivacy},
		{"RowPrivacy", bpRowPrivacy},
		{"UnknownOperation", bpUnknownOperation},
		{"Limits", bpLimits},
		{"EveryWave", bpEveryWave},
		{"SlotsUnread", bpSlotsUnread},
		{"Command", bpCommand},
		{"Tool", bpTool},
		{"StoresNothing", bpStoresNothing},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, srv) })
	}
}

// The demo's acceptance cases, as a call key: a 24-hour deadline puts every row on fake-a's batch API at half the
// sync price; 5 minutes keeps them there, since escalate never keeps no room to escalate; with escalate auto the
// batch targets are too slow and the rows go to fake-a's flex lane; with only the batch lane they are at risk; and
// escalate auto with no max_cost_usd is refused as a create refuses it.
func bpDeadlinePicksLane(t *testing.T, srv *bpServer) {
	key := bxKey(t, srv.Server, "planner-1", core.RoleCall)
	rows := bpRows(100)

	p, _ := srv.plan(t, key, bpBody(`{"operation":"support.summarize","within":"24h"}`, rows))
	on, risk := bpOn(p)
	if !reflect.DeepEqual(on, map[string]int{"fake-a@batch": 100}) || len(risk) != 0 || p.Rows != 100 || p.AtRisk != 0 {
		t.Fatalf("within 24h: rows %v, at risk %v, totals %d/%d; want all 100 on fake-a@batch in time", on, risk, p.Rows, p.AtRisk)
	}
	if p.EstUSD <= 0 || p.EstUSD*2 != p.SyncEquivalentUSD || p.StatsSource != "prior" {
		t.Fatalf("within 24h: est_usd %v, sync_equivalent_usd %v, stats %q; want half the sync cost, from the priors",
			p.EstUSD, p.SyncEquivalentUSD, p.StatsSource)
	}
	if len(p.Targets) != 1 || p.Targets[0].Target.String() != "fake-a@batch" || p.Targets[0].Rows != 100 ||
		p.Targets[0].StatsSource != "prior" || p.Targets[0].EstUSD != p.EstUSD {
		t.Fatalf("within 24h: targets %+v", p.Targets)
	}
	if p.EstFinish == nil || !p.EstFinish.After(srv.now) || p.EstFinish.After(srv.now.Add(24*time.Hour)) {
		t.Fatalf("within 24h: est_finish %v, want after %v and within the deadline", p.EstFinish, srv.now)
	}

	p, _ = srv.plan(t, key, bpBody(`{"operation":"support.summarize","within":"5m"}`, rows))
	if on, risk := bpOn(p); !reflect.DeepEqual(on, map[string]int{"fake-a@batch": 100}) {
		t.Fatalf("within 5m, escalate never: rows %v, at risk %v; want all 100 on fake-a@batch", on, risk)
	}

	p, _ = srv.plan(t, key, bpBody(`{"operation":"support.summarize","within":"5m","lanes":["batch","flex"],"escalate":"auto","max_cost_usd":1}`, rows))
	on, risk = bpOn(p)
	if !reflect.DeepEqual(on, map[string]int{"fake-a@flex": 100}) || len(risk) != 0 {
		t.Fatalf("within 5m, batch and flex: rows %v, at risk %v; want all 100 on fake-a@flex", on, risk)
	}
	if got := bpNoted(p, "batch_too_slow"); !slices.Equal(got, []string{"fake-a@batch", "fake-b@batch"}) {
		t.Fatalf("within 5m, batch and flex: batch_too_slow on %v; want both batch targets: %+v", got, p.Notes)
	}
	// Sync is left out, yet the all-sync cost is still the rows on the first sync target: twice the flex cost.
	if got := bpNoted(p, "lane_not_allowed"); !slices.Equal(got, []string{"fake-a@sync", "fake-b@sync"}) || p.EstUSD*2 != p.SyncEquivalentUSD {
		t.Fatalf("within 5m, batch and flex: lane_not_allowed on %v, est_usd %v, sync_equivalent_usd %v", got, p.EstUSD, p.SyncEquivalentUSD)
	}

	p, _ = srv.plan(t, key, bpBody(`{"operation":"support.summarize","within":"5m","lanes":["batch"],"escalate":"auto","max_cost_usd":1}`, rows))
	if on, risk := bpOn(p); !reflect.DeepEqual(risk, map[string]int{"fake-a@batch": 100}) || !reflect.DeepEqual(on, risk) || p.AtRisk != 100 {
		t.Fatalf("within 5m, batch only: rows %v, at risk %v (%d); want 100 at risk on fake-a@batch", on, risk, p.AtRisk)
	}

	// A deadline is the same plan as the within that reaches it.
	_, within := srv.plan(t, key, bpBody(`{"operation":"support.summarize","within":"4h"}`, rows[:5]))
	_, deadline := srv.plan(t, key, bpBody(`{"operation":"support.summarize","deadline":"`+srv.now.Add(4*time.Hour).Format(time.RFC3339)+`"}`, rows[:5]))
	if !bytes.Equal(within, deadline) {
		t.Fatalf("within 4h and the deadline 4 hours ahead plan differently:\n  within %s\ndeadline %s", within, deadline)
	}

	resp, body := srv.post(t, key, bpBody(`{"operation":"support.summarize","within":"5m","escalate":"auto"}`, rows))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "escalate auto needs max_cost_usd")
}

// An operation that says no_batch is refused with batch_refused; a sensitive operation plans as any other, and the
// answer holds no row text. A security rule.
func bpNoBatch(t *testing.T, srv *bpServer) {
	rows := bpRows(10)
	resp, body := srv.post(t, "", bpBody(`{"operation":"support.quiet"}`, rows))
	wantError(t, resp, body, http.StatusBadRequest, "batch_refused", "operation support.quiet refuses batch jobs (no_batch)")

	_, plain := srv.plan(t, "", bpBody(`{"operation":"support.summarize"}`, rows))
	_, private := srv.plan(t, "", bpBody(`{"operation":"support.private"}`, rows))
	if !bytes.Equal(private, plain) {
		t.Fatalf("the sensitive operation plans differently:\nsensitive %s\n    plain %s", private, plain)
	}
	for i := range rows {
		id := fmt.Sprintf("r%03d", i)
		if bytes.Contains(private, []byte(bpText(id))) || bytes.Contains(private, []byte("late parcel")) {
			t.Fatalf("the plan of a sensitive operation holds row text: %s", private)
		}
	}
}

// Rows whose resolve carries a privacy requirement get no flex or batch target: they plan on sync, noted
// privacy_unmet, while the other tenant's rows of the same request go to the vendor batch. A security rule.
func bpPrivacy(t *testing.T, srv *bpServer) {
	var rows []string
	var private []int64
	for i := range 8 {
		tenant := "t-open"
		if i%3 == 0 {
			tenant = bpPrivate
			private = append(private, int64(i))
		}
		rows = append(rows, bpRow(fmt.Sprintf("p%d", i), tenant))
	}
	p, _ := srv.plan(t, "", bpBody(`{"operation":"support.summarize"}`, rows))
	on, _ := bpOn(p)
	if !reflect.DeepEqual(on, map[string]int{"fake-a@sync": 3, "fake-a@batch": 5}) {
		t.Fatalf("rows %v; want t-private's 3 on fake-a@sync and the other 5 on fake-a@batch: %+v", on, p.Assignments)
	}
	for _, a := range p.Assignments {
		if a.Target.String() == "fake-a@sync" && !slices.Equal(a.Rows, private) {
			t.Fatalf("the sync assignment holds rows %v, want t-private's %v", a.Rows, private)
		}
	}
	i := slices.IndexFunc(p.Notes, func(n core.PlanNote) bool { return n.Code == "privacy_unmet" })
	if i < 0 || p.Notes[i].Rows != 3 || p.Notes[i].Target != nil {
		t.Fatalf("notes %+v; want privacy_unmet for t-private's 3 rows", p.Notes)
	}
	// A job on sync only loses nothing to the requirement: no note, as the scheduler adds none.
	p, _ = srv.plan(t, "", bpBody(`{"operation":"support.summarize","lanes":["sync"]}`, rows))
	if on, _ := bpOn(p); !reflect.DeepEqual(on, map[string]int{"fake-a@sync": 8}) ||
		slices.ContainsFunc(p.Notes, func(n core.PlanNote) bool { return n.Code == "privacy_unmet" }) {
		t.Fatalf("sync only: rows %v, notes %+v; want all 8 on fake-a@sync and no privacy_unmet", on, p.Notes)
	}

	// A group whose resolve fails is no plan: the answer names the group and why.
	resp, body := srv.post(t, "", bpBody(`{"operation":"support.summarize"}`, []string{bpRow("a", "t-open"), bpRow("b", bpRefused)}))
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		`the rows of tenant "t-refused", entity "" and unit "" do not resolve: tenant t-refused is blocked`)
}

// bpWithPrivacy is row with its own privacy, the JSON object need.
func bpWithPrivacy(row, need string) string {
	return strings.Replace(row, `"request":`, `"privacy":`+need+`,"request":`, 1)
}

// A row's own privacy narrows its resolve as a call's does: of one tenant's rows, those that carry a requirement
// plan on sync, noted privacy_unmet, and those that carry none go to the vendor batch. A requirement no vendor
// meets is no plan, and a bad one is refused. A security rule. fake-a claims no-training from here on; no later
// case carries a requirement, so the claim changes none of their plans.
func bpRowPrivacy(t *testing.T, srv *bpServer) {
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"privacy":{"no_training":"account","evidence":"test DPA, section 4"}}`,
		"--reason", "test")
	var rows []string
	var private []int64
	for i := range 6 {
		row := bpRow(fmt.Sprintf("q%d", i), "t-open")
		if i%2 == 0 {
			row = bpWithPrivacy(row, `{"no_training":true}`)
			private = append(private, int64(i))
		}
		rows = append(rows, row)
	}
	p, _ := srv.plan(t, "", bpBody(`{"operation":"support.summarize"}`, rows))
	if on, _ := bpOn(p); !reflect.DeepEqual(on, map[string]int{"fake-a@sync": 3, "fake-a@batch": 3}) {
		t.Fatalf("rows %v; want the 3 private rows on fake-a@sync and the other 3 on fake-a@batch: %+v", on, p.Assignments)
	}
	for _, a := range p.Assignments {
		if a.Target.String() == "fake-a@sync" && !slices.Equal(a.Rows, private) {
			t.Fatalf("the sync assignment holds rows %v, want the private rows %v", a.Rows, private)
		}
	}
	i := slices.IndexFunc(p.Notes, func(n core.PlanNote) bool { return n.Code == "privacy_unmet" })
	if i < 0 || p.Notes[i].Rows != 3 {
		t.Fatalf("notes %+v; want privacy_unmet for the 3 private rows", p.Notes)
	}

	// No vendor claims zero retention: the row's group does not resolve, and the answer says why.
	resp, body := srv.post(t, "", bpBody(`{"operation":"support.summarize"}`, []string{bpWithPrivacy(bpRow("z", "t-open"), `{"zdr":true}`)}))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg,
		`the rows of tenant "t-open", entity "", unit "" and privacy "zdr" do not resolve: `) ||
		!strings.Contains(msg, "no vendor of model small-1 meets zdr") {
		t.Fatalf("a requirement no vendor meets: %s", body)
	}

	// A region label must be lowercase, as in a call's privacy.
	resp, body = srv.post(t, "", bpBody(`{"operation":"support.summarize"}`, []string{bpWithPrivacy(bpRow("e", "t-open"), `{"regions":["EU"]}`)}))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, "rows[0]: privacy.regions") {
		t.Fatalf("a bad region: %s", body)
	}
}

func bpUnknownOperation(t *testing.T, srv *bpServer) {
	resp, body := srv.post(t, "", bpBody(`{"operation":"support.nope"}`, bpRows(1)))
	wantError(t, resp, body, http.StatusNotFound, "not_found", "operation support.nope does not exist: a job's operation must be registered")
}

// At most 10,000 rows and a body of at most 32 MiB. A repeated custom_id keeps its first row, as a create stores
// them: the plan is the plan of the two rows the job would hold.
func bpLimits(t *testing.T, srv *bpServer) {
	resp, body := srv.post(t, "", bpBody(`{"operation":"support.summarize"}`, bpRows(10_001)))
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "at most 10000 rows in a plan")

	rows := bpRows(3)
	rows[1] = bpRow("r000", "")
	_, repeated := srv.plan(t, "", bpBody(`{"operation":"support.summarize"}`, rows))
	_, kept := srv.plan(t, "", bpBody(`{"operation":"support.summarize"}`, []string{rows[0], rows[2]}))
	if !bytes.Equal(repeated, kept) {
		t.Fatalf("a repeated custom_id plans differently from its first row alone:\nrepeated %s\n    kept %s", repeated, kept)
	}

	big := `{"custom_id":"big","request":{"messages":[{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("x", 33<<20) + `"}]}]}}`
	resp, body = srv.post(t, "", bpBody(`{"operation":"support.summarize"}`, []string{big}))
	wantError(t, resp, body, http.StatusRequestEntityTooLarge, "invalid", "the body is larger than 33554432 bytes")
}

// A preview plans every wave of vendor batches, not only those that can start now: with fake-a at max_active 1
// and max_rows 10, 100 rows within 24 hours are 10 vendor batches on fake-a, one a minute.
func bpEveryWave(t *testing.T, srv *bpServer) {
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"max_active":1,"max_rows":10}}`, "--reason", "test")
	t.Cleanup(func() {
		srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"max_active":null,"max_rows":null}}`, "--reason", "test")
	})
	p, _ := srv.plan(t, "", bpBody(`{"operation":"support.summarize","within":"24h"}`, bpRows(100)))
	if on, risk := bpOn(p); !reflect.DeepEqual(on, map[string]int{"fake-a@batch": 100}) || len(risk) != 0 || len(p.Assignments) != 10 {
		t.Fatalf("rows %v, at risk %v, in %d assignments; want all 100 on fake-a@batch in 10", on, risk, len(p.Assignments))
	}
	if p.EstFinish == nil || !p.EstFinish.Equal(srv.now.Add(10*time.Minute)) {
		t.Fatalf("est_finish %v, want the tenth wave's, %v", p.EstFinish, srv.now.Add(10*time.Minute))
	}
}

// When the vendor batches in flight cannot be read, the plan is an error, not a plan that puts no row on a vendor
// batch for want of a free slot.
func bpSlotsUnread(t *testing.T, srv *bpServer) {
	srv.store.down.Store(true)
	defer srv.store.down.Store(false)
	resp, body := srv.post(t, "", bpBody(`{"operation":"support.summarize","within":"24h"}`, bpRows(10)))
	wantError(t, resp, body, http.StatusInternalServerError, "internal", "")
}

// bpRowsFile writes rows as a JSONL file and answers its path.
func bpRowsFile(t *testing.T, rows []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rows.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// bobr batch plan --json prints the route's plan for the file's rows; without --json it names the target and the
// notes; a refused operation and a refused spec exit 5.
func bpCommand(t *testing.T, srv *bpServer) {
	rows := bpRows(100)
	file := bpRowsFile(t, rows)
	args := []string{"batch", "plan", "--rows", file, "--op", "support.summarize", "--within", "5m", "--lanes", "batch,flex", "--escalate", "auto", "--max-cost", "1"}

	_, route := srv.plan(t, "", bpBody(`{"operation":"support.summarize","within":"5m","lanes":["batch","flex"],"escalate":"auto","max_cost_usd":1}`, rows))
	out := srv.MustCLI(t, append(slices.Clone(args), "--json")...)
	if got, want := bpJSON(t, "bobr batch plan --json", []byte(out)), bpJSON(t, "the route", route); !reflect.DeepEqual(got, want) {
		t.Fatalf("bobr batch plan --json differs from the route:\n  cli %s\nroute %s", out, route)
	}

	table := srv.MustCLI(t, args...)
	for _, want := range []string{"fake-a@flex", "batch_too_slow", "fake-b@batch", "all on sync"} {
		if !strings.Contains(table, want) {
			t.Fatalf("bobr batch plan does not name %q:\n%s", want, table)
		}
	}

	if _, errOut, code := srv.CLI(t, "batch", "plan", "--rows", file, "--op", "support.quiet"); code != cli.ExitAPI || !strings.Contains(errOut, "batch_refused") {
		t.Fatalf("--op support.quiet: exit %d, stderr %q; want 5 and batch_refused", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "batch", "plan", "--rows", file, "--op", "support.summarize", "--escalate", "auto"); code != cli.ExitAPI ||
		!strings.Contains(errOut, "escalate auto needs max_cost_usd") {
		t.Fatalf("--escalate auto with no --max-cost: exit %d, stderr %q; want 5 and the reason", code, errOut)
	}
}

// The MCP tool batch_plan takes the rows inline and answers what bobr batch plan --json prints for them.
func bpTool(t *testing.T, srv *bpServer) {
	c, _, ok := catalog.Find([]string{"batch", "plan"})
	if !ok || catalog.ToolName(c) != "batch_plan" || c.Write || c.Mutates || c.CLIOnly {
		t.Fatalf("batch plan: found %v, tool %q, write %v, mutates %v, CLI only %v", ok, catalog.ToolName(c), c.Write, c.Mutates, c.CLIOnly)
	}
	rows := bpRows(3)
	cliOut := srv.MustCLI(t, "batch", "plan", "--rows", bpRowsFile(t, rows), "--op", "support.summarize", "--within", "5m", "--json")
	res := mcpTool(t, srv.Server, "batch_plan", map[string]any{"rows": strings.Join(rows, "\n"), "op": "support.summarize", "within": "5m"})
	if res["isError"] == true {
		t.Fatalf("batch_plan: %s", mcpText(res))
	}
	if got, want := bpJSON(t, "batch_plan", []byte(mcpText(res))), bpJSON(t, "bobr batch plan --json", []byte(cliOut)); !reflect.DeepEqual(got, want) {
		t.Fatalf("batch_plan differs from bobr batch plan --json:\n mcp %s\n cli %s", mcpText(res), cliOut)
	}
}

// Plans store nothing and call no vendor: no job, no row, no event, no chunk, no ledger row, and neither fake
// vendor got a request.
func bpStoresNothing(t *testing.T, srv *bpServer) {
	for _, spec := range []string{`{"operation":"support.summarize"}`, `{"operation":"support.private","within":"5m"}`,
		`{"operation":"support.summarize","within":"5m","lanes":["flex","sync"],"escalate":"auto","max_cost_usd":1}`} {
		srv.plan(t, "", bpBody(spec, bpRows(20)))
	}
	resp, body := srv.Do(t, http.MethodGet, "/v1/batch/jobs", "")
	if resp.StatusCode != http.StatusOK || !sameJSON(t, bpJSON(t, "the job list", body), `{"jobs":[]}`) {
		t.Fatalf("the job list after plans: %d %s", resp.StatusCode, body)
	}
	srv.Settle(t)
	var n int
	err := srv.Store.Pool().QueryRow(context.Background(), `SELECT (SELECT count(*) FROM batch_jobs) + (SELECT count(*) FROM batch_rows)
		+ (SELECT count(*) FROM batch_events) + (SELECT count(*) FROM batch_chunks) + (SELECT count(*) FROM calls WHERE project = $1)`,
		srv.Project).Scan(&n)
	if err != nil || n != 0 {
		t.Fatalf("plans stored %d jobs, rows, events, chunks and ledger rows (%v)", n, err)
	}
	if len(srv.a.Requests()) != 0 || len(srv.b.Requests()) != 0 || len(srv.a.Batches()) != 0 || len(srv.b.Batches()) != 0 {
		t.Fatalf("plans reached a vendor: fake-a %d requests, %d batches; fake-b %d requests, %d batches",
			len(srv.a.Requests()), len(srv.a.Batches()), len(srv.b.Requests()), len(srv.b.Batches()))
	}
}

// With the planner not built, the route answers 404 "is not built yet".
func TestPlanRouteNotBuilt(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Batch.Planner = nil })
	resp, body := srv.Do(t, http.MethodPost, "/v1/batch/plan", `{"spec":{"operation":"support.summarize"}}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "POST /v1/batch/plan is not built yet")
}
