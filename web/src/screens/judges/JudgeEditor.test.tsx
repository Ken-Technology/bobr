// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { suiteObjects } from '../evals/fixtures';
import { calibrations, fixtures, judgeObjects, rubricObjects } from './fixtures';
import type { JudgeObject, JudgeSpec, RubricObject } from './judges';

const model = (name: string, types = ['chat']): ApiObject => ({
  project: 'demo', kind: 'model', name, version: 1, spec: { types } as unknown as ApiObject['spec'],
  updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});
// embed-1 and rerank-1 cannot grade: a judge asks its model in a chat.
const MODELS = [
  ...['judge-1', 'judge-2', 'large-1', 'small-1', 'small-2', 'mid-1'].map((n) => model(n)), model('embed-1', ['embedding']), model('rerank-1', ['rerank']),
];
const models: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: MODELS }) };
// Where a judge is used: the registry's fixtures answer it in the demo; here, nothing uses any judge.
const references: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/objects\/judge\/[^/]+\/references$/, reply: () => ({ body: { references: [] } }) };
const routes = (extra: FixtureRoute[] = []): FixtureRoute[] => [...extra, models, references, ...fixtures, ...thinkingFixtures()];
const asPerson = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const seed = JSON.parse(JSON.stringify({ judgeObjects, calibrations, suiteObjects, rubricObjects })) as {
  judgeObjects: typeof judgeObjects; calibrations: typeof calibrations; suiteObjects: typeof suiteObjects; rubricObjects: typeof rubricObjects;
};
afterEach(() => {
  const copy = JSON.parse(JSON.stringify(seed)) as typeof seed;
  judgeObjects.splice(0, judgeObjects.length, ...copy.judgeObjects);
  suiteObjects.splice(0, suiteObjects.length, ...copy.suiteObjects);
  rubricObjects.splice(0, rubricObjects.length, ...copy.rubricObjects);
  for (const k of Object.keys(calibrations)) delete (calibrations as Record<string, unknown>)[k];
  Object.assign(calibrations, copy.calibrations);
});

const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const combo = (in_: HTMLElement, name: string) => within(in_).getByRole('combobox', { name }) as HTMLInputElement;
const footer = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const saved = (calls: ApiRequest[]) => puts(calls).filter((c) => c.query.get('dry_run') !== 'true');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: JudgeSpec & Record<string, unknown>; expected_version: number };
const lastSpec = (calls: ApiRequest[]) => bodyOf(puts(calls).at(-1)!).spec;
const reviewLines = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
const judge = (name: string) => (judgeObjects as JudgeObject[]).find((j) => j.name === name);
// header is the page header of judge name, once the page has drawn it.
const header = async (name: string) => (await screen.findByRole('heading', { name, level: 1 })).closest('header') as HTMLElement;
const pressed = (in_: HTMLElement, name: string) => button(in_, name).getAttribute('aria-pressed');
const option = (value: string) => screen.getAllByRole('option').find((o) => o.getAttribute('data-value') === value)!;
// store puts a judge in place of the stored one of the same name, or adds it.
const store = (j: JudgeObject) => {
  const i = (judgeObjects as JudgeObject[]).findIndex((o) => o.name === j.name);
  if (i >= 0) judgeObjects.splice(i, 1, j as never);
  else judgeObjects.push(j as never);
};

async function pick(user: UserEvent, in_: HTMLElement, label: string, value: string) {
  await user.type(within(in_).getByRole('combobox', { name: label }), value);
  await user.keyboard('{Enter}');
}
async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
  await within(drawer).findByText(/dry run/);
}
async function back(user: UserEvent, drawer: HTMLElement) {
  await user.click(button(drawer, 'Back'));
}
async function openNew(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'New judge' }));
  return screen.findByRole('dialog', { name: 'New judge' });
}
// openEdit presses Edit judge and waits for the stored judge's form: the drawer first shows a panel of the
// same name while the judge loads, and the form replaces that element.
async function openEdit(user: UserEvent, name: string): Promise<HTMLElement> {
  // The header's: a judge that runs nowhere offers the same editor again where its numbers would be.
  await user.click((await screen.findAllByRole('button', { name: 'Edit judge' }))[0]);
  return waitFor(() => {
    const drawer = screen.getByRole('dialog', { name: `judge ${name}` });
    if (!drawer.querySelector('fieldset.oe-fields')) throw new Error(`The form of judge ${name} is not drawn yet.`);
    return drawer;
  });
}

// problemOf runs Review changes and answers the footer's problem, the fields it marks and the one the
// focus went to.
async function problemOf(user: UserEvent, drawer: HTMLElement): Promise<{ text: string; fields: string[]; focus?: string }> {
  await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
  const alert = await within(footer(drawer)).findByRole('alert');
  const fields = [...drawer.querySelectorAll('[data-field] .field-err')].map((e) => (e.closest('[data-field]') as HTMLElement).dataset.field!);
  const focus = (document.activeElement?.closest('[data-field]') as HTMLElement | null)?.dataset.field;
  return { text: alert.textContent ?? '', fields, focus };
}

// judgeLinks are the links of the judges list that are a judge's own name: its row's link. A rubric is often named as
// its judge, and its tag in the row, the kit's link to the rubric, then has that name too.
const judgeLinks = (name: string) => screen.queryAllByRole('link', { name }).filter((a) => a.classList.contains('dtbl-link'));
const judgeLink = (name: string) => waitFor(() => {
  const [a] = judgeLinks(name);
  expect(a, name).toBeTruthy();
  return a;
});

describe('new judge', () => {
  it('creates a judge with one model and opens its page', async () => {
    const { user, calls } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    expectFormFirst(drawer);
    await user.type(within(drawer).getByLabelText('Name'), 'reply-check');
    await pick(user, drawer, 'Rubric', 'tone');
    await pick(user, drawer, 'Model', 'large-1');
    await review(user, drawer);
    expect(reviewLines(drawer)).toContain('Creates the judge.');
    expect(drawer.textContent).toContain('A new judge starts uncalibrated');
    await user.click(button(drawer, 'Create judge'));
    await waitFor(() => expect(location.hash).toBe('#/judges/reply-check'));
    expect(bodyOf(saved(calls)[0]).spec).toEqual({ rubric: 'tone', kind: 'classify', model: 'large-1' });
    expect(bodyOf(saved(calls)[0]).expected_version).toBe(0);
    expect(await screen.findByRole('heading', { name: 'reply-check', level: 1 })).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('opens on the form, asking to classify with one model and the built-in template', async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    expect(within(drawer).getByText('Lowercase letters, digits, dots, dashes and underscores. It cannot change later.')).toBeTruthy();
    expect(pressed(drawer, 'Classify one answer')).toBe('true');
    expect(pressed(drawer, 'One model')).toBe('true');
    expect(combo(drawer, 'Model').value).toBe('');
    expect((within(drawer).getByLabelText('Thinking') as HTMLSelectElement).value).toBe('');
    expect((within(drawer).getByRole('spinbutton', { name: 'Temperature' }) as HTMLInputElement).placeholder).toBe('Model default');
    expect(within(drawer).getByRole('switch', { name: 'Explain each choice' }).getAttribute('aria-checked')).toBe('false');
    expect(pressed(drawer, 'Built-in')).toBe('true');
    expect(within(drawer).queryByRole('textbox', { name: 'Template' })).toBeNull();
  });

  it('says every problem at once before the dry run', async () => {
    const { user, calls } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'reply-check');
    // The rubric and what grades are required: the filled button waits for them, and says so.
    const go = within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }) as HTMLButtonElement;
    expect(go.disabled).toBe(true);
    expect(go.title).toBe('Fill in the required fields first.');
    await pick(user, drawer, 'Rubric', 'helpful');
    expect(go.disabled).toBe(true);
    await user.click(button(drawer, 'A panel of 2 to 5 models'));
    await pick(user, drawer, 'Models in the panel', 'large-1');
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Temperature' }), '3');
    expect(go.disabled).toBe(false);
    await user.click(go);
    expect(await within(drawer).findByText('Pick 2 to 5 different models for the panel.')).toBeTruthy();
    expect(within(drawer).getByText('Temperature: use a number from 0 to 2.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
  });

  it('says in words what Review and create waits for, where a person reads it without hovering', async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    const waits = () => within(drawer).queryByText(/^Review and create waits for/);
    const go = within(drawer).getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;
    // The line is text in the form, and a status, so a screen reader hears what is left as the fields fill.
    expect(waits()!.textContent).toBe('Review and create waits for a name, a rubric and a model.');
    expect(waits()!.getAttribute('role')).toBe('status');
    expect(waits()!.closest('fieldset.oe-fields')).toBeTruthy();
    await user.type(within(drawer).getByLabelText('Name'), 'reply-check');
    expect(waits()!.textContent).toBe('Review and create waits for a rubric and a model.');
    await pick(user, drawer, 'Rubric', 'helpful');
    expect(waits()!.textContent).toBe('Review and create waits for a model.');
    await user.click(button(drawer, 'A panel of 2 to 5 models'));
    expect(waits()!.textContent).toBe("Review and create waits for the panel's models.");
    expect(go.disabled).toBe(true);
    // With nothing missing the line goes, and the button is on.
    await pick(user, drawer, 'Models in the panel', 'large-1');
    expect(waits()).toBeNull();
    expect(go.disabled).toBe(false);
  });

  it('says nothing is missing on a stored judge, which waits for a change', async () => {
    const { user } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
    const drawer = await openEdit(user, 'helpful');
    expect(within(drawer).queryByText(/^Review and create waits for/)).toBeNull();
  });

  it('lists only chat models, and says there are no rubrics when there are none', async () => {
    rubricObjects.splice(0, rubricObjects.length);
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.click(within(drawer).getByRole('combobox', { name: 'Rubric' }));
    expect(await screen.findByText('No rubrics yet')).toBeTruthy();
    await user.click(within(drawer).getByRole('combobox', { name: 'Model' }));
    await waitFor(() => expect(screen.getAllByRole('option').map((o) => o.getAttribute('data-value'))).toContain('large-1'));
    expect(screen.getAllByRole('option').map((o) => o.getAttribute('data-value'))).not.toContain('embed-1');
    expect(screen.getAllByRole('option').map((o) => o.getAttribute('data-value'))).not.toContain('rerank-1');
  });

  it('lists the rubrics with their questions and codes', async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.click(combo(drawer, 'Rubric'));
    await waitFor(() => expect(option('tone')).toBeTruthy());
    expect(option('helpful').textContent).toContain('1 question · no codes');
    expect(option('tone').textContent).toContain('1 question · 1 code');
    expect(within(drawer).getByText('The questions the judge answers. People label with the same rubric.')).toBeTruthy();
  });

  it('is not drawn for the read role', async () => {
    renderWithApp({ hash: '#/judges', routes: routes([asPerson('read')]) });
    expect(await judgeLink('helpful')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New judge' })).toBeNull();
  });
});

describe('grades with', () => {
  it('removes the model for a panel and the panel for a model, and brings each back', async () => {
    const { user, calls } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'j1');
    await pick(user, drawer, 'Rubric', 'helpful');
    await pick(user, drawer, 'Model', 'large-1');

    await user.click(button(drawer, 'A panel of 2 to 5 models'));
    expect(within(drawer).queryByRole('combobox', { name: 'Model' })).toBeNull();
    expect(within(drawer).getByText('They vote, and the majority wins. A split vote goes to people to label.')).toBeTruthy();
    await pick(user, drawer, 'Models in the panel', 'large-1');
    await pick(user, drawer, 'Models in the panel', 'small-1');
    await review(user, drawer);
    expect(lastSpec(calls)).toEqual({ kind: 'classify', rubric: 'helpful', panel: ['large-1', 'small-1'] });
    expect(reviewLines(drawer)).toContain('Grades with a panel of large-1, small-1');

    await back(user, drawer);
    await user.click(button(drawer, 'One model'));
    expect(combo(drawer, 'Model').value).toBe('large-1');
    await review(user, drawer);
    expect(lastSpec(calls)).toEqual({ kind: 'classify', rubric: 'helpful', model: 'large-1' });

    await back(user, drawer);
    await user.click(button(drawer, 'A panel of 2 to 5 models'));
    await review(user, drawer);
    expect(lastSpec(calls)).toEqual({ kind: 'classify', rubric: 'helpful', panel: ['large-1', 'small-1'] });
  });

  it('takes at most 5 models in a panel, and needs 2', async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'j1');
    await pick(user, drawer, 'Rubric', 'helpful');
    await user.click(button(drawer, 'A panel of 2 to 5 models'));
    await pick(user, drawer, 'Models in the panel', 'large-1');
    expect(await problemOf(user, drawer)).toEqual({ text: 'Pick 2 to 5 different models for the panel.', fields: ['panel'], focus: 'panel' });
    for (const m of ['small-1', 'mid-1', 'small-2', 'judge-1']) await pick(user, drawer, 'Models in the panel', m);
    await user.click(combo(drawer, 'Models in the panel'));
    await waitFor(() => expect(option('judge-2')).toBeTruthy());
    expect(option('judge-2').getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByText('You can pick at most 5. Remove one to pick another.')).toBeTruthy();
  });

  it('says what a compare judge does', async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.click(button(drawer, 'Compare two answers'));
    expect(within(drawer).getByText('Says which of two answers is better on each question. A suite uses it in a Compare two answers check.')).toBeTruthy();
  });
});

describe('thinking', () => {
  it("offers one model's levels in its vendor's words", async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await pick(user, drawer, 'Model', 'large-1');
    const select = within(drawer).getByLabelText('Thinking') as HTMLSelectElement;
    await waitFor(() => expect([...select.options].map((o) => o.value)).toEqual(['', 'low', 'medium', 'high']));
  });

  it('offers the levels every model of a panel has', async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.click(button(drawer, 'A panel of 2 to 5 models'));
    await pick(user, drawer, 'Models in the panel', 'large-1');
    await pick(user, drawer, 'Models in the panel', 'small-2');
    const select = within(drawer).getByLabelText('Thinking') as HTMLSelectElement;
    await waitFor(() => expect([...select.options].map((o) => o.value)).toEqual(['', 'low']));
  });

  it('keeps a stored level some panel model lacks, and says each is sent its nearest', async () => {
    store({ ...judge('tone')!, name: 'tone-panel', spec: { rubric: 'tone', kind: 'classify', panel: ['large-1', 'small-2'], thinking: 'high' } });
    const { user } = renderWithApp({ hash: '#/judges/tone-panel', routes: routes() });
    const drawer = await openEdit(user, 'tone-panel');
    const select = within(drawer).getByLabelText('Thinking') as HTMLSelectElement;
    await waitFor(() => expect([...select.options].map((o) => o.value)).toEqual(['', 'low', 'high']));
    expect(select.value).toBe('high');
    expect(within(drawer).getByText('Not every model in the panel has High: each is sent its nearest level.')).toBeTruthy();
  });

  it('says a panel whose models share no level, and clears a stored one', async () => {
    const panel: JudgeObject = { ...judge('tone')!, name: 'tone-panel', spec: { rubric: 'tone', kind: 'classify', panel: ['large-1', 'small-1'], thinking: 'high' } };
    judgeObjects.push(panel as never);
    const { user, calls } = renderWithApp({ hash: '#/judges/tone-panel', routes: routes() });
    const drawer = await openEdit(user, 'tone-panel');
    expect(await within(drawer).findByText('The models in the panel share no thinking level.')).toBeTruthy();
    const thinking = drawer.querySelector('[data-field="thinking"]') as HTMLElement;
    await user.click(within(thinking).getByRole('button', { name: 'Clear' }));
    await review(user, drawer);
    await user.click(button(drawer, 'Save judge'));
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0]).spec.thinking).toBeUndefined();
  });

  it('offers the six levels for a runner judge', async () => {
    store({ ...judge('tone')!, spec: { rubric: 'tone', kind: 'classify', runner: 'cli/large-1' } });
    const { user } = renderWithApp({ hash: '#/judges/tone', routes: routes() });
    const drawer = await openEdit(user, 'tone');
    const select = within(drawer).getByLabelText('Thinking') as HTMLSelectElement;
    expect([...select.options].map((o) => o.value)).toEqual(['', 'none', 'minimal', 'low', 'medium', 'high', 'max']);
  });
});

describe('the prompt template', () => {
  it('inserts a variable at the cursor', async () => {
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.click(button(drawer, 'Custom'));
    expect(within(drawer).getByText('Fence the graded text with {{nonce}} markers, as the built-in template does. bobr adds how to answer after the template.'))
      .toBeTruthy();
    const area = within(drawer).getByRole('textbox', { name: 'Template' }) as HTMLTextAreaElement;
    expect(area.rows).toBe(12);
    await user.type(area, 'Grade () here');
    area.setSelectionRange(7, 7);
    const insert = within(drawer).getByRole('group', { name: 'Insert a variable at the cursor' });
    expect(within(insert).getAllByRole('button').map((b) => b.textContent)).toEqual(
      ['{{instructions}}', '{{input}}', '{{output}}', '{{expected}}', '{{criteria}}', '{{nonce}}'],
    );
    await user.click(button(insert, '{{nonce}}'));
    expect(area.value).toBe('Grade ({{nonce}}) here');
    expect(document.activeElement).toBe(area);
    expect(area.selectionStart).toBe(16);
  });

  it('offers the two answers of a compare judge, and the steps and turns of a trace rubric', async () => {
    const traces: RubricObject = { ...rubricObjects[0], name: 'agent-runs', spec: { ...rubricObjects[0].spec, subject: 'trace' } };
    rubricObjects.push(traces as never);
    const { user } = renderWithApp({ hash: '#/judges', routes: routes() });
    const drawer = await openNew(user);
    await user.click(button(drawer, 'Custom'));
    const vars = () => within(within(drawer).getByRole('group', { name: 'Insert a variable at the cursor' })).getAllByRole('button').map((b) => b.textContent);
    await user.click(button(drawer, 'Compare two answers'));
    expect(vars()).toContain('{{output_a}}');
    expect(vars()).not.toContain('{{output}}');
    await user.click(button(drawer, 'Classify one answer'));
    await pick(user, drawer, 'Rubric', 'agent-runs');
    await waitFor(() => expect(vars()).toEqual(['{{instructions}}', '{{input}}', '{{steps}}', '{{turns}}', '{{output}}', '{{expected}}', '{{criteria}}', '{{nonce}}']));
  });

  it('removes the template when Built-in is picked', async () => {
    store({ ...judge('tone')!, spec: { ...judge('tone')!.spec, template: 'Grade {{output}}' } });
    const { user, calls } = renderWithApp({ hash: '#/judges/tone', routes: routes() });
    const drawer = await openEdit(user, 'tone');
    expect(pressed(drawer, 'Custom')).toBe('true');
    expect((within(drawer).getByRole('textbox', { name: 'Template' }) as HTMLTextAreaElement).value).toBe('Grade {{output}}');
    await user.click(button(drawer, 'Built-in'));
    expect(within(drawer).getByText(/^The built-in one shows the input/)).toBeTruthy();
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual(['Uses the built-in template']);
    expect(lastSpec(calls)).toEqual({ rubric: 'tone', kind: 'classify', model: 'mid-1' });
  });
});

describe('a stored judge', () => {
  it('names the version a save makes after Load the latest version, from the version loaded', async () => {
    let first = true;
    // The first dry run finds the judge moved on to version 4 with the same spec; the next ones answer as the server.
    const put: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/judge/helpful',
      reply: (req) => {
        const { spec, expected_version } = bodyOf(req);
        if (first) {
          first = false;
          return { status: 409, body: { error: { code: 'conflict', message: 'judge helpful is at version 4, not 2' } } };
        }
        return { body: { object: { ...judge('helpful')!, spec, version: expected_version }, change: { id: 0, before: judge('helpful')!.spec, after: spec } } };
      },
    };
    const { user } = renderWithApp({ hash: '#/judges/helpful', routes: routes([put]) });
    const drawer = await openEdit(user, 'helpful');
    store({ ...judge('helpful')!, version: 4 });
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Temperature' }), '0');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    await user.click(await within(drawer).findByRole('button', { name: 'Load the latest version' }));
    await within(drawer).findByText(/Loaded version 4/);
    await review(user, drawer);
    expect(drawer.textContent).toContain('Saving makes version 5 of this judge.');
  });

  it('edits from its page, keeps the fields the form does not show, and reads the page again', async () => {
    (judge('helpful')!.spec as Record<string, unknown>).later_knob = 2;
    const { user, calls } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
    const drawer = await openEdit(user, 'helpful');
    expectFormFirst(drawer);
    const temp = within(drawer).getByRole('spinbutton', { name: 'Temperature' });
    await user.type(temp, '0');
    await review(user, drawer);
    expect(reviewLines(drawer)).toContain('Temperature: the model default to 0');
    expect(drawer.textContent).toContain('Saving makes version 3 of this judge.');
    await user.click(button(drawer, 'Save judge'));
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    const body = bodyOf(saved(calls)[0]);
    expect(body.expected_version).toBe(2);
    expect(body.spec).toMatchObject({ rubric: 'helpful', model: 'small-2', max_tokens: 300, thinking: 'low', reasoning: true, temperature: 0, later_knob: 2 });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(await within(await header('helpful')).findByText('v3')).toBeTruthy();
  });

  it('keeps a stored panel or runner, and every other field, through an edit of the others', async () => {
    type Step = [edit: () => Promise<void>, change: Partial<JudgeSpec>];
    const spin = (drawer: HTMLElement, name: string) => within(drawer).getByRole('spinbutton', { name }) as HTMLInputElement;
    for (const grades of [{ panel: ['large-1', 'small-2'] }, { runner: 'cli/large-1' }] as Partial<JudgeSpec>[]) {
      // stored carries every field the form shows, and owner, which it does not.
      const stored = {
        rubric: 'helpful', kind: 'classify', ...grades, thinking: 'low', temperature: 0.2, max_tokens: 300, reasoning: true,
        template: 'Grade {{output}} between {{nonce}} markers.', owner: 'ops',
      } as JudgeSpec;
      store({ ...judge('helpful')!, spec: stored });
      const { user, calls } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
      const drawer = await openEdit(user, 'helpful');
      const steps: Step[] = [
        [async () => {
          await user.clear(spin(drawer, 'Temperature'));
          await user.type(spin(drawer, 'Temperature'), '1');
        }, { temperature: 1 }],
        [async () => {
          await user.clear(spin(drawer, 'Longest reply'));
          await user.type(spin(drawer, 'Longest reply'), '800');
        }, { max_tokens: 800 }],
        [() => user.selectOptions(within(drawer).getByLabelText('Thinking'), ''), { thinking: undefined }],
        ...(grades.panel ? [[() => pick(user, drawer, 'Models in the panel', 'mid-1'), { panel: ['large-1', 'small-2', 'mid-1'] }] satisfies Step] : []),
      ];
      // After each edit, the dry run's whole spec is the stored one with only the edits so far.
      let want = structuredClone(stored);
      for (const [edit, change] of steps) {
        await edit();
        want = { ...want, ...change };
        await review(user, drawer);
        expect(lastSpec(calls)).toEqual(JSON.parse(JSON.stringify(want)));
        await back(user, drawer);
      }
      cleanup();
    }
  });

  it("shows the server's refusal to delete a judge a suite uses", async () => {
    const { user } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
    const drawer = await openEdit(user, 'helpful');
    await user.click(button(drawer, 'More'));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete judge' }));
    await user.click(await screen.findByRole('button', { name: 'Delete judge' }));
    expect(await screen.findByText(/judge helpful is still used by suite support-quality/)).toBeTruthy();
    expect(judge('helpful')).toBeTruthy();
  });

  it('deletes a judge no suite uses and goes back to the list', async () => {
    const { user } = renderWithApp({ hash: '#/judges/tone', routes: routes() });
    const drawer = await openEdit(user, 'tone');
    await user.click(button(drawer, 'More'));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete judge' }));
    await user.click(await screen.findByRole('button', { name: 'Delete judge' }));
    await waitFor(() => expect(location.hash).toBe('#/judges'));
    expect(judge('tone')).toBeUndefined();
  });

  it('shows a runner and offers a model instead, and never writes a runner', async () => {
    const runner: JudgeObject = { ...judge('tone')!, name: 'tone-cli', spec: { rubric: 'tone', kind: 'classify', runner: 'cli/large-1' } };
    judgeObjects.push(runner as never);
    const { user, calls } = renderWithApp({ hash: '#/judges/tone-cli', routes: routes() });
    const drawer = await openEdit(user, 'tone-cli');
    expect(within(drawer).getByText(/Runs with the CLI runner/).textContent).toContain('cli/large-1');
    expect(within(drawer).queryByRole('combobox', { name: 'Model' })).toBeNull();
    await user.click(button(drawer, 'Use a model instead'));
    await pick(user, drawer, 'Model', 'large-1');
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual(['Grades with large-1 (was the CLI runner cli/large-1)']);
    await user.click(button(drawer, 'Save judge'));
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0]).spec).toEqual({ rubric: 'tone', kind: 'classify', model: 'large-1' });
  });

  it('shows a stored model that cannot grade, says why under it and holds the review until it is changed', async () => {
    store({ ...judge('helpful')!, spec: { ...judge('helpful')!.spec, model: 'embed-1' } });
    const { user, calls } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
    const drawer = await openEdit(user, 'helpful');
    expect(combo(drawer, 'Model').value).toBe('embed-1');
    const why = 'embed-1 is not a chat model, so it cannot grade answers. Pick a chat model.';
    expect(await within(drawer).findByText(why)).toBeTruthy();
    expect(await problemOf(user, drawer)).toEqual({ text: why, fields: ['model'], focus: 'model' });
    expect(puts(calls)).toHaveLength(0);

    await user.clear(combo(drawer, 'Model'));
    await pick(user, drawer, 'Model', 'large-1');
    await waitFor(() => expect(within(drawer).queryByText(why)).toBeNull());
    await review(user, drawer);
    expect(lastSpec(calls).model).toBe('large-1');
  });

  it('says which models of a stored panel cannot grade', async () => {
    store({ ...judge('helpful')!, spec: { rubric: 'helpful', kind: 'classify', panel: ['large-1', 'embed-1', 'rerank-1'] } });
    const { user } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
    const drawer = await openEdit(user, 'helpful');
    const why = 'embed-1 and rerank-1 are not chat models, so they cannot grade answers. Take them out of the panel.';
    expect(await within(drawer).findByText(why)).toBeTruthy();
    expect(await problemOf(user, drawer)).toEqual({ text: why, fields: ['panel'], focus: 'panel' });
  });

  it('is not drawn for the read role', async () => {
    renderWithApp({ hash: '#/judges/helpful', routes: routes([asPerson('read')]) });
    expect(await within(await header('helpful')).findByText('v2')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit judge' })).toBeNull();
  });

  it('writes with the version it read: a change made meanwhile is a conflict, and the latest version saves on top', async () => {
    const { user, calls } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
    const drawer = await openEdit(user, 'helpful');
    // Someone else saves version 3 while the drawer is open.
    store({ ...judge('helpful')!, version: 3, spec: { ...judge('helpful')!.spec, max_tokens: 500 } });
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Temperature' }), '0');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(await within(drawer).findByText(/Someone changed this judge since you opened it \(judge helpful is at version 3, not 2\)/)).toBeTruthy();
    expect(bodyOf(puts(calls)[0]).expected_version).toBe(2);
    await user.click(within(drawer).getByRole('button', { name: 'Load the latest version' }));
    await review(user, drawer);
    // A save on top of the version it loaded makes the one after it.
    expect(drawer.textContent).toContain('Saving makes version 4 of this judge.');
    await user.click(button(drawer, 'Save judge'));
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0])).toMatchObject({ expected_version: 3, spec: { max_tokens: 500, temperature: 0 } });
    expect(judge('helpful')!.version).toBe(4);
  });

  it('writes nothing when it is closed with no change', async () => {
    const { user, calls } = renderWithApp({ hash: '#/judges/helpful', routes: routes() });
    const drawer = await openEdit(user, 'helpful');
    await user.click(button(drawer, 'Cancel'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(calls.filter((c) => c.method !== 'GET')).toEqual([]);
    expect(judge('helpful')!.version).toBe(2);
    expect(within(await header('helpful')).getByText('v2')).toBeTruthy();
  });

  it("points a runner judge's calibration card at Edit judge, and shows a reader the fields to set", async () => {
    store({ ...judge('tone')!, name: 'tone-cli', spec: { rubric: 'tone', kind: 'classify', runner: 'cli/large-1' } });
    renderWithApp({ hash: '#/judges/tone-cli', routes: routes() });
    expect(await screen.findByText(/Pick a model or a panel with Edit judge to calibrate it\./)).toBeTruthy();
    expect(within(await header('tone-cli')).getByRole('button', { name: 'Edit judge' })).toBeTruthy();
    cleanup();
    renderWithApp({ hash: '#/judges/tone-cli', routes: routes([asPerson('read')]) });
    expect(await screen.findByText(/This version runs no runner judge/)).toBeTruthy();
    expect(screen.queryByText(/with Edit judge/)).toBeNull();
    expect(screen.getByText(/This version runs no runner judge/).textContent).toContain('Name a model or a panel to calibrate it.');
  });
});
