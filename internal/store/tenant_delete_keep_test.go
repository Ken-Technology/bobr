// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// tdContentLeft is the condition that a ledger row still holds content a keep usage delete clears, written out here
// on its own so the tests do not trust the delete's own list.
const tdContentLeft = `(session_id <> '' OR trace_id <> '' OR parent_span_id <> '' OR entity <> '' OR unit_key <> ''
	OR external_id IS NOT NULL OR error_message <> '' OR has_capture OR usage_raw IS NOT NULL
	OR facts - 'bridge' - 'declined' <> '{}'::jsonb OR coalesce(facts->>'bridge', '') <> '' OR coalesce(facts->>'declined', '') <> '')`

// tdUsage gives every ledger row of tenant in project a value in each column that can hold content, and usage of its
// own: tokens, units, costs, a failed first attempt, both payers, a run tag on the call outside the trace, and adapter
// facts. The rows of the call in the trace share one time, so a batch of rows ends between rows of the same time.
func tdUsage(t *testing.T, st *store.PG, project, tenant string) {
	t.Helper()
	tdExec(t, st, `UPDATE calls SET entity = 'user-' || tenant, unit_key = 'unit-' || id::text, external_id = 'ext-' || id::text,
		error_message = 'the vendor said: hello from ' || tenant, has_capture = true,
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

// tdLedger answers tenant's ledger rows as the ledger list reads them, by id, as JSON. With cleared, it answers them as
// a keep usage delete must leave them: the columns it clears empty, and of the facts only whether bridge and
// declined are there.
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
	want.UsageKept, want.Calls = want.Calls, 0
	if want.UsageKept != 6 {
		t.Fatalf("acme's worlds hold %d ledger rows, want 6", want.UsageKept)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme' AND `+tdContentLeft); n != 6 {
		t.Fatalf("%d of acme's 6 rows hold content before the delete", n)
	}
	now := time.Now()
	before := tdTotals(t, st, now)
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

	// Every aggregate read answers the same: the rows still count, by every key that is not content.
	after := tdTotals(t, st, now)
	for name, b := range before {
		if after[name] != b {
			t.Errorf("%s changed:\nbefore %s\nafter  %s", name, b, after[name])
		}
	}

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
	if counts, _ := ch[1]["counts"].(map[string]any); counts["calls"] != 0.0 || counts["usage_kept"] != 6.0 {
		t.Errorf("the done change's counts %v", ch[1]["counts"])
	}

	// A rerun deletes nothing, rewrites no row, keeps the same 6 rows, and its dry run counts the same.
	tdExec(t, st, `TRUNCATE td_updated`)
	dry, err = st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, true, tdAudit)
	if err != nil || dry.Counts != (core.TenantDeletion{UsageKept: 6}) {
		t.Errorf("the rerun's dry run %+v %v, want 6 rows kept and nothing else", dry.Counts, err)
	}
	again, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if again.Counts != (core.TenantDeletion{UsageKept: 6}) || again.Complete == nil || !*again.Complete {
		t.Errorf("the rerun %+v, complete %v; want 6 rows kept, nothing deleted, complete", again.Counts, again.Complete)
	}
	if n := delCount(t, st, `td_updated`); n != 0 {
		t.Errorf("the rerun rewrote %d rows", n)
	}
	if got := tdRowsOf(t, st, "beta"); got != betaRows {
		t.Error("the rerun changed beta's rows")
	}
	if got := tdTotals(t, st, now); !maps.Equal(got, before) {
		t.Error("the rerun changed an aggregate read")
	}
}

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
	if res.Counts.UsageKept != 1 || res.Complete == nil || *res.Complete || res.Remaining == nil ||
		*res.Remaining != (core.TenantRemaining{Calls: 1}) {
		t.Errorf("kept %d, complete %v, remaining %+v; want 1 kept, not complete, the late call remaining", res.Counts.UsageKept,
			res.Complete, res.Remaining)
	}
	tdExec(t, st, `DROP TRIGGER td_late ON ab_archive_experiments`)
	putCapture(t, st, "demo", call) // the queued capture of the kept row lands

	again, err := st.DeleteTenantData(ctx, "demo", "acme", core.TenantKeepUsage, false, tdAudit)
	if err != nil {
		t.Fatal(err)
	}
	if want := (core.TenantDeletion{UsageKept: 2, Captures: 1}); again.Counts != want || again.Complete == nil || !*again.Complete {
		t.Errorf("the rerun %+v, complete %v; want %+v and complete", again.Counts, again.Complete, want)
	}
	if n, m := delCount(t, st, `calls WHERE tenant = 'acme' AND `+tdContentLeft), delCount(t, st, `captures`); n != 0 || m != 0 {
		t.Errorf("%d of acme's rows hold content and %d captures are left, want none", n, m)
	}
	if n := delCount(t, st, `calls WHERE tenant = 'acme'`); n != 2 {
		t.Errorf("acme has %d ledger rows, want both kept", n)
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
