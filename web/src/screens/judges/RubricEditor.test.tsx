// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { labelRoutes, rubricObjects as labelRubrics } from '../labels/fixtures';
import { fixtures, judgeObjects, overviews, rubricObjects } from './fixtures';
import type { RubricObject, RubricSpec } from './judges';

const asPerson = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
// The labels screen's routes first, as in a test of that screen; the judges' routes answer the rubric writes and the judges.
const labelsAt = (extra: FixtureRoute[] = []) => [...extra, ...labelRoutes(), ...fixtures];
const judgesAt = (extra: FixtureRoute[] = []) => [...extra, ...fixtures];

const seed = JSON.parse(JSON.stringify({ rubricObjects, labelRubrics, overviews, judgeObjects })) as {
  rubricObjects: typeof rubricObjects; labelRubrics: typeof labelRubrics; overviews: typeof overviews; judgeObjects: typeof judgeObjects;
};
afterEach(() => {
  const copy = JSON.parse(JSON.stringify(seed)) as typeof seed;
  rubricObjects.splice(0, rubricObjects.length, ...copy.rubricObjects);
  for (const k of Object.keys(labelRubrics)) delete labelRubrics[k];
  Object.assign(labelRubrics, copy.labelRubrics);
  for (const k of Object.keys(overviews) as (keyof typeof overviews)[]) Object.assign(overviews[k], copy.overviews[k]);
  judgeObjects.splice(0, judgeObjects.length, ...copy.judgeObjects);
});

// stock stores a rubric in both screens, as a write does, so its queue page and the drawer read it.
function stock(o: RubricObject) {
  const all = rubricObjects as RubricObject[];
  const i = all.findIndex((r) => r.name === o.name);
  if (i < 0) all.push(o);
  else all[i] = o;
  labelRubrics[o.name] = o as unknown as ApiObject;
}
const judgesTone = () => structuredClone(rubricObjects[1]) as RubricObject;

const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const input = (in_: HTMLElement, role: 'textbox' | 'spinbutton', name: string) => within(in_).getByRole(role, { name }) as HTMLInputElement;
const question = (drawer: HTMLElement, i: number) => within(drawer).getByRole('group', { name: `Question ${i + 1}` });
const choices = (drawer: HTMLElement, i: number) => within(question(drawer, i)).getByRole('group', { name: 'Choices' });
const footer = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const saved = (calls: ApiRequest[]) => puts(calls).filter((c) => c.query.get('dry_run') !== 'true');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: RubricSpec & Record<string, unknown>; expected_version: number };
const lastSpec = (calls: ApiRequest[]) => bodyOf(puts(calls).at(-1)!).spec;
const keysOf = (spec: RubricSpec, i = 0) => spec.criteria[i].choices.map((c) => c.key);
const reviewLines = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
// actsOf is the Up, Down and Remove of row i of a RowList, not those of a list inside the row.
const actsOf = (list: HTMLElement, i: number) => within([...list.querySelectorAll(':scope > .rowlist-row')][i].querySelector(':scope > .rowlist-acts') as HTMLElement);

async function type(user: UserEvent, el: HTMLElement, text: string) {
  await user.clear(el);
  if (text) await user.type(el, text);
}
async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
  await within(drawer).findByText(/dry run/);
}
async function back(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: 'Back' }));
}
async function deleteIt(user: UserEvent, drawer: HTMLElement) {
  await user.click(button(drawer, 'More'));
  await user.click(await screen.findByRole('menuitem', { name: 'Delete rubric' }));
  await user.click(await screen.findByRole('button', { name: 'Delete rubric' }));
}
// openNew presses New rubric on Labels and returns the drawer.
async function openNew(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'New rubric' }));
  return screen.findByRole('dialog', { name: 'New rubric' });
}
// openStored presses Edit rubric (in scope when given) and waits for the stored rubric's form: the drawer
// first shows a panel of the same name while the rubric loads, and the form replaces that element.
async function openStored(user: UserEvent, name: string, scope?: HTMLElement): Promise<HTMLElement> {
  await user.click(await (scope ? within(scope) : screen).findByRole('button', { name: 'Edit rubric' }));
  return waitFor(() => {
    const drawer = screen.getByRole('dialog', { name: `rubric ${name}` });
    if (!drawer.querySelector('fieldset.oe-fields')) throw new Error(`The form of rubric ${name} is not drawn yet.`);
    return drawer;
  });
}

describe('new rubric', () => {
  it('creates a rubric from Labels and opens its queue', async () => {
    const { user, calls } = renderWithApp({ hash: '#/labels', routes: labelsAt() });
    await user.click(await screen.findByRole('button', { name: 'New rubric' }));
    const drawer = await screen.findByRole('dialog', { name: 'New rubric' });
    expectFormFirst(drawer);
    await user.type(drawer.querySelector('.oe-name input') as HTMLElement, 'refund-check');
    await user.type(within(question(drawer, 0)).getByRole('textbox', { name: 'Question' }), 'Does the reply say when the refund arrives?');
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual([
      'Creates the rubric.', 'It grades: Calls', 'Adds the question helpful with 2 choices: yes scores 1, no scores 0',
      'helpful asks: Does the reply say when the refund arrives?', 'Labels needed: 30', 'Agreement needed: 0.60', 'Labelled twice: 0%',
    ]);
    await user.click(button(drawer, 'Create rubric'));
    await waitFor(() => expect(location.hash).toBe('#/labels/refund-check'));
    expect(bodyOf(saved(calls)[0])).toEqual({
      expected_version: 0,
      spec: { criteria: [{ name: 'helpful', question: 'Does the reply say when the refund arrives?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }] },
    });
    expect(await screen.findByText('Nothing left to label in refund-check')).toBeTruthy();
    expect(rubricObjects.some((r) => r.name === 'refund-check')).toBe(true);
  });

  it('is on Labels with no queue open, in the empty state, for the change role', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/eval/labels', reply: () => ({ body: { queues: [] } }) };
    renderWithApp({ hash: '#/labels', routes: labelsAt([empty, asPerson('change')]) });
    const none = (await screen.findByText('No label queues yet')).closest('.empty') as HTMLElement;
    expect(within(none).getByRole('button', { name: 'New rubric' })).toBeTruthy();
  });

  it('is on the Labels list only: a queue page edits its own rubric and creates none', async () => {
    renderWithApp({ hash: '#/labels/tone', routes: labelsAt() });
    expect(await screen.findByRole('button', { name: 'Edit rubric' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New rubric' })).toBeNull();
  });

  it('is not drawn for the read role, on Labels, a queue or a judge page', async () => {
    renderWithApp({ hash: '#/labels', routes: labelsAt([asPerson('read')]) });
    // The queue's own link is the one in its row's header cell: a judge of the same name is a link in the row too.
    expect(await screen.findByRole('rowheader', { name: 'helpful' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New rubric' })).toBeNull();
    window.location.hash = '#/labels/tone';
    expect(await screen.findByText('Judge agrees with you')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit rubric' })).toBeNull();
    window.location.hash = '#/judges/helpful';
    expect(await screen.findByRole('heading', { name: 'What it judges' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit rubric' })).toBeNull();
  });

  it('opens on the form with one question and yes and no', async () => {
    const { user } = renderWithApp({ hash: '#/labels', routes: labelsAt() });
    const drawer = await openNew(user);
    expectFormFirst(drawer);
    expect(within(drawer).getByText('Lowercase letters, digits, dots, dashes and underscores. It cannot change later.')).toBeTruthy();
    expect(button(drawer, 'Calls').getAttribute('aria-pressed')).toBe('true');
    const q = question(drawer, 0);
    expect(input(q, 'textbox', 'Name').value).toBe('helpful');
    expect(input(q, 'textbox', 'Question').value).toBe('');
    expect(input(q, 'textbox', 'Question').placeholder).toBe('Does the reply answer what the customer asked?');
    expect([input(q, 'textbox', 'Answer 1').value, input(q, 'textbox', 'Answer 2').value]).toEqual(['yes', 'no']);
    expect([input(q, 'spinbutton', 'Score 1').value, input(q, 'spinbutton', 'Score 2').value]).toEqual(['1', '0']);
    expect(within(q).getByRole('switch', { name: 'The choices are in order' }).getAttribute('aria-checked')).toBe('false');
    expect(input(q, 'spinbutton', 'Weight').placeholder).toBe('1');
    expect(within(drawer).getByText('No codes. Add one when people keep writing the same reason.')).toBeTruthy();
    // A rubric needs a question: the only one cannot be removed, and a question keeps two choices.
    expect(actsOf(within(drawer).getByRole('group', { name: 'Questions' }), 0).getByRole('button', { name: 'Remove row 1' })).toHaveProperty('disabled', true);
    expect(actsOf(choices(drawer, 0), 1).getByRole('button', { name: 'Remove row 2' })).toHaveProperty('disabled', true);
  });

  it('adds a question, a choice and a code, and reorders questions and choices', async () => {
    const { user, calls } = renderWithApp({ hash: '#/labels', routes: labelsAt() });
    const drawer = await openNew(user);
    await user.type(drawer.querySelector('.oe-name input') as HTMLElement, 'two');
    await user.type(input(question(drawer, 0), 'textbox', 'Question'), 'Is it helpful?');
    await user.click(button(drawer, 'Add a question'));
    const q2 = question(drawer, 1);
    // A new question starts with yes and no, and its name to fill in.
    expect(input(q2, 'textbox', 'Name').value).toBe('');
    expect([input(q2, 'textbox', 'Answer 1').value, input(q2, 'textbox', 'Answer 2').value]).toEqual(['yes', 'no']);
    await user.type(input(q2, 'textbox', 'Name'), 'on_topic');
    await user.type(input(q2, 'textbox', 'Question'), 'Does it stay on topic?');
    await user.click(within(q2).getByRole('button', { name: 'Add a choice' }));
    await user.type(input(q2, 'textbox', 'Answer 3'), 'partly');
    await user.type(input(q2, 'spinbutton', 'Score 3'), '0.5');
    await user.click(button(drawer, 'Add a code'));
    await user.type(input(drawer, 'textbox', 'Code 1'), 'off_topic');
    await review(user, drawer);
    let spec = lastSpec(calls);
    expect(spec.criteria.map((c) => c.name)).toEqual(['helpful', 'on_topic']);
    expect(spec.criteria[1]).toEqual({
      name: 'on_topic', question: 'Does it stay on topic?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }, { key: 'partly', score: 0.5 }],
    });
    expect(spec.codes).toEqual([{ key: 'off_topic' }]);
    expect(reviewLines(drawer)).toContain('Adds the question on_topic with 3 choices: yes scores 1, no scores 0, partly scores 0.5');

    await back(user, drawer);
    await user.click(actsOf(within(drawer).getByRole('group', { name: 'Questions' }), 1).getByRole('button', { name: 'Move row 2 up' }));
    // The question moved, and the choices with it: partly is now the first question's third choice.
    expect(input(question(drawer, 0), 'textbox', 'Name').value).toBe('on_topic');
    await user.click(actsOf(choices(drawer, 0), 2).getByRole('button', { name: 'Move row 3 up' }));
    await user.click(actsOf(choices(drawer, 0), 0).getByRole('button', { name: 'Move row 1 down' }));
    await review(user, drawer);
    spec = lastSpec(calls);
    expect(spec.criteria.map((c) => c.name)).toEqual(['on_topic', 'helpful']);
    expect(keysOf(spec)).toEqual(['partly', 'yes', 'no']);
  });

  it('writes the ordered switch only when on, the subject only when not Calls, and the weight', async () => {
    const { user, calls } = renderWithApp({ hash: '#/labels', routes: labelsAt() });
    const drawer = await openNew(user);
    await user.type(drawer.querySelector('.oe-name input') as HTMLElement, 'ordered');
    const q = question(drawer, 0);
    await user.type(input(q, 'textbox', 'Question'), 'How warm is it?');
    await user.click(within(q).getByRole('switch', { name: 'The choices are in order' }));
    await user.click(button(drawer, 'Agent traces'));
    await user.type(input(q, 'spinbutton', 'Weight'), '2');
    await user.type(input(drawer, 'textbox', 'Instructions'), 'Judge only the last reply.');
    await review(user, drawer);
    expect(lastSpec(calls)).toMatchObject({ subject: 'trace', instructions: 'Judge only the last reply.', criteria: [{ ordinal: true, weight: 2 }] });
    expect(reviewLines(drawer)).toContain('helpful: the choices are in order');
    expect(reviewLines(drawer)).toContain('It grades: Agent traces');

    await back(user, drawer);
    await user.click(within(q).getByRole('switch', { name: 'The choices are in order' }));
    await user.click(button(drawer, 'Calls'));
    await user.clear(input(q, 'spinbutton', 'Weight'));
    await user.clear(input(drawer, 'textbox', 'Instructions'));
    await review(user, drawer);
    const spec = lastSpec(calls);
    expect(spec).not.toHaveProperty('subject');
    expect(spec).not.toHaveProperty('instructions');
    expect(spec.criteria[0]).not.toHaveProperty('ordinal');
    expect(spec.criteria[0]).not.toHaveProperty('weight');
  });

  it('writes the bar: Labelled twice as a share, and no calibration when every field is empty', async () => {
    const { user, calls } = renderWithApp({ hash: '#/labels', routes: labelsAt() });
    const drawer = await openNew(user);
    await user.type(drawer.querySelector('.oe-name input') as HTMLElement, 'barred');
    await user.type(input(question(drawer, 0), 'textbox', 'Question'), 'Is it helpful?');
    expect(input(drawer, 'spinbutton', 'Labels needed').placeholder).toBe('30');
    expect(input(drawer, 'spinbutton', 'Agreement needed').placeholder).toBe('0.60');
    expect(input(drawer, 'spinbutton', 'Labelled twice').placeholder).toBe('0');
    // Kappa explains itself.
    expect(within(drawer).getByRole('tooltip', { hidden: true }).textContent).toBe('A measure of agreement that discounts agreeing by chance: 1 is perfect, 0 is chance.');
    await user.type(input(drawer, 'spinbutton', 'Labels needed'), '50');
    await user.type(input(drawer, 'spinbutton', 'Agreement needed'), '0.7');
    await user.type(input(drawer, 'spinbutton', 'Labelled twice'), '10');
    await review(user, drawer);
    expect(lastSpec(calls).calibration).toEqual({ min_labels: 50, min_kappa: 0.7, double_label_share: 0.1 });
    expect(reviewLines(drawer)).toEqual(expect.arrayContaining(['Labels needed: 50', 'Agreement needed: 0.70', 'Labelled twice: 10%']));

    await back(user, drawer);
    for (const name of ['Labels needed', 'Agreement needed', 'Labelled twice']) await user.clear(input(drawer, 'spinbutton', name));
    await review(user, drawer);
    expect(lastSpec(calls)).not.toHaveProperty('calibration');
  });

  it('says in words what Review and create waits for, where a person reads it without hovering', async () => {
    const { user } = renderWithApp({ hash: '#/labels', routes: labelsAt() });
    const drawer = await openNew(user);
    const waits = () => within(drawer).queryByText(/^Review and create waits for/);
    const go = within(drawer).getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;
    // A new rubric starts with one named question: only its own name is missing.
    expect(waits()!.textContent).toBe('Review and create waits for a name.');
    expect(waits()!.getAttribute('role')).toBe('status');
    await user.type(drawer.querySelector('.oe-name input') as HTMLElement, 'reply-tone');
    expect(waits()).toBeNull();
    expect(go.disabled).toBe(false);
    // A question that loses its name is named by its number.
    await type(user, input(question(drawer, 0), 'textbox', 'Name'), '');
    expect(waits()!.textContent).toBe('Review and create waits for a name for question 1.');
    expect(go.disabled).toBe(true);
  });

  it("shows the form's problems in the footer and marks the field", async () => {
    const { user, calls } = renderWithApp({ hash: '#/labels', routes: labelsAt() });
    const drawer = await openNew(user);
    await user.type(drawer.querySelector('.oe-name input') as HTMLElement, 'broken');
    await user.type(input(question(drawer, 0), 'textbox', 'Question'), 'Is it helpful?');
    await type(user, input(question(drawer, 0), 'textbox', 'Name'), '');
    // A question's name is required: the filled button waits for it, and says so.
    const go = within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }) as HTMLButtonElement;
    expect(go.disabled).toBe(true);
    expect(go.title).toBe('Fill in the required fields first.');

    await user.type(input(question(drawer, 0), 'textbox', 'Name'), 'helpful');
    await type(user, input(question(drawer, 0), 'textbox', 'Answer 2'), 'yes');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footer(drawer)).getByRole('alert').textContent).toBe('helpful: two choices are both yes.');
    expect(input(question(drawer, 0), 'textbox', 'Answer 2').getAttribute('aria-invalid')).toBe('true');

    await type(user, input(question(drawer, 0), 'textbox', 'Answer 2'), 'no');
    await type(user, input(question(drawer, 0), 'spinbutton', 'Score 2'), '2');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footer(drawer)).getByRole('alert').textContent).toBe('helpful: a score must be from 0 to 1.');

    await type(user, input(question(drawer, 0), 'spinbutton', 'Score 2'), '0');
    await user.click(button(drawer, 'Add a code'));
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footer(drawer)).getByRole('alert').textContent).toBe('Code 1 has no name.');
    expect(document.activeElement).toBe(input(drawer, 'textbox', 'Code 1'));

    // Every problem at once: the footer says the first and how many more, and each field is marked.
    await type(user, input(question(drawer, 0), 'spinbutton', 'Score 1'), '3');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footer(drawer)).getByRole('alert').textContent).toBe('helpful: a score must be from 0 to 1. 1 more problem to fix.');
    expect(input(question(drawer, 0), 'spinbutton', 'Score 1').getAttribute('aria-invalid')).toBe('true');
    expect(input(drawer, 'textbox', 'Code 1').getAttribute('aria-invalid')).toBe('true');
    expect(within(choices(drawer, 0)).queryByText('At least two. 1 is the best answer, 0 the worst.')).toBeNull();
    expect(document.activeElement).toBe(input(question(drawer, 0), 'spinbutton', 'Score 1'));
    // None of these reached the server.
    expect(puts(calls)).toHaveLength(0);
  });
});

describe('a stored rubric', () => {
  it('edits a score from its queue, names the judges it reaches, and reads the rubric again', async () => {
    const { user, calls } = renderWithApp({ hash: '#/labels/helpful', routes: labelsAt() });
    const drawer = await openStored(user, 'helpful');
    expectFormFirst(drawer);
    const score = within(question(drawer, 0)).getByRole('spinbutton', { name: 'Score 2' });
    await user.clear(score);
    await user.type(score, '0.2');
    await review(user, drawer);
    expect(reviewLines(drawer)).toContain('helpful: the choice no scores 0.2 (was 0)');
    expect(drawer.textContent).toContain('2 judges use this rubric: helpful, helpful-pair.');
    await user.click(button(drawer, 'Save rubric'));
    await waitFor(() => expect(saved(calls)).toHaveLength(1));
    expect(bodyOf(saved(calls)[0]).expected_version).toBe(1);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/rubric/helpful').length).toBeGreaterThan(1));
  });

  it("keeps the queue's keys to the queue while the drawer is open", async () => {
    // The queue's keys listen on the document: S skips the output, a digit marks a choice. Pressed in the
    // drawer, over the queue, they are the drawer's.
    const { user, calls } = renderWithApp({ hash: '#/labels/helpful', routes: labelsAt() });
    expect(await screen.findByRole('button', { name: /^Skip/ })).toBeTruthy();
    const drawer = await openStored(user, 'helpful');
    button(drawer, 'Agent traces').focus();
    await user.keyboard('s1');
    expect(calls.some((c) => c.path.endsWith('/skip'))).toBe(false);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByText('yes', { selector: '.lb-ck' }).closest('button')!.getAttribute('aria-pressed')).toBe('false');
  });

  it('keeps them from the queue when a press in the drawer left nothing focused, and gives them back on close', async () => {
    // A press on the drawer's text focuses nothing, so the keys go to the page; the queue is behind a modal and keeps out.
    const { user, calls } = renderWithApp({ hash: '#/labels/helpful', routes: labelsAt() });
    expect(await screen.findByRole('button', { name: /^Skip/ })).toBeTruthy();
    const yes = () => screen.getByText('yes', { selector: '.lb-ck' }).closest('button')!.getAttribute('aria-pressed');
    const drawer = await openStored(user, 'helpful');
    await user.click(within(drawer).getByText('What it grades'));
    expect(document.activeElement).toBe(document.body);
    await user.keyboard('s1');
    expect(calls.some((c) => c.path.endsWith('/skip'))).toBe(false);
    expect(yes()).toBe('false');
    await user.click(button(drawer, 'Cancel'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // With the drawer closed the queue's keys work again.
    (document.activeElement as HTMLElement | null)?.blur();
    await user.keyboard('1');
    expect(yes()).toBe('true');
  });

  it("shows the server's refusal to delete a rubric a judge uses", async () => {
    const { user } = renderWithApp({ hash: '#/labels/helpful', routes: labelsAt() });
    await deleteIt(user, await openStored(user, 'helpful'));
    expect(await screen.findByText(/rubric helpful is still used by judge helpful, judge helpful-pair/)).toBeTruthy();
    expect(rubricObjects.some((r) => r.name === 'helpful')).toBe(true);
  });

  it('deletes a rubric no judge uses and goes to Labels', async () => {
    const spare = { ...rubricObjects[0], name: 'spare' };
    rubricObjects.push(spare);
    labelRubrics.spare = spare as never;
    const { user } = renderWithApp({ hash: '#/labels/spare', routes: labelsAt() });
    await deleteIt(user, await openStored(user, 'spare'));
    await waitFor(() => expect(location.hash).toBe('#/labels'));
    expect(rubricObjects.some((r) => r.name === 'spare')).toBe(false);
    expect(Object.hasOwn(labelRubrics, 'spare')).toBe(false);
  });

  it("edits from a judge's page, offers no delete there, and the card shows the new question", async () => {
    const { user } = renderWithApp({ hash: '#/judges/tone', routes: judgesAt() });
    const card = (await screen.findByRole('heading', { name: 'What it judges' })).closest('.card') as HTMLElement;
    const drawer = await openStored(user, 'tone', card);
    const text = within(question(drawer, 0)).getByRole('textbox', { name: 'Question' });
    await user.clear(text);
    await user.type(text, 'How kind does the reply sound?');
    await user.click(button(drawer, 'More'));
    expect(screen.queryByRole('menuitem', { name: 'Delete rubric' })).toBeNull();
    await user.keyboard('{Escape}');
    await review(user, drawer);
    await user.click(button(drawer, 'Save rubric'));
    expect(await within(card).findByText('How kind does the reply sound?')).toBeTruthy();
    expect(within(card).getByText(/v2/)).toBeTruthy();
  });

  it('edits each field of a rubric that holds them all and keys the form does not show, and sends the whole spec', async () => {
    // Every field the form shows, set; and a key it does not show at each level: the rubric, a question, a
    // choice, a code and the bar. A second question stays as it is through every edit of the first.
    const spec = {
      subject: 'trace', instructions: 'Judge the tone only.',
      criteria: [
        {
          name: 'warmth', question: 'How warm is the reply?', ordinal: true, weight: 2, note: 'kept',
          choices: [{ key: 'cold', score: 0, hint: 'kept' }, { key: 'neutral', score: 0.5 }, { key: 'warm', score: 1 }],
        },
        { name: 'clear', question: 'Is it clear?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] },
      ],
      codes: [{ key: 'too_formal', description: 'Reads like a legal notice', severity: 'low' }],
      calibration: { min_labels: 40, min_kappa: 0.7, double_label_share: 0.1, note: 'kept' },
      owner: 'ops',
    } as unknown as RubricSpec;
    stock({ ...judgesTone(), name: 'voice', spec });
    const { user, calls } = renderWithApp({ hash: '#/labels/voice', routes: labelsAt() });
    const drawer = await openStored(user, 'voice');
    const want = structuredClone(spec);
    const q = () => question(drawer, 0);
    const retype = async (el: HTMLElement, text: string) => type(user, el, text);
    const steps: [edit: () => Promise<void>, change: (w: RubricSpec) => void][] = [
      // The stored rubric names its subject, so Calls is written, not removed.
      [() => user.click(button(drawer, 'Calls')), (w) => (w.subject = 'call')],
      [() => user.type(input(drawer, 'textbox', 'Instructions'), ' Ignore greetings.'), (w) => (w.instructions = 'Judge the tone only. Ignore greetings.')],
      [() => user.type(input(q(), 'textbox', 'Name'), '_2'), (w) => (w.criteria[0].name = 'warmth_2')],
      [() => user.type(input(q(), 'textbox', 'Question'), ' Say why.'), (w) => (w.criteria[0].question = 'How warm is the reply? Say why.')],
      [() => retype(input(q(), 'textbox', 'Answer 1'), 'icy'), (w) => (w.criteria[0].choices[0].key = 'icy')],
      [() => retype(input(q(), 'spinbutton', 'Score 2'), '0.4'), (w) => (w.criteria[0].choices[1].score = 0.4)],
      [() => user.click(within(q()).getByRole('switch', { name: 'The choices are in order' })), (w) => delete w.criteria[0].ordinal],
      [() => retype(input(q(), 'spinbutton', 'Weight'), '3'), (w) => (w.criteria[0].weight = 3)],
      [() => retype(input(drawer, 'textbox', 'Code 1'), 'too_stiff'), (w) => (w.codes![0].key = 'too_stiff')],
      [() => retype(input(drawer, 'textbox', 'What it means 1'), 'Stiff'), (w) => (w.codes![0].description = 'Stiff')],
      [() => retype(input(drawer, 'spinbutton', 'Labels needed'), '50'), (w) => (w.calibration!.min_labels = 50)],
      [() => retype(input(drawer, 'spinbutton', 'Agreement needed'), '0.65'), (w) => (w.calibration!.min_kappa = 0.65)],
      [() => retype(input(drawer, 'spinbutton', 'Labelled twice'), '20'), (w) => (w.calibration!.double_label_share = 0.2)],
    ];
    for (const [edit, change] of steps) {
      await edit();
      change(want);
      await review(user, drawer);
      // The dry run sends the stored spec with only the edits so far: every key kept, every number a number.
      expect(lastSpec(calls)).toEqual(want);
      await back(user, drawer);
    }
    await review(user, drawer);
    await user.click(button(drawer, 'Save rubric'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const put = puts(calls).at(-1)!;
    expect(put.query.get('dry_run')).toBeNull();
    expect(bodyOf(put)).toEqual({ expected_version: 1, spec: want });
  });

  it('keeps a field the form does not show, and min_kappa null', async () => {
    const tone: RubricObject = {
      ...judgesTone(),
      spec: { ...judgesTone().spec, calibration: { min_kappa: null, min_labels: 40 }, extra_note: 'kept' } as unknown as RubricSpec,
    };
    stock(tone);
    const { user, calls } = renderWithApp({ hash: '#/labels/tone', routes: labelsAt() });
    const drawer = await openStored(user, 'tone');
    expectFormFirst(drawer);
    expect(input(drawer, 'spinbutton', 'Agreement needed').value).toBe('');
    expect(input(drawer, 'spinbutton', 'Labels needed').value).toBe('40');
    expect(within(question(drawer, 0)).getByRole('switch', { name: 'The choices are in order' }).getAttribute('aria-checked')).toBe('true');
    expect(input(drawer, 'textbox', 'What it means 1').value).toBe('Reads like a legal notice');
    await user.type(input(drawer, 'textbox', 'Instructions'), 'Judge the tone only.');
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual(['Instructions: added']);
    await user.click(button(drawer, 'Save rubric'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const put = puts(calls).at(-1)!;
    expect(put.query.get('dry_run')).toBeNull();
    expect(bodyOf(put)).toEqual({ expected_version: 1, spec: { ...tone.spec, instructions: 'Judge the tone only.' } });
    expect(bodyOf(put).spec.calibration).toEqual({ min_kappa: null, min_labels: 40 });
  });

  it('takes a question with no text, as the server does: it warns under the field and in the review, and saves', async () => {
    // The CLI wrote this rubric with an empty question; the server took it, so the app must too.
    const tone: RubricObject = { ...judgesTone(), spec: { ...judgesTone().spec, criteria: [{ ...judgesTone().spec.criteria[0], question: '' }] } };
    stock(tone);
    const { user, calls } = renderWithApp({ hash: '#/labels/tone', routes: labelsAt() });
    const drawer = await openStored(user, 'tone');
    const text = input(question(drawer, 0), 'textbox', 'Question');
    const warning = 'No question text: the judge and the people who label see only the name warmth.';
    expect(within(question(drawer, 0)).getByText(warning)).toBeTruthy();
    expect(text.getAttribute('aria-invalid')).toBeNull();
    expect(text.getAttribute('aria-required')).toBeNull();
    await user.type(input(drawer, 'textbox', 'Instructions'), 'Judge the tone only.');
    await review(user, drawer);
    expect(within(footer(drawer)).queryByRole('alert')).toBeNull();
    expect(reviewLines(drawer)).toEqual(['Instructions: added']);
    expect([...drawer.querySelectorAll('.oe-notice p')].map((p) => p.textContent)).toEqual([
      '1 judge uses this rubric: tone. It grades with it from its next answer.',
      'warmth has no question text: the judge and the people who label see only its name.',
    ]);
    await user.click(button(drawer, 'Save rubric'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(bodyOf(puts(calls).at(-1)!)).toEqual({ expected_version: 1, spec: { ...tone.spec, instructions: 'Judge the tone only.' } });
  });

  it('clears a bar field to its default and removes an empty calibration', async () => {
    stock({ ...judgesTone(), spec: { ...judgesTone().spec, calibration: { min_labels: 50 } } });
    const { user, calls } = renderWithApp({ hash: '#/labels/tone', routes: labelsAt() });
    const drawer = await openStored(user, 'tone');
    await user.clear(input(drawer, 'spinbutton', 'Labels needed'));
    await review(user, drawer);
    expect(lastSpec(calls)).not.toHaveProperty('calibration');
    expect(reviewLines(drawer)).toEqual(['Labels needed: 50 to 30, the default']);
  });

  it('names the judges that use it when a score changes, and warns when the choices change', async () => {
    const { user } = renderWithApp({ hash: '#/labels/helpful', routes: labelsAt() });
    const drawer = await openStored(user, 'helpful');
    await type(user, input(question(drawer, 0), 'spinbutton', 'Score 2'), '0.2');
    await review(user, drawer);
    expect(reviewLines(drawer)).toEqual(['helpful: the choice no scores 0.2 (was 0)']);
    expect(drawer.querySelector('.oe-notice')!.textContent).toBe(
      '2 judges use this rubric: helpful, helpful-pair. They grade with it from their next answer.',
    );

    await back(user, drawer);
    await user.click(within(question(drawer, 0)).getByRole('button', { name: 'Add a choice' }));
    await user.type(input(question(drawer, 0), 'textbox', 'Answer 3'), 'partly');
    await user.type(input(question(drawer, 0), 'spinbutton', 'Score 3'), '0.5');
    await review(user, drawer);
    expect(drawer.querySelector('.oe-notice')!.textContent).toBe(
      '2 judges use this rubric: helpful, helpful-pair. A change to the choices drops any of them that is at gate to advisory until it is calibrated again.',
    );
  });
});
