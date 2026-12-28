// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { ICONS } from '../../ui/icons';
import type { RegistryObject, SuiteSpec } from './evals';
import { calibrationRoute, fixtures, suiteObjects } from './fixtures';
import { suiteFixtures } from './fixtures.suites';
import { SUITE_TEMPLATES } from './suiteTemplates';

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
  await app.user.click(await screen.findByRole('button', { name: `More for suite ${name}` }));
  await app.user.click(screen.getByRole('menuitem', { name: 'Edit' }));
  return { ...app, drawer: await screen.findByRole('dialog', { name: `suite ${name}` }) };
}

// newForm is the New suite dialog once it holds the editor's form. New suite opens on its templates: this presses
// the scratch card when it is there.
async function newForm(user: UserEvent): Promise<HTMLElement> {
  const scratch = within(await screen.findByRole('dialog', { name: 'New suite' })).queryByRole('button', { name: 'Empty suite' });
  if (scratch) await user.click(scratch);
  return screen.findByRole('dialog', { name: 'New suite' });
}

// openNew opens New suite from the Suites tab's header, on the empty form.
async function openNew(extra: FixtureRoute[] = []) {
  const app = at('#/suites', extra);
  await app.user.click(await screen.findByRole('button', { name: 'New suite' }));
  return { ...app, drawer: await newForm(app.user) };
}

const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const scores = (drawer: HTMLElement) => within(drawer).getByRole('group', { name: 'It scores' });
const cards = (drawer: HTMLElement) => [...drawer.querySelectorAll<HTMLElement>('.se-card')];
const names = (drawer: HTMLElement) => cards(drawer).map((c) => (within(c).getByLabelText('Check name') as HTMLInputElement).value);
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

async function addCheck(user: UserEvent, drawer: HTMLElement, item: string): Promise<HTMLElement> {
  await user.click(button(drawer, 'Add a check'));
  await user.click(within(screen.getByRole('menu')).getByRole('menuitem', { name: item }));
  return cards(drawer).at(-1)!;
}

async function typeNumber(user: UserEvent, in_: HTMLElement, label: string, text: string) {
  const input = within(in_).getByRole('spinbutton', { name: label });
  await user.clear(input);
  if (text) await user.type(input, text);
}

async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
  await within(drawer).findByText(/dry run/);
}

// save saves with no note: the note is optional.
async function save(user: UserEvent, drawer: HTMLElement, verb: string) {
  await user.click(button(drawer, verb));
}

describe('suite editor', () => {
  it('draws New suite and Edit only for a role that may write suites', async () => {
    at('#/suites', [asPerson('read')]);
    expect(await screen.findByRole('link', { name: 'support-quality' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New suite' })).toBeNull();
    // A row with no action the person may take has no menu.
    expect(screen.queryByRole('button', { name: 'More for suite support-quality' })).toBeNull();
  });

  it('draws New suite and Edit for the change role', async () => {
    const { user } = at('#/suites', [asPerson('change')]);
    await user.click(await screen.findByRole('button', { name: 'More for suite support-quality' }));
    expect(screen.getByRole('menuitem', { name: 'Edit' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'New suite' })).toBeTruthy();
  });

  it('opens New suite on the form', async () => {
    const { drawer } = await openNew();
    await within(drawer).findByRole('combobox', { name: 'Operation' });
    expectFormFirst(drawer);
    expect(within(drawer).getByText('Lowercase letters, digits, dots and dashes. It cannot change later.')).toBeTruthy();
    expect(within(drawer).getByRole('heading', { name: 'What it tests' })).toBeTruthy();
    expect(within(drawer).getByRole('heading', { name: 'Checks' })).toBeTruthy();
    expect(within(drawer).getByText(/No checks yet\. Most suites start with a cheap pattern or JSON check/)).toBeTruthy();
    expect(within(drawer).getByText('One request and its answer.')).toBeTruthy();
  });

  it('adds a pattern check with only its own fields, named and focused', async () => {
    const { user, drawer } = await openNew();
    const card = await addCheck(user, drawer, 'Matches a pattern');
    expect(names(drawer)).toEqual(['pattern']);
    expect(document.activeElement).toBe(within(card).getByLabelText('Check name'));
    const body = card.querySelector('.se-cb') as HTMLElement;
    expect(within(body).getAllByRole('textbox').map((i) => i.getAttribute('id') && document.querySelector(`label[for="${i.id}"]`)?.textContent))
      .toEqual(['Pattern', 'Try it on']);
    expect(within(drawer).getByRole('heading', { name: 'Checks' }).closest('section')!.textContent).toContain('1');

    // A second one takes the next free name.
    await addCheck(user, drawer, 'Matches a pattern');
    expect(names(drawer)).toEqual(['pattern', 'pattern-2']);
  });

  it('tries a pattern in the browser', async () => {
    const { user, drawer } = await openNew();
    const card = await addCheck(user, drawer, 'Matches a pattern');
    await user.type(within(card).getByLabelText('Pattern'), '^Hello');
    await user.type(within(card).getByLabelText('Try it on'), 'Hello there');
    expect(within(card).getByText('Matches')).toBeTruthy();
    await user.clear(within(card).getByLabelText('Try it on'));
    await user.type(within(card).getByLabelText('Try it on'), 'Hi there');
    expect(within(card).getByText('Does not match')).toBeTruthy();
    await user.type(within(card).getByLabelText('Pattern'), '(');
    expect(within(card).getByText('Not a valid pattern')).toBeTruthy();
    expect(within(card).getByText('Checked in your browser. bobr checks the pattern itself when you review.')).toBeTruthy();
  });

  it('keeps the trace checks off a calls suite, and the menu works by keyboard', async () => {
    const { user, drawer } = await openNew();
    await user.click(button(drawer, 'Add a check'));
    const menu = screen.getByRole('menu');
    const tools = within(menu).getByRole('menuitem', { name: 'Used the right tools' });
    expect(tools.getAttribute('aria-disabled')).toBe('true');
    expect(tools.textContent).toContain('Needs a suite that scores agent traces or sessions.');
    expect(within(menu).getByRole('group', { name: /Judged by a model/ })).toBeTruthy();
    // The first item has the focus; Down, Down, Enter adds the third, Contains.
    expect(document.activeElement).toBe(within(menu).getByRole('menuitem', { name: 'Matches a pattern' }));
    await user.click(tools);
    expect(cards(drawer)).toHaveLength(0);
    expect(screen.getByRole('menu')).toBeTruthy();

    await user.keyboard('{Home}{ArrowDown}{ArrowDown}{Enter}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(names(drawer)).toEqual(['contains']);
    // Escape closes the menu and keeps the drawer open.
    await user.click(button(drawer, 'Add a check'));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button(drawer, 'Add a check'));
    expect(screen.getByRole('dialog', { name: 'New suite' })).toBeTruthy();
  });

  it('writes only the fields of each check type', async () => {
    const { user, drawer, calls } = await openNew();
    await user.type(within(drawer).getByLabelText('Name'), 'all-types');
    await pick(user, drawer, 'Operation', 'support.reply');
    await pick(user, drawer, /^Dataset/, 'support-gold');

    await user.type(within(await addCheck(user, drawer, 'Matches a pattern')).getByLabelText('Pattern'), 'x');
    await user.type(within(await addCheck(user, drawer, 'Equals')).getByLabelText(/^The answer must equal/), 'yes');
    await user.type(within(await addCheck(user, drawer, 'Contains')).getByLabelText(/^The answer must contain/), 'order');
    const length = await addCheck(user, drawer, 'Length');
    await typeNumber(user, length, 'Shortest', '1');
    await typeNumber(user, length, 'Longest', '600');
    const json = await addCheck(user, drawer, 'Valid JSON');
    expect(within(json).getByText('Nothing to set. It passes when the whole answer parses as JSON.')).toBeTruthy();
    await addCheck(user, drawer, 'Matches a schema');
    const fields = await addCheck(user, drawer, 'Has fields');
    await user.type(within(fields).getByRole('combobox', { name: /^Fields to compare/ }), 'category');
    await user.keyboard('{Enter}');
    const range = await addCheck(user, drawer, 'Number in range');
    await typeNumber(user, range, 'Lowest', '1');
    await typeNumber(user, range, 'Highest', '5');
    await pick(user, await addCheck(user, drawer, 'A judge scores it'), 'Judge', 'helpful');
    const pair = await addCheck(user, drawer, 'Compare two answers');
    expect(within(pair).getByText(/Needs a baseline in the run\. Scores 1 when the judge prefers the candidate\./)).toBeTruthy();
    await pick(user, pair, 'Judge', 'helpful-pair');
    // The footer's fields on the first card.
    const first = cards(drawer)[0];
    await user.click(within(first).getByRole('switch', { name: 'Required' }));
    await user.click(within(first).getByRole('switch', { name: 'Enough by itself' }));
    await typeNumber(user, first, 'Weight', '2');

    await review(user, drawer);
    await save(user, drawer, 'Create suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    const { spec, expected_version } = bodyOf(saved(calls)[0]);
    expect(expected_version).toBe(0);
    expect(spec.scorers.map((s) => Object.keys(s).sort())).toEqual([
      ['name', 'pattern', 'required', 'sufficient', 'type', 'weight'],
      ['name', 'type', 'value'],
      ['name', 'type', 'value'],
      ['max', 'min', 'name', 'type'],
      ['name', 'type'],
      ['name', 'schema', 'type'],
      ['fields', 'name', 'type'],
      ['max', 'min', 'name', 'type'],
      ['judge', 'name', 'type'],
      ['judge', 'name', 'type'],
    ]);
    expect(spec.scorers[0]).toEqual({ name: 'pattern', type: 'regex', pattern: 'x', required: true, sufficient: true, weight: 2 });
    expect(spec.scorers[3]).toEqual({ name: 'length', type: 'length', min: 1, max: 600 });
    expect(spec.scorers[5].schema).toEqual({ type: 'object' });
    expect(spec.scorers[6].fields).toEqual(['category']);
    expect(spec.scorers[9].judge).toBe('helpful-pair');
  });

  it('writes only the fields of each trace check', async () => {
    const { user, drawer, calls } = await openNew();
    await user.type(within(drawer).getByLabelText('Name'), 'agent-checks');
    await user.click(button(within(drawer).getByRole('group', { name: 'It scores' }), 'Agent traces'));
    const tools = await addCheck(user, drawer, 'Used the right tools');
    await user.type(within(tools).getByRole('combobox', { name: 'Tools' }), 'lookup_order');
    await user.keyboard('{Enter}');
    await user.selectOptions(within(tools).getByLabelText('Passes when the agent'), 'These in order');
    const loops = await addCheck(user, drawer, 'Did not loop');
    expect(within(loops).getByRole('spinbutton', { name: 'Most runs of a step under one parent' }).getAttribute('placeholder')).toBe('9');
    await typeNumber(user, loops, 'Most runs of a step in a row', '3');
    const limits = await addCheck(user, drawer, 'Stayed within limits');
    await typeNumber(user, limits, 'Steps', '20');
    await typeNumber(user, limits, 'Cost', '0.5');

    await review(user, drawer);
    await save(user, drawer, 'Create suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0]).spec).toEqual({
      subject: 'trace',
      scorers: [
        { name: 'tools', type: 'trace_tools', tools: ['lookup_order'], match: 'in_order' },
        { name: 'no-loops', type: 'trace_loops', limits: { max_in_a_row: 3 } },
        { name: 'limits', type: 'trace_limits', limits: { max_steps: 20, max_cost_usd: 0.5 } },
      ],
    });
  });

  it('reorders and removes checks', async () => {
    const { user, drawer, calls } = await openSuite('support-quality');
    const stored = SEED.find((o) => o.name === 'support-quality')!.spec;
    await waitFor(() => expect(names(drawer)).toEqual(['format', 'helpful']));
    const [format] = cards(drawer);
    expect(button(format, 'Run earlier').disabled).toBe(true);
    await user.click(button(format, 'Run later'));
    expect(names(drawer)).toEqual(['helpful', 'format']);
    expect(document.activeElement).toBe(button(cards(drawer)[1], 'Run earlier'));
    await user.click(button(cards(drawer)[1], 'Run earlier'));
    expect(names(drawer)).toEqual(['format', 'helpful']);
    await user.click(button(cards(drawer)[1], 'Run earlier'));
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual(asReview(describeChange('suite', stored, bodyOf(puts(calls).at(-1)!).spec)).map(plain));
    expect(within(drawer).getByText('The next run uses these checks. Past runs keep their scores.')).toBeTruthy();
    await user.click(button(drawer, 'Back'));
    await user.click(button(cards(drawer)[0], 'Remove'));
    expect(names(drawer)).toEqual(['format']);
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual(asReview(describeChange('suite', stored, bodyOf(puts(calls).at(-1)!).spec)).map(plain));
    expect(bodyOf(puts(calls).at(-1)!).spec.scorers).toEqual([{ name: 'format', type: 'regex', pattern: '^GOOD' }]);
  });

  it('creates a suite: name, operation, dataset and a pattern, then it lists and opens again', async () => {
    const { user, drawer, calls } = await openNew();
    await user.type(within(drawer).getByLabelText('Name'), 'demo-suite');
    await pick(user, drawer, 'Operation', 'agents.plan');
    await pick(user, drawer, /^Dataset/, 'plan-cases');
    const card = await addCheck(user, drawer, 'Matches a pattern');
    await user.type(within(card).getByLabelText('Pattern'), '\\S');
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual(asReview(describeChange('suite', null, bodyOf(puts(calls).at(-1)!).spec)).map(plain));
    await save(user, drawer, 'Create suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    const put = saved(calls)[0];
    expect(put.path).toBe('/admin/v1/objects/suite/demo-suite');
    expect(put.headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(put)).toEqual({
      spec: { operation: 'agents.plan', dataset: 'plan-cases', scorers: [{ name: 'pattern', type: 'regex', pattern: '\\S' }] },
      expected_version: 0,
    });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(location.hash).toBe('#/suites');
    expect(await screen.findByRole('link', { name: 'demo-suite' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'More for suite demo-suite' }));
    await user.click(screen.getByRole('menuitem', { name: 'Edit' }));
    const again = await screen.findByRole('dialog', { name: 'suite demo-suite' });
    await waitFor(() => expect(names(again)).toEqual(['pattern']));
    expect((within(cards(again)[0]).getByLabelText('Pattern') as HTMLInputElement).value).toBe('\\S');
  });

  it("shows a judge's status and the line for it", async () => {
    const { user, drawer } = await openNew();
    const card = await addCheck(user, drawer, 'A judge scores it');
    await user.click(within(card).getByRole('combobox', { name: 'Judge' }));
    expect(optionValues()).toEqual(['helpful']);
    expect(screen.getByText('rubric helpful · large-1')).toBeTruthy();
    await user.keyboard('{ArrowDown}{Enter}');
    expect(await within(card).findByText('Calibrated, below the bar: its scores do not count yet.')).toBeTruthy();
    expect(within(card).getByRole('link', { name: 'Open judge' }).getAttribute('href')).toBe('#/judges/helpful');
    const pair = await addCheck(user, drawer, 'Compare two answers');
    await pick(user, pair, 'Judge', 'helpful-pair');
    expect(await within(pair).findByText('Its scores show on runs but do not count in a gate yet.')).toBeTruthy();
  });

  it('says when there is no judge yet', async () => {
    const { user, drawer } = await openNew([answer('/admin/v1/objects/judge', [])]);
    const card = await addCheck(user, drawer, 'A judge scores it');
    expect(await within(card).findByText(/No judges yet\./)).toBeTruthy();
    expect(within(card).getByRole('link', { name: 'Make one on the Judges page' }).getAttribute('href')).toBe('#/judges');
  });

  it('waits for what a new suite tests, then says the missing check, then the problem of the check it adds', async () => {
    const { user, drawer, calls } = await openNew();
    const go = () => button(drawer, 'Review and create');
    // What the held button waits for is a sentence on the form, read without hovering: every required field
    // still empty, by its name, shorter with each one filled.
    const waits = () => drawer.querySelector('.se-waits')?.textContent;
    expect(waits()).toBe('Review and create waits for a name, the operation it tests and a dataset.');
    expect(within(drawer).getByRole('status').textContent).toBe(waits());
    await user.type(within(drawer).getByLabelText('Name'), 'demo-suite');
    // The operation and the dataset are required: the button waits for both and says so.
    expect(go().disabled).toBe(true);
    expect(go().title).toBe('Fill in the required fields first.');
    expect(waits()).toBe('Review and create waits for the operation it tests and a dataset.');
    await pick(user, drawer, 'Operation', 'agents.plan');
    expect(go().disabled).toBe(true);
    expect(waits()).toBe('Review and create waits for a dataset.');
    await pick(user, drawer, /^Dataset/, 'plan-cases');
    expect(go().disabled).toBe(false);
    expect(waits()).toBeUndefined();
    // A suite with no check is said by the press, not by the button: its checks are a list, not a field.
    await user.click(go());
    expect((await within(drawer).findByRole('alert')).textContent).toBe('Add at least one check.');
    await addCheck(user, drawer, 'Matches a pattern');
    await user.click(go());
    expect((await within(drawer).findByRole('alert')).textContent).toBe('pattern: write a pattern.');
    expect(document.activeElement).toBe(within(cards(drawer)[0]).getByLabelText('Pattern'));
    expect(puts(calls)).toHaveLength(0);
  });

  it('refuses a weight of 0, which bobr would count as 1', async () => {
    const { user, drawer, calls } = await openSuite('support-quality');
    const card = await waitFor(() => cards(drawer)[0]);
    await typeNumber(user, card, 'Weight', '0');
    const weight = within(card).getByRole('spinbutton', { name: 'Weight' });
    expect(weight.closest('.numf')!.classList.contains('bad')).toBe(true);
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect((await within(drawer).findByRole('alert')).textContent).toBe('format: a weight is more than 0. Empty counts as 1.');
    expect(document.activeElement).toBe(weight);
    expect(puts(calls)).toHaveLength(0);
  });

  it('offers on a judge check only the judges whose rubric scores what the suite scores', async () => {
    const rubrics = answer('/admin/v1/objects/rubric', [
      obj('rubric', 'helpful', { criteria: [] }),
      obj('rubric', 'agent-steps', { criteria: [], subject: 'trace' }),
    ]);
    const judges = answer('/admin/v1/objects/judge', [...JUDGES, obj('judge', 'steps', { rubric: 'agent-steps', kind: 'classify', model: 'large-1' })]);
    const { user, drawer } = await openNew([rubrics, judges]);
    let card = await addCheck(user, drawer, 'A judge scores it');
    await user.click(within(card).getByRole('combobox', { name: 'Judge' }));
    await waitFor(() => expect(optionValues()).toEqual(['helpful']));
    await user.keyboard('{Escape}');

    await user.click(button(within(drawer).getByRole('group', { name: 'It scores' }), 'Agent traces'));
    card = cards(drawer)[0];
    await user.click(within(card).getByRole('combobox', { name: 'Judge' }));
    await waitFor(() => expect(optionValues()).toEqual(['steps']));
  });

  it('says a stored judge cannot score the suite, and holds the review', async () => {
    const rubrics = answer('/admin/v1/objects/rubric', [obj('rubric', 'helpful', { criteria: [] })]);
    suiteObjects.push(obj('suite', 'agent-judged', { subject: 'trace', scorers: [{ name: 'judged', type: 'judge', judge: 'helpful' }] }));
    const { user, drawer, calls } = await openSuite('agent-judged', [rubrics]);
    const message = 'helpful answers the rubric helpful, which scores calls, so it cannot score agent traces: every run of this suite would be refused. '
      + 'Pick a judge whose rubric scores agent traces.';
    const card = await waitFor(() => cards(drawer)[0]);
    expect(await within(card).findByText(message)).toBeTruthy();
    expect((within(card).getByRole('combobox', { name: 'Judge' }) as HTMLInputElement).value).toBe('helpful');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    await waitFor(() => expect(within(drawer).getAllByText(message).length).toBeGreaterThan(1));
    expect(puts(calls)).toHaveLength(0);
  });

  it('says a call suite whose judge scores traces would find no transcript, not that its runs are refused', async () => {
    // The server refuses such a judge only on a trace or session suite; on a call suite each case reads as
    // having no transcript (internal/eval/score_judge.go).
    const rubrics = answer('/admin/v1/objects/rubric', [obj('rubric', 'agent-steps', { criteria: [], subject: 'trace' })]);
    const judges = answer('/admin/v1/objects/judge', [obj('judge', 'steps', { rubric: 'agent-steps', kind: 'classify', model: 'large-1' })]);
    suiteObjects.push(obj('suite', 'reply-judged', { operation: 'support.reply', scorers: [{ name: 'judged', type: 'judge', judge: 'steps' }] }));
    const { drawer } = await openSuite('reply-judged', [rubrics, judges]);
    const card = await waitFor(() => cards(drawer)[0]);
    expect(await within(card).findByText('steps answers the rubric agent-steps, which scores agent traces, so it cannot score calls: '
      + 'it would find no transcript to score in any case. Pick a judge whose rubric scores calls.')).toBeTruthy();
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
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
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
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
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

  it('keeps every field it does not change, and a split the stored suite named', async () => {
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
    expect(reviewLines(drawer)).toEqual(asReview(describeChange('suite', GUARDED.spec, after)).map(plain));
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
    expect(button(drawer, 'Review changes').disabled).toBe(true);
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

  it('draws the bar sections after the checks, with the stored gate in its fields', async () => {
    const { drawer } = await openSuite('support-quality');
    expect([...drawer.querySelectorAll('.se-form h3')].map((h) => h.textContent))
      .toEqual(['What it tests', 'Checks', 'Passing', 'Gate', 'What it guards', 'Scoring live traffic']);
    const gate = within(drawer).getByRole('region', { name: 'Gate' });
    expect((within(gate).getByRole('spinbutton', { name: 'Largest drop allowed' }) as HTMLInputElement).value).toBe('0.02');
    expect(gate.querySelector('.sb-bar')?.textContent).toContain('at most 0.02 below the baseline');
    expect(drawer.querySelector('.se-rest')).toBeNull();
  });

  it('saves a gate limit with the rest of the suite as it was', async () => {
    const { user, drawer, calls } = await openSuite('support-quality');
    await typeNumber(user, within(drawer).getByRole('region', { name: 'Gate' }), 'Lowest score', '0.6');
    await review(user, drawer);
    await save(user, drawer, 'Save suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    const stored = SEED.find((o) => o.name === 'support-quality')!;
    expect(bodyOf(saved(calls)[0])).toEqual({
      spec: { ...stored.spec, gate: { split: 'dev', max_drop: 0.02, min: 0.6 } },
      expected_version: 2,
    });
  });

  it('draws no What it guards on a stored trace suite, and saves a gate limit with what it guards as it was', async () => {
    const TRACED = obj('suite', 'agent-guarded', {
      subject: 'trace', scorers: [{ name: 'valid-json', type: 'json_valid' }],
      default: true, promotes: ['support/reply-system'], floor: 0.5, gate: { min_n: 30 },
    }, 3);
    suiteObjects.push(TRACED);
    const { user, drawer, calls } = await openSuite('agent-guarded');
    expect([...drawer.querySelectorAll('.se-form h3')].map((h) => h.textContent))
      .toEqual(['What it tests', 'Checks', 'Passing', 'Gate', 'Scoring live traffic']);
    await typeNumber(user, within(drawer).getByRole('region', { name: 'Gate' }), 'Largest drop allowed', '0.05');
    await review(user, drawer);
    await save(user, drawer, 'Save suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0])).toEqual({ spec: { ...TRACED.spec, gate: { min_n: 30, max_drop: 0.05 } }, expected_version: 3 });
  });

  it('refuses a save over a newer version and offers the latest', async () => {
    const { user, drawer, calls } = await openSuite('support-smoke');
    const i = suiteObjects.findIndex((o) => o.name === 'support-smoke');
    suiteObjects[i] = { ...suiteObjects[i], version: suiteObjects[i].version + 1 };
    await typeNumber(user, drawer, 'Runs each case', '2');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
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

  it('opens a stored suite with its checks as cards', async () => {
    const { drawer } = await openSuite('support-quality');
    await waitFor(() => expect(names(drawer)).toEqual(['format', 'helpful']));
    // No read-only list of the checks any more: the cards are the checks.
    expect(drawer.querySelector('ol')).toBeNull();
    expect((within(cards(drawer)[0]).getByLabelText('Pattern') as HTMLInputElement).value).toBe('^GOOD');
    expect(within(drawer).getByText('Each check scores an answer from 0 to 1. They run in this order, so put cheap ones first: a broken answer never pays for a judge.')).toBeTruthy();
    expect(await within(cards(drawer)[1]).findByText('Calibrated, below the bar: its scores do not count yet.')).toBeTruthy();
    expect(within(cards(drawer)[1]).getByRole('link', { name: 'Open judge' }).getAttribute('href')).toBe('#/judges/helpful');
  });
});

describe('a schema check', () => {
  it('shows its JSON Schema as a code field, the one JSON in the form', async () => {
    const { user, drawer } = await openNew();
    const card = await addCheck(user, drawer, 'Matches a schema');
    const field = within(card).getByLabelText('JSON Schema') as HTMLTextAreaElement;
    expect(field.value).toBe('{\n  "type": "object"\n}');
    expect(field.closest('[data-code-field]')).toBeTruthy();
    expect(field.closest('[data-field="scorers.0.schema"]')).toBeTruthy();
    expectFormFirst(drawer);
  });

  it('says why text is not a JSON Schema, and holds the review until it is one', async () => {
    const { user, drawer, calls } = await openNew();
    await user.type(within(drawer).getByLabelText('Name'), 'support-shape');
    await pick(user, drawer, 'Operation', 'support.reply');
    await pick(user, drawer, /^Dataset/, 'support-gold');
    const card = await addCheck(user, drawer, 'Matches a schema');
    const field = () => within(card).getByLabelText('JSON Schema') as HTMLTextAreaElement;

    fireEvent.change(field(), { target: { value: '{"type": ' } });
    expect(within(card).getByText(/^This is not valid JSON/)).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect((await within(drawer).findByRole('alert')).textContent).toMatch(/^JSON Schema: This is not valid JSON/);
    expect(puts(calls)).toHaveLength(0);

    fireEvent.change(field(), { target: { value: '[1, 2]' } });
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect((await within(drawer).findByRole('alert')).textContent).toBe('schema: A JSON Schema is a JSON object, such as {"type": "object"}.');
    expect(puts(calls)).toHaveLength(0);

    fireEvent.change(field(), { target: { value: '' } });
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect((await within(drawer).findByRole('alert')).textContent).toBe('schema: write a JSON Schema.');
    expect(puts(calls)).toHaveLength(0);

    fireEvent.change(field(), { target: { value: '{"type": "object", "required": ["answer"]}' } });
    // The person's own text stays as typed while it holds the schema.
    expect(field().value).toBe('{"type": "object", "required": ["answer"]}');
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!).spec.scorers).toEqual([
      { name: 'schema', type: 'json_schema', schema: { type: 'object', required: ['answer'] } },
    ]);
  });
});

describe('New suite and the checks a person leaves alone', () => {
  it('lists the thirteen check types in four groups', async () => {
    const { user, drawer } = await openNew();
    await user.click(button(drawer, 'Add a check'));
    const menu = screen.getByRole('menu', { name: 'Add a check' });
    expect(within(menu).getAllByRole('menuitem')).toHaveLength(13);
    expect(within(menu).getAllByRole('group').map((g) => g.firstElementChild?.firstChild?.textContent))
      .toEqual(['Text', 'Structure', 'Judged by a model', 'Agent traces']);
  });

  it('closes New suite on Cancel, sends nothing, and opens it empty again', async () => {
    const { user, drawer, calls } = await openNew();
    await user.type(within(drawer).getByLabelText('Name'), 'left-behind');
    await addCheck(user, drawer, 'Matches a pattern');
    await user.click(button(drawer, 'Cancel'));
    const confirm = screen.queryByRole('button', { name: 'Discard changes' });
    if (confirm) await user.click(confirm);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New suite' })).toBeNull());
    expect(puts(calls)).toHaveLength(0);

    await user.click(screen.getByRole('button', { name: 'New suite' }));
    const again = await newForm(user);
    expect((within(again).getByLabelText('Name') as HTMLInputElement).value).toBe('');
    expect(cards(again)).toHaveLength(0);
  });

  it("keeps a stored suite's checks as they are when only what it tests changes", async () => {
    const schema = { type: 'object', properties: { answer: { type: 'string', minLength: 1 } }, required: ['answer'], additionalProperties: false };
    const scorers = [
      { name: 'shape', type: 'json_schema', schema, required: true },
      { name: 'format', type: 'regex', pattern: '^GOOD', weight: 2 },
    ];
    suiteObjects.push(obj('suite', 'shape-kept', { operation: 'support.reply', dataset: 'support-gold', scorers }));
    const { user, drawer, calls } = await openSuite('shape-kept');
    await waitFor(() => expect(names(drawer)).toEqual(['shape', 'format']));
    expect((within(cards(drawer)[0]).getByLabelText('JSON Schema') as HTMLTextAreaElement).value).toBe(JSON.stringify(schema, null, 2));
    await typeNumber(user, drawer, 'Runs each case', '2');
    await review(user, drawer);
    expect(within(drawer).queryByText('The next run uses these checks. Past runs keep their scores.')).toBeNull();
    await save(user, drawer, 'Save suite');
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0]).spec.scorers).toEqual(scorers);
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

describe('new suite: start from a template', () => {
  // openGrid opens New suite and returns the sheet it opens on.
  async function openGrid() {
    const app = at('#/suites');
    await app.user.click(await screen.findByRole('button', { name: 'New suite' }));
    return { ...app, grid: await screen.findByRole('dialog', { name: 'New suite' }) };
  }
  // form is the New suite dialog once it holds the editor's form: the step has the same name and no form.
  const form = () => waitFor(() => {
    const drawer = screen.getByRole('dialog', { name: 'New suite' });
    if (!drawer.querySelector('fieldset.oe-fields')) throw new Error('New suite has not drawn its form yet.');
    return drawer;
  });

  it('opens on the template step: the question, four templates and the scratch card, and no form yet', async () => {
    const { grid } = await openGrid();
    expect(grid.querySelector('fieldset.oe-fields')).toBeNull();
    expect(within(grid).getByRole('heading', { level: 3, name: 'What should it check?' })).toBeTruthy();
    // The question stands beside the icon of a suite, in the square a card's icon has, as New operation's does.
    expect(grid.querySelector('.stf-intro > .tcard-kind svg')!.innerHTML.replace(/><\/\w+>/g, '/>')).toBe(ICONS.suite);
    expect(within(grid).getByText(/^A template fills the checks and the gate\. You pick what it tests/)).toBeTruthy();
    const templates = within(grid).getByRole('group', { name: 'Start from a template' });
    expect(within(templates).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual(SUITE_TEMPLATES.map((t) => t.title));
    const own = within(grid).getByRole('group', { name: 'Start from scratch' });
    expect(within(own).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual(['Empty suite']);
    expect(grid.querySelector('.btn.pri')).toBeNull();
  });

  it('fills a suite of agent traces that is complete as it stands: it can be reviewed at once, under the suggested name', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(within(grid).getByRole('button', { name: 'Agent trace limits' }));
    const drawer = await form();
    expectFormFirst(drawer);
    expect((within(drawer).getByLabelText('Name') as HTMLInputElement).value).toBe('agent-limits');
    expect(drawer.querySelector('.oe-sub')?.textContent).toBe('From the template Agent trace limits');
    expect(names(drawer)).toEqual(['no-loops', 'limits']);
    // A suite of traces needs no operation and no dataset, so the filled button is live before anything is typed,
    // and the form has nothing to say it waits for.
    expect(button(drawer, 'Review and create').disabled).toBe(false);
    expect(drawer.querySelector('.se-waits')).toBeNull();
    await user.click(button(drawer, 'Review and create'));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].path).toBe('/admin/v1/objects/suite/agent-limits');
    expect(puts(calls)[0].query.get('dry_run')).toBe('true');
    expect(bodyOf(puts(calls)[0])).toEqual({ spec: SUITE_TEMPLATES.find((t) => t.key === 'trace')!.initial, expected_version: 0 });
  });

  it('fills the checks of Exact answers and waits for what it tests', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(within(grid).getByRole('button', { name: 'Exact answers' }));
    const drawer = await form();
    expect((within(drawer).getByLabelText('Name') as HTMLInputElement).value).toBe('classify-exact');
    expect(names(drawer)).toEqual(['equals']);
    // The operation and the dataset are the person's to pick: the button waits for them and nothing is sent.
    expect(button(drawer, 'Review and create').disabled).toBe(true);
    expect(button(drawer, 'Review and create').title).toBe('Fill in the required fields first.');
    await pick(user, drawer, 'Operation', 'support.reply');
    await pick(user, drawer, /^Dataset/, 'support-gold');
    expect(button(drawer, 'Review and create').disabled).toBe(false);
    expect(puts(calls)).toHaveLength(0);
  });

  it('closes an untouched template on Cancel without asking', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(within(grid).getByRole('button', { name: 'Judged quality with a gate' }));
    const drawer = await form();
    await user.click(button(drawer, 'Cancel'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New suite' })).toBeNull());
    expect(screen.queryByText('Discard your changes?')).toBeNull();
    expect(puts(calls)).toHaveLength(0);
  });
});
