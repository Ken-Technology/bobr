// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { describeChange } from '../../lib/describeChange';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import type { RegistryObject, SuiteSpec } from './evals';
import { calibrationRoute, fixtures, suiteObjects } from './fixtures';
import { suiteFixtures } from './fixtures.suites';

type Dataset = components['schemas']['Dataset'];

const answer = (path: string, body: unknown): FixtureRoute => ({ method: 'GET', path, reply: () => ({ body }) });
const obj = (kind: string, name: string, spec: object, version = 1) =>
  ({ project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T00:00:00Z', updated_by: 'ana@example.com' }) as RegistryObject;
const dataset = (name: string, over: Partial<Dataset>): Dataset =>
  ({ name, kind: 'cases', created_at: '2026-11-01T00:00:00Z', cases: 3, dev: 3, holdout: 0, ...over });
// asPerson answers /admin/v1/me with a signed-in person of role, before the base fixtures do.
const asPerson = (role: string): FixtureRoute => answer('/admin/v1/me', { project: 'demo', name: 'ana@example.com', kind: 'user', role });

const FORMAT = { name: 'format', type: 'regex', pattern: '^GOOD' };
const OPERATIONS = [
  obj('operation', 'agents.plan', { group: 'agents', type: 'chat' }),
  obj('operation', 'support.classify', { group: 'support', type: 'chat' }),
  obj('operation', 'support.reply', { group: 'support', type: 'chat' }),
];
const JUDGES = [
  obj('judge', 'helpful', { rubric: 'helpful', kind: 'classify', model: 'large-1' }),
  obj('judge', 'helpful-pair', { rubric: 'helpful', kind: 'pairwise', model: 'large-1' }),
];
const PROMPTS = [
  obj('prompt', 'support/reply-system', { type: 'text', text: 'You reply for {{product}}.' }),
  obj('prompt', 'support/tone', { type: 'text', text: 'Write in a calm tone.' }),
];
const DATASETS: Dataset[] = [
  dataset('support-gold', { operation: 'support.reply', cases: 120, dev: 96, holdout: 24 }),
  dataset('classify-gold', { operation: 'support.classify' }),
  dataset('plan-cases', { operation: 'agents.plan' }),
  dataset('agent-gold', { subject: 'trace' }),
  dataset('chats', { subject: 'session' }),
  dataset('labels.helpful', { kind: 'labels', operation: 'support.reply' }),
];

// The PUT and DELETE routes change suiteObjects in place, and a test may push a suite of its own: each test
// starts again from the same three suites.
const SEED = [...suiteObjects];
afterEach(() => {
  suiteObjects.splice(0, suiteObjects.length, ...SEED);
});

// at renders the app at hash: extra first, then the lists the pickers read, then the screen's fixtures (the
// suite routes of fixtures.suites.ts among them), then the judges' calibrations.
function at(hash: string, extra: FixtureRoute[] = []) {
  return renderWithApp({
    hash,
    routes: [
      ...extra, answer('/admin/v1/objects/operation', OPERATIONS), answer('/admin/v1/objects/judge', JUDGES),
      answer('/admin/v1/eval/datasets', { datasets: DATASETS }), answer('/admin/v1/objects/prompt', PROMPTS), ...fixtures, calibrationRoute,
    ],
  });
}

// openSuite opens Edit on a suite's row of the Suites tab.
async function openSuite(name: string, extra: FixtureRoute[] = []) {
  const app = at('#/suites', extra);
  await app.user.click(await screen.findByRole('button', { name: `Edit ${name}` }));
  return { ...app, drawer: await screen.findByRole('dialog', { name: `suite ${name}` }) };
}

const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const scores = (drawer: HTMLElement) => within(drawer).getByRole('group', { name: 'It scores' });
// checkLines are the read-only checks: each line's name, type and what it passes on.
const checkLines = (drawer: HTMLElement) => [...drawer.querySelectorAll('.se-list li')].map((li) => [...li.children].map((c) => c.textContent));
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const saved = (calls: ApiRequest[]) => puts(calls).filter((c) => c.query.get('dry_run') !== 'true');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: SuiteSpec & Record<string, unknown>; expected_version: number };
const optionValues = () => [...document.querySelectorAll<HTMLElement>('[role="option"]')].map((o) => o.dataset.value);
// reviewLines are the review's sentences as the drawer shows them; plain is a describeChange line without the
// backticks that mark its names, as ChangeLine draws them.
const reviewLines = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
const plain = (s: string) => s.replace(/`/g, '');

async function pick(user: UserEvent, in_: HTMLElement, label: string | RegExp, value: string) {
  const box = within(in_).getByRole('combobox', { name: label });
  await user.type(box, value);
  await user.keyboard('{Enter}');
}

async function typeNumber(user: UserEvent, in_: HTMLElement, label: string, text: string) {
  const input = within(in_).getByRole('spinbutton', { name: label });
  await user.clear(input);
  if (text) await user.type(input, text);
}

async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(button(drawer, 'Review changes'));
  await within(drawer).findByText(/dry run/);
}

// save saves with no note: the note is optional.
async function save(user: UserEvent, drawer: HTMLElement, verb: string) {
  await user.click(button(drawer, verb));
}

describe('suite editor', () => {
  it('draws Edit only for a role that may write suites', async () => {
    at('#/suites', [asPerson('read')]);
    expect(await screen.findByRole('link', { name: 'support-quality' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit support-quality' })).toBeNull();
  });

  it('draws Edit for the change role, and no New suite while the form cannot add checks', async () => {
    at('#/suites', [asPerson('change')]);
    expect(await screen.findByRole('button', { name: 'Edit support-quality' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New suite' })).toBeNull();
  });

  it('opens a stored suite filled in, on the form', async () => {
    const { drawer } = await openSuite('support-quality');
    await within(drawer).findByRole('combobox', { name: 'Operation' });
    expectFormFirst(drawer);
    expect(within(drawer).getByRole('heading', { name: 'What it tests' })).toBeTruthy();
    expect(within(drawer).getByRole('heading', { name: 'Checks' })).toBeTruthy();
    expect(within(scores(drawer)).getByRole('button', { name: 'Calls' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(drawer).getByText('One request and its answer.')).toBeTruthy();
    expect((within(drawer).getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).value).toBe('support.reply');
    expect((within(drawer).getByRole('combobox', { name: /^Dataset/ }) as HTMLInputElement).value).toBe('support-gold');
    const split = within(drawer).getByRole('group', { name: 'Cases the gate counts' });
    expect(within(split).getByRole('button', { name: 'Dev' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('shows its checks one line each, and keeps them as they are', async () => {
    const { user, drawer, calls } = await openSuite('support-quality');
    expect(checkLines(drawer)).toEqual([
      ['format', 'Matches a pattern', 'matches ^GOOD'],
      ['helpful', 'A judge scores it', 'scored by the judge helpful'],
    ]);
    expect(within(drawer).getByRole('heading', { name: 'Checks' }).closest('section')!.querySelector('.se-n')?.textContent).toBe('2');
    expect(within(drawer).getByText('Each check scores an answer from 0 to 1, in this order. This form does not change them yet: saving keeps them as they are.')).toBeTruthy();
    expect(within(drawer).queryByRole('button', { name: 'Add a check' })).toBeNull();
    expect(within(drawer).queryByLabelText('Check name')).toBeNull();
    await typeNumber(user, drawer, 'Runs each case', '2');
    await review(user, drawer);
    await save(user, drawer, 'Save suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0]).spec.scorers).toEqual([FORMAT, { name: 'helpful', type: 'judge', judge: 'helpful' }]);
  });

  it('shows the fields of what it scores, and drops the operation of a trace suite', async () => {
    const { user, drawer, calls } = await openSuite('support-smoke');
    expect(within(drawer).queryByLabelText(/^Which traces/)).toBeNull();
    await user.click(button(scores(drawer), 'Agent traces'));
    expect(within(drawer).getByText('A whole agent run: every step and tool call.')).toBeTruthy();
    expect(within(drawer).queryByRole('combobox', { name: 'Operation' })).toBeNull();
    expect(within(drawer).getByRole('combobox', { name: /^Dataset optional/ })).toBeTruthy();
    await user.type(within(drawer).getByLabelText(/^Which traces/), 'agent:refunds');
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({ subject: 'trace', where: 'agent:refunds', scorers: [FORMAT] });

    // Back on Calls, the filter goes and the subject is left out again.
    await user.click(button(drawer, 'Back'));
    await user.click(button(scores(drawer), 'Calls'));
    expect(within(drawer).queryByLabelText(/^Which traces/)).toBeNull();
    await pick(user, drawer, 'Operation', 'support.classify');
    await pick(user, drawer, /^Dataset/, 'classify-gold');
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({ operation: 'support.classify', dataset: 'classify-gold', scorers: [FORMAT] });
  });

  it('lists only the datasets of the picked operation, or of the subject', async () => {
    const { user, drawer } = await openSuite('support-smoke');
    const ds = () => within(drawer).getByRole('combobox', { name: /^Dataset/ });
    await user.click(ds());
    await waitFor(() => expect(optionValues()).toEqual(['support-gold']));
    expect(screen.getByText('120 cases: 96 dev, 24 held out')).toBeTruthy();
    await user.keyboard('{Escape}');

    await pick(user, drawer, 'Operation', 'agents.plan');
    await user.click(ds());
    expect(optionValues()).toEqual(['plan-cases']);
    await user.keyboard('{Escape}');

    await user.click(button(scores(drawer), 'Sessions'));
    await user.click(ds());
    expect(optionValues()).toEqual(['chats']);
  });

  it('says when the operation has no dataset yet', async () => {
    const { drawer } = await openSuite('support-smoke', [answer('/admin/v1/eval/datasets', { datasets: [] })]);
    expect(await within(drawer).findByText('No dataset for support.reply yet.')).toBeTruthy();
    expect(within(drawer).getByRole('link', { name: 'Open Datasets' }).getAttribute('href')).toBe('#/datasets');
  });

  it('drops the dataset when the operation or what it scores changes and it no longer fits', async () => {
    const { user, drawer } = await openSuite('support-smoke');
    const dataset = () => (within(drawer).getByRole('combobox', { name: /^Dataset/ }) as HTMLInputElement).value;
    expect(dataset()).toBe('support-gold');
    // Wait for the dataset list, which decides what still fits.
    await user.click(within(drawer).getByRole('combobox', { name: /^Dataset/ }));
    await waitFor(() => expect(optionValues()).toEqual(['support-gold']));
    await user.keyboard('{Escape}');
    await pick(user, drawer, 'Operation', 'support.classify');
    expect(dataset()).toBe('');
    await pick(user, drawer, /^Dataset/, 'classify-gold');
    await user.click(button(scores(drawer), 'Agent traces'));
    expect(dataset()).toBe('');
    await pick(user, drawer, /^Dataset/, 'agent-gold');
    expect(dataset()).toBe('agent-gold');
  });

  it('shows every problem at once and marks their fields', async () => {
    const { user, drawer, calls } = await openSuite('support-smoke');
    // Turning to traces and back to calls empties the operation and the dataset.
    await user.click(button(scores(drawer), 'Agent traces'));
    await user.click(button(scores(drawer), 'Calls'));
    await user.click(button(drawer, 'Review changes'));
    const alert = await within(drawer).findByRole('alert');
    expect(alert.textContent).toContain('Pick the operation this suite tests.');
    expect(alert.textContent).toContain('1 more problem to fix.');
    expect(within(drawer).getByRole('combobox', { name: 'Operation' }).getAttribute('aria-invalid')).toBe('true');
    expect(within(drawer).getByRole('combobox', { name: /^Dataset/ }).getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(within(drawer).getByRole('combobox', { name: 'Operation' }));
    expect(puts(calls)).toHaveLength(0);
  });

  it('checks the trace filter as the Traces page does, and holds the review on one the server refuses', async () => {
    // The trace list reads the filter language: a term without key:value is refused, as internal/analytics/where.go does.
    const traces: FixtureRoute = {
      method: 'GET', path: '/admin/v1/traces',
      reply: (req) => {
        const bad = (req.query.get('q') ?? '').split(/\s+/).find((t) => t && !t.includes(':'));
        return bad ? { status: 400, body: { error: { code: 'invalid', message: `${bad} is not key:value` } } } : { body: { traces: [] } };
      },
    };
    const { user, drawer, calls } = await openSuite('support-smoke', [traces]);
    await user.click(button(scores(drawer), 'Agent traces'));
    const where = within(drawer).getByLabelText(/^Which traces/) as HTMLInputElement;
    expect(where.placeholder).toBe('agent:refunds');
    expect(within(drawer).getByText('A filter in the language of the Traces page, such as agent:refunds tool:search. Empty scores every trace.')).toBeTruthy();
    await user.type(where, 'agent = "refunds"');
    const message = 'The filter does not parse: agent is not key:value';
    expect(await within(drawer).findByText(message)).toBeTruthy();
    expect(where.getAttribute('aria-invalid')).toBe('true');
    const asked = calls.filter((c) => c.path === '/admin/v1/traces');
    expect(asked.at(-1)!.query.get('q')).toBe('agent = "refunds"');
    expect(asked.at(-1)!.query.get('limit')).toBe('1');
    await user.click(button(drawer, 'Review changes'));
    await waitFor(() => expect(within(drawer).getAllByText(message).length).toBeGreaterThan(1));
    expect(puts(calls)).toHaveLength(0);

    await user.clear(where);
    await user.type(where, 'agent:refunds');
    await waitFor(() => expect(within(drawer).queryByText(message)).toBeNull());
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!).spec.where).toBe('agent:refunds');
  });

  it('writes the cases the gate counts, some of them, the seed and the repeats, and drops an empty gate', async () => {
    const { user, drawer, calls } = await openSuite('support-smoke');
    const split = () => within(drawer).getByRole('group', { name: 'Cases the gate counts' });
    expect(within(split()).getByRole('button', { name: 'Held out' }).getAttribute('aria-pressed')).toBe('true');
    expect((within(drawer).getByRole('spinbutton', { name: 'Only some cases' }) as HTMLInputElement).placeholder).toBe('All');
    expect((within(drawer).getByRole('spinbutton', { name: 'Runs each case' }) as HTMLInputElement).placeholder).toBe('1');
    await user.click(within(split()).getByRole('button', { name: 'Dev' }));
    await typeNumber(user, drawer, 'Only some cases', '10');
    await typeNumber(user, drawer, 'Seed', '7');
    await typeNumber(user, drawer, 'Runs each case', '3');
    await review(user, drawer);
    const base = { operation: 'support.reply', dataset: 'support-gold', scorers: [FORMAT] };
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({ ...base, repeats: 3, gate: { split: 'dev', sample: 10, seed: 7 } });

    // Held out is the server's default and the stored suite names no split: it is left out, and an empty gate goes.
    await user.click(button(drawer, 'Back'));
    await user.click(within(split()).getByRole('button', { name: 'Held out' }));
    for (const label of ['Only some cases', 'Seed']) await typeNumber(user, drawer, label, '');
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({ ...base, repeats: 3 });
  });

  it('warns that a gate on held-out cases cannot decide on a dataset with none', async () => {
    const { user, drawer } = await openSuite('support-smoke');
    const warning = /^plan-cases has no held-out cases yet, so this gate can only answer undecided\./;
    // support-gold has held-out cases.
    expect(within(drawer).queryByText(warning)).toBeNull();
    await pick(user, drawer, 'Operation', 'agents.plan');
    await pick(user, drawer, /^Dataset/, 'plan-cases');
    const note = await within(drawer).findByText(warning);
    expect(note.textContent).toBe('plan-cases has no held-out cases yet, so this gate can only answer undecided. Count all cases, or mark cases as held out in plan-cases.');
    expect(within(note).getByRole('link', { name: 'mark cases as held out in plan-cases' }).getAttribute('href')).toBe('#/datasets/plan-cases');
    // A warning, not a refusal: the review still runs.
    await user.click(within(note).getByRole('button', { name: 'Count all cases' }));
    const split = within(drawer).getByRole('group', { name: 'Cases the gate counts' });
    expect(within(split).getByRole('button', { name: 'All' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(drawer).queryByText(warning)).toBeNull();
  });

  it('keeps every field the form does not show, and a split the stored suite named', async () => {
    const GUARDED = obj('suite', 'support-guarded', {
      operation: 'support.reply', dataset: 'support-gold', scorers: [FORMAT],
      item_pass: 0.7, repeats: 2, cap_usd: 12,
      gate: { split: 'holdout', max_drop: 0.02, min: 0.6, min_n: 30, max_errors: 0.05, max_grader_errors: 0.2, max_cost_usd: 0.002, max_latency_ms: 3000 },
      default: true, promotes: ['support/reply-system'], floor: 0.7,
      online: { share: 0.05, every: '1h', label_per_day: 5 },
    }, 4);
    suiteObjects.push(GUARDED);
    const { user, drawer, calls } = await openSuite('support-guarded');
    const split = within(drawer).getByRole('group', { name: 'Cases the gate counts' });
    await user.click(within(split).getByRole('button', { name: 'Dev' }));
    await user.click(within(split).getByRole('button', { name: 'Held out' }));
    await typeNumber(user, drawer, 'Runs each case', '3');
    await review(user, drawer);
    const after = { ...GUARDED.spec, repeats: 3 };
    expect(reviewLines(drawer)).toEqual(describeChange('suite', GUARDED.spec, after).map(plain));
    await save(user, drawer, 'Save suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(saved(calls)[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(saved(calls)[0])).toEqual({ spec: after, expected_version: 4 });
  });

  it('keeps keys the form does not know, in the spec, its gate and its checks', async () => {
    const spec = {
      operation: 'support.reply', dataset: 'support-gold', scorers: [{ ...FORMAT, note_for_later: 'kept' }],
      gate: { split: 'dev', future_limit: 3 }, future: { mode: 'kept' },
    };
    suiteObjects.push(obj('suite', 'support-future', spec, 5));
    const { user, drawer, calls } = await openSuite('support-future');
    await typeNumber(user, drawer, 'Only some cases', '10');
    await typeNumber(user, drawer, 'Runs each case', '2');
    await review(user, drawer);
    await save(user, drawer, 'Save suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0])).toEqual({
      spec: { ...spec, repeats: 2, gate: { split: 'dev', future_limit: 3, sample: 10 } }, expected_version: 5,
    });
  });

  it('changes nothing when what it scores is picked again, even with a dataset the list does not offer', async () => {
    // The server takes any dataset name; classify-gold was recorded for another operation, so the list does not
    // offer it for support.reply and the form could not pick it back.
    suiteObjects.push(obj('suite', 'support-legacy', { operation: 'support.reply', dataset: 'classify-gold', scorers: [FORMAT] }, 2));
    const { user, drawer } = await openSuite('support-legacy');
    const ds = () => within(drawer).getByRole('combobox', { name: /^Dataset/ }) as HTMLInputElement;
    await user.click(ds());
    await waitFor(() => expect(optionValues()).toEqual(['support-gold']));
    await user.keyboard('{Escape}');
    await user.click(button(scores(drawer), 'Calls'));
    expect(ds().value).toBe('classify-gold');
    expect(within(drawer).getByText('No changes yet')).toBeTruthy();
  });

  it('drops what a suite guards when it turns to traces', async () => {
    suiteObjects.push(obj('suite', 'support-floor', {
      operation: 'support.reply', dataset: 'support-gold', scorers: [{ name: 'valid-json', type: 'json_valid' }],
      default: true, promotes: ['support/reply-system'], floor: 0.5, gate: { max_drop: 0.02 },
    }, 4));
    const { user, drawer, calls } = await openSuite('support-floor');
    await user.click(button(scores(drawer), 'Agent traces'));
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!).spec).toEqual({
      subject: 'trace', scorers: [{ name: 'valid-json', type: 'json_valid' }], gate: { max_drop: 0.02 },
    });
  });

  it('drops the trace wait when a suite goes back to calls', async () => {
    suiteObjects.push(obj('suite', 'agent-live', {
      subject: 'trace', scorers: [{ name: 'valid-json', type: 'json_valid' }], online: { share: 1, every: '5m', settle: '1m' },
    }, 2));
    const { user, drawer, calls } = await openSuite('agent-live');
    await user.click(button(scores(drawer), 'Calls'));
    await pick(user, drawer, 'Operation', 'support.reply');
    await pick(user, drawer, /^Dataset/, 'support-gold');
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!).spec.online).toEqual({ share: 1, every: '5m' });
  });

  it('says which parts of a suite this form does not show yet', async () => {
    const { drawer } = await openSuite('support-smoke');
    expect(drawer.querySelector('.se-rest')?.textContent).toBe(
      "This form does not show the pass mark, the gate's limits, what the suite guards or live scoring yet. Saving keeps what the suite has for them.",
    );
  });

  it('refuses a save over a newer version and offers the latest', async () => {
    const { user, drawer, calls } = await openSuite('support-smoke');
    const i = suiteObjects.findIndex((o) => o.name === 'support-smoke');
    suiteObjects[i] = { ...suiteObjects[i], version: suiteObjects[i].version + 1 };
    await typeNumber(user, drawer, 'Runs each case', '2');
    await user.click(button(drawer, 'Review changes'));
    expect(await within(drawer).findByRole('button', { name: 'Load the latest version' })).toBeTruthy();
    expect(saved(calls)).toHaveLength(0);
  });

  it('deletes a suite from the More menu', async () => {
    const { user, drawer, calls } = await openSuite('support-smoke');
    await user.click(button(drawer, 'More'));
    await user.click(screen.getByRole('menuitem', { name: /^Delete suite/ }));
    const confirm = await screen.findByRole('dialog', { name: 'Delete suite support-smoke?' });
    await user.click(within(confirm).getByRole('button', { name: 'Delete suite' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const del = calls.find((c) => c.method === 'DELETE');
    expect(del?.path).toBe('/admin/v1/objects/suite/support-smoke');
    expect(del?.query.get('expected_version')).toBe('3');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'support-smoke' })).toBeNull());
  });
});

describe('the suite fixture routes', () => {
  const send = fixtureTransport(suiteFixtures);
  const req = (method: string, path: string, body?: unknown, query = ''): ApiRequest =>
    ({ method, path, query: new URLSearchParams(query), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) });
  const SPEC = { operation: 'support.reply', dataset: 'support-gold', scorers: [{ name: 'format', type: 'regex', pattern: '^OK' }] };

  it('creates and saves a suite, refuses a stale version, and writes nothing on a dry run', async () => {
    const created = await send(req('PUT', '/admin/v1/objects/suite/support-new', { spec: SPEC, expected_version: 0 }));
    expect(created.status).toBe(200);
    expect(JSON.parse(created.body).object).toMatchObject({ kind: 'suite', name: 'support-new', version: 1, spec: SPEC });
    expect(suiteObjects.map((o) => o.name)).toEqual(['support-new', 'support-pairwise', 'support-quality', 'support-smoke']);

    expect((await send(req('PUT', '/admin/v1/objects/suite/support-quality', { spec: SPEC, expected_version: 1 }))).status).toBe(409);
    const dry = await send(req('PUT', '/admin/v1/objects/suite/support-quality', { spec: SPEC, expected_version: 2 }, 'dry_run=true'));
    expect(JSON.parse(dry.body).change).toMatchObject({ id: 0, version: 3, after: SPEC });
    expect(suiteObjects.find((o) => o.name === 'support-quality')!.version).toBe(2);

    const real = await send(req('PUT', '/admin/v1/objects/suite/support-quality', { spec: SPEC, expected_version: 2 }));
    expect(JSON.parse(real.body).object).toMatchObject({ version: 3, spec: SPEC });
    expect((await send(req('GET', '/admin/v1/objects/suite/support-quality'))).body).toContain('"version":3');
  });

  it('deletes a suite at its version, and answers 404 for one it does not have', async () => {
    expect((await send(req('DELETE', '/admin/v1/objects/suite/support-smoke', undefined, 'expected_version=2'))).status).toBe(409);
    const gone = await send(req('DELETE', '/admin/v1/objects/suite/support-smoke', undefined, 'expected_version=3'));
    expect(gone.status).toBe(200);
    expect(suiteObjects.some((o) => o.name === 'support-smoke')).toBe(false);
    expect((await send(req('GET', '/admin/v1/objects/suite/support-smoke'))).status).toBe(404);
  });
});
