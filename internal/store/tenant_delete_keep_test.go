// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// tdCallIDShape is the shape of a call id: the one cache_hit_of a kept row may keep.
const tdCallIDShape = `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`

// tdContentLeft is the condition that a ledger row still holds content a keep usage delete clears, written out here
// on its own so the tests do not trust the delete's own list.
const tdContentLeft = `(session_id <> '' OR trace_id <> '' OR parent_span_id <> '' OR entity <> '' OR unit_key <> ''
	OR external_id IS NOT NULL OR error_message <> '' OR has_capture OR usage_raw IS NOT NULL OR tenant_key_id <> ''
	OR experiment <> '' OR NOT variant_forced
	OR (cache_hit_of <> '' AND cache_hit_of !~ '` + tdCallIDShape + `')
	OR facts - 'bridge' - 'declined' <> '{}'::jsonb OR coalesce(facts->>'bridge', '') <> '' OR coalesce(facts->>'declined', '') <> '')`

// tdUsage gives every ledger row of tenant in project a value in each column that can hold content, and usage of its
// own: tokens, units, costs, a failed first attempt, both payers, a run tag on the call outside the trace, and adapter
// facts. The call outside the trace is a cache hit of a call in the trace, which cache_hit_of names by its call id; a
// second attempt holds an app's text there instead. The rows of the call in the trace share one time, so a batch of rows
// ends between rows of the same time.
func tdUsage(t *testing.T, st *store.PG, project, tenant string) {
	t.Helper()
	tdExec(t, st, `UPDATE calls SET entity = 'user-' || tenant, unit_key = 'unit-' || id::text, external_id = 'ext-' || id::text,
		error_message = 'the vendor said: hello from ' || tenant, has_capture = true, tenant_key_id = 'tk_live_' || tenant,
		cache_status = CASE WHEN session_id = '' THEN 'hit' ELSE cache_status END,
		cache_hit_of = CASE WHEN session_id = '' THEN (SELECT s.call_id::text FROM calls s WHERE s.project = calls.project
				AND s.tenant = calls.tenant AND s.session_id <> '' ORDER BY s.id LIMIT 1)
			WHEN attempt = 2 THEN 'the app said: hello from ' || tenant ELSE '' END,
		usage_raw = '{"prompt_tokens": 101, "echo": "hello"}', caller = 'backend', experiment = 'exp-1',
		payer = CASE WHEN attempt = 2 THEN 'tenant' ELSE 'operator' END,
		input_tokens = 100 + attempt, output_tokens = 20 * attempt, cache_read_tokens = 5, cache_write_tokens = 2,
		reasoning_tokens = 3, units = 2.5, vendor_cost_usd = 0.0009, cost_usd = 0.001 * attempt + 0.0005, latency_ms = 300 * attempt,
		status = CASE WHEN session_id <> '' AND attempt = 1 THEN 'error' ELSE 'ok' END,
		error_kind = CASE WHEN session_id <> '' AND attempt = 1 THEN 'rate_limit' ELSE '' END,
		http_status = CASE WHEN session_id <> '' AND attempt = 1 THEN 429 ELSE 200 END,
		run = CASE WHEN session_id = '' THEN 'climb-7' ELSE '' END,
		facts = CASE WHEN session_id = '' THEN '{"language": "en"}'::jsonb WHEN attempt = 2 THEN '{"bridge": "ocr", "voice": "v1"}'::jsonb
			ELSE '{"declined": "temperature", "size": "512x512"}'::jsonb END,
		started_at = date_trunc('hour', now()) - CASE WHEN session_id = '' THEN interval '3 days' ELSE interval '2 hours' END
		WHERE project = $1 AND tenant = $2`, project, tenant)
}

// tdBudgets are budgets over the tenants' rows: by tenant in dollars, by model in tokens for the caller, by vendor in
// calls of the operator's payer.
var tdBudgets = map[string]core.BudgetSpec{
	"by-tenant": {Match: core.BudgetScope{Tenant: []string{"acme", "beta"}}, SplitBy: []core.BudgetDim{core.BudgetDimTenant},
		Metric: core.BudgetUSD, Window: core.BudgetMonth, Limit: 10},
	"by-model": {Match: core.BudgetScope{Caller: []string{"backend"}}, SplitBy: []core.BudgetDim{core.BudgetDimModel},
		Metric: core.BudgetTokens, Window: core.BudgetWeek, Limit: 1e6},
	"by-vendor": {Match: core.BudgetScope{Payer: []string{core.PayerOperator}, Tenant: []string{"acme"}},
		SplitBy: []core.BudgetDim{core.BudgetDimVendor}, Metric: core.BudgetCalls, Window: core.BudgetDay, Limit: 100},
}

// tdTotals answers, as JSON by name, every aggregate read of the ledger a deployment bills, budgets or limits by, for
// acme and for the whole project: the spend report by each of its keys, filtered by acme, by its payer, by its tagged
// rows and by its caller; the budgets' ledger sums, previews and forecasts; the quotas' spend; capacity; the catalog's
// usage and drift sums; the cache's daily usage; and the hourly rollups, computed again from the ledger.
func tdTotals(t *testing.T, st *store.PG, now time.Time) map[string]string {
	t.Helper()
	ctx := context.Background()
	since, until := now.Add(-10*24*time.Hour), now.Add(time.Hour)
	out := map[string]string{}
	put := func(name string, v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(b)
	}
	yes, no := true, false
	for _, by := range []string{"group", "operation", "model", "vendor", "tier", "status", "day", "run", "lane", "experiment", "source",
		"payer", "tenant", "variant", "caller"} {
		rows, err := st.Spend(ctx, "demo", core.SpendFilter{By: by, Tenant: "acme", Since: since, Until: until, Limit: 1000})
		put("spend acme by "+by, rows, err)
	}
	for name, f := range map[string]core.SpendFilter{
		"spend by tenant":            {By: "tenant"},
		"spend acme daily by model":  {By: "model", Interval: "day", Tenant: "acme"},
		"spend acme tagged":          {By: "run", Tenant: "acme", Tagged: &yes},
		"spend acme untagged":        {By: "operation", Tenant: "acme", Tagged: &no},
		"spend acme operator":        {By: "model", Tenant: "acme", Payer: core.PayerOperator},
		"spend acme tenant payer":    {By: "model", Tenant: "acme", Payer: core.PayerTenant},
		"spend acme backend":         {By: "status", Tenant: "acme", Caller: "backend"},
		"spend acme trusted run tag": {By: "tenant", Tenant: "acme", Run: "climb-7", Trusted: &yes},
	} {
		f.Since, f.Until, f.Limit = since, until, 1000
		rows, err := st.Spend(ctx, "demo", f)
		put(name, rows, err)
	}
	for name, spec := range tdBudgets {
		start, _ := spec.Defaults().WindowAt(now)
		buckets, _, err := st.LedgerSum(ctx, "demo", spec, start)
		put("ledger sum "+name, buckets, err)
		preview, err := st.PreviewBudget(ctx, "demo", spec, now)
		put("budget preview "+name, preview, err)
	}
	forecast, err := st.BudgetForecast(ctx, "demo", tdBudgets, now)
	put("budget forecast", forecast, err)
	quota, err := st.QuotaSpend(ctx, "demo", "tenant", []string{"acme", "beta"}, since)
	put("quota spend by tenant", quota, err)
	quota, err = st.QuotaSpend(ctx, "demo", "caller", []string{"backend"}, since)
	put("quota spend by caller", quota, err)
	capacity, err := st.CapacityUsage(ctx, "demo", since)
	put("capacity usage", capacity, err)
	cacheCalls, err := st.CacheCallStats(ctx, "demo", "", since, until)
	put("cache call stats", cacheCalls, err)
	usage, err := st.UsageSums(ctx, core.UsageQuery{Project: "demo", Model: "small", Since: since, Until: until, ByLane: true})
	put("usage sums", usage, err)
	drift, err := st.DriftSums(ctx, "demo", since)
	put("drift sums", drift, err)
	cache, err := st.DailyCacheUsage(ctx, core.CachePredictionQuery{Project: "demo", Since: since, Until: until})
	put("daily cache usage", cache, err)
	out["hourly rollups"] = tdRollups(t, st, now)
	return out
}

// tdRollups computes every hourly rollup of project demo again from the ledger and answers them as JSON.
func tdRollups(t *testing.T, st *store.PG, now time.Time) string {
	t.Helper()
	ctx := context.Background()
	if err := st.MarkRollupsDirty(ctx, "demo", now.Add(-10*24*time.Hour), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := st.RefreshRollups(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	return tdRollupRows(t, st)
}

// tdRollupRows answers the hourly rollups of project demo as they are stored, as JSON.
func tdRollupRows(t *testing.T, st *store.PG) string {
	t.Helper()
	var s string
	if err := st.Pool().QueryRow(context.Background(), `SELECT coalesce(jsonb_agg(to_jsonb(h) ORDER BY to_jsonb(h)::text), '[]')::text
		FROM calls_hourly h WHERE project = 'demo'`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// tdAB answers, as JSON by name, the A/B reads of project demo's experiment exp-1, which every row tdUsage writes is
// in: the arms' sums and each unit's outcome conversion, by each unit kind, and the planner's baseline of the
// operation, which reads every row of it, in an experiment or not.
func tdAB(t *testing.T, st *store.PG, now time.Time) map[string]string {
	t.Helper()
	ctx := context.Background()
	out := map[string]string{}
	put := func(name string, v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(b)
	}
	since := now.Add(-10 * 24 * time.Hour)
	metrics := []core.MetricPair{{Name: "cost_per_call", Num: core.UnitColCost, Den: core.UnitColCalls},
		{Name: "calls_per_unit", Num: core.UnitColCalls, Den: core.UnitColOne}}
	for _, unit := range []core.UnitKind{core.UnitUnit, core.UnitTenant, core.UnitEntity, core.UnitCall} {
		q := core.SumsQuery{Experiment: "exp-1", Unit: unit, Since: since, Until: now.Add(time.Hour), Window: time.Hour, Now: now,
			Metrics: metrics}
		arms, err := st.ArmSums(ctx, "demo", q)
		put("arm sums by "+string(unit), arms, err)
		outcomes, err := st.OutcomeSums(ctx, "demo", q, "conversion")
		slices.SortFunc(outcomes, func(a, b core.UnitOutcome) int { return strings.Compare(a.Unit, b.Unit) })
		put("outcome sums by "+string(unit), outcomes, err)
		for _, m := range metrics {
			sums, days, err := st.PlanBaseline(ctx, "demo", core.ABPlanInput{Operation: "support.reply", Unit: unit, Since: since}, m)
			put("plan baseline "+m.Name+" by "+string(unit), []any{sums, days}, err)
		}
	}
	return out
}

// tdLedger answers tenant's ledger rows as the ledger list reads them, by id, as JSON. With cleared, it answers them as
// a keep usage delete must leave them: the columns it clears empty, cache_hit_of only when it is a call id, and of the
// facts only whether bridge and declined are there.
func tdLedger(t *testing.T, st *store.PG, tenant string, cleared bool) map[string]string {
	t.Helper()
	rows, _, err := st.ListCalls(context.Background(), "demo", core.CallFilter{Tenant: tenant, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		if cleared {
			r.SessionID, r.TraceID, r.ParentSpanID, r.Entity, r.UnitKey, r.ExternalID, r.ErrorMessage, r.HasCapture = "", "", "", "", "", "",
				"", false
			r.TenantKeyID, r.Experiment, r.VariantForced = "", "", true
			if !regexp.MustCompile(tdCallIDShape).MatchString(r.CacheHitOf) {
				r.CacheHitOf = ""
			}
			r.Usage.Raw = nil
			var facts map[string]string
			for _, k := range []string{core.FactBridge, core.FactDeclined} {
				if _, ok := r.Usage.Facts[k]; ok {
					if facts == nil {
						facts = map[string]string{}
					}
					facts[k] = ""
				}
			}
			r.Usage.Facts = facts
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		out[r.ID] = string(b)
	}
	return out
}

// tdRowsOf answers every column of tenant's ledger rows as stored, as JSON.
func tdRowsOf(t *testing.T, st *store.PG, tenant string) string {
	t.Helper()
	var s string
	if err := st.Pool().QueryRow(context.Background(), `SELECT coalesce(jsonb_agg(to_jsonb(c) ORDER BY id), '[]')::text FROM calls c
		WHERE project = 'demo' AND tenant = $1`, tenant).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// A keep usage delete of acme, in batches of 2: acme's 6 ledger rows stay with every content column cleared and every
// other column as it was; everything else of acme goes, exactly as the delete without keep removes it, and the dry
// run counts the same; beta's rows of every kind stay as they were; every aggregate read of the ledger (spend, the
// budgets, quotas, capacity, the usage sums and the hourly rollups computed again) answers the same before and after,
// and no hour is marked dirty; the changes say what was kept; and a rerun deletes nothing and keeps the same 6 rows.
func TestDeleteTenantDataKeepUsage(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	store.SetTenantBatches(t, 2, 2, 2)
	for i := range 2 {
		tdWorldAs(t, st, "demo", "beta", fmt.Sprintf("beta-%d", i))
	}
	tdUsage(t, st, "demo", "beta")
	beta := tdCounts(t, st)
	var want core.TenantDeletion
	for i := range 2 {
		want.Add(tdWorldAs(t, st, "demo", "acme", fmt.Sprintf("acme-%d", i)))
	}
	tdUsage(t, st, "demo", "acme")
	want.KeptCalls, want.Calls = want.Calls, 0
	if want.KeptCalls != 6 {
		t.Fatalf("acme's worlds hold %d ledger rows, want 6", want.KeptCalls)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme' AND `+tdContentLeft); n != 6 {
		t.Fatalf("%d of acme's 6 rows hold content before the delete", n)
	}
	now := time.Now()
	before, abBefore := tdTotals(t, st, now), tdAB(t, st, now)
	betaRows, acmeLedger := tdRowsOf(t, st, "beta"), tdLedger(t, st, "acme", true)
	// Each kept row records the transaction that cleared it.
	tdExec(t, st, `CREATE TABLE td_updated (xid bigint)`)
	tdExec(t, st, `CREATE FUNCTION td_updated() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO td_updated VALUES (txid_current()); RETURN NEW; END $$`)
	tdExec(t, st, `CREATE TRIGGER td_updated AFTER UPDATE ON calls FOR EACH ROW EXECUTE FUNCTION td_updated()`)

	dry, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, true, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || dry.Keep != core.TenantKeepUsage || dry.Counts != want || dry.Complete != nil || dry.ChangeID != 0 {
		t.Errorf("dry run %+v, want keep usage and counts %+v", dry, want)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme' AND `+tdContentLeft); n != 6 {
		t.Fatalf("the dry run cleared rows: %d of 6 hold content", n)
	}
	rollups, dirty := tdRollupRows(t, st), delCount(t, st, `calls_hourly_dirty WHERE project = 'demo'`)

	res, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if res.Keep != core.TenantKeepUsage || res.Counts != want || res.Counts != dry.Counts {
		t.Errorf("deleted %+v, want %+v, the dry run counted %+v", res.Counts, want, dry.Counts)
	}
	if res.Complete == nil || !*res.Complete || res.Remaining == nil || *res.Remaining != (core.TenantRemaining{}) {
		t.Errorf("complete %v, remaining %v: want complete, nothing left", res.Complete, res.Remaining)
	}

	// No hour was marked dirty, and the stored rollups are as they were.
	if n := delCount(t, st, `calls_hourly_dirty WHERE project = 'demo'`); n != dirty {
		t.Errorf("%d hours dirty after the delete, %d before: want none marked", n, dirty)
	}
	if got := tdRollupRows(t, st); got != rollups {
		t.Errorf("the stored rollups changed:\nbefore %s\nafter  %s", rollups, got)
	}
	// acme's rows stay, with no content and every other column as it was; beta's are untouched.
	if n, m := delCount(t, st, `calls WHERE tenant = 'acme'`), delCount(t, st, `calls WHERE tenant = 'acme' AND `+tdContentLeft); n != 6 || m != 0 {
		t.Errorf("acme has %d ledger rows, %d holding content; want 6 and 0", n, m)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme' AND facts ? 'bridge'`); n != 2 {
		t.Errorf("%d of acme's rows keep the bridge fact, want 2", n)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme' AND cache_hit_of ~ '`+tdCallIDShape+`'`); n != 2 {
		t.Errorf("%d of acme's rows keep the call id their cache hit served, want 2", n)
	}
	if got := tdLedger(t, st, "acme", false); !maps.Equal(got, acmeLedger) {
		for id, row := range acmeLedger {
			if got[id] != row {
				t.Errorf("acme's row %s:\nwant %s\ngot  %s", id, row, got[id])
			}
		}
	}
	if got := tdRowsOf(t, st, "beta"); got != betaRows {
		t.Errorf("beta's rows changed:\nbefore %s\nafter  %s", betaRows, got)
	}
	// Everything else of acme went: every table holds beta's rows alone, but for acme's kept ledger rows.
	wantRows := maps.Clone(beta)
	wantRows["calls"] += 6
	if got := tdCounts(t, st); !maps.Equal(got, wantRows) {
		for _, table := range tdTables {
			if got[table] != wantRows[table] {
				t.Errorf("%s: %d rows after, want %d", table, got[table], wantRows[table])
			}
		}
	}
	for _, q := range []string{`traces WHERE tenant = 'acme'`, `spans WHERE tenant = 'acme'`, `eval_runs WHERE tenant = 'acme'`,
		`captures WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'acme') OR call_id IN (SELECT call_id FROM calls WHERE tenant = 'acme')`,
		`call_prefixes WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'acme')`,
		`call_verdicts WHERE call_id IN (SELECT call_id FROM calls WHERE tenant = 'acme')`,
		`eval_scores WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'acme')`,
		`eval_label_items WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'acme')`,
		`eval_results WHERE call_id IN (SELECT id FROM calls WHERE tenant = 'acme')`,
		`eval_scores WHERE session_id LIKE 'chat-acme%'`, `trace_comments WHERE session_id LIKE 'chat-acme%'`,
		`prompt_archive WHERE tenant = 'acme'`, `tenant_keys WHERE tenant = 'acme'`, `picks WHERE tenant = 'acme'`,
		`response_cache WHERE source_tenant = 'acme'`, `ab_outcomes WHERE tenant = 'acme'`} {
		if n := delCount(t, st, q); n != 0 {
			t.Errorf("%s: %d left", q, n)
		}
	}
	// No transaction cleared more than a batch of rows.
	if n := delCount(t, st, `(SELECT xid FROM td_updated GROUP BY xid HAVING count(*) > 2) x`); n != 0 {
		t.Errorf("%d transactions cleared more than 2 rows", n)
	}
	if n := delCount(t, st, `td_updated`); n != 6 {
		t.Errorf("%d rows cleared, want 6", n)
	}

	// Every aggregate read answers the same: the rows still count, by every key that is not content. Spend by experiment
	// counts them under no experiment, with the same sums, and the same total.
	after := tdTotals(t, st, now)
	for name, b := range before {
		if name == tdByExperiment {
			continue
		}
		if after[name] != b {
			t.Errorf("%s changed:\nbefore %s\nafter  %s", name, b, after[name])
		}
	}
	var byExperiment []core.SpendRow
	if err := json.Unmarshal([]byte(before[tdByExperiment]), &byExperiment); err != nil || len(byExperiment) != 2 ||
		byExperiment[0].Key != "exp-1" {
		t.Fatalf("%s before the delete: %s %v, want one experiment and the total", tdByExperiment, before[tdByExperiment], err)
	}
	byExperiment[0].Key = ""
	if b, _ := json.Marshal(byExperiment); after[tdByExperiment] != string(b) {
		t.Errorf("%s:\nafter  %s\nwant   %s", tdByExperiment, after[tdByExperiment], b)
	}
	// The A/B reads no longer count acme's calls: they answer as they do once its rows are deleted, which the delete
	// without keep below checks.
	abKeep := tdAB(t, st, now)

	// The changes say what the run kept.
	ch := tdChanges(t, st, "demo")
	if len(ch) != 2 {
		t.Fatalf("changes %v, want two", ch)
	}
	for i, stage := range []string{"started", "done"} {
		if c := ch[i]; c["stage"] != stage || c["keep"] != core.TenantKeepUsage || c["complete"] != (stage == "done") {
			t.Errorf("change %d: %v", i, c)
		}
	}
	if counts, _ := ch[1]["counts"].(map[string]any); counts["calls"] != 0.0 || counts["kept_calls"] != 6.0 {
		t.Errorf("the done change's counts %v", ch[1]["counts"])
	}

	// A rerun deletes nothing, rewrites no row, keeps the same 6 rows, and its dry run counts the same.
	tdExec(t, st, `TRUNCATE td_updated`)
	dry, err = st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, true, tdAudit)
	if err != nil || dry.Counts != (core.TenantDeletion{KeptCalls: 6}) {
		t.Errorf("the rerun's dry run %+v %v, want 6 rows kept and nothing else", dry.Counts, err)
	}
	again, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if again.Counts != (core.TenantDeletion{KeptCalls: 6}) || again.Complete == nil || !*again.Complete {
		t.Errorf("the rerun %+v, complete %v; want 6 rows kept, nothing deleted, complete", again.Counts, again.Complete)
	}
	if n := delCount(t, st, `td_updated`); n != 0 {
		t.Errorf("the rerun rewrote %d rows", n)
	}
	if got := tdRowsOf(t, st, "beta"); got != betaRows {
		t.Error("the rerun changed beta's rows")
	}
	if got := tdTotals(t, st, now); !maps.Equal(got, after) {
		t.Error("the rerun changed an aggregate read")
	}

	// A delete that keeps nothing then removes the kept rows, and marks their hours dirty, so the rollups drop them.
	rows, err := st.Pool().Query(ctx, `SELECT DISTINCT date_trunc('hour', started_at, 'UTC') FROM calls WHERE tenant = 'acme'`)
	if err != nil {
		t.Fatal(err)
	}
	hours, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil || len(hours) != 2 {
		t.Fatalf("acme's kept rows are in hours %v %v, want 2", hours, err)
	}
	if n := delCount(t, st, `calls_hourly_dirty`); n != 0 {
		t.Fatalf("%d hours dirty before the delete without keep, want the rollups computed", n)
	}
	full, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil || full.Keep != "" || full.Counts != (core.TenantDeletion{Calls: 6}) || full.Complete == nil || !*full.Complete {
		t.Errorf("a delete without keep after keep usage: %+v complete %v %v, want the 6 kept rows deleted", full.Counts,
			full.Complete, err)
	}
	if n := delCount(t, st, `calls_hourly_dirty WHERE project = 'demo' AND hour = ANY($1)`, hours); n != 2 {
		t.Errorf("%d of the kept rows' 2 hours marked dirty, want both", n)
	}
	if got := tdCounts(t, st); !maps.Equal(got, beta) {
		t.Errorf("rows after the delete without keep %v, want beta's alone %v", got, beta)
	}
	abFull := tdAB(t, st, now)
	for _, name := range []string{"arm sums by unit", "outcome sums by unit", "plan baseline calls_per_unit by unit"} {
		if abFull[name] == abBefore[name] {
			t.Errorf("%s did not count acme's calls before the deletes: the test needs it to", name)
		}
	}
	for name, got := range abFull {
		if got != abKeep[name] {
			t.Errorf("%s after keep usage differs from the delete without keep:\nkeep usage %s\nwithout    %s", name, abKeep[name], got)
		}
	}
}

// tdByExperiment is the spend read that a keep usage delete changes: its rows leave their A/B experiment.
const tdByExperiment = "spend acme by experiment"

// What comes in while a keep usage delete runs: a call of acme written after the run cleared the rows of its time holds
// content, so the run answers complete false with it in remaining.calls; a capture queued for a kept row lands after
// the run. A rerun clears the call and deletes the capture, which a delete without keep could not find, and answers
// complete.
func TestDeleteTenantDataKeepUsageLate(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	call := core.NewID()
	tdCall(t, st, "demo", "acme", call, call, 1, "chat-1", tdHex("trace-1", 32))
	tdExec(t, st, `CREATE FUNCTION td_late() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		  INSERT INTO calls (id, call_id, attempt, project, started_at, operation, grp, variant, type, model, vendor,
		    vendor_model, status, cost_source, trusted, source, tenant, session_id, cost_usd)
		  VALUES (gen_random_uuid(), gen_random_uuid(), 1, 'demo', now() + interval '1 minute', 'support.reply', 'support', 'default',
		    'chat', 'small', 'fake', 'small-1', 'ok', 'price', true, 'gateway', 'acme', 'late-session', 0.002);
		  RETURN NULL;
		END $$`)
	tdExec(t, st, `CREATE TRIGGER td_late AFTER DELETE ON ab_archive_experiments FOR EACH STATEMENT EXECUTE FUNCTION td_late()`)
	tdExec(t, st, `INSERT INTO ab_archive_experiments (project, name, tenant, origin_at, external_id, imported_by)
		VALUES ('demo', 'exp-late', 'acme', now(), 'exp-late', 'admin')`)

	res, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts.KeptCalls != 1 || res.Complete == nil || *res.Complete || res.Remaining == nil ||
		*res.Remaining != (core.TenantRemaining{Calls: 1}) {
		t.Errorf("kept %d, complete %v, remaining %+v; want 1 kept, not complete, the late call remaining", res.Counts.KeptCalls,
			res.Complete, res.Remaining)
	}
	tdExec(t, st, `DROP TRIGGER td_late ON ab_archive_experiments`)
	putCapture(t, st, "demo", call) // the queued capture of the kept row lands

	again, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TenantDeletion{KeptCalls: 2, Captures: 1}); again.Counts != want || again.Complete == nil || !*again.Complete {
		t.Errorf("the rerun %+v, complete %v; want %+v and complete", again.Counts, again.Complete, want)
	}
	if n, m := delCount(t, st, `calls WHERE tenant = 'acme' AND `+tdContentLeft), delCount(t, st, `captures`); n != 0 || m != 0 {
		t.Errorf("%d of acme's rows hold content and %d captures are left, want none", n, m)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme'`); n != 2 {
		t.Errorf("acme has %d ledger rows, want both kept", n)
	}
}

// A capture queued for a kept row that lands after the keep step cleared the row, with nothing else of acme late, keeps
// the run from being complete, with the row in remaining.calls: the kept row still ties the capture to acme. A rerun
// deletes the capture and answers complete.
func TestDeleteTenantDataKeepUsageLateCapture(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	call := core.NewID()
	tdCall(t, st, "demo", "acme", call, call, 1, "chat-1", "")
	tdExec(t, st, `CREATE FUNCTION td_late_capture() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
		  INSERT INTO captures (call_id, project, expires_at, request, response)
		    VALUES ('`+call+`', 'demo', now() + interval '1 day', '\x01', '\x02');
		  RETURN NULL;
		END $$`)
	tdExec(t, st, `CREATE TRIGGER td_late_capture AFTER DELETE ON ab_archive_experiments FOR EACH STATEMENT
		EXECUTE FUNCTION td_late_capture()`)
	tdExec(t, st, `INSERT INTO ab_archive_experiments (project, name, tenant, origin_at, external_id, imported_by)
		VALUES ('demo', 'exp-late', 'acme', now(), 'exp-late', 'admin')`)

	res, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if n := delCount(t, st, `captures WHERE call_id = $1`, call); n != 1 {
		t.Fatalf("%d captures of the kept row after the delete, want the late one", n)
	}
	if res.Counts.KeptCalls != 1 || res.Complete == nil || *res.Complete || res.Remaining == nil ||
		*res.Remaining != (core.TenantRemaining{Calls: 1}) {
		t.Errorf("kept %d, complete %v, remaining %+v; want 1 kept, not complete, the row with the capture remaining",
			res.Counts.KeptCalls, res.Complete, res.Remaining)
	}
	tdExec(t, st, `DROP TRIGGER td_late_capture ON ab_archive_experiments`)

	again, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TenantDeletion{KeptCalls: 1, Captures: 1}); again.Counts != want || again.Complete == nil || !*again.Complete {
		t.Errorf("the rerun %+v, complete %v; want %+v and complete", again.Counts, again.Complete, want)
	}
	if n := delCount(t, st, `captures`); n != 0 {
		t.Errorf("%d captures left, want none", n)
	}
}

// A tenant delete takes keep usage or nothing: any other keep is refused before anything is read or deleted.
func TestDeleteTenantDataKeepRefuses(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	tdWorld(t, st, "demo", "acme")
	for _, keep := range []string{"all", "Usage", "usage ", "calls"} {
		for _, dry := range []bool{true, false} {
			if _, err := st.DeleteTenantData(ctx, "demo", "acme", keep, dry, tdAudit); !errors.Is(err, core.ErrInvalid) {
				t.Errorf("keep %q, dry run %v: %v, want invalid", keep, dry, err)
			}
		}
	}
	if n, m := delCount(t, st, `calls WHERE tenant = 'acme' AND session_id <> ''`), len(tdChanges(t, st, "demo")); n != 2 || m != 0 {
		t.Errorf("a refused keep left %d of acme's 2 rows in their session and wrote %d changes", n, m)
	}
}

// A kept row of acme in beta's trace no longer ties acme to it: the keep step marks the trace dirty, so it is summed up
// again, and its summary no longer carries acme's session, which it took from acme's row; beta's span stays.
func TestDeleteTenantDataKeepUsageOtherTenantsTrace(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	trace := tdHex("beta-trace", 32)
	tdSpan(t, st, "demo", "beta", trace, tdHex("beta-span", 16), "")
	call := core.NewID()
	tdCall(t, st, "demo", "acme", call, call, 1, "acme-chat", trace)
	if _, err := st.RefreshTraces(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if n := delCount(t, st, `traces WHERE trace_id = $1 AND session_id = 'acme-chat'`, trace); n != 1 {
		t.Fatalf("beta's trace summary does not carry acme's session (%d): the test needs it to", n)
	}
	res, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil || res.Counts != (core.TenantDeletion{KeptCalls: 1}) {
		t.Fatalf("delete %+v %v, want acme's row kept", res.Counts, err)
	}
	if n := delCount(t, st, `traces_dirty WHERE trace_id = $1`, trace); n != 1 {
		t.Errorf("beta's trace is not marked to be summed up again")
	}
	if _, err := st.RefreshTraces(ctx, 10); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		`traces WHERE trace_id = '` + trace + `'`:                               1,
		`traces WHERE session_id = 'acme-chat'`:                                 0,
		`spans WHERE trace_id = '` + trace + `' AND tenant = 'beta'`:            1,
		`calls WHERE id = '` + call + `' AND trace_id = '' AND tenant = 'acme'`: 1,
	} {
		if n := delCount(t, st, q); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
}

// The last transaction of a keep usage delete holds the project's change lock, and its count of what is left reads no
// ledger row: all of the tenant's rows are still there, and the run reads which still hold content before it. Without
// keep it counts the tenant's rows, which are few by then.
func TestDeleteTenantDataKeepUsageLockedCountReadsNoLedger(t *testing.T) {
	st := testdb.Store(t)
	onCalls := regexp.MustCompile(`(?m) on calls( |$)`)
	for keep, wantCalls := range map[string]bool{"": true, core.TenantKeepUsage: false} {
		rows, err := st.Pool().Query(context.Background(), `EXPLAIN (COSTS OFF) `+store.TenantRemainingSQL(keep), "demo", "acme")
		if err != nil {
			t.Fatal(err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		plan := strings.Join(lines, "\n")
		if got := onCalls.MatchString(plan); got != wantCalls {
			t.Errorf("keep %q: the count reads calls %v, want %v:\n%s", keep, got, wantCalls, plan)
		}
	}
}

// tdKeptColumns are the ledger columns a keep usage delete keeps on each row as they are, with why: every column of
// calls is here or in store.TenantClearedColumns (TestKeepUsageColumnsClassified). docs/tenancy.md has the same table.
var tdKeptColumns = map[string]string{
	"id": "the row's own id", "call_id": "groups the attempts of a call", "attempt": "last-attempt and fallback counts",
	"project": "scope", "tenant": "whose usage it is", "started_at": "every window",
	"operation": "spend, budgets, rollups", "grp": "spend, budgets, rollups", "variant": "spend by variant, rollups",
	"type": "the operation type", "model": "spend, budgets, rollups", "model_version": "the price table it was priced on",
	"family": "catalog reads", "catalog_model": "catalog reads", "vendor": "spend, budgets, rollups",
	"vendor_model": "rollups, capacity", "tier": "route tier", "fell_back": "rollup fallbacks", "lane": "spend by lane",
	"job_id": "bobr's batch job id", "status": "outcome", "error_kind": "outcome, budget call counts, capacity",
	"http_status": "outcome", "finish_reason": "rollup length stops", "stream": "outcome",
	"input_tokens": "tokens", "cache_read_tokens": "tokens", "cache_write_tokens": "tokens", "cache_write_long_tokens": "tokens",
	"reasoning_tokens": "tokens", "output_tokens": "tokens", "audio_input_tokens": "tokens", "image_input_tokens": "tokens",
	"audio_output_tokens": "tokens", "image_output_tokens": "tokens", "units": "units", "unit_kind": "what units count",
	"units_counted": "units", "dimensions": "embedding size", "cost_usd": "cost", "vendor_cost_usd": "cost drift",
	"cost_source": "unpriced counts", "saved_usd": "cache savings", "latency_ms": "latency", "ttft_ms": "latency",
	"cache_status": "cache savings, rollups", "cache_reason": "cache stats", "cache_plan_id": "the prompt-cache plan",
	"thinking_asked": "the level billed", "thinking_sent": "the level billed", "thinking_caller": "the level asked",
	"schema_mode": "how JSON was asked", "prompt_name": "prompt stats", "prompt_version": "prompt stats",
	"config_hash": "a hash of the resolved config", "picked": "a model name", "budget_action": "budget reports",
	"budget_name": "budget reports", "left_out": "bobr's own text",
	"caller": "budgets, quotas, spend by caller", "payer": "budgets, spend by payer", "trusted": "trusted and untrusted budgets",
	"source": "spend by source, rollups", "run": "spend by run, the usage sums' production split",
	"privacy": "the requirement", "privacy_met": "the requirement met", "sensitive": "a flag",
}

// Every column of the ledger is either kept or cleared by a keep usage delete, and none is both: a column added later
// fails here until it is put on one side.
func TestKeepUsageColumnsClassified(t *testing.T) {
	st := testdb.Store(t)
	rows, err := st.Pool().Query(context.Background(), `SELECT column_name::text FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'calls' ORDER BY ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	cols, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	cleared := store.TenantClearedColumns()
	for _, c := range cleared {
		if _, ok := tdKeptColumns[c]; ok {
			t.Errorf("%s is both kept and cleared", c)
		}
	}
	for _, c := range cols {
		if _, ok := tdKeptColumns[c]; !ok && !slices.Contains(cleared, c) {
			t.Errorf("calls.%s is neither kept nor cleared by a keep usage delete: classify it", c)
		}
	}
	for _, c := range append(slices.Sorted(maps.Keys(tdKeptColumns)), cleared...) {
		if !slices.Contains(cols, c) {
			t.Errorf("%s is not a column of calls", c)
		}
	}
}

// tdBatchJob writes a running batch job of project with one row a state (tdBatchJobIn).
func tdBatchJob(t *testing.T, st *store.PG, project string, rows []tdBatchRow) string {
	t.Helper()
	return tdBatchJobIn(t, st, project, "running", rows)
}

// tdBatchJobIn writes a batch job of project in state with one row a state, each named by tenant and holding a sealed
// request of its bytes (none when taken: a sensitive read deleted it) and a result when it has ended. The job's bytes
// are those of the requests it still holds, and its counts those of its rows. It answers the job's id.
func tdBatchJobIn(t *testing.T, st *store.PG, project, state string, rows []tdBatchRow) string {
	t.Helper()
	job := core.NewID()
	var bytes int64
	counts := map[string]int{"total": len(rows)}
	for _, r := range rows {
		if !r.taken {
			bytes += r.bytes
		}
		counts[r.state]++
	}
	b, err := json.Marshal(counts)
	if err != nil {
		t.Fatal(err)
	}
	tdExec(t, st, `INSERT INTO batch_jobs (id, project, operation, state, spec, created_by, created_by_kind, counts, bytes, open)
		VALUES ($1, $2, 'support.reply', $3, '{}', 'admin', 'key', $4, $5, true)`, job, project, state, string(b), bytes)
	for seq, r := range rows {
		request, result := []byte("sealed request"), []byte("sealed result")
		if r.taken {
			request, result = nil, nil
		}
		if r.state == "queued" || r.state == "running" {
			result = nil
		}
		tdExec(t, st, `INSERT INTO batch_rows (job_id, seq, id, custom_id, state, tenant, entity, bytes, request, result, error_message)
			VALUES ($1, $2, $3, $4, $5, $6, 'user-' || $6, $7, $8, $9, 'the vendor said: hello')`,
			job, seq, core.NewID(), fmt.Sprintf("row-%d", seq), r.state, r.tenant, r.bytes, request, result)
	}
	return job
}

type tdBatchRow struct {
	tenant, state string
	bytes         int64
	taken         bool
}

// tdLateChunk gives job a vendor batch abandoned at its last moment and not ended yet, as escalation leaves one: the
// late poller polls it until the vendor ends it, so a billed answer of it can still come for any row of the job.
func tdLateChunk(t *testing.T, st *store.PG, project, job string) string {
	t.Helper()
	return tdVendorChunk(t, st, project, job, "abandoned", "")
}

// tdVendorChunk gives job a vendor batch sent now and not ended, in state with error chunkErr, and answers its id.
func tdVendorChunk(t *testing.T, st *store.PG, project, job, state, chunkErr string) string {
	t.Helper()
	id := core.NewID()
	tdExec(t, st, `INSERT INTO batch_chunks (id, job_id, project, lane, model, vendor, vendor_model, state, vendor_batch_id,
		submitted_at, next_poll_at, error) VALUES ($1, $2, $3, 'batch', 'small', 'fake', 'small-1', $4, 'vb-1', now(), now(), $5)`,
		id, job, project, state, chunkErr)
	return id
}

// tdBatchState answers a job's bytes and counts, and each of its rows as stored, as JSON.
func tdBatchState(t *testing.T, st *store.PG, job string) (bytes int64, counts string, rows map[int64]string) {
	t.Helper()
	ctx := context.Background()
	if err := st.Pool().QueryRow(ctx, `SELECT bytes, counts::text FROM batch_jobs WHERE id = $1`, job).Scan(&bytes, &counts); err != nil {
		t.Fatal(err)
	}
	q, err := st.Pool().Query(ctx, `SELECT seq, to_jsonb(r)::text FROM batch_rows r WHERE job_id = $1 ORDER BY seq`, job)
	if err != nil {
		t.Fatal(err)
	}
	rows = map[int64]string{}
	var seq int64
	var row string
	if _, err := pgx.ForEachRow(q, []any{&seq, &row}, func() error { rows[seq] = row; return nil }); err != nil {
		t.Fatal(err)
	}
	return bytes, counts, rows
}

// tdRowMeta answers each of a job's rows as stored but for its request and result, as JSON.
func tdRowMeta(t *testing.T, st *store.PG, job string) map[int64]string {
	t.Helper()
	q, err := st.Pool().Query(context.Background(), `SELECT seq, (to_jsonb(r) - 'request' - 'result')::text FROM batch_rows r
		WHERE job_id = $1 ORDER BY seq`, job)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[int64]string{}
	var seq int64
	var row string
	if _, err := pgx.ForEachRow(q, []any{&seq, &row}, func() error { rows[seq] = row; return nil }); err != nil {
		t.Fatal(err)
	}
	return rows
}

// tdCountsOf answers a job's counts by state.
func tdCountsOf(t *testing.T, st *store.PG, job string) map[string]int64 {
	t.Helper()
	_, raw, _ := tdBatchState(t, st, job)
	var counts map[string]int64
	if err := json.Unmarshal([]byte(raw), &counts); err != nil {
		t.Fatal(err)
	}
	return counts
}

// tdQueued answers the seqs of a job's rows the scheduler would send next.
func tdQueued(t *testing.T, st *store.PG, job string) []int64 {
	t.Helper()
	rows, err := st.QueuedRows(context.Background(), job, 1000)
	if err != nil {
		t.Fatal(err)
	}
	seqs := []int64{}
	for _, r := range rows {
		seqs = append(seqs, r.Seq)
	}
	return seqs
}

// A tenant delete, with keep usage and without, deletes the tenant's batch rows that have ended, with their request and
// result, and takes their requests' bytes off the job's; it cancels the tenant's rows still queued first, so the job
// never sends them, moves them from queued to canceled in the job's counts, and deletes them too. It counts them on a
// dry run the same. A row of the tenant still running stays, and keeps the run from being complete, with
// remaining.batch_rows, until a rerun after it ended. So does every row of the tenant in a job with a vendor batch that
// has not ended: none of them goes, though its queued row is canceled, and the request and result of each that has
// ended go at once, their bytes off the job's. Another tenant's rows in the same jobs, the tenant's row in another
// project's job, and the job's totals stay as they were.
func TestDeleteTenantDataBatchRows(t *testing.T) {
	for _, keep := range []string{"", core.TenantKeepUsage} {
		t.Run("keep="+keep, func(t *testing.T) {
			ctx := context.Background()
			st := testdb.Store(t)
			newProject(t, st, "demo")
			newProject(t, st, "other")
			job := tdBatchJob(t, st, "demo", []tdBatchRow{
				{tenant: "acme", state: "succeeded", bytes: 100},
				{tenant: "acme", state: "queued", bytes: 200},
				{tenant: "beta", state: "succeeded", bytes: 400},
				{tenant: "acme", state: "failed", bytes: 800, taken: true},
				{tenant: "", state: "canceled", bytes: 1600},
				{tenant: "acme", state: "running", bytes: 3200},
				{tenant: "beta", state: "queued", bytes: 6400},
			})
			held := tdBatchJob(t, st, "demo", []tdBatchRow{
				{tenant: "acme", state: "succeeded", bytes: 100},
				{tenant: "acme", state: "queued", bytes: 200},
			})
			chunk := tdLateChunk(t, st, "demo", held)
			other := tdBatchJob(t, st, "other", []tdBatchRow{{tenant: "acme", state: "succeeded", bytes: 100}})
			bytes, _, before := tdBatchState(t, st, job)
			if bytes != 11900 {
				t.Fatalf("the job holds %d bytes, want 11900", bytes)
			}
			counts := tdCountsOf(t, st, job)
			heldBefore := tdRowMeta(t, st, held)
			_, _, otherBefore := tdBatchState(t, st, other)

			dry, err := st.DeleteTenantData(ctx, "demo", "acme", keep, true, tdAudit)
			if err != nil {
				t.Fatal(err)
			}
			if dry.Keep != keep || dry.Counts != (core.TenantDeletion{BatchRows: 3}) {
				t.Errorf("dry run %+v, want the 2 ended rows and the queued one", dry)
			}
			if got := tdQueued(t, st, held); !slices.Equal(got, []int64{1}) {
				t.Fatalf("the dry run canceled a row: the held job's queued rows are %v", got)
			}
			if b, _, _ := tdBatchState(t, st, held); b != 300 {
				t.Fatalf("the dry run took text: the held job holds %d bytes, want 300", b)
			}
			res, err := st.DeleteTenantData(ctx, "demo", "acme", keep, false, tdAudit)
			if err != nil {
				t.Fatal(err)
			}
			if res.Counts != dry.Counts {
				t.Errorf("delete %+v, want the dry run's %+v", res.Counts, dry.Counts)
			}
			if res.Complete == nil || *res.Complete || res.Remaining == nil || *res.Remaining != (core.TenantRemaining{BatchRows: 3}) {
				t.Errorf("complete %v, remaining %v: want not complete, the running row and the held job's 2 left", res.Complete,
					res.Remaining)
			}
			if ch := tdChanges(t, st, "demo"); len(ch) != 2 || ch[1]["complete"] != false {
				t.Errorf("changes %v, want a done change that is not complete", ch)
			} else if left, _ := ch[1]["remaining"].(map[string]any); left["batch_rows"] != 3.0 {
				t.Errorf("the done change's remaining %v, want the 3 rows left", ch[1]["remaining"])
			}

			// The job: the ended and queued rows of acme went, with their bytes; the queued one moved to canceled in the
			// counts; beta's rows, the row of no tenant and acme's running row are as they were.
			gotBytes, _, after := tdBatchState(t, st, job)
			if gotBytes != 11900-100-200 {
				t.Errorf("the job holds %d bytes, want %d", gotBytes, 11900-100-200)
			}
			counts["queued"], counts["canceled"] = counts["queued"]-1, counts["canceled"]+1
			if got := tdCountsOf(t, st, job); !maps.Equal(got, counts) {
				t.Errorf("the job's counts %v, want %v", got, counts)
			}
			if !maps.Equal(after, map[int64]string{2: before[2], 4: before[4], 5: before[5], 6: before[6]}) {
				t.Errorf("the job's rows after the delete:\n%v\nwant rows 2, 4, 5 and 6 as they were:\n%v", after, before)
			}
			if got := tdQueued(t, st, job); !slices.Equal(got, []int64{6}) {
				t.Errorf("the job would send rows %v next, want beta's 6 alone", got)
			}

			// The held job: no row went, but their request and result did, with their bytes; acme's queued row is
			// canceled, so it is never sent.
			heldBytes, _, _ := tdBatchState(t, st, held)
			heldAfter := tdRowMeta(t, st, held)
			if heldBytes != 0 || heldAfter[0] != heldBefore[0] || len(heldAfter) != 2 {
				t.Errorf("the held job holds %d bytes and rows %v, want 0 and both rows, row 0 as it was:\n%v", heldBytes,
					heldAfter, heldBefore[0])
			}
			if n := delCount(t, st, `batch_rows WHERE job_id = $1 AND (request IS NOT NULL OR result IS NOT NULL)`, held); n != 0 {
				t.Errorf("%d rows of the held job keep their text, want none", n)
			}
			if got := tdQueued(t, st, held); len(got) != 0 {
				t.Errorf("the held job would send rows %v next, want none", got)
			}
			// The scheduler's take of rows it read as queued before the delete takes none of acme's.
			for j, seq := range map[string]int64{job: 1, held: 1} {
				c, err := st.CreateChunk(ctx, core.BatchChunk{ID: core.NewID(), JobID: j, Project: "demo", Lane: core.LaneSync,
					Model: "small", Vendor: "fake", VendorModel: "small-1"}, []int64{seq})
				if err != nil || c != nil {
					t.Errorf("a chunk of job %s took acme's row %d: %+v %v", j, seq, c, err)
				}
			}
			if n := delCount(t, st, `batch_rows WHERE job_id = $1 AND seq = 1 AND state = 'canceled' AND error_kind = 'canceled'
				AND error_message <> ''`, held); n != 1 {
				t.Errorf("the held job's queued row is not canceled")
			}
			heldCounts := map[string]int64{"total": 2, "succeeded": 1, "queued": 0, "canceled": 1}
			if got := tdCountsOf(t, st, held); !maps.Equal(got, heldCounts) {
				t.Errorf("the held job's counts %v, want %v", got, heldCounts)
			}
			if _, _, got := tdBatchState(t, st, other); !maps.Equal(got, otherBefore) {
				t.Error("the delete changed a row of another project's job")
			}

			// The running row ends, and the vendor ends the held job's batch; a rerun deletes the 3 rows and answers
			// complete.
			tdExec(t, st, `UPDATE batch_rows SET state = 'succeeded', result = 'sealed result' WHERE job_id = $1 AND seq = 5`, job)
			tdExec(t, st, `UPDATE batch_chunks SET state = 'ended', ended_at = now() WHERE id = $1`, chunk)
			dry, err = st.DeleteTenantData(ctx, "demo", "acme", keep, true, tdAudit)
			if err != nil || dry.Counts != (core.TenantDeletion{BatchRows: 3}) {
				t.Errorf("the rerun's dry run %+v %v, want the 3 rows left", dry.Counts, err)
			}
			again, err := st.DeleteTenantData(ctx, "demo", "acme", keep, false, tdAudit)
			if err != nil || again.Counts != (core.TenantDeletion{BatchRows: 3}) || again.Complete == nil || !*again.Complete {
				t.Errorf("the rerun %+v complete %v %v, want the 3 rows left, and complete", again.Counts, again.Complete, err)
			}
			gotBytes, _, after = tdBatchState(t, st, job)
			if gotBytes != 11900-100-200-3200 || !maps.Equal(after, map[int64]string{2: before[2], 4: before[4], 6: before[6]}) {
				t.Errorf("after the rerun the job holds %d bytes and rows %v, want %d and rows 2, 4 and 6", gotBytes, after,
					11900-100-200-3200)
			}
			if _, _, got := tdBatchState(t, st, held); len(got) != 0 {
				t.Errorf("after the rerun the held job has rows %v, want none", got)
			}
		})
	}
}

// A vendor batch still running holds the rows of its job as an abandoned one does. When a deadline or the cost cap
// ends a held batch, its rows fail with kind budget a page at a time, each page in a transaction of its own, and only
// then does the batch read abandoned; the vendor's cancel can still return a billed answer for each of those rows, and
// recording it needs the row. A delete in between, with keep usage and without, finds the batch running with error
// budget and the tenant's row failed: it keeps the row, takes its request and result with their bytes, and counts it in
// remaining; the dry run counts no row.
func TestDeleteTenantDataBatchRowsRunningBatch(t *testing.T) {
	for _, keep := range []string{"", core.TenantKeepUsage} {
		t.Run("keep="+keep, func(t *testing.T) {
			ctx := context.Background()
			st := testdb.Store(t)
			newProject(t, st, "demo")
			job := tdBatchJob(t, st, "demo", []tdBatchRow{
				{tenant: "acme", state: "failed", bytes: 100},
				{tenant: "acme", state: "running", bytes: 200},
			})
			tdVendorChunk(t, st, "demo", job, "running", core.ChunkHeld)
			tdExec(t, st, `UPDATE batch_rows SET error_kind = 'budget' WHERE job_id = $1 AND seq = 0`, job)
			before := tdRowMeta(t, st, job)

			dry, err := st.DeleteTenantData(ctx, "demo", "acme", keep, true, tdAudit)
			if err != nil {
				t.Fatal(err)
			}
			if dry.Counts != (core.TenantDeletion{}) {
				t.Errorf("dry run %+v, want no row", dry.Counts)
			}
			res, err := st.DeleteTenantData(ctx, "demo", "acme", keep, false, tdAudit)
			if err != nil {
				t.Fatal(err)
			}
			if res.Counts != (core.TenantDeletion{}) || res.Complete == nil || *res.Complete || res.Remaining == nil ||
				*res.Remaining != (core.TenantRemaining{BatchRows: 2}) {
				t.Errorf("delete %+v complete %v remaining %v: want no row deleted, not complete, the 2 rows left", res.Counts,
					res.Complete, res.Remaining)
			}
			if after := tdRowMeta(t, st, job); !maps.Equal(after, before) {
				t.Errorf("the job's rows after the delete:\n%v\nwant both as they were:\n%v", after, before)
			}
			if n := delCount(t, st, `batch_rows WHERE job_id = $1 AND seq = 0 AND request IS NULL AND result IS NULL`, job); n != 1 {
				t.Errorf("acme's failed row is gone or keeps its text")
			}
			if b, _, _ := tdBatchState(t, st, job); b != 200 {
				t.Errorf("the job holds %d bytes, want 200: the running row's", b)
			}
		})
	}
}

// A draft job never ends on its own, so the tenant's rows queued in one must not keep a delete from being complete: the
// delete, with keep usage and without, cancels and deletes them, counts them on a dry run the same, moves them from
// queued to canceled in the job's counts and answers complete, as the delete did before it took batch rows. The job
// keeps its total, so a row added to it after takes the next sequence number; another tenant's row stays queued.
func TestDeleteTenantDataDraftJob(t *testing.T) {
	for _, keep := range []string{"", core.TenantKeepUsage} {
		t.Run("keep="+keep, func(t *testing.T) {
			ctx := context.Background()
			st := testdb.Store(t)
			newProject(t, st, "demo")
			job := tdBatchJobIn(t, st, "demo", "draft", []tdBatchRow{
				{tenant: "acme", state: "queued", bytes: 100},
				{tenant: "beta", state: "queued", bytes: 200},
				{tenant: "acme", state: "queued", bytes: 400},
			})
			dry, err := st.DeleteTenantData(ctx, "demo", "acme", keep, true, tdAudit)
			if err != nil {
				t.Fatal(err)
			}
			if dry.Counts != (core.TenantDeletion{BatchRows: 2}) {
				t.Errorf("dry run %+v, want acme's 2 queued rows", dry.Counts)
			}
			res, err := st.DeleteTenantData(ctx, "demo", "acme", keep, false, tdAudit)
			if err != nil {
				t.Fatal(err)
			}
			if res.Counts != dry.Counts {
				t.Errorf("delete %+v, want the dry run's %+v", res.Counts, dry.Counts)
			}
			if res.Complete == nil || !*res.Complete || res.Remaining == nil || *res.Remaining != (core.TenantRemaining{}) {
				t.Errorf("complete %v, remaining %+v: want complete, nothing left", res.Complete, res.Remaining)
			}
			bytes, _, rows := tdBatchState(t, st, job)
			if bytes != 200 || len(rows) != 1 || !strings.Contains(rows[1], `"tenant": "beta"`) || !strings.Contains(rows[1], `"state": "queued"`) {
				t.Errorf("the job holds %d bytes and rows %v, want 200 and beta's queued row", bytes, rows)
			}
			if got, want := tdCountsOf(t, st, job), map[string]int64{"total": 3, "queued": 1, "canceled": 2}; !maps.Equal(got, want) {
				t.Errorf("the job's counts %v, want %v", got, want)
			}
			added, _, err := st.AddBatchRows(ctx, "demo", job, []core.BatchRow{{ID: core.NewID(), CustomID: "row-new", Tenant: "beta",
				Bytes: 10, Request: []byte("sealed request")}}, 100, 1<<20, core.BatchCaps{})
			if err != nil || added != 1 {
				t.Fatalf("add a row to the draft: %d %v", added, err)
			}
			if got := tdQueued(t, st, job); !slices.Equal(got, []int64{1, 3}) {
				t.Errorf("the draft's queued rows are %v, want beta's 1 and the new 3", got)
			}
		})
	}
}

// The batch row step goes through the tenant's rows one job at a time: it reads one job's keys, and each of its
// transactions deletes rows of that one job, under that job's lock alone. With batches of 2 and 3 rows of acme in each
// of 3 jobs, 6 transactions delete the 9 rows, 2 a job's first and 1 its last.
func TestDeleteTenantDataBatchRowsJobAtATime(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	store.SetTenantBatches(t, 2, 2, 2)
	for range 3 {
		tdBatchJob(t, st, "demo", []tdBatchRow{
			{tenant: "acme", state: "succeeded", bytes: 1}, {tenant: "acme", state: "failed", bytes: 1},
			{tenant: "beta", state: "succeeded", bytes: 1}, {tenant: "acme", state: "succeeded", bytes: 1},
		})
	}
	tdExec(t, st, `CREATE TABLE td_batch_deleted (xid bigint, job_id uuid)`)
	tdExec(t, st, `CREATE FUNCTION td_batch_deleted() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO td_batch_deleted VALUES (txid_current(), OLD.job_id); RETURN OLD; END $$`)
	tdExec(t, st, `CREATE TRIGGER td_batch_deleted AFTER DELETE ON batch_rows FOR EACH ROW EXECUTE FUNCTION td_batch_deleted()`)

	res, err := st.DeleteTenantData(ctx, "demo", "acme", "", false, tdAudit)
	if err != nil || res.Counts != (core.TenantDeletion{BatchRows: 9}) || res.Complete == nil || !*res.Complete {
		t.Fatalf("delete %+v complete %v %v, want acme's 9 rows, and complete", res.Counts, res.Complete, err)
	}
	if n := delCount(t, st, `(SELECT xid FROM td_batch_deleted GROUP BY xid HAVING count(DISTINCT job_id) > 1) x`); n != 0 {
		t.Errorf("%d transactions deleted rows of more than one job", n)
	}
	if n := delCount(t, st, `(SELECT DISTINCT xid FROM td_batch_deleted) x`); n != 6 {
		t.Errorf("%d transactions deleted batch rows, want 2 for each of the 3 jobs", n)
	}
	if n := delCount(t, st, `batch_rows WHERE tenant = 'beta'`); n != 3 {
		t.Errorf("beta has %d batch rows, want its 3", n)
	}
}
