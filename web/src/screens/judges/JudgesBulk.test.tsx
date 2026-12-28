// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { suiteObjects } from '../evals/fixtures';
import { calibrations, fixtures, judgeObjects } from './fixtures';
import { judgePatch, judgeProblem, type JudgeEdit } from './JudgesBulk';
import type { JudgeObject } from './judges';

const model = (name: string) => ({ project: 'demo', kind: 'model', name, version: 1, spec: { type: 'chat' }, updated_at: '2026-11-20T09:00:00Z', updated_by: 'ana@example.com' });
const models: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [model('small-2'), model('mid-1'), model('large-1')] }) };
const routes: FixtureRoute[] = [...changeSetFixtures, ...fixtures, models];

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// Each test starts from the seed: applies write into judgeObjects and calibrations, a rename into the suites too.
const seed = JSON.parse(JSON.stringify({ judgeObjects, calibrations, suiteObjects })) as { judgeObjects: typeof judgeObjects; calibrations: typeof calibrations; suiteObjects: typeof suiteObjects };
afterEach(() => {
  const copy = JSON.parse(JSON.stringify(seed)) as typeof seed;
  judgeObjects.splice(0, judgeObjects.length, ...copy.judgeObjects);
  suiteObjects.splice(0, suiteObjects.length, ...copy.suiteObjects);
  for (const k of Object.keys(calibrations)) delete (calibrations as Record<string, unknown>)[k];
  Object.assign(calibrations, copy.calibrations);
});

const box = (name: string) => screen.findByRole('checkbox', { name });
const bar = () => screen.getByRole('group', { name: 'Selected judges' });
const judge = (name: string) => (judgeObjects as JudgeObject[]).find((j) => j.name === name);
// toastWith is the toast that says this. The list's footer count is a status too, so the role alone names two:
// the toast is looked for among the toasts.
const toastWith = (text: string) => waitFor(() => {
  const t = [...document.querySelectorAll<HTMLElement>('.toasts .toast')].find((el) => el.textContent?.includes(text));
  if (!t) throw new Error(`no toast says ${text}`);
  return t;
});

// judgeLinks are the links of the judges list that are a judge's own name: its row's link. A rubric is often named as
// its judge, and its tag in the row, the kit's link to the rubric, then has that name too.
const judgeLinks = (name: string) => screen.queryAllByRole('link', { name }).filter((a) => a.classList.contains('dtbl-link'));
const judgeLink = (name: string) => waitFor(() => {
  const [a] = judgeLinks(name);
  expect(a, name).toBeTruthy();
  return a;
});

describe('judges bulk edits', () => {
  it('sets max tokens and temperature on two judges in one change set, each a new uncalibrated version', async () => {
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select helpful'));
    await user.click(await box('Select tone'));
    expect(within(bar()).getByText('2 selected')).toBeTruthy();

    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 judges' });
    expect(within(dialog).getByText('Change at least one field.')).toBeTruthy();
    expect(dialog.textContent).toContain('starts uncalibrated');
    expect(within(dialog).getByText('helpful').closest('li')!.textContent).toContain('small-2, 300 max tokens');
    // A judge's name and its model's are names, in the text face a name has everywhere: no code font.
    const now = within(dialog).getByText('helpful').closest('li')!;
    expect([...now.querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['helpful', 'small-2']);
    expect(now.querySelector('code, .mono')).toBeNull();

    await user.type(within(dialog).getByLabelText('Max tokens'), '400');
    await user.selectOptions(within(dialog).getByLabelText('Temperature'), 'set');
    await user.type(within(dialog).getByLabelText('Temperature to send'), '0');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('helpful')).toBeTruthy();
    expect(within(list).getByText('tone')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));

    const status = await toastWith('Set max tokens to 400 and temperature to 0 on 2 judges.');
    expect(status.textContent).toContain('Set max tokens to 400 and temperature to 0 on 2 judges.');
    expect(status.textContent).toContain('One entry in history.');
    expect(judge('helpful')).toMatchObject({ version: 3, spec: { model: 'small-2', max_tokens: 400, temperature: 0 } });
    expect(judge('tone')).toMatchObject({ version: 2, spec: { max_tokens: 400, temperature: 0 } });
    expect([...sets.values()].at(-1)!.set.title).toBe('Set max tokens to 400 and temperature to 0 on 2 judges');
    // The list reads the new versions: uncalibrated until calibrated again.
    expect(await within((await judgeLink('tone')).closest('tr')!).findByRole('img', { name: /^Not calibrated/ })).toBeTruthy();
  });

  it('sets a model only on a judge that runs one model', async () => {
    const panel: JudgeObject = { project: 'demo', kind: 'judge', name: 'jury', version: 1, updated_at: '2026-11-20T09:00:00Z', updated_by: 'ana@example.com',
      spec: { rubric: 'helpful', kind: 'classify', panel: ['small-2', 'mid-1'] } };
    (judgeObjects as JudgeObject[]).push(panel);
    (calibrations as Record<string, unknown>).jury = { judge: 'jury', version: 1, status: 'uncalibrated', reason: '', calibration: null, history: [] };
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select jury'));
    await user.click(await box('Select tone'));
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 judges' });
    await user.click(within(dialog).getByRole('combobox', { name: 'Model' }));
    await user.click(await screen.findByRole('option', { name: /large-1/ }));
    expect(dialog.textContent).toContain('A judge that runs a panel or a runner takes no model. Left as is: jury');
    // The judge left out is named in the text face, and so are its panel's models in what it sends now.
    expect(within(dialog.querySelector('.jb-hint') as HTMLElement).getByText('jury').className).toBe('nm');
    const jury = within(dialog.querySelector('.jb-now') as HTMLElement).getByText('jury').closest('li')!;
    expect([...jury.querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['jury', 'small-2', 'mid-1']);
    expect(dialog.querySelector('code')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).queryByText('jury')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    const status = await toastWith('Set the model to large-1 on 1 judge.');
    expect(status.textContent).toContain('Set the model to large-1 on 1 judge.');
    expect(within(status).getByText('large-1').className).toBe('nm');
    expect(judge('tone')!.spec.model).toBe('large-1');
    expect(judge('jury')!.spec).not.toHaveProperty('model');
  });

  it('holds the review back when no ticked judge takes the edit', async () => {
    (judgeObjects as JudgeObject[])[0] = { ...judgeObjects[0], spec: { rubric: 'helpful', kind: 'classify', runner: 'cli/one' } } as JudgeObject;
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select helpful'));
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · helpful' });
    // A runner is no object of the project: its id stays in the code font, as on the judge's page.
    const now = within(dialog).getByText('helpful').closest('li')!;
    expect(now.textContent).toContain('runner cli/one');
    expect(within(now).getByText('cli/one').className).toBe('mono');
    expect(within(now).getByText('helpful').className).toBe('nm');
    await user.click(within(dialog).getByRole('combobox', { name: 'Model' }));
    await user.click(await screen.findByRole('option', { name: /mid-1/ }));
    expect(within(dialog).getByText('None of these judges runs one model, so none takes a model.')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('takes Rename for two judges', async () => {
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select helpful'));
    await user.click(await box('Select tone'));
    const rename = within(bar()).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect(rename.disabled).toBe(false);
    expect(rename.title).toBe('');
  });

  it('renames one judge with the suite that names it, as one change set', async () => {
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select helpful'));
    await user.click(within(bar()).getByRole('button', { name: 'Rename' }));
    const dialog = screen.getByRole('dialog', { name: 'Rename · judge helpful' });
    await user.clear(within(dialog).getByLabelText('New name'));
    await user.type(within(dialog).getByLabelText('New name'), 'helpful-v2');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('helpful-v2')).toBeTruthy();
    expect(within(list).getByText('support-quality')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    const status = await toastWith('Renamed judge helpful to helpful-v2.');
    expect(status.textContent).toContain('Renamed judge helpful to helpful-v2.');
    expect(status.textContent).toContain('One entry in history.');
    expect(await screen.findByRole('link', { name: 'helpful-v2' })).toBeTruthy();
    expect(judgeLinks('helpful')).toEqual([]);
  });

  it('deletes judges as one change set', async () => {
    // No suite names tone or spare (support-quality names helpful, support-pairwise helpful-pair).
    (judgeObjects as JudgeObject[]).push({ ...(judgeObjects[1] as JudgeObject), name: 'spare' });
    (calibrations as Record<string, unknown>).spare = { judge: 'spare', version: 1, status: 'uncalibrated', reason: '', calibration: null, history: [] };
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select tone'));
    await user.click(await box('Select spare'));
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 judges' });
    expect(dialog.textContent).toContain('Deletes spare, tone.');
    expect([...dialog.querySelectorAll('.jb-p .nm')].map((e) => e.textContent)).toEqual(['spare', 'tone']);
    expect(dialog.querySelector('code')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Delete 2 judges' }));
    expect((await toastWith('Deleted 2 judges.')).textContent).toContain('Deleted 2 judges.');
    expect(judgeObjects.map((j) => j.name)).toEqual(['helpful', 'helpful-pair']);
  });

  it('keeps the banner and its undo when the last judges are deleted', async () => {
    // Only judges no suite names: deleting them empties the list.
    const tone = judge('tone')!;
    (judgeObjects as JudgeObject[]).splice(0, judgeObjects.length, tone, { ...tone, name: 'spare' });
    (calibrations as Record<string, unknown>).spare = { judge: 'spare', version: 1, status: 'uncalibrated', reason: '', calibration: null, history: [] };
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select spare'));
    await user.click(await box('Select tone'));
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 judges' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Delete 2 judges' }));
    expect(await screen.findByText('No judges yet')).toBeTruthy();
    const status = await toastWith('Deleted 2 judges. One entry in history.');
    expect(status.textContent).toContain('Deleted 2 judges. One entry in history.');
    await user.click(within(status).getByRole('button', { name: 'Undo all 2' }));
    const undo = await screen.findByRole('dialog', { name: 'Undo · Delete 2 judges' });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 2 changes' }));
    // The rows come back under the same banner, which now says what the undo did and offers no second undo.
    expect(await screen.findByRole('link', { name: 'spare' })).toBeTruthy();
    expect((await toastWith('Undid 2 changes.')).textContent).toContain('Undid 2 changes.');
    expect(screen.queryByRole('button', { name: 'Undo all 2' })).toBeNull();
  });

  it('undoes a bulk edit in one step from the banner', async () => {
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select helpful'));
    await user.click(await box('Select tone'));
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 judges' });
    await user.type(within(dialog).getByLabelText('Max tokens'), '400');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 2 changes' }));
    await user.click(await screen.findByRole('button', { name: 'Undo all 2' }));
    const undo = await screen.findByRole('dialog', { name: 'Undo · Set max tokens to 400 on 2 judges' });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(judge('helpful')).toMatchObject({ version: 4, spec: { model: 'small-2', max_tokens: 300 } }));
    expect(judge('tone')).toMatchObject({ version: 3 });
    expect(judge('tone')!.spec).not.toHaveProperty('max_tokens');
    expect(await within((await judgeLink('tone')).closest('tr')!).findByText('v3')).toBeTruthy();
  });

  it("names one judge's scores as its own in the delete drawer", async () => {
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select tone'));
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete tone' });
    expect(dialog.textContent).toContain('Deletes tone. Its scores and calibrations stay.');
  });

  it("shows the server's refusal of a judge a suite still names", async () => {
    const used: FixtureRoute = { method: 'POST', path: '/admin/v1/change-sets', reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'judge helpful is still used by suite support-quality' } } }) };
    const { user } = renderWithApp({ routes: [used, ...routes], hash: '#/judges' });
    await user.click(await box('Select helpful'));
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete helpful' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('judge helpful is still used by suite support-quality');
    expect(judgeObjects).toHaveLength(3);
  });

  it('refuses in the demo, as the server does, to delete a judge a suite names', async () => {
    const { user } = renderWithApp({ routes, hash: '#/judges' });
    await user.click(await box('Select helpful'));
    await user.click(await box('Select helpful-pair'));
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 judges' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent)
      .toBe('judge helpful is still used by suite support-quality; judge helpful-pair is still used by suite support-pairwise');
    expect(judgeObjects).toHaveLength(3);
  });

  it('shows no checkboxes to a read person', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...routes], hash: '#/judges' });
    expect(await judgeLink('tone')).toBeTruthy();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });
});

describe('judgePatch and judgeProblem', () => {
  const none: JudgeEdit = { model: null, maxTokens: null, tempMode: 'leave', temp: null };
  const one = judgeObjects[0] as JudgeObject;                       // helpful, runs small-2
  const jury = { ...one, spec: { rubric: 'helpful', kind: 'classify', panel: ['small-2', 'mid-1'] } } as JudgeObject;

  it('sends only what changes, a model only to a one-model judge, and null for the default temperature', () => {
    expect(judgePatch(one, none)).toEqual({});
    expect(judgePatch(one, { ...none, model: 'mid-1', maxTokens: 400 })).toEqual({ model: 'mid-1', max_tokens: 400 });
    expect(judgePatch(jury, { ...none, model: 'mid-1', maxTokens: 400 })).toEqual({ max_tokens: 400 });
    expect(judgePatch(one, { ...none, tempMode: 'default' })).toEqual({ temperature: null });
    expect(judgePatch(one, { ...none, tempMode: 'set', temp: 0 })).toEqual({ temperature: 0 });
  });

  it('holds the review back with the server bounds', () => {
    expect(judgeProblem(none)).toBe('Change at least one field.');
    expect(judgeProblem({ ...none, maxTokens: 0 })).toBe('Max tokens is a whole number above 0.');
    expect(judgeProblem({ ...none, tempMode: 'set', temp: null })).toBe('Temperature is from 0 to 2.');
    expect(judgeProblem({ ...none, tempMode: 'set', temp: 2.5 })).toBe('Temperature is from 0 to 2.');
    expect(judgeProblem({ ...none, tempMode: 'set', temp: 0 })).toBeUndefined();
  });
});
