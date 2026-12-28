// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { ThinkingLevel } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import type { BulkResult } from '../../lib/changeSets';
import { navigate } from '../../shell/route';
import { renderSettled } from '../../test/render';
import { fixtures as registry } from '../registry/fixtures';
import type { ModelFacts, ReplaceRef, ReplaceRequest } from './replace';

// The undo dialog belongs to the history task; here it only has to open, and say it undid.
vi.mock('../../ui/UndoSet', () => ({
  UndoSetDialog: (p: { id: number; onUndone(res: BulkResult): void; onClose(): void }) => (
    <div role="dialog" aria-label={`Undo set ${p.id}`}>
      <button onClick={() => p.onUndone({ change_set: null, changes: [] })}>Confirm undo</button>
    </div>
  ),
}));

// A place as the server lists it, and what it says about the place once it is ticked.
type Place = ReplaceRef & { whenTicked?: Partial<ReplaceRef> };

const at = (id: string, more: Partial<Place> = {}): Place => {
  const [kind, name] = id.split('#')[0].split('/');
  return { id, kind: kind as ReplaceRef['kind'], name, field: 'model', role: 'model', model: 'large-1', action: 'swap', ticked: false, ...more };
};

const REPLY = at('operation/support.reply#/settings/model', { whenTicked: { thinking: 'medium', new_thinking: 'low', thinking_note: 'medium is not a level of small-2: it will use low' } });
const PLAN = at('operation/agents.plan#/settings/model', {
  whenTicked: { thinking: 'high', new_thinking: 'low', thinking_note: 'high is not a level of small-2: it will use low', dropped_vendors: ['fake-c'] },
});
const BUDGET = at('budget/team-cap#/match/model/0', { role: 'budget_match', field: 'match models', action: 'add' });
const JUDGE = at('judge/tone#/model', { role: 'judge_model', field: 'judge model', whenTicked: { thinking: 'low', new_thinking: 'low' } });
const GROUP = at('group/support#/settings/model', { field: 'default model', follows: ['operation/support.classify'], whenTicked: { thinking: 'low', new_thinking: 'low' } });
const CLASSIFY = at('operation/support.classify#/settings/model', { role: 'follows', field: 'model, from group support', action: 'set' });
const AGENTS = at('group/agents#/settings/model', { field: 'default model', follows: ['operation/agents.plan'] });
const FOLLOWER = at('operation/agents.plan#/settings/model', { role: 'follows', field: 'model, from group agents', action: 'set' });
const LEFT_OUT = 'it takes its model from group agents, which moves to small-2, and its vendor order names fake-c, which small-2 is not ' +
  'routed to; change it too, so it keeps only the vendors small-2 is routed to, or leave group agents out';

// facts fills prices and tiers from the price and vendors given, so a row reads as before: one price, one vendor a tier.
const facts = (name: string, more: Partial<ModelFacts> = {}): ModelFacts => {
  const f = { name, exists: true, price_input: 3, price_output: 15, context_window: 0, thinking_levels: ['low', 'medium', 'high'] as ThinkingLevel[],
    vendors: ['fake-a', 'fake-b', 'fake-c'], ...more };
  return { ...f, prices: more.prices ?? [{ input: f.price_input, output: f.price_output }], tiers: more.tiers ?? f.vendors.map((v) => [v]) };
};
const SMALL_2 = facts('small-2', { price_input: 0.4, price_output: 1.6, thinking_levels: ['none', 'low'], vendors: ['fake-a', 'fake-b'] });

interface Sent { body: ReplaceRequest; dry: boolean; reason?: string }
type Refusal = { status: number; code: string; message: string };

// server answers POST /admin/v1/models/replace for these places as the real one would: refs ticks exactly the ids
// given, a ticked place says what it becomes, one change per object, a set from two changes, and a ticked place
// with a problem leaves nothing to write: a dry run says why in refusal, an apply refuses. blocks gives the
// problem of each place left out that blocks the ticked ones, by id.
function server(places: Place[], o: {
  to?: ModelFacts; refuse?(s: Sent): Refusal | undefined; notes?: string[]; blocks?(on: Set<string>): Record<string, string> | undefined;
} = {}) {
  const sent: Sent[] = [];
  const route: FixtureRoute = {
    method: 'POST',
    path: '/admin/v1/models/replace',
    reply: (req) => {
      const body = JSON.parse(req.body!) as ReplaceRequest;
      const s: Sent = { body, dry: req.query.get('dry_run') === 'true', reason: req.headers['X-Bobr-Reason'] };
      sent.push(s);
      const no = o.refuse?.(s);
      if (no) return { status: no.status, body: { error: { code: no.code, message: no.message } } };
      const on = new Set(body.refs ?? places.filter((p) => p.role !== 'follows').map((p) => p.id));
      const left = o.blocks?.(on) ?? {};
      const refs = places.map(({ whenTicked, ...p }) => {
        if (!on.has(p.id)) return left[p.id] ? { ...p, problem: left[p.id] } : p;
        const picked = body.thinking?.[p.id];
        return { ...p, ...whenTicked, ticked: true, ...(picked ? { new_thinking: picked, thinking_note: undefined } : {}) };
      });
      const to = o.to ?? { ...SMALL_2, name: body.to };
      const refusal = refs.filter((r) => (r.ticked || left[r.id]) && r.problem).map((r) => `${r.id}: ${r.problem}`).join('; ');
      if (refusal && !s.dry) return { status: 400, body: { error: { code: 'invalid', message: refusal } } };
      const blocked = refusal !== '';
      const objects = blocked ? [] : [...new Set(refs.filter((r) => r.ticked).map((r) => `${r.kind}/${r.name}`))];
      if (!to.exists && !blocked) objects.unshift(`model/${body.to}`);
      const changes = objects.map((k, i) => {
        const [kind, name] = k.split('/');
        return { id: s.dry ? 0 : 50 + i, project: 'demo', kind, name, version: 5, before: kind === 'model' ? null : { settings: { model: 'large-1' } },
          after: { settings: { model: body.to } }, reason: s.reason ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z' };
      });
      const set = changes.length >= 2 ? { id: s.dry ? 0 : 12, project: 'demo', title: `Replace ${body.from.join(', ')} with ${body.to}`,
        note: s.reason ?? '', actor: 'ana@example.com', actor_kind: 'user', size: changes.length, created_at: '2026-12-15T10:00:00Z' } : null;
      const warnings = refs.filter((r) => r.ticked && r.dropped_vendors).map((r) => ({ name: 'replace', ok: false, advisory: true,
        message: `${r.id}: ${body.to} is not routed to fake-c: the vendor order here is now fake-a` }))
        .concat((o.notes ?? []).map((message) => ({ name: 'replace', ok: false, advisory: true, message })));
      return { body: {
        compare: { from: body.from.map((f) => facts(f)), to }, refs, created: null, change_set: set, changes,
        ...(refusal ? { refusal } : { digest: 'digest-1' }), ...(warnings.length ? { warnings } : {}),
      } };
    },
  };
  return { sent, last: () => sent[sent.length - 1], route };
}

// SPEND is the calls of the last 24 hours by operation, the numbers of the Operations list (opsUse.ts): calls, the
// share that failed, the p95 and the cost.
const SPEND: FixtureRoute = {
  method: 'POST',
  path: '/admin/v1/query',
  reply: () => ({ body: {
    columns: [], filters: [], source: 'rollup', approximate: false,
    rows: [{ keys: ['support.reply'], values: [1204, 0, 900, 3.1] }, { keys: ['agents.plan'], values: [310, 0, 900, 0.9] }], totals: { keys: [], values: [1514, 0, 900, 4] },
  } }),
};

async function open(hash: string, places: Place[], o: Parameters<typeof server>[1] = {}, first: FixtureRoute[] = []) {
  const s = server(places, o);
  const app = await renderSettled({ hash, routes: [...first, s.route, SPEND, ...registry] });
  return { ...s, ...app };
}

// changeKey answers GET /admin/v1/me as a change key: the server asks it on whose behalf it writes.
const changeKey: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' } }),
};

// table is the one table step 2 lists every place in; its argument names the group row the test's rows sit under.
const table = (_group: string) => screen.getByRole('table', { name: 'Places' });
// bands is the table's group rows as they read: "Operations2".
const bands = () => [...table('').querySelectorAll('.dtbl-band')].map((b) => b.textContent);
const box = (t: HTMLElement, row: string) => within(t).getByRole('checkbox', { name: `Select ${row}` }) as HTMLInputElement;

describe('Replace page', () => {
  it('says the calls of every listed operation, asked by name: none past the 50 with the most calls is blank', async () => {
    // 52 operations run on large-1. The analytics query answers 50 rows at most and folds the rest into one.
    const places = Array.from({ length: 52 }, (_, i) => at(`operation/batch.step-${String(i + 1).padStart(2, '0')}#/settings/model`));
    const all = places.map((p, i) => ({ keys: [p.name], values: [1000 - i, 0, 900, 1] }));
    const asked: string[][] = [];
    const open: (() => void)[] = [];
    const day: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query',
      reply: (req) => {
        const where = (JSON.parse(req.body!) as { where?: string }).where;
        const names = where?.replace(/^operation:/, '').split(',');
        asked.push(names ?? []);
        const rows = names ? all.filter((r) => names.includes(r.keys[0])) : [...all.slice(0, 50), { keys: ['_other'], values: [1899, 0, 900, 2] }];
        return new Promise((resolve) => open.push(() => resolve({ body: { columns: [], filters: [], source: 'rollup', approximate: false, rows, totals: { keys: [], values: [] } } })));
      },
    };
    await renderSettled({ hash: '#/replace?from=large-1&to=small-2', routes: [server(places).route, day, ...registry] });
    await screen.findByRole('button', { name: 'Apply 52 changes' });
    // said is what the Calls cell of an operation's row says.
    const said = (n: number) => box(table('Operations'), places[n - 1].name).closest('tr')!.lastElementChild!.querySelector('.dtbl-v')?.textContent;
    // The first question is out: every cell says so, none is blank.
    expect(asked.map((names) => names.length)).toEqual([50]);
    expect([said(1), said(50), said(51), said(52)]).toEqual(['Loading', 'Loading', 'Loading', 'Loading']);
    await act(async () => open[0]());
    // Its 50 have their numbers; the second question went out after the first was answered, and its 2 still load.
    await waitFor(() => expect(asked.map((names) => names.length)).toEqual([50, 2]));
    expect([said(1), said(50), said(51), said(52)]).toEqual(['1,000', '951', 'Loading', 'Loading']);
    await act(async () => open[1]());
    await waitFor(() => expect([said(51), said(52)]).toEqual(['950', '949']));
    // Each operation was asked for once, by name.
    expect(asked.flat().sort()).toEqual(places.map((p) => p.name).sort());
  });

  it('lists every place from a dry run under the Models tab, and previews the ones it ticks', async () => {
    const { sent } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN, BUDGET, JUDGE]);
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('heading', { name: 'Replace large-1' })).toBeTruthy();
    expect(sent[0]).toEqual({ body: { from: ['large-1'], to: 'small-2', refs: [] }, dry: true, reason: undefined });
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1].dry).toBe(true);
    expect(sent[1].body.refs).toEqual([BUDGET.id, JUDGE.id, PLAN.id, REPLY.id]);
    // The button names the preview's change count, so once it shows, every row reads the preview's answer.
    expect(((await screen.findByRole('button', { name: 'Apply 4 changes' })) as HTMLButtonElement).disabled).toBe(false);

    const compare = screen.getByRole('table', { name: 'Old and new model' });
    // Neither side knows its context: two unknowns are not the same fact.
    // The comparison is the kit's table: a column a model, each value after its model's name for a phone row.
    expect(compare.classList.contains('dtbl')).toBe(true);
    expect(within(compare).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Fact', 'large-1', 'small-2']);
    expect(within(compare).getByRole('row', { name: /Context/ }).textContent).toBe('Contextlarge-1Unknownsmall-2Unknown');
    // Where every model agrees, a chip says so after the new model's value; no column of its own.
    expect(within(compare).getByRole('row', { name: /Vendors/ }).querySelector('td:last-child .chip')).toBeNull();
    expect(within(compare).getByRole('row', { name: /Thinking/ }).textContent).toContain('None, Low');
    // A route's tiers are joined by the kit's arrow icon, said "then", as a place's now and after are: three tiers, two arrows.
    const tiers = within(compare).getByRole('row', { name: /Vendors/ }).querySelector('td') as HTMLElement;
    expect(tiers.querySelectorAll('[role="img"][aria-label="then"] > svg.i.s12')).toHaveLength(2);
    expect(tiers.textContent).toBe('large-1fake-afake-bfake-c');
    expect(compare.textContent).not.toContain('→');
    expect(screen.getByText(/change their thinking level or vendor order/)).toBeTruthy();

    expect(screen.getByText('4 of 4 places ticked')).toBeTruthy();
    // One table for every place, its header drawn once and a group row over each kind of place.
    expect(screen.getAllByRole('table').map((t) => t.getAttribute('aria-label'))).toEqual(['Old and new model', 'Places']);
    expect(bands()).toEqual(['Operations2', 'Budgets1', 'Judges1']);
    const ops = table('Operations');
    expect(box(ops, 'support.reply').checked).toBe(true);
    expect(within(ops).getByText('Medium is not a level of small-2: it will use low')).toBeTruthy();
    expect(await within(ops).findByText('1,204')).toBeTruthy();
    expect(within(ops).getByText(/Its vendor order leaves out/).textContent).toContain('fake-c');
    expect(within(table('Budgets')).getByText('Counted by the budget')).toBeTruthy();
    expect(within(table('Judges')).getByText(/Kept/).parentElement!.textContent).toContain('Low');
    expect(screen.getByRole('heading', { name: 'bobr warns' })).toBeTruthy();
    // A note on one place names it as its row does, not by its id.
    expect(screen.getByText(/is not routed to fake-c/).textContent).toBe('agents.plan, its model: small-2 is not routed to fake-c: the vendor order here is now fake-a');
    expect(screen.getByText('One entry in history. Undo restores all 4.')).toBeTruthy();
  });

  it('names the object of a note on a block no row lists, never by its id', async () => {
    await open('#/replace?from=large-1&to=small-2', [REPLY], { notes: [
      'operation/search.embed#/settings/thinking: it runs embed-1 and inherits its thinking level, which moves from medium to low',
      'operation/support.reply#/variants/1/settings/thinking: it runs mid-1 and inherits its thinking level, which moves from medium to low',
      'group/agents#/settings/thinking: it runs large-1 and inherits its thinking level, which moves from medium to low',
      'the prices and capabilities are large-1\'s: check them for acme/small-2',
    ] });
    await screen.findByRole('button', { name: 'Apply 1 change' });
    const notes = within(screen.getByRole('heading', { name: 'bobr warns' }).parentElement!).getAllByRole('listitem').map((li) => li.textContent);
    expect(notes).toEqual([
      'Operation search.embed: it runs embed-1 and inherits its thinking level, which moves from medium to low',
      'A variant of operation support.reply: it runs mid-1 and inherits its thinking level, which moves from medium to low',
      'Group agents: it runs large-1 and inherits its thinking level, which moves from medium to low',
      "the prices and capabilities are large-1's: check them for acme/small-2",
    ]);
  });

  it("writes a family's follow note with the family's name in the text face and the catalog identity it follows in the code font", async () => {
    await open('#/replace?from=large-1&to=small-2', [REPLY], { notes: ['family swift follows acme/swift: the catalog may move its current model again'] });
    await screen.findByRole('button', { name: 'Apply 1 change' });
    const [li] = within(screen.getByRole('heading', { name: 'bobr warns' }).parentElement!).getAllByRole('listitem');
    expect(li.textContent).toBe('Family swift follows acme/swift: the catalog may move its current model again');
    // The family is a name; what it follows is an id of the price catalog.
    expect([...li.querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['swift']);
    expect([...li.querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['acme/swift']);
  });

  it('starts over on another new model, and writes the pick in the address in place', async () => {
    const { sent, last, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN]);
    await user.selectOptions(await screen.findByRole('combobox', { name: 'Thinking for support.reply (model)' }), 'none');
    await waitFor(() => expect(last().body.thinking).toEqual({ [REPLY.id]: 'none' }));
    const before = sent.length;
    await user.click(screen.getByRole('combobox', { name: 'New model' }));
    await user.click(screen.getByRole('option', { name: /mid-1/ }));
    await waitFor(() => expect(sent[before]?.body).toEqual({ from: ['large-1'], to: 'mid-1', refs: [] }));
    await waitFor(() => expect(last().body).toEqual({ from: ['large-1'], to: 'mid-1', refs: [PLAN.id, REPLY.id] }));
    // The picked model is in the address, as every switch a person sets is: a reload opens on it.
    expect(location.hash).toBe('#/replace?from=large-1&to=mid-1');
  });

  it('starts a place the new model cannot take unticked, says why, and holds Apply while it is ticked', async () => {
    const stuck = { ...PLAN, problem: 'small-2 is routed to none of the vendors this setting orders: fake-c' };
    const { sent, last, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, stuck]);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1].body.refs).toEqual([REPLY.id]);
    const ops = table('Operations');
    expect(box(ops, 'agents.plan').checked).toBe(false);
    expect(within(ops).getByText(/is routed to none of the vendors this setting orders: fake-c/)).toBeTruthy();
    expect(screen.getByText(/cannot take 1 place/)).toBeTruthy();
    await user.click(box(ops, 'agents.plan'));
    await waitFor(() => expect(last().body.refs).toEqual([PLAN.id, REPLY.id]));
    expect((await screen.findByText(/Untick the places/)).textContent).toContain('small-2 cannot take: agents.plan');
    expect(((await screen.findByRole('button', { name: 'Nothing to apply' })) as HTMLButtonElement).disabled).toBe(true);
    // The hold says what to do, so the refusal the dry run carries too is not said twice.
    expect(screen.queryByText(/^Cannot apply/)).toBeNull();
  });

  it('says why the apply would be refused and keeps Apply off, until the follower is ticked too', async () => {
    // The dry run answers 200 with refusal and the follower's problem while operation/agents.plan#/settings/model is
    // left out, and with no refusal once it is ticked.
    const { last, user } = await open('#/replace?from=large-1&to=small-2', [AGENTS, FOLLOWER], {
      blocks: (on) => (on.has(AGENTS.id) && !on.has(FOLLOWER.id) ? { [FOLLOWER.id]: LEFT_OUT } : undefined),
    });
    expect((await screen.findByRole('alert')).textContent).toMatch(/^Cannot apply: operation\/agents\.plan#\/settings\/model: it takes its model from group agents/);
    // The follower's problem is about being left out, which ticking fixes: it is no place small-2 cannot take.
    expect(screen.queryByText(/cannot take/)).toBeNull();
    expect(last().body.refs).toEqual([AGENTS.id]);
    expect(within(table('Operations')).getByText(LEFT_OUT)).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Apply' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByText(/Untick the places/)).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: /agents\.plan/ }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(last().body.refs).toEqual([AGENTS.id, FOLLOWER.id]);
    expect(((await screen.findByRole('button', { name: /^Apply \d+ changes?$/ })) as HTMLButtonElement).disabled).toBe(false);
  });

  it('counts a ticked follower with a problem as a place the new model cannot take', async () => {
    const stuck = { ...FOLLOWER, whenTicked: { problem: 'small-2 is routed to none of the vendors this setting orders: fake-c' } };
    const { last, user } = await open('#/replace?from=large-1&to=small-2', [AGENTS, stuck]);
    await screen.findByRole('table', { name: 'Places' });
    expect(screen.queryByText(/cannot take/)).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: /agents\.plan/ }));
    await waitFor(() => expect(last().body.refs).toEqual([AGENTS.id, FOLLOWER.id]));
    expect(await screen.findByText(/cannot take 1 place/)).toBeTruthy();
  });

  it('leaves an operation that follows a default unticked, sends it once ticked, and holds Apply with nothing ticked', async () => {
    const { sent, last, user } = await open('#/replace?from=large-1&to=small-2', [GROUP, CLASSIFY]);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1].body.refs).toEqual([GROUP.id]);
    const ops = table('Operations');
    expect(box(ops, 'support.classify').checked).toBe(false);
    expect(within(ops).getByText(/Takes its model from group/).textContent).toContain('support');
    expect(screen.getByText(/moves with that default/)).toBeTruthy();
    await user.click(box(ops, 'support.classify'));
    await waitFor(() => expect(last().body.refs).toEqual([GROUP.id, CLASSIFY.id]));
    await user.click(box(table('Group defaults'), 'support'));
    await user.click(box(ops, 'support.classify'));
    await waitFor(() => expect(last().body.refs).toEqual([]));
    expect(await screen.findByText('Tick at least one place.')).toBeTruthy();
    expect(((await screen.findByRole('button', { name: 'Nothing to apply' })) as HTMLButtonElement).disabled).toBe(true);
  });

  it('sends a level picked on a row, for that row only while it is ticked', async () => {
    const { last, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN]);
    const pick = await screen.findByRole('combobox', { name: 'Thinking for support.reply (model)' });
    expect([...(pick as HTMLSelectElement).options].map((x) => x.textContent)).toEqual(['None', 'Low']);
    await user.selectOptions(pick, 'none');
    await waitFor(() => expect(last().body.thinking).toEqual({ [REPLY.id]: 'none' }));
    await user.click(box(table('Operations'), 'support.reply'));
    await waitFor(() => expect(last().body.refs).toEqual([PLAN.id]));
    expect(last().body.thinking).toBeUndefined();
  });

  it('proposes the vendor id as the new model, and asks the server to add it', async () => {
    const { sent } = await open('#/replace?from=small-1&vendor=fake-b&vendor_model=small-1-1214', [{ ...GROUP, model: 'small-1' }], {
      to: facts('small-1-1214', { exists: false, price_input: 0.2, price_output: 0.8, thinking_levels: [], vendors: ['fake-b', 'fake-a'] }),
    });
    expect((screen.getByRole('combobox', { name: 'New model' }) as HTMLInputElement).value).toBe('small-1-1214');
    const line = screen.getByText(/does not exist yet: bobr adds it with the route, limits and price settings of/);
    expect(line.textContent).toContain('and calls it small-1-1214 at fake-b');
    // The models and the vendor are names, in the text face. The id the vendor knows the model by is an id, in the
    // code font, also here where it is the new model's own name.
    expect([...line.querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['small-1-1214', 'small-1', 'fake-b']);
    expect([...line.querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['small-1-1214']);
    expect(line.querySelector('.mono')!.previousSibling!.textContent).toMatch(/, and calls it $/);
    expect(sent[0].body).toEqual({ from: ['small-1'], to: 'small-1-1214', refs: [], create: { vendor_models: { 'fake-b': 'small-1-1214' } } });
    expect(screen.getByText(/^Adds/).textContent).toBe("Adds small-1-1214 with small-1's route, limits and price settings");
    expect(await screen.findByRole('button', { name: 'Apply 2 changes' })).toBeTruthy();
  });

  it('names the vendors the new model is asked for under its own name, less the one the address gives an id', async () => {
    // small-1 as bobr model add writes it: each vendor's id is the model's own name, so a copy asks them for the new one.
    const models: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [{
      project: 'demo', kind: 'model', name: 'small-1', version: 1, updated_at: '2026-12-15T10:00:00Z', updated_by: 'ana@example.com',
      spec: { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'small-1' }] }, { vendors: [{ vendor: 'fake-b', vendor_model: 'small-1' }] }] },
    }] }) };
    await open('#/replace?from=small-1&to=small-9', [{ ...GROUP, model: 'small-1' }], { to: facts('small-9', { exists: false }) }, [models]);
    expect(screen.getByText(/does not exist yet/).textContent).toBe(
      'small-9 does not exist yet: bobr adds it with the route, limits and price settings of small-1, and asks fake-a and fake-b for small-9, its new name.');
  });

  it('leaves out of that sentence the vendor the address names an id for', async () => {
    const models: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [{
      project: 'demo', kind: 'model', name: 'small-1', version: 1, updated_at: '2026-12-15T10:00:00Z', updated_by: 'ana@example.com',
      spec: { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'small-1' }] }, { vendors: [{ vendor: 'fake-b', vendor_model: 'small-1' }] }] },
    }] }) };
    await open('#/replace?from=small-1&vendor=fake-b&vendor_model=small-1-1214', [{ ...GROUP, model: 'small-1' }],
      { to: facts('small-1-1214', { exists: false }) }, [models]);
    expect(screen.getByText(/does not exist yet/).textContent).toBe('small-1-1214 does not exist yet: bobr adds it with the route, limits and ' +
      'price settings of small-1, and asks fake-a for small-1-1214, its new name, and calls it small-1-1214 at fake-b.');
  });

  it('shows every step before a pick: each place with what it is, and Apply off with why', async () => {
    const { sent } = await open('#/replace?from=small-1', []);
    const field = screen.getByText('New model', { selector: 'label' }).closest('.field') as HTMLElement;
    expect(field.querySelector('.field-hint')?.textContent).toBe('Pick the model that takes its place, or type a new name.');
    // The steps are the kit's numbered sections, which count themselves inside the page's fsec-steps.
    expect([...document.querySelectorAll('.fsec-steps > .fsec.numbered > .fsec-h h3')].map((h) => h.textContent)).toEqual(['Replace with', 'What changes', 'Apply']);
    const two = screen.getByRole('heading', { name: 'What changes' }).closest('.fsec') as HTMLElement;
    expect(two.classList.contains('rp-later')).toBe(true);
    expect(within(two).getByText('Pick the new model to see what each of these places becomes, and choose which ones move.')).toBeTruthy();
    // The places are in the table step 2 keeps after the pick, with no checkbox yet.
    const places = await within(two).findByRole('table', { name: 'Places' });
    expect(within(places).queryByRole('checkbox')).toBeNull();
    expect([...places.querySelectorAll('.dtbl-band')].map((b) => b.textContent)).toContain('Group defaults1');
    const support = within(places).getByRole('link', { name: 'support' }).closest('tr') as HTMLElement;
    expect(within(support).getByText('Default for its operations')).toBeTruthy();
    expect(support.nextElementSibling?.querySelector('.rp-fol')?.textContent).toBe('lead.fit, support.classify and support.draft take their model from here.');
    // No row ends in a bare field ("Model", "Switch to"): each says what the place is.
    expect(within(places).queryByText('Model', { selector: 'td *' })).toBeNull();
    const three = screen.getByRole('heading', { name: 'Apply' }).closest('.fsec') as HTMLElement;
    expect(three.classList.contains('rp-later')).toBe(true);
    expect((within(three).getByRole('button', { name: 'Apply' }) as HTMLButtonElement).disabled).toBe(true);
    expect(within(three).getByText('Pick a model first.').className).toBe('rp-hold');
    // Cancel is the kit's button as a link.
    const cancel = within(three).getByRole('link', { name: 'Cancel' });
    expect([cancel.getAttribute('href'), cancel.className]).toEqual(['#/models/small-1', 'btn gh']);
    expect(screen.queryByRole('heading', { name: 'Used by' })).toBeNull();
    expect(sent).toHaveLength(0);
  });

  it('lists the places of each old model under its own heading before a pick, and leaves the later steps once one is picked', async () => {
    const { sent, user } = await open('#/replace?from=small-1,large-1', []);
    expect(await screen.findByRole('heading', { name: 'Used by small-1' })).toBeTruthy();
    expect(await screen.findByRole('heading', { name: 'Used by large-1' })).toBeTruthy();
    // Each heading names its model in the text face, as every name on screen is: the code font is for an id.
    expect([...document.querySelectorAll('.rp-mh')].map((m) => [m.textContent, m.querySelector('.mono, code')])).toEqual([['Used by small-1', null], ['Used by large-1', null]]);
    expect(sent).toHaveLength(0);
    await user.click(screen.getByRole('combobox', { name: 'New model' }));
    await user.click(screen.getByRole('option', { name: /small-2/ }));
    await waitFor(() => expect(sent[0]?.body).toEqual({ from: ['small-1', 'large-1'], to: 'small-2', refs: [] }));
    expect(screen.queryByRole('heading', { name: /^Used by/ })).toBeNull();
    expect(screen.queryByText('Pick a model first.')).toBeNull();
    expect(document.querySelector('.rp-later')).toBeNull();
    const field = screen.getByText('New model', { selector: 'label' }).closest('.field') as HTMLElement;
    expect(field.querySelector('.field-hint')).toBeNull();
  });

  it('names three operations that follow a default before a pick, then how many more', async () => {
    const refs: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/model/small-1/references',
      reply: () => ({ body: { references: [{
        id: 'group/support#/settings/model', kind: 'group', name: 'support', path: '/settings/model', field: 'model', role: 'model',
        follows: ['operation/support.a', 'operation/support.b', 'operation/support.c', 'operation/support.d', 'operation/support.e'],
      }] } }),
    };
    await open('#/replace?from=small-1', [], {}, [refs]);
    const fol = (await screen.findByRole('table', { name: 'Places' })).querySelector('.rp-fol') as HTMLElement;
    expect(fol.textContent).toBe('support.a, support.b, support.c and 2 more take their model from here.');
    expect([...fol.querySelectorAll('a')].map((a) => a.getAttribute('href'))).toEqual(['#/operations/support.a', '#/operations/support.b', '#/operations/support.c']);
  });

  it('says it could not read where the old model is named before a pick, and reads it again on Try again', async () => {
    let asked = 0;
    const refs: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/model/small-1/references',
      reply: () => {
        asked += 1;
        return asked === 1 ? { status: 500, body: { error: { code: 'internal', message: 'down' } } } : { body: { references: [] } };
      },
    };
    const { user } = await open('#/replace?from=small-1', [], {}, [refs]);
    const two = screen.getByRole('heading', { name: 'What changes' }).closest('.fsec') as HTMLElement;
    const alert = await within(two).findByRole('alert');
    expect(alert.textContent).toBe('Could not read where small-1 is used. Try again');
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect((await within(two).findByText(/^Nothing names/)).closest('p')?.textContent).toBe('Nothing names small-1: there is nothing to replace.');
    expect(asked).toBe(2);
  });

  it('waits for a new model when the vendor id is no valid name, then sends no create for a model that exists', async () => {
    const { sent, user } = await open('#/replace?from=small-1&vendor=fake-b&vendor_model=Small%2F1', [{ ...GROUP, model: 'small-1' }]);
    expect(sent).toHaveLength(0);
    // Small/1 is no model name, so the field starts empty, with its hint under it and the places below.
    expect(screen.getByText('Pick the model that takes its place, or type a new name.').classList.contains('field-hint')).toBe(true);
    expect(await screen.findByRole('table', { name: 'Places' })).toBeTruthy();
    await user.click(screen.getByRole('combobox', { name: 'New model' }));
    await user.click(screen.getByRole('option', { name: /large-1/ }));
    await waitFor(() => expect(sent[0]?.body).toEqual({ from: ['small-1'], to: 'large-1', refs: [] }));
  });

  it('applies once with the note, says what changed, and undoes it in one step', async () => {
    const { sent, last, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN]);
    await user.type(screen.getByLabelText('Note (optional)'), 'cheaper model');
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    expect(last()).toEqual({ body: { from: ['large-1'], to: 'small-2', refs: [PLAN.id, REPLY.id], expect: 'digest-1' }, dry: false, reason: 'cheaper model' });
    const done = await screen.findByRole('status', { name: '2 changes applied' });
    expect(done.textContent).toContain('small-2 takes the place of large-1 in 2 operations. large-1 stays in the project');
    // The card's links that look like buttons are the kit's Button, and its mark the app's status mark.
    const calls = within(done).getByRole('link', { name: 'See calls on the new model' });
    // The link names its range, All time: the call list's own is the last 24 hours, and the model may have calls from before.
    expect([calls.getAttribute('href'), calls.className]).toEqual(['#/calls?model=small-2&range=all', 'btn out']);
    const back = within(done).getByRole('link', { name: 'Back to models' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/models', 'btn gh']);
    expect(done.querySelector('h2 .si')?.getAttribute('data-tone')).toBe('ok');
    expect(within(done).getByRole('link', { name: 'One entry in history' }).getAttribute('href')).toBe('#/history?set=12');
    const before = sent.length;
    await user.click(within(done).getByRole('button', { name: 'Undo all 2' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Undo set 12' })).getByRole('button', { name: 'Confirm undo' }));
    expect(await screen.findByText('Undone: 2 changes reverted.')).toBeTruthy();
    await waitFor(() => expect(sent.slice(before).map((s) => s.body.refs)).toContainEqual([]));
    expect(await screen.findByRole('button', { name: 'Apply 2 changes' })).toBeTruthy();
  });

  it("asks a change key on whose behalf it replaces, and sends the app's word with the previews", async () => {
    const { calls, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN], {}, [changeKey]);
    const posts = () => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/models/replace');
    const writes = () => posts().filter((c) => c.query.get('dry_run') === null);
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    expect(posts().at(-1)!.query.get('dry_run')).toBe('true');
    expect(posts().at(-1)!.headers['X-Bobr-On-Behalf-Of']).toBe('Checked from the app');
    expect(writes()).toHaveLength(0); // the field is empty: nothing is written
    const field = screen.getByLabelText('On behalf of');
    expect(document.activeElement).toBe(field);
    await user.type(field, 'OPS-142');
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }));
    await screen.findByRole('status', { name: '2 changes applied' });
    expect(writes().map((c) => c.headers['X-Bobr-On-Behalf-Of'])).toEqual(['OPS-142']);
  });

  it('applies a single change with no set, so with no Undo', async () => {
    const { user } = await open('#/replace?from=large-1&to=small-2', [REPLY]);
    expect(await screen.findByText("One change, in that object's history.")).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Apply 1 change' }));
    const done = await screen.findByRole('status', { name: '1 change applied' });
    expect(within(done).queryByRole('button', { name: /^Undo/ })).toBeNull();
    expect(done.textContent).toContain('One change, in the history of operation support.reply');
  });

  it('shows a refusal at apply, and reads the places again', async () => {
    const { sent, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN], {
      refuse: (s) => (s.dry ? undefined : { status: 409, code: 'conflict', message: 'operation support.reply is at version 6, not 5' }),
    });
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('operation support.reply is at version 6, not 5');
    expect(alert.textContent).toContain('read again');
    const at = sent.findIndex((s) => !s.dry);
    await waitFor(() => expect(sent.slice(at + 1).map((s) => s.body.refs)).toContainEqual([]));
    expect(screen.getByRole('heading', { name: 'What changes' })).toBeTruthy();
  });

  it('says once that the places changed after the preview, in its own words', async () => {
    const { sent, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN], {
      refuse: (s) => (s.dry ? undefined : { status: 409, code: 'conflict', message: 'the places changed after the preview: preview again, then apply' }),
    });
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    const alert = await screen.findByRole('alert');
    const said = 'Something changed after this page read it, so the places were read again: check them, then apply again.';
    expect(alert.textContent).toBe(said);
    expect(screen.getAllByText(said)).toHaveLength(1);
    expect(screen.queryByText(/preview again, then apply/)).toBeNull();
    const at = sent.findIndex((s) => !s.dry);
    await waitFor(() => expect(sent.length).toBeGreaterThan(at + 1));
  });

  it('keeps a place the person unticked unticked when the places are read again', async () => {
    const { sent, last, user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN, JUDGE], {
      refuse: (s) => (s.dry ? undefined : { status: 409, code: 'conflict', message: 'operation support.reply is at version 6, not 5' }),
    });
    await user.click(box(await screen.findByRole('table', { name: 'Places' }), 'tone'));
    await waitFor(() => expect(last().body.refs).toEqual([PLAN.id, REPLY.id]));
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    expect(await screen.findByRole('alert')).toBeTruthy();
    const at = sent.findIndex((s) => !s.dry);
    await waitFor(() => expect(sent.slice(at + 1).map((s) => s.body.refs)).toContainEqual([]));
    // Reset to the first ticks, the judge would come back and the button would read 3.
    expect(await screen.findByRole('button', { name: 'Apply 2 changes' })).toBeTruthy();
    expect(last().body.refs).toEqual([PLAN.id, REPLY.id]);
    expect(box(table('Judges'), 'tone').checked).toBe(false);
  });

  it('shows why the server refuses the preview, and keeps the places so one can be unticked', async () => {
    const { user } = await open('#/replace?from=large-1&to=small-2', [REPLY, BUDGET], {
      refuse: (s) => (s.body.refs?.includes(BUDGET.id) ? { status: 403, code: 'forbidden', message: 'this change to budget team-cap needs the admin role' } : undefined),
    });
    expect((await screen.findByRole('alert')).textContent).toContain('this change to budget team-cap needs the admin role');
    await user.click(box(table('Budgets'), 'team-cap'));
    expect(await screen.findByRole('button', { name: 'Apply 1 change' })).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('points to Models when no model is named', async () => {
    const { sent } = await open('#/replace', []);
    expect(screen.getByText(/Pick the model to replace/)).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Open Models' }).getAttribute('href')).toBe('#/models');
    expect(sent).toHaveLength(0);
  });

  it('asks for the change role before it reads any place', async () => {
    const { sent } = await open('#/replace?from=large-1&to=small-2', [REPLY], {}, [{
      method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
    }]);
    expect(screen.getByText('Replacing a model needs the change role')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Apply/ })).toBeNull();
    expect(sent).toHaveLength(0);
  });

  it('says when the model to replace does not exist', async () => {
    const { sent } = await open('#/replace?from=nope-9&to=large-1', []);
    expect(screen.getByText('No model named nope-9')).toBeTruthy();
    expect(sent).toHaveLength(0);
  });
});

describe('Replace page: built from the kit', () => {
  it('says a warning in the kit\'s note and folds what each object becomes, closed, behind its count', async () => {
    const { user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN]);
    await screen.findByRole('button', { name: 'Apply 2 changes' });
    const warns = screen.getByRole('heading', { name: 'bobr warns' }).closest('section') as HTMLElement;
    expect(warns.className).toBe('note warn rp-warns');
    expect(warns.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    // The summary says what kind of line it is with the app's status mark: amber for a level or an order that moves.
    expect(screen.getByText(/change their thinking level or vendor order/).closest('.rp-sum')?.querySelector('.si')?.getAttribute('data-tone')).toBe('warn');
    // A level that moves is said after the same mark in its row, in the text's color: no amber sentence.
    const moved = within(table('Operations')).getByText('Medium is not a level of small-2: it will use low');
    expect(moved.previousElementSibling?.getAttribute('data-tone')).toBe('warn');
    const fold = screen.getByRole('button', { name: 'What each object becomes' });
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    expect(fold.closest('.fsec')?.querySelector('.fsec-note')?.textContent).toBe('2 changes');
    expect(document.querySelector('details')).toBeNull();
    await user.click(fold);
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    expect(fold.closest('.fsec')?.querySelector('.bulk-rv')).toBeTruthy();
  });

  it('marks a place the new model cannot take in red, and a refusal in the kit\'s error box', async () => {
    const stuck = { ...PLAN, problem: 'small-2 is routed to none of the vendors this setting orders: fake-c' };
    const refuse = (sent: Sent): Refusal | undefined => (sent.dry && sent.body.refs?.length ? { status: 422, code: 'invalid', message: 'the plan cannot be made' } : undefined);
    await open('#/replace?from=large-1&to=small-2', [REPLY, stuck], { refuse });
    const why = await within(table('Operations')).findByText(stuck.problem);
    expect(why.previousElementSibling?.getAttribute('data-tone')).toBe('fail');
    expect((await screen.findByText('the plan cannot be made')).className).toBe('dlg-err');
    expect(document.querySelector('.rp-err')).toBeNull();
  });

  it('tells two places of one name apart for a screen reader: an operation and its variant', async () => {
    const variant = at('operation/support.reply#/variants/1/settings/model', { field: 'variant low-thinking model' });
    await open('#/replace?from=large-1&to=small-2', [REPLY, variant]);
    await screen.findByRole('button', { name: 'Apply 1 change' });
    expect(bands()).toEqual(['Operations1', 'Variants1']);
    expect(within(table('')).getAllByRole('checkbox').slice(1).map((c) => c.getAttribute('aria-labelledby')!.split(' ')
      .map((id) => document.getElementById(id)?.textContent).join(' '))).toEqual(['Select support.reply, Its model', 'Select support.reply, Variant low-thinking']);
  });

  it('marks a fact every model agrees on with a chip after the new model\'s value', async () => {
    await open('#/replace?from=large-1&to=small-2', [REPLY], { to: facts('small-2') });
    const compare = await screen.findByRole('table', { name: 'Old and new model' });
    const price = within(compare).getByRole('row', { name: /Price per 1M tokens/ });
    expect([...price.querySelectorAll('td')].map((td) => td.querySelector('.chip')?.textContent)).toEqual([undefined, 'Same']);
    // Two unknown contexts are not the same fact.
    expect(within(compare).getByRole('row', { name: /Context/ }).querySelector('.chip')).toBeNull();
  });

  it('reads the picked model from an address that changes under it', async () => {
    const { sent } = await open('#/replace?from=large-1&to=small-2', [REPLY]);
    await waitFor(() => expect(sent[0]?.body.to).toBe('small-2'));
    const before = sent.length;
    await act(async () => {
      window.location.hash = '#/replace?from=large-1&to=mid-1';
    });
    await waitFor(() => expect(sent[before]?.body).toEqual({ from: ['large-1'], to: 'mid-1', refs: [] }));
    expect((screen.getByRole('combobox', { name: 'New model' }) as HTMLInputElement).value).toBe('mid-1');
  });
});

describe('Replace page: the header, the empty states and the toast', () => {
  const header = () => document.querySelector('header.hdr') as HTMLElement;
  const emptyOf = (title: string) => screen.getByText(title).closest('.empty') as HTMLElement;
  // toasts is what the toasts on the page say, oldest first; toastHost is where they are drawn.
  const toastHost = () => document.querySelector('.toasts') as HTMLElement;
  const toasts = () => [...toastHost().querySelectorAll('.toast-m')].map((m) => m.textContent);
  const reader: FixtureRoute = {
    method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
  };

  it('draws the crumb line from the project down, and a plain title', async () => {
    await open('#/replace?from=large-1&to=small-2', [REPLY]);
    const crumbs = within(header()).getByRole('navigation', { name: 'Breadcrumb' });
    const links = [...crumbs.querySelectorAll('a')];
    expect(links).toHaveLength(2);
    expect(links[0].classList.contains('crumb-root')).toBe(true);
    expect([links[1].textContent, links[1].getAttribute('href')]).toEqual(['Models', '#/models']);
    expect(crumbs.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('Replace large-1');
    const h1 = within(header()).getByRole('heading', { level: 1 });
    expect([h1.textContent, h1.querySelector('.mono')]).toEqual(['Replace large-1', null]);
  });

  it('says how to pick a model when the address names none', async () => {
    await open('#/replace', []);
    const empty = emptyOf('Pick the model to replace');
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent)
      .toBe('Open a model and pick Replace everywhere, or tick models on the Models list and press Replace with...');
    const link = within(empty).getByRole('link', { name: 'Open Models' });
    expect([link.getAttribute('href'), link.className]).toEqual(['#/models', 'btn out']);
  });

  it('says a model that does not exist with a sentence and the way to Models', async () => {
    await open('#/replace?from=nope-9&to=large-1', []);
    const empty = emptyOf('No model named nope-9');
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('It may have been renamed or deleted, or the address is mistyped.');
    // The same way out as the model page's own missing state.
    const all = within(empty).getByRole('link', { name: 'All models' });
    expect([all.getAttribute('href'), all.className]).toEqual(['#/models', 'btn out']);
  });

  it('tells a reader who may replace the model', async () => {
    await open('#/replace?from=large-1&to=small-2', [REPLY], {}, [reader]);
    const empty = emptyOf('Replacing a model needs the change role');
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('A person with the change role can replace large-1.');
    expect(within(empty).getByRole('link', { name: 'Open Models' }).getAttribute('href')).toBe('#/models');
  });

  it("names a family in the text face, as every name is: the code font is for an id", async () => {
    await open('#/replace?from=large-1&to=small-2', [REPLY, at('family/swift#/current_model', { role: 'family_current', field: 'current model' })]);
    await screen.findByRole('button', { name: 'Apply 2 changes' });
    expect(bands()).toEqual(['Operations1', 'Families1']);
    const name = box(table('Families'), 'swift').closest('tr')!.querySelector('th') as HTMLElement;
    expect(name.textContent).toBe('swift');
    expect(name.querySelector('.mono')).toBeNull();
    // A family has a page, so its name is the kit's link to it, as an operation's or a group's is.
    const link = within(name).getByRole('link', { name: 'swift' });
    expect([link.getAttribute('href'), link.classList.contains('ent')]).toEqual(['#/families/swift', true]);
  });

  it('says where each cell of a place goes in a phone row: every cell on the second line, three of them with their labels', async () => {
    await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN]);
    await screen.findByRole('button', { name: 'Apply 2 changes' });
    const row = box(table('Operations'), 'support.reply').closest('tr') as HTMLElement;
    const cells = [...row.querySelectorAll('td:not(.dtbl-ck)')];
    expect(cells.map((c) => [c.querySelector('.dtbl-lbl')?.textContent, c.classList.contains('dtbl-named')])).toEqual([
      ['Where', true], ['Nowafter', false], ['Thinking', true], ['Calls, 24 hours', true],
    ]);
    // The arrows of the column and of its cells are the kit's icon, said "then": no arrow is a character of the text.
    const head = within(table('Operations')).getAllByRole('columnheader').find((h) => h.textContent === 'Nowafter') as HTMLElement;
    expect(head.querySelector('[role="img"][aria-label="then"] > svg.i.s12')).toBeTruthy();
    const change = row.querySelector('.rp-na') as HTMLElement;
    expect([change.querySelector('.was')!.textContent, change.querySelector('.now')!.textContent]).toEqual(['large-1', 'small-2']);
    expect(change.querySelector('.now > [role="img"][aria-label="then"] > svg.i.s12')).toBeTruthy();
    // Both are model names: nothing in the cell is set in the code font (its sheet's rule: registry/styles.test.ts).
    expect(change.querySelector('.mono, code')).toBeNull();
    expect(table('Operations').textContent).not.toContain('→');
    expect(row.querySelector('.hide-phone, .dtbl-aside')).toBeNull();
  });

  it('says the replacement in a toast with Undo all, beside the result card, and its Undo opens the one dialog', async () => {
    const { user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN]);
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    const done = await screen.findByRole('status', { name: '2 changes applied' });
    expect(toasts()).toEqual(['Replaced large-1 with small-2.']);
    // The address stays: the result card is this page.
    expect(location.hash).toBe('#/replace?from=large-1&to=small-2');
    // One action has one label: the card's button says what the toast's does.
    expect(within(done).getByRole('button', { name: 'Undo all 2' })).toBeTruthy();
    expect(within(done).getByRole('link', { name: 'One entry in history' }).className).toBe('link');
    await user.click(within(toastHost()).getByRole('button', { name: 'Undo all 2' }));
    expect(screen.getAllByRole('dialog', { name: 'Undo set 12' })).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Confirm undo' }));
    expect(await screen.findByText('Undone: 2 changes reverted.')).toBeTruthy();
    expect(toasts()).toEqual([]);
  });

  it('takes the toast away when the card undoes the set, and shows one toast again for the next apply', async () => {
    const { user } = await open('#/replace?from=large-1&to=small-2', [REPLY, PLAN]);
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    const done = await screen.findByRole('status', { name: '2 changes applied' });
    expect(toasts()).toHaveLength(1);
    await user.click(within(done).getByRole('button', { name: 'Undo all 2' }));
    await user.click(screen.getByRole('button', { name: 'Confirm undo' }));
    expect(await screen.findByText('Undone: 2 changes reverted.')).toBeTruthy();
    expect(toasts()).toEqual([]);
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    await screen.findByRole('status', { name: '2 changes applied' });
    expect(toasts()).toEqual(['Replaced large-1 with small-2.']);
  });

  // An apply the server answers only once the test lets it: the person has time to leave first.
  // left is true once the address leaveTo is drawn: the flow that applied is gone by then.
  async function slowApply(leaveTo: string, left: () => boolean) {
    const s = server([REPLY, PLAN]);
    let answer = () => {};
    const waited = new Promise<void>((done) => { answer = done; });
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/models/replace',
      reply: async (req, match) => {
        if (req.query.get('dry_run') !== 'true') await waited;
        return s.route.reply(req, match);
      },
    };
    const { user } = await renderSettled({ hash: '#/replace?from=large-1&to=small-2', routes: [held, SPEND, ...registry] });
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    act(() => navigate(leaveTo));
    // The address is read on its own event, so the answer waits for the new one to be drawn.
    await waitFor(() => expect(left()).toBe(true));
    await act(async () => {
      answer();
      await waited;
    });
    await waitFor(() => expect(s.sent.filter((x) => !x.dry)).toHaveLength(1));
  }

  it('says a replacement that was answered after the person left, with no Undo that would open nothing', async () => {
    // Another screen: the flow is gone, so nothing could draw the undo dialog.
    await slowApply('#/models', () => screen.queryByRole('heading', { level: 1, name: 'Models' }) !== null);
    await waitFor(() => expect(toasts()).toEqual(['Replaced large-1 with small-2.']));
    expect(within(toastHost()).queryByRole('button', { name: /^Undo/ })).toBeNull();
  });

  it('gives no Undo either when the person moved on to another new model before the answer', async () => {
    // The same screen to the toast host, but another flow: the one that applied is gone.
    await slowApply('#/replace?from=large-1&to=small-3', () => (screen.getByRole('combobox', { name: 'New model' }) as HTMLInputElement).value === 'small-3');
    await waitFor(() => expect(toasts()).toEqual(['Replaced large-1 with small-2.']));
    expect(within(toastHost()).queryByRole('button', { name: /^Undo/ })).toBeNull();
    expect(screen.queryByRole('status', { name: '2 changes applied' })).toBeNull();
  });

  it('says a single change in a plain toast, with no Undo', async () => {
    const { user } = await open('#/replace?from=large-1&to=small-2', [REPLY]);
    await user.click(await screen.findByRole('button', { name: 'Apply 1 change' }));
    await screen.findByRole('status', { name: '1 change applied' });
    expect(toasts()).toEqual(['Replaced large-1 with small-2.']);
    expect(within(toastHost()).queryByRole('button', { name: /^Undo/ })).toBeNull();
  });
});
