// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo tells one story: each test reads routes `pnpm demo` answers on two pages and checks they agree, as a
// new person comparing the pages would. install.ts builds the transport exactly as the demo does. The read-only
// tests come first and the tests that write come last, in that order: vitest runs a file's tests in order, and the
// demo's stores are shared.
import { describe, expect, it } from 'vitest';
import { api, ApiError } from '../api/client';
import type { ApiObject, ChangeList, ChangeSetResult } from '../api/types';
import { formatValue, measureWords, windowWords } from '../screens/alerts/alerts';
import { usageSince } from '../screens/registry/usage';
import './install';

interface Item {
  id: string; kind: string; state: string; title: string; created_at: string; resolved_by?: string; model?: string; vendor?: string;
  vendor_model?: string; new_model?: string; change_ids?: number[]; price_before?: { input?: number; output?: number };
  price_after?: { input?: number; output?: number };
  impact?: { operations: number; calls_7d: number; cost_usd_7d: number; new_cost_usd_7d: number | null };
}
type Route = { vendors: { vendor: string; vendor_model?: string; price?: { input?: number; output?: number; source?: string } }[] }[];
const items = async (state: string) => (await api.get<{ items: Item[] }>('/admin/v1/inbox', { state, limit: '200' })).items;
const spec = async <T,>(kind: string, name: string) => (await api.get<ApiObject>(`/admin/v1/objects/${kind}/${name}`)).spec as T;
const entry = (route: Route, vendor: string) => route.flatMap((t) => t.vendors).find((v) => v.vendor === vendor)!;

describe('the demo reads the same on every page', () => {
  it('shows a price bobr applied on the model it changed, made by bobr', async () => {
    const price = (await items('auto_applied')).find((i) => i.kind === 'price_change' && i.model === 'small-2')!;
    const small2 = await spec<{ route: Route }>('model', 'small-2');
    expect(entry(small2.route, 'fake-b').price?.output).toBe(price.price_after!.output);
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'model', name: 'small-2' });
    expect(log.changes[0]).toMatchObject({ id: price.change_ids![0], actor_kind: 'system' });
  });

  it('lists a model bobr added on Models', async () => {
    const added = (await items('auto_applied')).find((i) => i.kind === 'new_model')!;
    const model = await spec<{ route: Route }>('model', added.new_model!);
    expect(model.route[0].vendors[0]).toMatchObject({ vendor: added.vendor, vendor_model: added.vendor_model });
    const log = await api.get<ChangeList>('/admin/v1/changes', { kind: 'model', name: added.new_model! });
    expect(log.changes.map((c) => c.id)).toEqual(added.change_ids);
  });

  it('gives large-1 one fake-a price on Inbox, Vendors and Catalog', async () => {
    const item = (await items('open')).find((i) => i.kind === 'price_change' && i.model === 'large-1')!;
    const listed = await api.get<{ models: { id: string; price: { input?: number; output?: number } | null }[] }>('/admin/v1/upstream/vendors/fake-a/models');
    expect(listed.models.find((m) => m.id === 'fake-a/large-1')!.price).toEqual({ input: item.price_after!.input, output: item.price_after!.output });
    const detail = await api.get<{ offers: { provider: string; price: { input: number; output: number } }[] }>('/admin/v1/catalog/models/acme/swift-3');
    expect(detail.offers.find((o) => o.provider === 'fake-a')!.price).toMatchObject({ input: item.price_after!.input, output: item.price_after!.output });
    const diff = await api.get<{ changes: { subject: string; field: string; before: unknown; after: unknown }[] }>('/admin/v1/catalog/diff', { since: new Date(Date.now() - 7 * 864e5).toISOString() });
    const offer = diff.changes.filter((c) => c.subject === 'offer:fake-a/swift-3');
    expect(offer.find((c) => c.field === 'price.input')).toMatchObject({ before: item.price_before!.input, after: item.price_after!.input });
    expect(offer.find((c) => c.field === 'price.output')).toMatchObject({ before: item.price_before!.output, after: item.price_after!.output });
  });

  it('says the calls and cost the model page says', async () => {
    const spend = await api.get<{ rows: { key: string; calls: number; cost_usd: number }[] }>('/admin/v1/spend', { by: 'model', since: usageSince().iso, limit: '1000' });
    const withImpact = (await items('open')).filter((i) => i.impact);
    expect(withImpact.length).toBeGreaterThan(0);
    for (const i of withImpact) {
      const row = spend.rows.find((r) => r.key === i.model)!;
      expect(i.impact!.calls_7d).toBe(row.calls);
      expect(i.impact!.cost_usd_7d).toBeCloseTo(row.cost_usd, 2);
    }
  });

  it("lists each firing alert with the alert page's numbers", async () => {
    type Alert = {
      name: string; spec: { measure: string; by?: string; window: string; condition: { value: number }; disabled?: boolean; muted_until?: string | null };
      states: { series: string; state: string; since: string; value: number }[];
    };
    const { alerts } = await api.get<{ alerts: Alert[] }>('/admin/v1/alerts');
    // As the server's inbox: an alert that is off or muted raises no item.
    const live = alerts.filter((a) => !a.spec.disabled && !(a.spec.muted_until && Date.parse(a.spec.muted_until) > Date.now()));
    const firing = live.flatMap((a) => a.states.filter((s) => s.state === 'firing').map((s) => ({ a, s })));
    const open = (await items('open')).filter((i) => i.kind === 'alert');
    expect(open.map((i) => i.id).sort()).toEqual(firing.map(({ a, s }) => `alert:${a.name}:${s.series}:${Math.floor(Date.parse(s.since) / 1000)}`).sort());
    const { a, s } = firing.find((f) => f.a.name === 'support-errors' && f.s.series === 'fake-a')!;
    const title = open.find((i) => i.id.startsWith('alert:support-errors:fake-a:'))!.title;
    expect(title).toContain(`: ${measureWords(a.spec.measure)} for vendor fake-a is ${formatValue(s.value, a.spec.measure)} over ${windowWords(a.spec.window)}, above ${formatValue(a.spec.condition.value, a.spec.measure)}.`);
  });

  it('asks about the eval runs whose verdicts are undecided, and no other', async () => {
    const { runs } = await api.get<{ runs: { id: string; kind: string; status: string }[] }>('/admin/v1/eval/runs', { limit: '200' });
    const want: string[] = [];
    for (const r of runs.filter((x) => x.kind === 'run' && x.status === 'done')) {
      const d = await api.get<{ verdicts?: { candidate: string; role: string; result: string }[] }>(`/admin/v1/eval/runs/${r.id}`);
      for (const v of d.verdicts ?? []) if (v.role === 'candidate' && v.result === 'undecided') want.push(`eval_gate:${r.id}:${v.candidate}`);
    }
    expect(want).toEqual(['eval_gate:run-pair-1:model:small-2']);
    expect((await items('open')).filter((i) => i.kind === 'eval_gate').map((i) => i.id)).toEqual(want);
  });

  it('counts the labels a judge needs one way on Inbox, the judge and Labels', async () => {
    const open = await items('open');
    for (const judge of ['helpful', 'tone']) {
      const cal = await api.get<{ version: number; calibration: { metrics: { criteria: { held_out: number }[] } } }>(`/admin/v1/eval/judges/${judge}/calibration`);
      const need = Math.max(...cal.calibration.metrics.criteria.map((c) => 30 - c.held_out));
      expect(open.find((i) => i.id === `judge_labels:${judge}:${cal.version}`)!.title).toBe(`The judge ${judge} needs ${need} more labels before it can gate.`);
    }
    const { queues } = await api.get<{ queues: { rubric: string; pending: number }[] }>('/admin/v1/eval/labels');
    expect(queues.find((q) => q.rubric === 'tone')!.pending).toBe(18);
  });

  it("counts a vendor's listed models as its list shows them", async () => {
    const { sources } = await api.get<{ sources: { vendors?: { vendor: string; listed: number }[] }[] }>('/admin/v1/catalog/sources');
    const vendors = sources.flatMap((s) => s.vendors ?? []);
    expect(vendors.length).toBeGreaterThan(0);
    for (const v of vendors) {
      const list = await api.get<{ models: { status: string }[] }>(`/admin/v1/upstream/vendors/${v.vendor}/models`);
      expect(v.listed).toBe(list.models.filter((m) => m.status !== 'gone').length);
    }
  });

  it('says what each vendor changed last as the inbox has it', async () => {
    const { vendors } = await api.get<{ vendors: { vendor: string; last_change_title?: string; last_change_state?: string; last_change_resolved_by?: string }[] }>('/admin/v1/upstream/vendors');
    const all = (await Promise.all(['open', 'applied', 'auto_applied', 'dismissed'].map(items))).flat();
    for (const v of vendors) {
      const newest = all.filter((i) => i.vendor === v.vendor && ['price_change', 'new_version', 'new_model', 'limits_change'].includes(i.kind))
        .sort((x, y) => y.created_at.localeCompare(x.created_at))[0];
      expect(v.last_change_title).toBe(newest?.title);
      expect(v.last_change_state).toBe(newest?.state);
      expect(v.last_change_resolved_by).toBe(newest?.resolved_by);
    }
  });

  it('gives every model an upstream state, each item it names open', async () => {
    const { models } = await api.get<{ models: { model: string; item_id: string }[] }>('/admin/v1/upstream/models');
    expect(models.map((m) => m.model)).toEqual((await api.get<ApiObject[]>('/admin/v1/objects/model')).map((m) => m.name).sort());
    const open = (await items('open')).map((i) => i.id);
    for (const m of models.filter((x) => x.item_id)) expect(open).toContain(m.item_id);
  });

  it('asks agents.plan for the level its page shows', async () => {
    const plan = await spec<{ settings: { thinking?: string } }>('operation', 'agents.plan');
    const { mismatches } = await api.get<{ mismatches: { name: string; level: string }[] }>('/admin/v1/thinking/mismatches');
    expect(mismatches.find((m) => m.name === 'agents.plan')!.level).toBe(plan.settings.thinking);
  });

  it('raises a thinking item for each mismatch the server raises one for, and none for a level only inherited on a model with no thinking control', async () => {
    type Row = { name: string; own_level: boolean; level_from: string; levels: string[] };
    const { mismatches } = await api.get<{ mismatches: Row[] }>('/admin/v1/thinking/mismatches');
    // internal/inbox/thinking_kinds.go: a level the setting only takes from above, on a model with no levels, raises no item.
    const raised = mismatches.filter((m) => m.own_level || m.level_from === '' || m.levels.length > 0).map((m) => m.name);
    const levels = (await items('open')).filter((i) => i.kind === 'thinking_level').map((i) => i.id.split(':')[1]);
    expect(levels.sort()).toEqual(raised.sort());
    expect(levels).toEqual(['agents.plan']);
  });

  it('says support.reply ran what it is set to run', async () => {
    const reply = await spec<{ settings: { model: string; max_tokens: number } }>('operation', 'support.reply');
    const report = await api.get<{ arms: { sent?: { model: string }[] }[] }>('/admin/v1/experiments/reply-thinking/report');
    expect([...new Set(report.arms.flatMap((a) => (a.sent ?? []).map((s) => s.model)))]).toEqual([reply.settings.model]);
    const run = await api.get<{ tested: { sides: { role: string; ran?: { model?: string; max_tokens?: number } }[] } }>('/admin/v1/eval/runs/run-pair-1');
    expect(run.tested.sides.find((s) => s.role === 'baseline')!.ran).toMatchObject({ model: reply.settings.model, max_tokens: reply.settings.max_tokens });
  });

  it('lists no family move the families page says a person made', async () => {
    const { moves } = await api.get<{ moves: { trigger: string }[] }>('/admin/v1/families/swift/moves');
    expect(moves[0].trigger).toBe('person');
    expect((await items('auto_applied')).some((i) => i.kind === 'family_move')).toBe(false);
  });

  it('has the operations an experiment and a prompt name', async () => {
    expect(await spec('operation', 'support.draft')).toMatchObject({ type: 'chat' });
    expect(await spec('operation', 'billing.note')).toMatchObject({ settings: { prompt: { name: 'billing/invoice-note', version: 1 } } });
  });

  it("shows bobr's own changes under Made by bobr", async () => {
    const page = await api.get<ChangeList>('/admin/v1/changes', { collapse: 'sets', limit: '50' });
    const bobr = page.changes.filter((c) => c.actor_kind === 'system').map((c) => c.id);
    const auto = (await items('auto_applied')).flatMap((i) => i.change_ids ?? []);
    expect(auto.length).toBe(2);
    for (const id of auto) expect(bobr).toContain(id);
  });

  it('opens a started run on its result, and every run has results by check', async () => {
    for (const id of ['run-q0', 'run-q1', 'run-q2', 'run-q3', 'run-smoke-1', 'run-pair-1', 'run-imp-1']) {
      expect((await api.get<{ checks: unknown[] }>(`/admin/v1/eval/runs/${id}/checks`)).checks.length).toBeGreaterThan(0);
    }
    const q2 = await api.get<{ verdicts: { candidate: string; sentence: string }[] }>('/admin/v1/eval/runs/run-q2');
    expect(q2.verdicts.find((v) => v.candidate === 'variant:concise')!.sentence).toContain('as good as variant:default on the code checks');
    const c12 = await api.get<{ results: { output: { content: { text: string }[] }; scores: { name: string; value?: number }[] }[] }>('/admin/v1/eval/runs/run-q2/results/c12');
    for (const r of c12.results) expect(r.scores.find((s) => s.name === 'format')!.value).toBe(/^GOOD/.test(r.output.content[0].text) ? 1 : 0);
    const started = await api.send<{ id: string }>('POST', '/admin/v1/eval/runs',
      { suite: 'support-quality', baseline: 'variant:default', candidates: ['variant:concise'] });
    const page = await api.get<{ verdicts?: { candidate: string; sentence: string }[] }>(`/admin/v1/eval/runs/${started.id}`);
    expect(page.verdicts?.map((v) => v.sentence)).toEqual([
      'variant:default is the baseline the other candidates are compared with.', 'variant:concise is undecided: the run is still running.',
    ]);
  });

  it("keeps large-1's and small-2's own prices until a person applies a change", async () => {
    const large1 = await spec<{ price: { input: number; output: number }; route: Route }>('model', 'large-1');
    expect(large1.price).toMatchObject({ input: 3, output: 15 });
    expect(entry(large1.route, 'fake-a').price).toBeUndefined();
    expect((await spec<{ price: { output: number } }>('model', 'small-2')).price.output).toBe(1.6);
  });

  it("counts the upstream changes of the last 30 days from the inbox's items, as the server does", async () => {
    type Kind = { kind: string; seen: number; waiting: number; applied: number; auto_applied: number; dismissed: number; closed_by_bobr: number; undone: number };
    const { kinds } = await api.get<{ kinds: Kind[] }>('/admin/v1/upstream/stats');
    const all = (await Promise.all(['open', 'applied', 'auto_applied', 'dismissed'].map(items))).flat();
    for (const k of kinds) {
      const of = all.filter((i) => i.kind === k.kind);
      const n = (state: string) => of.filter((i) => i.state === state).length;
      expect(k, k.kind).toMatchObject({
        seen: of.length, waiting: n('open'), applied: n('applied'), auto_applied: n('auto_applied'),
        dismissed: of.filter((i) => i.state === 'dismissed' && i.resolved_by).length,
        closed_by_bobr: of.filter((i) => i.state === 'dismissed' && !i.resolved_by).length,
      });
    }
    expect(kinds.find((k) => k.kind === 'price_change')).toMatchObject({ seen: 3, waiting: 1, auto_applied: 1, closed_by_bobr: 1 });
  });

  it('sends traces to a label queue, which counts them, and a second send finds them queued', async () => {
    const pending = async () => (await api.get<{ queues: { rubric: string; pending: number }[] }>('/admin/v1/eval/labels')).queues.find((q) => q.rubric === 'helpful')!.pending;
    const before = await pending();
    const send = () => api.send('POST', '/admin/v1/eval/labels/enqueue', { rubric: 'helpful', traces: { trace_ids: ['t-1', 't-2'] } });
    expect(await send()).toEqual({ added: 2, duplicates: 0, skipped: 0 });
    expect(await pending()).toBe(before + 2);
    expect(await send()).toEqual({ added: 0, duplicates: 2, skipped: 0 });
    expect(await pending()).toBe(before + 2);
  });
});

describe('what the demo writes can be undone', () => {
  it('moves the upstream counts when a person dismisses an item, and back when it is restored', async () => {
    const price = async () => (await api.get<{ kinds: { kind: string }[] }>('/admin/v1/upstream/stats')).kinds.find((k) => k.kind === 'price_change');
    const open = (await items('open')).find((i) => i.kind === 'price_change')!;
    expect(await price()).toMatchObject({ seen: 3, waiting: 1, dismissed: 0, auto_applied: 1, closed_by_bobr: 1 });
    await api.send('POST', '/admin/v1/inbox/dismiss', { ids: [open.id] });
    // A person's dismissal has a resolver: it counts as dismissed, not closed by bobr.
    expect(await price()).toMatchObject({ seen: 3, waiting: 0, dismissed: 1, auto_applied: 1, closed_by_bobr: 1 });
    await api.send('POST', '/admin/v1/inbox/dismiss', { ids: [open.id], undo: true });
    expect(await price()).toMatchObject({ seen: 3, waiting: 1, dismissed: 0, auto_applied: 1, closed_by_bobr: 1 });
  });

  it('adds models from a vendor list as one set, and its undo takes them out', async () => {
    const res = await api.send<{ created: { name: string }[]; change_set: { id: number; size: number } | null }>('POST', '/admin/v1/upstream/vendors/fake-a/models',
      { models: [{ id: 'fake-a/small-3' }, { id: 'fake-a/large-1', name: 'large-1-copy', from: 'large-1' }] });
    expect(res.change_set?.size).toBe(2);
    const small3 = res.created[0].name;
    expect(entry((await spec<{ route: Route }>('model', small3)).route, 'fake-a').vendor_model).toBe('fake-a/small-3');
    expect(entry((await spec<{ route: Route }>('model', 'large-1-copy')).route, 'fake-a').price?.source).toBe('carried');
    await api.send('POST', `/admin/v1/change-sets/${res.change_set!.id}/revert`, {});
    await expect(api.get(`/admin/v1/objects/model/${small3}`)).rejects.toMatchObject({ status: 404 });
  });

  it("frees a vendor's listed id again once the add that took it is undone", async () => {
    const small3 = async () => (await api.get<{ models: { id: string; model: string; status: string }[] }>('/admin/v1/upstream/vendors/fake-a/models'))
      .models.find((m) => m.id === 'fake-a/small-3')!;
    expect(await small3()).toMatchObject({ model: '', status: 'available' });
    const res = await api.send<{ created: { name: string }[]; change_set: { id: number } | null }>('POST', '/admin/v1/upstream/vendors/fake-a/models',
      { models: [{ id: 'fake-a/small-3' }, { id: 'fake-a/large-1', name: 'large-1-again', from: 'large-1' }] });
    expect(await small3()).toMatchObject({ model: res.created[0].name, status: 'in_use' });
    await api.send('POST', `/admin/v1/change-sets/${res.change_set!.id}/revert`, {});
    expect(await small3()).toMatchObject({ model: '', status: 'available' });
  });

  it('applies one inbox item to its model, and its Undo writes the model back', async () => {
    const limits = (await items('open')).find((i) => i.kind === 'limits_change' && i.model === 'large-1')!;
    const before = await spec('model', 'large-1');
    const done = await api.send<{ item: Item; changes: { id: number }[] }>('POST', '/admin/v1/inbox/act', { id: limits.id, action: 'apply_limits' });
    expect((await spec<{ capabilities: { max_output_tokens: number } }>('model', 'large-1')).capabilities.max_output_tokens).toBe(64000);
    expect(done.item.change_ids).toEqual(done.changes.map((c) => c.id));
    await api.send('POST', '/admin/v1/inbox/act', { id: limits.id, action: 'undo' });
    expect(await spec('model', 'large-1')).toEqual(before);
  });

  it('applies two inbox items as one set, and Undo puts both back', async () => {
    const open = await items('open');
    const price = open.find((i) => i.kind === 'price_change' && i.model === 'large-1')!;
    const nimbus = open.find((i) => i.kind === 'new_model' && i.vendor === 'fake-a')!;
    const res = await api.send<{ change_set: { id: number } | null; items: Item[] }>('POST', '/admin/v1/inbox/act-many',
      { acts: [{ id: price.id, action: 'apply_price' }, { id: nimbus.id, action: 'add_model' }] });
    const added = res.items[1].new_model!;
    expect(entry((await spec<{ route: Route }>('model', 'large-1')).route, 'fake-a').price?.input).toBe(price.price_after!.input);
    expect((await spec<{ route: Route }>('model', added)).route[0].vendors[0].vendor).toBe('fake-a');
    const undo = await api.send<ChangeSetResult>('POST', `/admin/v1/change-sets/${res.change_set!.id}/revert`, {});
    expect(undo.change_set?.revert_of).toBe(res.change_set!.id);
    expect(entry((await spec<{ route: Route }>('model', 'large-1')).route, 'fake-a').price).toBeUndefined();
    await expect(api.get(`/admin/v1/objects/model/${added}`)).rejects.toMatchObject({ status: 404 });
  });

  it('makes a set of one when an undo writes one object back, and marks the set undone', async () => {
    const a = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'support.draft', patch: { settings: { max_tokens: 300 } } },
      { kind: 'operation', name: 'billing.note', patch: { settings: { max_tokens: 300 } } },
    ] });
    await api.send('POST', '/admin/v1/change-sets', { writes: [{ kind: 'operation', name: 'billing.note', patch: { settings: { max_tokens: null } } }] });
    // History's forced undo sends force=true (revertChangeSet in lib/changeSets.ts).
    const undo = await api.send<ChangeSetResult>('POST', `/admin/v1/change-sets/${a.change_set!.id}/revert`, {}, { query: { force: true } });
    expect(undo.change_set).toMatchObject({ size: 1, revert_of: a.change_set!.id });
    const set = await api.get<{ change_set: { undone_by?: number } }>(`/admin/v1/change-sets/${a.change_set!.id}`);
    expect(set.change_set.undone_by).toBe(undo.change_set!.id);
  });

  it('edits and deletes a quota from Budgets in the store the quota list reads', async () => {
    const path = '/admin/v1/objects/budget/quota.tenant.tenant-9';
    const quotas = async () => (await api.get<{ quotas: { tenant?: string; caller?: string; limit_usd: number }[] }>('/admin/v1/quotas')).quotas;
    const o = await api.get<ApiObject>(path);
    await api.send('PUT', path, { spec: { ...(o.spec as object), limit: 600 }, expected_version: o.version });
    expect((await quotas()).find((q) => q.tenant === 'tenant-9')?.limit_usd).toBe(600);
    const rows = (await api.get<{ budgets: { name: string; limit: number }[] }>('/admin/v1/budgets')).budgets;
    expect(rows.find((b) => b.name === 'quota.tenant.tenant-9')?.limit).toBe(600);
    // A budget named as a quota keeps a quota's shape, as the server refuses any other.
    await expect(api.send('PUT', path, { spec: { ...(o.spec as object), match: { tenant: ['tenant-9'], model: ['small-1'] } } }))
      .rejects.toMatchObject({ status: 400 });
    await api.send('DELETE', '/admin/v1/objects/budget/quota.caller.evals');
    expect((await quotas()).some((q) => q.caller === 'evals')).toBe(false);
  });

  it('lists a quota on Budgets, and Remove quota takes it off both pages', async () => {
    const names = async () => (await api.get<{ budgets: { name: string }[] }>('/admin/v1/budgets')).budgets.map((b) => b.name);
    expect(await names()).toContain('quota.tenant.tenant-9');
    await api.send('POST', '/admin/v1/change-sets', { title: 'Remove the quota of 1 tenant', writes: [{ kind: 'budget', name: 'quota.tenant.tenant-9', delete: true }] });
    const { quotas } = await api.get<{ quotas: { tenant?: string }[] }>('/admin/v1/quotas');
    expect(quotas.some((q) => q.tenant === 'tenant-9')).toBe(false);
    expect(await names()).not.toContain('quota.tenant.tenant-9');
  });

  it('starts a replay run that the evals pages show, on a dataset of the replayed calls', async () => {
    const r = await api.send<{ run_id: string; dataset: string; cases: Record<string, number> }>(
      'POST', '/admin/v1/experiments/reply-thinking/replay', { suite: 'support-quality', phase: 1, sample: 20 });
    expect(await api.get(`/admin/v1/eval/runs/${r.run_id}`)).toMatchObject({
      id: r.run_id, suite: 'support-quality', dataset: r.dataset, baseline: 'variant:default', status: 'running',
      tested: { dataset: r.dataset, dataset_cases: 20, cases: 0 },
    });
    // The server fills the dataset from the phase's calls before the run starts (internal/ab/replay), so the run
    // page's dataset link opens it, holding the cases the replay answered.
    expect(Object.values(r.cases)).toEqual([10, 10]);
    expect(await api.get(`/admin/v1/eval/datasets/${r.dataset}`)).toMatchObject({ name: r.dataset, kind: 'cases', operation: 'support.reply', cases: 20 });
  });

  it('refuses a replay on a suite the demo lacks, and keeps no dataset for it', async () => {
    const before = (await api.get<{ datasets: { name: string }[] }>('/admin/v1/eval/datasets')).datasets.length;
    const err = await api.send('POST', '/admin/v1/experiments/reply-thinking/replay', { suite: 'no-such-suite', phase: 1 }).catch((e: ApiError) => e);
    expect([(err as ApiError).status, (err as ApiError).message]).toEqual([400, 'suite no-such-suite does not exist']);
    expect((await api.get<{ datasets: { name: string }[] }>('/admin/v1/eval/datasets')).datasets).toHaveLength(before);
  });
});
