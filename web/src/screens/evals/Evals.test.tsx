// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { costDecimals, duration, money, NONE, oneCost, utcStamp, utcTime } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';
import { dayOf } from '../traces/list';
import type { RunVerdict } from './evals';
import { calibrationRoute, fixtures, listRuns, runs } from './fixtures';
import { runVerdicts } from './fixtures.verdicts';
import type { RunListItem } from './runs';
import { RunCost } from './RunState';
import { headlineVerdict } from './verdicts';

// at puts routes before the screen's fixtures, so they answer first; the judges' calibrations come last.
const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });

const RUNS = '/admin/v1/eval/runs';
// READER signs in with the read role: the demo's own session has the admin role.
const READER: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
const runsTable = () => screen.getByRole('table', { name: 'Runs' });
// runIds is the runs shown, by the link in their titles (a run that is not done says so after it); none while no table is drawn.
const runIds = () => (screen.queryByRole('table', { name: 'Runs' }) ? within(runsTable()).getAllByRole('rowheader').map((h) => h.querySelector('a')?.textContent) : []);
const runHeaders = () => within(runsTable()).getAllByRole('columnheader').map((h) => h.textContent ?? '');
// runRow is a run's row, found by the link its id is.
const runRow = async (id: string) => (await screen.findByRole('link', { name: id })).closest('tr') as HTMLElement;
// cell is a row's value under header, without the label a phone card shows.
function cell(row: HTMLElement, header: string): HTMLElement {
  const c = row.children[runHeaders().indexOf(header)] as HTMLElement;
  return (c.querySelector('.dtbl-v') ?? c) as HTMLElement;
}
const listCalls = (calls: ApiRequest[]) => calls.filter((c) => c.path === RUNS);
// filteredCalls are the list's own reads under a filter on key. While a filter is on, the shell reads the newest
// runs of every suite and status for the Runs tab's number: that read sends no filter.
const filteredCalls = (calls: ApiRequest[], key: string) => listCalls(calls).filter((c) => c.query.has(key));
type User = ReturnType<typeof at>['user'];
const pick = (dialog: HTMLElement, name: string) => within(dialog).getByRole('combobox', { name }) as HTMLSelectElement;
// valueBox is the panel's Value control: a text box (with or without a list of suggestions), or a select.
const valueBox = (dialog: HTMLElement) => within(dialog).getByLabelText<HTMLInputElement | HTMLSelectElement>('Value');
// suggested are the values a text box offers under it, in order.
const suggested = (dialog: HTMLElement) => [...(document.getElementById(valueBox(dialog).getAttribute('list') ?? '')?.querySelectorAll('option') ?? [])].map((o) => o.value);
// addFilter adds one filter through Add filter: a pick from the field's list, or a name typed in.
async function addFilter(user: User, field: string, value: string): Promise<void> {
  await user.click(screen.getByRole('button', { name: 'Add filter' }));
  const dialog = screen.getByRole('dialog', { name: 'Add filter' });
  await user.selectOptions(pick(dialog, 'Field'), field);
  const box = valueBox(dialog);
  if (box.tagName === 'INPUT') await user.type(box, `${value}{Enter}`);
  else {
    await user.selectOptions(box, value);
    await user.click(within(dialog).getByRole('button', { name: 'Add' }));
  }
}
// chip is the remove button of the filter chip that reads words, or null.
const chip = (words: string) => screen.queryByRole('button', { name: `Remove filter: ${words}` });
// verdict is an invented headline verdict.
const verdict = (result: RunVerdict['result'], over: Partial<RunVerdict> = {}): RunVerdict => ({
  candidate: 'variant:concise', role: 'candidate', result, against: 'baseline', baseline: 'variant:default', measure: 'score',
  n: 34, score: 0.97, low: 0.847, high: 0.995, min_n: 20, sentence: `variant:concise ${result} against variant:default.`, reasons: [],
  ...over,
});
// paged answers the runs list from list, 50 (or limit) at a time by cursor, as the server pages it.
function paged(list: RunListItem[]): FixtureRoute {
  return {
    method: 'GET',
    path: RUNS,
    reply: (req) => {
      const cursor = req.query.get('cursor');
      const from = cursor ? list.findIndex((r) => r.id === cursor) + 1 : 0;
      const limit = Number(req.query.get('limit') || 50);
      const page = list.slice(from, from + limit);
      return { body: { runs: page, next_cursor: from + limit < list.length ? page[page.length - 1].id : undefined } };
    },
  };
}
const many: RunListItem[] = Array.from({ length: 120 }, (_, i) => ({ ...runs['run-q1'], id: `run-${String(i + 1).padStart(3, '0')}` }));
// STARTED is the head of the column the runs are ordered by.
const STARTED = 'Started (UTC)';
// days are the day rows the table draws, top to bottom.
const days = () => [...runsTable().querySelectorAll('.dtbl-band')].map((b) => b.textContent);
const searchBox = () => screen.getByRole('textbox', { name: 'Search runs' }) as HTMLInputElement;
// counted is what the list's footer says.
const counted = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
// onPhone answers the phone's media query, so the page draws a phone's row.
const onPhone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
afterEach(() => vi.unstubAllGlobals());

describe('evals list', () => {
  it('leaves out what the run\'s page says where the window has no room: the kind under 1280px, the operation under 1152px', async () => {
    const w = windowOf(1280);
    try {
      at('#/evals');
      await screen.findByRole('table', { name: 'Runs' });
      await waitFor(() => expect(runIds().length).toBeGreaterThan(0));
      expect(runHeaders()).toEqual(['Status', 'Run', 'Suite', 'Operation', 'Kind', 'Result', 'Cost', 'Duration', STARTED]);
      w.resize(1279);
      expect(runHeaders()).toEqual(['Status', 'Run', 'Suite', 'Operation', 'Result', 'Cost', 'Duration', STARTED]);
      w.resize(1152);
      expect(runHeaders()).toEqual(['Status', 'Run', 'Suite', 'Operation', 'Result', 'Cost', 'Duration', STARTED]);
      w.resize(1024);
      expect(runHeaders()).toEqual(['Status', 'Run', 'Suite', 'Result', 'Cost', 'Duration', STARTED]);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('shows the empty state: Start a run for a person who may, who may for one who may only read', async () => {
    at('#/evals', [answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    const empty = (await screen.findByText('No runs yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(await within(empty).findByRole('button', { name: 'Start a run' })).toBeTruthy();
    expect(empty.textContent).toContain("A run tests one side of an operation on a suite's cases. Pick a suite, the side to test and the cases.");
    // The one filled button is the state's own: the header draws none, and no toolbar stands over nothing.
    expect(screen.getAllByRole('button', { name: 'Start a run' })).toHaveLength(1);
    expect(screen.queryByRole('toolbar', { name: 'Runs' })).toBeNull();
    expect(screen.queryByText(/bobr eval run/)).toBeNull();
    cleanup();
    at('#/evals', [READER, answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    expect(await screen.findByText('No runs yet')).toBeTruthy();
    expect(screen.getByText("A run tests one side of an operation on a suite's cases. A person with the change role starts one here.")).toBeTruthy();
    expect(screen.queryByText(/bobr eval run/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Start a run' })).toBeNull();
  });

  it('heads the runs with their columns, newest first, 50 asked', async () => {
    const { calls } = at('#/evals');
    await runRow('run-q2');
    expect(runHeaders()).toEqual(['Status', 'Run', 'Suite', 'Operation', 'Kind', 'Result', 'Cost', 'Duration', STARTED]);
    expect(runIds()).toEqual(['run-q3', 'run-q2', 'run-imp-1', 'run-pair-1', 'run-q1', 'run-smoke-1', 'run-q0', 'run-cal-t4', 'run-cal-h3']);
    expect(listCalls(calls)[0].query.get('limit')).toBe('50');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it("says each run's suite, operation, kind, cost, duration, start and status", async () => {
    at('#/evals');
    const q2 = await runRow('run-q2');
    expect(within(q2).getByRole('link', { name: 'run-q2' }).getAttribute('href')).toBe('#/evals/runs/run-q2');
    expect(within(cell(q2, 'Suite')).getByRole('link', { name: 'support-quality' }).getAttribute('href')).toBe('#/evals?suite=support-quality');
    expect(within(cell(q2, 'Operation')).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(cell(q2, 'Kind').textContent).toBe('Eval');
    expect(cell(q2, 'Cost').textContent).toBe('$0.1364');
    // Under its day a run says the time alone, in UTC as the column's head says; the whole stamp is its title.
    expect(cell(q2, STARTED).textContent).toBe(utcTime(runs['run-q2'].created_at, false));
    expect(cell(q2, STARTED).querySelector('[title]')!.getAttribute('title')).toBe(`${utcStamp(runs['run-q2'].created_at, true)} UTC`);
    // A finished run's mark is its verdict, as a suite's row draws it: run-q2 passed.
    expect(within(q2).getByRole('img', { name: 'Passed' }).getAttribute('data-tone')).toBe('ok');
    expect(within(q2).queryByText('done')).toBeNull();
    // A done run's mark says it all; nothing follows a run's id on its line, done or not.
    expect(q2.querySelector('.rl-why')).toBeNull();
    const q3 = await runRow('run-q3');
    // Running is said once, by the spinning ring: the word is not spelled beside it.
    expect(within(q3).getAllByRole('img')).toHaveLength(1);
    expect(within(q3).getByRole('img', { name: 'Running' }).getAttribute('data-tone')).toBe('run');
    expect(within(q3).getByRole('rowheader').querySelector('.dtbl-after')).toBeNull();
    expect(within(q3).queryByText('Running')).toBeNull();
    // A run that has not ended is not "Undecided": nothing has been decided on yet.
    expect(within(q3).queryByText('Undecided')).toBeNull();
    expect(q3.querySelector('.chip.ok, .chip.fail, .chip.warn')).toBeNull();
    // What a run cost and how long it took are the kit's measure chips, at the right of their columns, neutral:
    // this run's state is not about either. A cost of the column has digits of one width (nums), as it shares
    // the column's precision.
    for (const measure of ['Cost', 'Duration']) {
      const chip = cell(q2, measure).querySelector('.chip')!;
      expect(chip.className).toBe(measure === 'Cost' ? 'chip nums' : 'chip');
      expect(cell(q2, measure).closest('td')!.className.split(' ')).toContain('r');
    }
    const took = Date.parse(runs['run-q2'].finished_at!) - Date.parse(runs['run-q2'].created_at);
    expect(cell(q2, 'Duration').textContent).toBe(duration(took));
    expect(cell(q2, 'Duration').querySelector('.chip svg')).toBeTruthy();
    // A run that has not ended has no duration yet.
    expect(cell(q3, 'Duration').textContent).toBe(NONE);
    // A kind is plain text in the secondary tone.
    expect(cell(q2, 'Kind').querySelector('.muted')).toBeTruthy();
    expect(within(cell(q2, 'Suite')).getByRole('link', { name: 'support-quality' }).className).toContain('chip');
    expect(within(cell(q2, 'Operation')).getByRole('link', { name: 'support.reply' }).className).toContain('chip');
    expect(cell(await runRow('run-q0'), 'Kind').textContent).toBe('Rescore');
    expect(cell(await runRow('run-pair-1'), 'Kind').textContent).toBe('Pairwise');
    const imp = await runRow('run-imp-1');
    // An imported run's kind is one short word, so its row is as high as any other: the tool it came from is the
    // chip's tooltip, and the run's page says it whole.
    expect(cell(imp, 'Kind').textContent).toBe('Imported');
    expect(cell(imp, 'Kind').querySelector('.chip')!.getAttribute('title')).toBe('Imported from promptfoo');
    // An imported run has no suite: the id it has in the tool it came from is a code chip, which the tooltip names.
    expect(cell(imp, 'Suite').textContent).toBe('eval-demo-0001');
    expect(cell(imp, 'Suite').querySelector('.chip')!.className).toBe('chip mono');
    expect(cell(imp, 'Suite').querySelector('.chip')!.getAttribute('title')).toBe('The id of this run in promptfoo');
    expect(cell(imp, 'Operation').textContent).toBe(NONE);
    // An imported run's 0 means its tool recorded no cost, and its two times are when it was imported.
    expect(cell(imp, 'Cost').textContent).toBe(NONE);
    expect(cell(imp, 'Duration').textContent).toBe(NONE);
  });

  it("tints a run's cost only when the run stopped on its spend: red for a failed run, amber for one that waits", async () => {
    const list = [
      { ...runs['run-q1'], id: 'run-cap', status: 'failed', stop_reason: 'budget' },
      { ...runs['run-q1'], id: 'run-day', status: 'paused', stop_reason: 'daily_cap' },
      { ...runs['run-q1'], id: 'run-asked', status: 'stopped', stop_reason: 'requested' },
    ];
    at('#/evals', [answer('GET', RUNS, { runs: list })]);
    const tone = async (id: string) => cell(await runRow(id), 'Cost').querySelector('.chip')!.className;
    expect(await tone('run-cap')).toBe('chip fail nums');
    expect(await tone('run-day')).toBe('chip warn nums');
    expect(await tone('run-asked')).toBe('chip nums');
    expect(cell(await runRow('run-cap'), 'Cost').textContent).toBe(oneCost(runs['run-q1'].spent_usd));
  });

  it('writes the costs of the runs shown with one precision, so their digits line up down the column', async () => {
    const [real, imported] = [runs['run-q2'], runs['run-imp-1']];
    const list: RunListItem[] = [
      { ...real, id: 'run-small', spent_usd: 0.0042 },
      { ...real, id: 'run-cents', spent_usd: 0.03 },
      { ...real, id: 'run-dear', spent_usd: 1.5 },
      // A run its spend cap stopped is tinted, and has the column's precision as every other.
      { ...real, id: 'run-cap', status: 'failed', stop_reason: 'budget', spent_usd: 0.5 },
      { ...imported, id: 'run-imp-a' },
    ];
    at('#/evals', [paged(list)]);
    const cost = async (id: string) => cell(await runRow(id), 'Cost');
    // A cost under a dollar has four decimals, so every cost of the column has four.
    expect(costDecimals(list.map((r) => r.spent_usd))).toBe(4);
    expect((await cost('run-small')).textContent).toBe('$0.0042');
    expect((await cost('run-cents')).textContent).toBe('$0.0300');
    expect((await cost('run-dear')).textContent).toBe('$1.5000');
    expect((await cost('run-cap')).textContent).toBe('$0.5000');
    expect((await cost('run-imp-a')).textContent).toBe(NONE);
    // A chip of a column has digits of one width, so the decimal points are under one another.
    for (const id of ['run-small', 'run-cents', 'run-dear']) expect((await cost(id)).querySelector('.chip')!.className).toBe('chip nums');
    expect((await cost('run-cap')).querySelector('.chip')!.className).toBe('chip fail nums');
    cleanup();
    // The precision is of the runs shown: a search that leaves no cost under a dollar leaves cents.
    at('#/evals?q=run-dear', [paged(list)]);
    expect((await cost('run-dear')).textContent).toBe('$1.50');
  });

  it("shows each run's result from its verdict, the sentence in the title", async () => {
    const list = [
      { ...runs['run-q2'], id: 'run-a', verdict: verdict('passed') },
      { ...runs['run-q2'], id: 'run-b', verdict: verdict('failed') },
      { ...runs['run-q2'], id: 'run-c', verdict: verdict('undecided') },
      { ...runs['run-q2'], id: 'run-d' },
    ];
    at('#/evals', [answer('GET', RUNS, { runs: list })]);
    await runRow('run-d');
    // word is the result's word: the count of failed cases after it has a test of its own.
    const word = (c: HTMLElement) => (c.querySelector('.resw-w') ?? c).textContent;
    const words = await Promise.all(['run-a', 'run-b', 'run-c', 'run-d'].map(async (id) => word(cell(await runRow(id), 'Result'))));
    expect(words).toEqual(['Passed', 'Failed', 'Undecided', NONE]);
    expect(cell(await runRow('run-a'), 'Result').querySelector('.resw')!.getAttribute('title')).toBe(verdict('passed').sentence);
    // Undecided stands back, in the secondary tone; Passed and Failed are in the text's own.
    const quiet = async (id: string) => cell(await runRow(id), 'Result').querySelector('.resw')!.classList.contains('quiet');
    expect([await quiet('run-a'), await quiet('run-b'), await quiet('run-c')]).toEqual([false, false, true]);
    // The row's first mark carries the verdict, as a suite's does: the green check passed, the red cross failed, and
    // the kit's neutral mark undecided, which is neither a warning nor stale. A done run with no verdict has that mark
    // too, named for what it is. The word under Result is plain text: no chip, no second mark.
    const mark = async (id: string) => {
      const icon = within(await runRow(id)).getByRole('img');
      return [icon.getAttribute('aria-label'), icon.getAttribute('data-tone')];
    };
    expect(await mark('run-a')).toEqual(['Passed', 'ok']);
    expect(await mark('run-b')).toEqual(['Failed', 'fail']);
    expect(await mark('run-c')).toEqual(['Undecided', 'none']);
    expect(await mark('run-d')).toEqual(['Done: no result', 'none']);
    expect(within(await runRow('run-c')).getByRole('img').className).toBe('si');
    for (const id of ['run-a', 'run-b', 'run-c']) {
      const result = cell(await runRow(id), 'Result');
      expect(result.querySelector('.chip')).toBeNull();
      expect(result.querySelector('[role="img"]')).toBeNull();
    }
  });

  it('says a finished run\'s outcome with the score it read, as the suites list does, and a score also when nothing decides it', async () => {
    const side = runs['run-q1'].summary!.candidates[0];
    const list = [
      { ...runs['run-q1'], id: 'run-a', summary: { candidates: [{ ...side, scored: 34, passed: 34 }] }, verdict: verdict('passed', { score: 1 }) },
      { ...runs['run-q1'], id: 'run-b', summary: { candidates: [{ ...side, scored: 34, passed: 31 }] }, verdict: verdict('failed', { score: 0.412 }) },
      // No bar to decide by: a lone candidate of a suite with no minimum. It still shows its score.
      { ...runs['run-q1'], id: 'run-c', verdict: verdict('undecided', { against: 'none', score: 0.939 }) },
      // No score counts: the word alone.
      { ...runs['run-q1'], id: 'run-d', verdict: verdict('undecided', { score: null, low: null, high: null }) },
    ];
    at('#/evals', [answer('GET', RUNS, { runs: list })]);
    const result = async (id: string) => cell(await runRow(id), 'Result');
    expect((await result('run-a')).textContent).toBe('Passed1.000');
    expect((await result('run-b')).textContent).toBe('Failed0.412 · 3 cases failed');
    expect((await result('run-c')).textContent).toBe('Undecided0.939 · no baseline');
    expect((await result('run-d')).textContent).toBe('Undecidedno score to read');
    // The score is the number of the cell, in the text's tone, also beside a word that stands back.
    for (const [id, score] of [['run-a', '1.000'], ['run-b', '0.412'], ['run-c', '0.939']]) {
      expect((await result(id)).querySelector('.resw-d b')!.textContent).toBe(score);
    }
    expect((await result('run-d')).querySelector('b')).toBeNull();
    // The demo's runs: the one with a baseline passed, the ones with no bar say their score.
    cleanup();
    at('#/evals');
    expect((await result('run-q2')).textContent).toBe('Passed1.000');
    expect((await result('run-q1')).textContent).toBe('Undecided1.000 · no baseline');
    expect((await result('run-imp-1')).textContent).toBe('Undecided0.600 · imported');
  });

  it('says after an undecided result why nothing decided it, in a few words in the secondary tone', async () => {
    const line = (code: RunVerdict['reasons'][number]['code'], over: Partial<RunVerdict['reasons'][number]> = {}) => ({ code, effect: 'blocks' as const, text: `the gate's line for ${code}`, ...over });
    const sentence = 'variant:concise is undecided: only 12 cases were scored on both sides.';
    const list = [
      { ...runs['run-q1'], id: 'run-a', verdict: verdict('undecided', { reasons: [line('too_few_cases', { count: 12, limit: 20 })], sentence }) },
      { ...runs['run-q1'], id: 'run-b', verdict: verdict('undecided', { diff: 0, diff_low: -0.04, diff_high: 0.04, max_drop: 0.02 }) },
      { ...runs['run-q1'], id: 'run-c', verdict: verdict('undecided', { against: 'none', reasons: [line('no_bar')] }) },
      // A server that gives no line: the row still says what is true of a verdict with no bar.
      { ...runs['run-q1'], id: 'run-d', verdict: verdict('undecided', { against: 'none' }) },
      { ...runs['run-q1'], id: 'run-e', verdict: verdict('passed') },
    ];
    at('#/evals', [answer('GET', RUNS, { runs: list })]);
    const why = async (id: string) => cell(await runRow(id), 'Result').querySelector('.rl-und');
    expect((await why('run-a'))!.textContent).toBe('too few cases');
    expect((await why('run-b'))!.textContent).toBe('inside the noise');
    expect((await why('run-c'))!.textContent).toBe('no baseline');
    expect((await why('run-d'))!.textContent).toBe('no baseline');
    // The whole sentence is the result's tooltip, as before.
    expect((await why('run-a'))!.closest('.resw')!.getAttribute('title')).toBe(sentence);
    // A decided result has no reason to give.
    expect(await why('run-e')).toBeNull();
    // The demo: the run on the wrong split says so, and no undecided row is left without its reason.
    cleanup();
    at('#/evals');
    expect((await why('run-pair-1'))!.textContent).toBe('dev split');
    for (const row of runsTable().querySelectorAll('.dtbl-row')) {
      if (row.querySelector('.resw.quiet')) expect(row.querySelector('.rl-und')?.textContent).toBeTruthy();
    }
  });

  // A run with a precision to stop at ends as done, with that as its stop reason: it ended and has an outcome.
  it('says the outcome of a run that ended early at its precision, then why it ended', async () => {
    const side = runs['run-q1'].summary!.candidates[0];
    const early = { ...runs['run-q1'], id: 'run-e', stop_reason: 'precision', summary: { candidates: [{ ...side, scored: 20, passed: 20 }] }, verdict: verdict('passed', { score: 0.95 }) };
    at('#/evals', [answer('GET', RUNS, { runs: [early] })]);
    const result = cell(await runRow('run-e'), 'Result');
    expect(result.querySelector('.resw')!.textContent).toBe('Passed0.950');
    expect(result.querySelector('.rl-why')!.textContent).toBe('Done: precision');
  });

  it('shows how far a running run is, its cases with a result of the cases it reads, and nothing where that is not known', async () => {
    const counts = answer('GET', '/admin/v1/eval/datasets/support-gold', { dev: 34, holdout: 6 });
    const { calls } = at('#/evals', [counts]);
    const q3 = await runRow('run-q3');
    await waitFor(() => expect(cell(q3, 'Result').textContent).toBe('9 of 34'));
    expect(cell(q3, 'Result').querySelector('[title]')!.getAttribute('title')).toBe('9 of 34 cases have a result');
    // The run's own read says it: one read for each running run, none for a run that ended.
    expect(calls.filter((c) => c.path.startsWith(`${RUNS}/`)).map((c) => c.path)).toEqual([`${RUNS}/run-q3`]);
    cleanup();
    // With no count of the split's cases the cell is the table's dash, not a guess.
    at('#/evals', [answer('GET', '/admin/v1/eval/datasets/support-gold', { error: { code: 'internal', message: 'boom' } }, 500)]);
    const again = await runRow('run-q3');
    await act(async () => {});
    expect(cell(again, 'Result').textContent).toBe(NONE);
  });

  it('counts on the Runs tab the runs the list has loaded, "50+" while older ones are not, and the shell reads them for a filtered list', async () => {
    const link = () => within(screen.getByRole('navigation', { name: 'Evals' })).getByRole('link', { name: /^Runs/ });
    // tab is what the tab shows: its label and its count, without the words only a screen reader hears.
    const tab = () => {
      const shown = link().cloneNode(true) as HTMLElement;
      shown.querySelectorAll('.sr').forEach((e) => e.remove());
      return shown.textContent;
    };
    const named = (name: string) => within(screen.getByRole('navigation', { name: 'Evals' })).queryByRole('link', { name });
    at('#/evals');
    await runRow('run-q2');
    // Every run is loaded: the number is exact.
    await waitFor(() => expect(tab()).toBe('Runs 9'));
    expect(named('Runs 9')).toBeTruthy();
    cleanup();
    // The server gives no total: with older runs still to load, the tab says at least what the list holds, and
    // follows Load more until the last page makes the number exact.
    const { user } = at('#/evals', [paged(many)]);
    await runRow('run-001');
    await waitFor(() => expect(tab()).toBe('Runs 50+'));
    expect(named('Runs 50 or more')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(tab()).toBe('Runs 100+'));
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(tab()).toBe('Runs 120'));
    expect(named('Runs 120')).toBeTruthy();
    cleanup();
    // A filtered list is not the tab's: the shell reads the first page of every run for the number.
    const filtered = at('#/evals?suite=support-smoke');
    await runRow('run-smoke-1');
    await waitFor(() => expect(tab()).toBe('Runs 9'));
    expect(listCalls(filtered.calls).map((c) => c.query.get('suite'))).toEqual(['support-smoke', null]);
    cleanup();
    // And says "50+" for it too, while that first page is not the last.
    at('#/evals?suite=support-smoke', [paged(many)]);
    await waitFor(() => expect(tab()).toBe('Runs 50+'));
  });

  it('answers "did it pass" with how many cases failed, where the run counts them', async () => {
    const side = runs['run-q1'].summary!.candidates[0];
    const summary = (scored: number, passed: number) => ({ candidates: [{ ...side, scored, passed }] });
    const list = [
      { ...runs['run-q1'], id: 'run-a', summary: summary(34, 29), verdict: verdict('failed') },
      { ...runs['run-q1'], id: 'run-b', summary: summary(34, 33), verdict: verdict('passed') },
      { ...runs['run-q1'], id: 'run-c', summary: summary(34, 34), verdict: verdict('passed') },
      // The code checks alone decided this one: the summary's passes are on the full score, so no count is said.
      { ...runs['run-q1'], id: 'run-d', summary: summary(34, 30), verdict: verdict('passed', { measure: 'code_score' }) },
    ];
    at('#/evals', [answer('GET', RUNS, { runs: list })]);
    const said = async (id: string) => [...cell(await runRow(id), 'Result').querySelectorAll('.resw-w, .resw-d')].map((p) => p.textContent);
    expect(await said('run-a')).toEqual(['Failed', '0.970 · 5 cases failed']);
    expect(await said('run-b')).toEqual(['Passed', '0.970 · 1 case failed']);
    expect(await said('run-c')).toEqual(['Passed', '0.970']);
    expect(await said('run-d')).toEqual(['Passed', '0.970']);
    cleanup();
    // A run with repeats counts answers: a suite of 10 cases at 3 repeats where one case fails every time has 3
    // failed answers, of one case. The summary has no count of cases, so the list says what it counted.
    const repeated = [
      { ...runs['run-q1'], id: 'run-f', repeats: 3, summary: summary(30, 27), verdict: verdict('failed') },
      { ...runs['run-q1'], id: 'run-g', repeats: 3, summary: summary(30, 29), verdict: verdict('passed') },
      { ...runs['run-q1'], id: 'run-h', repeats: 1, summary: summary(10, 7), verdict: verdict('failed') },
    ];
    at('#/evals', [answer('GET', RUNS, { runs: repeated })]);
    expect(await said('run-f')).toEqual(['Failed', '0.970 · 3 answers failed']);
    expect(await said('run-g')).toEqual(['Passed', '0.970 · 1 answer failed']);
    expect(await said('run-h')).toEqual(['Failed', '0.970 · 3 cases failed']);
    cleanup();
    // An undecided run stands back: it says that and its score, and counts no failed case.
    at('#/evals', [answer('GET', RUNS, { runs: [{ ...runs['run-q1'], id: 'run-e', summary: summary(34, 30), verdict: verdict('undecided') }] })]);
    expect(await said('run-e')).toEqual(['Undecided', '0.970 · inside the noise']);
  });

  it('answers the fixture runs with their operation and headline verdict', () => {
    const body = listRuns({ method: 'GET', path: RUNS, query: new URLSearchParams(), headers: {} }).body as { runs: RunListItem[] };
    const q2 = body.runs.find((r) => r.id === 'run-q2')!;
    expect(q2.operation).toBe('support.reply');
    expect(q2.verdict).toEqual(headlineVerdict(runVerdicts['run-q2']));
    expect(body.runs.find((r) => r.id === 'run-imp-1')!.operation).toBeUndefined();
    const only = listRuns({ method: 'GET', path: RUNS, query: new URLSearchParams('operation=support.classify'), headers: {} }).body as { runs: RunListItem[] };
    expect(only.runs).toEqual([]);
  });

  it('narrows the runs to a filter added in the toolbar, and keeps it in the address', async () => {
    const { calls, user } = at('#/evals');
    await runRow('run-q2');
    await addFilter(user, 'suite', 'support-smoke');
    await waitFor(() => expect(window.location.hash).toBe('#/evals?suite=support-smoke'));
    await waitFor(() => expect(runIds()).toEqual(['run-smoke-1']));
    expect(filteredCalls(calls, 'suite').at(-1)!.query.get('suite')).toBe('support-smoke');
    // A reload of the address keeps the filter.
    cleanup();
    at(window.location.hash);
    await waitFor(() => expect(runIds()).toEqual(['run-smoke-1']));
    expect(chip('Suite is support-smoke')).toBeTruthy();
  });

  it('reads the filter from the address and sends it to the list', async () => {
    const { calls } = at('#/evals?operation=support.reply&kind=rescore');
    await waitFor(() => expect(runIds()).toEqual(['run-q0']));
    const q = listCalls(calls)[0].query;
    expect([q.get('operation'), q.get('kind'), q.get('limit')]).toEqual(['support.reply', 'rescore', '50']);
  });

  it('offers the fields the server filters by: the suites and their operations as suggestions, a status by its word', async () => {
    const { user } = at('#/evals');
    await runRow('run-q2');
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const dialog = screen.getByRole('dialog', { name: 'Add filter' });
    expect([...pick(dialog, 'Field').options].map((o) => o.textContent)).toEqual(['Suite', 'Operation', 'Kind', 'Status']);
    await user.selectOptions(pick(dialog, 'Field'), 'status');
    expect([...pick(dialog, 'Value').options].map((o) => o.textContent)).toEqual(['Running', 'Paused', 'Done', 'Stopped', 'Failed']);
    expect(pick(dialog, 'Value').value).toBe('failed');
    // A suite's box suggests the project's suites, and an operation's the ones they test: no name typed from
    // memory. Neither picks one for the person: the box starts empty and Add waits.
    await user.selectOptions(pick(dialog, 'Field'), 'suite');
    expect([valueBox(dialog).tagName, valueBox(dialog).value]).toEqual(['INPUT', '']);
    expect(suggested(dialog)).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
    expect(within(dialog).getByRole('button', { name: 'Add' })).toHaveProperty('disabled', true);
    await user.selectOptions(pick(dialog, 'Field'), 'operation');
    expect(suggested(dialog)).toEqual(['support.reply']);
    expect(window.location.hash).toBe('#/evals');
  });

  // Runs outlive their suite, and an operation may have runs no current suite tests: the list of names is what
  // the project has now, so the box takes a name it does not hold.
  it('takes a typed name of a suite since deleted, and of an operation no suite tests now', async () => {
    const { calls, user } = at('#/evals');
    await runRow('run-q2');
    await addFilter(user, 'suite', 'gone-suite');
    await waitFor(() => expect(window.location.hash).toBe('#/evals?suite=gone-suite'));
    expect(chip('Suite is gone-suite')).toBeTruthy();
    await waitFor(() => expect(filteredCalls(calls, 'suite').at(-1)?.query.get('suite')).toBe('gone-suite'));
    await addFilter(user, 'operation', 'support.classify');
    await waitFor(() => expect(window.location.hash).toBe('#/evals?suite=gone-suite&operation=support.classify'));
    expect(chip('Operation is support.classify')).toBeTruthy();
    await waitFor(() => expect(filteredCalls(calls, 'operation').at(-1)?.query.get('operation')).toBe('support.classify'));
    // The names typed are not suggested the next time: the list is the project's suites and their operations.
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const dialog = screen.getByRole('dialog', { name: 'Add filter' });
    await user.selectOptions(pick(dialog, 'Field'), 'suite');
    expect(suggested(dialog)).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
    // A name that is none is still refused.
    await user.type(valueBox(dialog), 'no such suite');
    expect(within(dialog).getByRole('alert').textContent).toBe('"no such suite" is not a suite name.');
  });

  it('keeps the chip of a suite the address names though no suite has the name', async () => {
    const { calls } = at('#/evals?suite=gone-suite');
    expect(await screen.findByText('No runs match')).toBeTruthy();
    expect(chip('Suite is gone-suite')).toBeTruthy();
    expect(listCalls(calls)[0].query.get('suite')).toBe('gone-suite');
  });

  it('takes a typed suite name while the suites cannot be read, and refuses one that is none', async () => {
    const { user } = at('#/evals', [answer('GET', '/admin/v1/objects/suite', { error: { code: 'internal', message: 'boom' } }, 500)]);
    await runRow('run-q2');
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const dialog = screen.getByRole('dialog', { name: 'Add filter' });
    await user.selectOptions(pick(dialog, 'Field'), 'suite');
    await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), 'no such suite');
    expect(within(dialog).getByRole('alert').textContent).toBe('"no such suite" is not a suite name.');
    expect((within(dialog).getByRole('button', { name: 'Add' }) as HTMLButtonElement).disabled).toBe(true);
    expect(window.location.hash).toBe('#/evals');
  });

  it('goes back to every run with Back, the chip gone', async () => {
    const { user } = at('#/evals');
    await runRow('run-q2');
    await addFilter(user, 'suite', 'support-smoke');
    await waitFor(() => expect(runIds()).toEqual(['run-smoke-1']));
    act(() => history.back());
    await waitFor(() => expect(window.location.hash).toBe('#/evals'));
    await waitFor(() => expect(runIds()).toHaveLength(9));
    expect(chip('Suite is support-smoke')).toBeNull();
  });

  it("opens a suite's runs from its name in the list", async () => {
    const { user } = at('#/evals');
    await user.click(within(cell(await runRow('run-smoke-1'), 'Suite')).getByRole('link', { name: 'support-smoke' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals?suite=support-smoke'));
    await waitFor(() => expect(runIds()).toEqual(['run-smoke-1']));
    expect(chip('Suite is support-smoke')).toBeTruthy();
  });

  it('asks older runs under the same filter', async () => {
    const { calls, user } = at('#/evals?status=done&kind=run', [paged(many)]);
    await runRow('run-050');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await runRow('run-100');
    const q = listCalls(calls).at(-1)!.query;
    expect([q.get('status'), q.get('kind'), q.get('cursor'), q.get('limit')]).toEqual(['done', 'run', 'run-050', '50']);
  });

  it('keeps Verdict drift in the header', async () => {
    at('#/evals');
    await runRow('run-q2');
    const header = screen.getByRole('heading', { name: 'Evals' }).closest('header') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Verdict drift' }).getAttribute('href')).toBe('#/drift');
    // The one filled button is the last of the header's actions.
    expect([...header.querySelector('.acts')!.children].map((c) => c.textContent)).toEqual(['Verdict drift', 'Start a run']);
  });

  it('says when no run matches the filters, and clears them', async () => {
    const { user } = at('#/evals?operation=support.classify');
    const none = (await screen.findByText('No runs match')).closest('.empty') as HTMLElement;
    expect(within(none).getByText('Nothing matches these filters.')).toBeTruthy();
    expect(screen.queryByText('No runs yet')).toBeNull();
    expect(chip('Operation is support.classify')).toBeTruthy();
    await user.click(within(none).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals'));
  });

  it('shows older runs 50 at a time, appended', async () => {
    const { calls, user } = at('#/evals', [paged(many)]);
    await runRow('run-050');
    expect(runIds()).toHaveLength(50);
    // While older runs remain the footer says how many are loaded: these may not be all of them.
    expect(screen.getByText('50 loaded')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await runRow('run-100');
    expect(runIds()).toEqual(many.slice(0, 100).map((r) => r.id));
    expect(screen.getByText('100 loaded')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await runRow('run-120');
    expect(runIds()).toHaveLength(120);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(screen.getByText('120 runs')).toBeTruthy();
    expect(listCalls(calls).map((c) => c.query.get('cursor'))).toEqual([null, 'run-050', 'run-100']);
    expect(listCalls(calls).every((c) => c.query.get('limit') === '50')).toBe(true);
  });

  it('starts over from the newest runs when the filter changes', async () => {
    const { calls, user } = at('#/evals', [paged(many)]);
    await runRow('run-050');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await runRow('run-100');
    await addFilter(user, 'status', 'done');
    await waitFor(() => expect(window.location.hash).toBe('#/evals?status=done'));
    await waitFor(() => expect(runIds()).toHaveLength(50));
    const last = filteredCalls(calls, 'status').at(-1)!.query;
    expect([last.get('status'), last.get('cursor')]).toEqual(['done', null]);
  });

  it('drops an older page that answers after the filter was changed and put back', async () => {
    // The third page waits for release, so the test changes the filter and puts it back while it is read.
    const list = paged(many);
    let release = () => {};
    const slow: FixtureRoute = {
      ...list,
      reply: (req, m) => (req.query.get('cursor') === 'run-100' ? new Promise((ok) => { release = () => ok(list.reply(req, m)); }) : list.reply(req, m)),
    };
    const { calls, user } = at('#/evals', [slow]);
    await runRow('run-050');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await runRow('run-100');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(listCalls(calls).at(-1)!.query.get('cursor')).toBe('run-100'));
    await addFilter(user, 'status', 'done');
    await waitFor(() => expect(window.location.hash).toBe('#/evals?status=done'));
    await user.click(chip('Status is Done')!);
    await waitFor(() => expect(window.location.hash).toBe('#/evals'));
    await waitFor(() => expect(runIds()).toHaveLength(50));
    await act(async () => {
      release();
      await new Promise((ok) => setTimeout(ok, 0));
    });
    // The list started over from the newest 50. The page that answers now followed the 100th run of the list
    // before: appended here it would leave runs 51 to 100 out, with nothing to say so.
    expect(runIds()).toEqual(many.slice(0, 50).map((r) => r.id));
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await runRow('run-100');
    expect(runIds()).toEqual(many.slice(0, 100).map((r) => r.id));
  });

  it('says when older runs cannot be read, and tries again', async () => {
    const list = paged(many);
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET',
      path: RUNS,
      reply: (req, m) => (req.query.get('cursor') && fail ? { status: 500, body: { error: { code: 'internal', message: 'boom' } } } : list.reply(req, m)),
    };
    const { user } = at('#/evals', [flaky]);
    await runRow('run-050');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    // The footer says the server's message and offers Try again in place of the button; the rows stay.
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(runIds()).toHaveLength(50);
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await runRow('run-100');
    expect(screen.queryByText('boom')).toBeNull();
  });

  it('says why a run failed or stopped in words under Result, and nothing after its id', async () => {
    const reason = 'scorer exact: type exact is not built in this version';
    // A run that failed has a verdict too, an undecided one: the row says why it failed, not "Undecided".
    const failed = { ...runs['run-q1'], id: 'run-f1', status: 'failed', stop_reason: reason, summary: null, verdict: verdict('undecided', { score: null }) };
    const stopped = { ...runs['run-q1'], id: 'run-s1', status: 'stopped', stop_reason: 'cap_reached' };
    const paused = { ...runs['run-q1'], id: 'run-p1', status: 'paused' };
    at('#/evals', [answer('GET', RUNS, { runs: [failed, stopped, paused] })]);
    const row = await runRow('run-f1');
    const icon = within(row).getByRole('img', { name: `Failed: ${reason}` });
    expect(icon.getAttribute('data-tone')).toBe('fail');
    // The words are on the row, read without a hover: the kit's word, then the reason. The red is the mark's:
    // the words are plain text, not a second red thing.
    const why = cell(row, 'Result').querySelector('.rl-why') as HTMLElement;
    expect(cell(row, 'Result').textContent).toBe(`Failed: ${reason}`);
    expect(why.className).toBe('rl-why');
    expect(why.getAttribute('title')).toBe(`Failed: ${reason}`);
    // The run's id stands alone on its line: nothing follows it.
    expect(within(row).getByRole('link', { name: 'run-f1' }).textContent).toBe('run-f1');
    expect(within(row).getByRole('rowheader').querySelector('.dtbl-after, .rl-why')).toBeNull();
    const s1 = await runRow('run-s1');
    expect(within(s1).getByRole('img', { name: 'Stopped: cap_reached' }).getAttribute('data-tone')).toBe('warn');
    expect(cell(s1, 'Result').textContent).toBe('Stopped: cap_reached');
    const p1 = await runRow('run-p1');
    expect(within(p1).getByRole('img', { name: 'Paused' }).getAttribute('data-tone')).toBe('off');
    expect(cell(p1, 'Result').textContent).toBe('Paused');
    expect(document.querySelector('.rl-why.chip')).toBeNull();
  });

  it("gives a phone's card fixed lines: the suite and the result, the operation and the start, then the labelled values", async () => {
    onPhone();
    const reason = 'scorer exact: type exact is not built in this version';
    const operation = 'support.reply';
    const failed = { ...runs['run-q1'], id: 'run-f1', operation, status: 'failed', stop_reason: reason, verdict: verdict('undecided') };
    const list = [
      failed,
      { ...runs['run-q2'], operation, verdict: verdict('passed') },
      { ...runs['run-q1'], operation, verdict: verdict('undecided', { against: 'none' }) },
      { ...runs['run-imp-1'], verdict: headlineVerdict(runVerdicts['run-imp-1']) },
      runs['run-cal-t4'],
    ];
    at('#/evals', [answer('GET', RUNS, { runs: list })]);
    await waitFor(() => expect(runsTable().querySelectorAll('.dtbl-row')).toHaveLength(5));
    // The cards are in the order of their starts: each is found by the id its last line says.
    const cardOf = (id: string) => [...runsTable().querySelectorAll<HTMLElement>('.dtbl-row')].find((r) => [...r.querySelectorAll('td.mono .dtbl-v')].some((v) => v.textContent === id))!;
    const [f1, q2, q1, imp, c4] = ['run-f1', 'run-q2', 'run-q1', 'run-imp-1', 'run-cal-t4'].map(cardOf);
    // card reads a card as its lines: the name, the end of its line, the cells of the second line that show no
    // label, then the labelled values in the order drawn, as [label, value].
    const card = (r: HTMLElement) => ({
      name: within(r).getByRole('rowheader').textContent,
      end: r.querySelector('td.dtbl-aside .dtbl-v')!.textContent,
      second: [...r.querySelectorAll<HTMLElement>('td:not(.dtbl-named):not(.dtbl-ic):not(.dtbl-aside):not(.hide-phone):not(.dtbl-nil) > .dtbl-v')].map((v) => v.textContent),
      labelled: [...r.querySelectorAll<HTMLElement>('td.dtbl-named:not(.dtbl-nil)')].map((td) => [td.querySelector('.dtbl-lbl')!.textContent, td.querySelector('.dtbl-v')!.textContent]),
    });
    const took = (id: string) => duration(Date.parse(runs[id].finished_at!) - Date.parse(runs[id].created_at));
    const at0 = (id: string) => utcTime(runs[id].created_at, false);
    // A finished run: its suite and its result, the operation it tested and when it started, then what it cost,
    // how long it took and its id, each after its label on a line of the kit's grid (no cell rides inline).
    expect(card(q2)).toEqual({
      name: 'support-quality', end: 'Passed0.970 · 1 case failed', second: ['support.reply', at0('run-q2')],
      labelled: [['Cost', oneCost(runs['run-q2'].spent_usd)], ['Duration', took('run-q2')], ['Run', 'run-q2']],
    });
    expect(q2.querySelector('.dtbl-inl')).toBeNull();
    // The card opens the run, and the operation's chip is its own link.
    expect(within(q2).getByRole('rowheader').querySelector('a')!.getAttribute('href')).toBe('#/evals/runs/run-q2');
    expect(within(q2).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    // An undecided one says why on a line of its own: the first line has no room for it.
    expect(card(q1)).toEqual({
      name: 'support-quality', end: 'Undecided0.970', second: ['support.reply', at0('run-q1')],
      labelled: [['Why', 'no baseline'], ['Cost', oneCost(runs['run-q1'].spent_usd)], ['Duration', took('run-q1')], ['Run', 'run-q1']],
    });
    // A run that did not end has no result: the line's end is left out, and Status says why, once, whole.
    expect(card(f1).labelled).toEqual([['Status', `Failed: ${reason}`], ['Cost', oneCost(runs['run-q1'].spent_usd)], ['Duration', took('run-q1')], ['Run', 'run-f1']]);
    expect(f1.querySelector('td.dtbl-aside')!.className).toContain('dtbl-nil');
    expect(f1.querySelectorAll('.rl-why')).toHaveLength(1);
    expect(f1.querySelector('.rl-why')!.className).toContain('whole');
    // A run with no suite is named by what it is, and a line with nothing to say is left out whole: an imported
    // run has no operation, no cost and no duration, and says the id it has in its own tool.
    expect(card(imp)).toEqual({
      name: 'Imported from promptfoo', end: 'Undecided0.600', second: [at0('run-imp-1')],
      labelled: [['Why', 'imported'], ['Source', 'eval-demo-0001'], ['Run', 'run-imp-1']],
    });
    expect(card(c4).name).toBe('Calibration');
    expect(card(c4).second).toEqual([at0('run-cal-t4')]);
  });

  it('says when the runs cannot be read', async () => {
    at('#/evals', [answer('GET', RUNS, { error: { code: 'internal', message: 'boom' } }, 500)]);
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('has one toolbar: the range, the search, the filters as chips, the columns menu and the row height', async () => {
    const { calls, user } = at('#/evals?status=done&kind=run');
    await runRow('run-q2');
    const bar = screen.getByRole('toolbar', { name: 'Runs' });
    expect(within(bar).getByRole('button', { name: 'Remove filter: Status is Done' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Time range: All time' })).toBeTruthy();
    expect(within(bar).getByRole('textbox', { name: 'Search runs' })).toBeTruthy();
    const asked = listCalls(calls).length;
    await user.click(within(bar).getByRole('button', { name: 'Remove filter: Kind is Eval or Pairwise' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals?status=done'));
    await runRow('run-q2');
    // The server is asked again, without the filter that went.
    expect(listCalls(calls).length).toBeGreaterThan(asked);
    expect([listCalls(calls).at(-1)!.query.get('status'), listCalls(calls).at(-1)!.query.get('kind')]).toEqual(['done', null]);
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    await user.click(within(bar).getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Kind' }));
    expect(runHeaders()).not.toContain('Kind');
    expect(localStorage.getItem('bobr-cols:eval-runs')).toContain('kind');
  });

  it('draws a run as a row that opens it, the id in the code font, and counts the runs', async () => {
    at('#/evals');
    const row = await runRow('run-q2');
    const title = within(row).getByRole('rowheader');
    expect(title.className).toContain('mono');
    expect(title.querySelector('a')!.getAttribute('href')).toBe('#/evals/runs/run-q2');
    // Every run is here, so the footer counts them; the server gives no total.
    expect(screen.getByText('9 runs')).toBeTruthy();
  });

  it('lists no suites: they have a tab of their own', async () => {
    const { calls } = at('#/evals');
    await screen.findByRole('link', { name: 'run-q2' });
    expect(screen.queryByText('Suites', { selector: '.card-h h2' })).toBeNull();
    expect(screen.queryByRole('table', { name: 'Suites' })).toBeNull();
    // The suites are read once, for the count on their tab and the values the Suite and Operation filters offer,
    // and none of their runs.
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/objects/suite')).toHaveLength(1));
    expect(listCalls(calls).every((c) => c.query.get('suite') === null)).toBe(true);
  });

  it('puts the runs under their day, newest day first', async () => {
    at('#/evals');
    await runRow('run-q2');
    const now = new Date();
    const want = [...new Set(['run-q3', 'run-q2', 'run-imp-1', 'run-pair-1', 'run-q1', 'run-smoke-1', 'run-q0', 'run-cal-t4', 'run-cal-h3']
      .map((id) => dayOf(runs[id].created_at, now)))];
    expect(days()).toEqual(want);
    expect(days()[0]).toMatch(/^(Today|Yesterday), /);
    // The list is in the order of time, and its header says so.
    const head = within(runsTable()).getByRole('columnheader', { name: STARTED });
    expect(head.getAttribute('aria-sort')).toBe('descending');
  });

  it('orders the loaded runs by a press on Cost or Started, in the address, each row then with its date', async () => {
    const { calls, user } = at('#/evals');
    await runRow('run-q2');
    const asked = listCalls(calls).length;
    await user.click(within(runsTable()).getByRole('button', { name: 'Cost' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals?order=cost.desc'));
    const byCost = Object.values(runs).filter((r) => runIds().includes(r.id)).sort((a, b) => b.spent_usd - a.spent_usd).map((r) => r.id);
    expect(runIds().slice(0, 3)).toEqual(byCost.slice(0, 3));
    // Out of the order of time no row is under a day, so each says its date.
    expect(days()).toEqual([]);
    expect(cell(await runRow('run-q2'), STARTED).textContent).toBe(utcStamp(runs['run-q2'].created_at));
    // The first press on Started is the list's own order again, and the address drops the order; the next is oldest first.
    await user.click(within(runsTable()).getByRole('button', { name: STARTED }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals'));
    expect(runIds()[0]).toBe('run-q3');
    await user.click(within(runsTable()).getByRole('button', { name: STARTED }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals?order=started.asc'));
    expect(runIds().at(-1)).toBe('run-q3');
    expect(days().at(-1)).toBe(dayOf(runs['run-q3'].created_at, new Date()));
    // The order is the page's own: the server was not asked again.
    expect(listCalls(calls)).toHaveLength(asked);
  });

  // An imported run's 0 means its tool recorded no cost: its cell is a dash, and it is no $0.00 run.
  it('keeps the runs with no recorded cost after every cost, whichever way Cost is ordered', async () => {
    const [real, imported] = [runs['run-q2'], runs['run-imp-1']];
    const list: RunListItem[] = [
      { ...imported, id: 'run-imp-a' },
      { ...real, id: 'run-free', spent_usd: 0 },
      { ...real, id: 'run-dear', spent_usd: 0.5 },
      { ...imported, id: 'run-imp-b' },
      { ...imported, id: 'run-imp-paid', spent_usd: 0.25 },
      { ...real, id: 'run-cheap', spent_usd: 0.01 },
    ];
    const { user } = at('#/evals?order=cost.desc', [paged(list)]);
    expect(cell(await runRow('run-imp-a'), 'Cost').textContent).toBe(NONE);
    expect(cell(await runRow('run-free'), 'Cost').textContent).toBe('$0.0000');
    // Highest first: the free run is the last of the costs, and the two with none come after it.
    expect(runIds()).toEqual(['run-dear', 'run-imp-paid', 'run-cheap', 'run-free', 'run-imp-a', 'run-imp-b']);
    await user.click(within(runsTable()).getByRole('button', { name: 'Cost' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals?order=cost.asc'));
    // Lowest first: the free run leads, and the two with none are still at the end, in the order they had.
    expect(runIds()).toEqual(['run-free', 'run-cheap', 'run-imp-paid', 'run-dear', 'run-imp-a', 'run-imp-b']);
  });

  it('narrows the runs to a range picked in the toolbar, kept in the address beside the filter', async () => {
    const { calls, user } = at('#/evals?status=done');
    await runRow('run-q2');
    await user.click(screen.getByRole('button', { name: 'Time range: All time' }));
    await user.click(screen.getByRole('menuitemradio', { name: 'Last 24 hours' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals?status=done&range=24h'));
    // run-q2 started 5 hours ago; every other done run is older than a day.
    await waitFor(() => expect(runIds()).toEqual(['run-q2']));
    expect(screen.getByRole('button', { name: 'Time range: Last 24 hours' })).toBeTruthy();
    expect(counted()).toBe('1 run');
    // The server takes no dates: the range is the page's own, and the filter is sent as before.
    expect(listCalls(calls).every((c) => c.query.get('range') === null)).toBe(true);
    expect(filteredCalls(calls, 'status').map((c) => c.query.get('status'))).toEqual(['done']);
    // A change of the filter keeps the range.
    await user.click(chip('Status is Done')!);
    await waitFor(() => expect(window.location.hash).toBe('#/evals?range=24h'));
    await waitFor(() => expect(runIds()).toEqual(['run-q3', 'run-q2']));
  });

  it('stops Load more at the start of the range, and says so when the range holds no run', async () => {
    // Every one of these runs started 50 hours ago: none in the last 24 hours, all in the last 7 days.
    const { user } = at('#/evals?range=24h', [paged(many)]);
    const none = (await screen.findByText('No runs match')).closest('.empty') as HTMLElement;
    expect(within(none).getByText('Nothing matches in the last 24 hours.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    // The toolbar stays: its range is why the list is empty.
    expect(screen.getByRole('toolbar', { name: 'Runs' })).toBeTruthy();
    await user.click(within(none).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals'));
    await runRow('run-050');
    cleanup();
    at('#/evals?range=7d', [paged(many)]);
    await runRow('run-050');
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
    expect(counted()).toBe('50 loaded');
  });

  it("says what the search looks in behind its info button, as every list's search does", async () => {
    const { user } = at('#/evals');
    await runRow('run-q2');
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    const help = screen.getByRole('dialog', { name: 'Search help' });
    // Plain words only: the typed filters of the other lists are Add filter's here, so the panel names none.
    expect(help.textContent).toContain('Runs with the word in their id, suite, operation, kind, result, status or stop reason');
    expect(help.textContent).not.toContain('key:value');
  });

  it('searches the loaded runs as the words are typed, in the address, and counts what it found', async () => {
    const { calls, user } = at('#/evals');
    await runRow('run-q2');
    const asked = listCalls(calls).length;
    await user.type(searchBox(), 'smoke');
    await waitFor(() => expect(runIds()).toEqual(['run-smoke-1']));
    expect(window.location.hash).toBe('#/evals?q=smoke');
    expect(counted()).toBe('1 of 9 runs');
    // The server takes no text: it is not asked again.
    expect(listCalls(calls)).toHaveLength(asked);
    // A kind and a status are found by the words the list shows.
    await user.clear(searchBox());
    await user.type(searchBox(), 'pairwise');
    await waitFor(() => expect(runIds()).toEqual(['run-pair-1']));
    await user.clear(searchBox());
    await user.type(searchBox(), 'running');
    await waitFor(() => expect(runIds()).toEqual(['run-q3']));
    await user.clear(searchBox());
    await waitFor(() => expect(runIds()).toHaveLength(9));
    expect(window.location.hash).toBe('#/evals');
  });

  it('reads a search from the address, says when nothing matches, and clears it', async () => {
    const { user } = at('#/evals?q=nothing-like-it');
    const none = (await screen.findByText('No runs match')).closest('.empty') as HTMLElement;
    expect(searchBox().value).toBe('nothing-like-it');
    await user.click(within(none).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/evals'));
    await waitFor(() => expect(runIds()).toHaveLength(9));
    expect(searchBox().value).toBe('');
  });

  it('undoes a whole search with one Back', async () => {
    const { user } = at('#/evals?status=done');
    await runRow('run-q2');
    await user.type(searchBox(), 'smoke{Enter}');
    await waitFor(() => expect(window.location.hash).toBe('#/evals?status=done&q=smoke'));
    act(() => history.back());
    await waitFor(() => expect(window.location.hash).toBe('#/evals?status=done'));
    await waitFor(() => expect(searchBox().value).toBe(''));
  });

  it('says how many runs a search looked in while older ones are not loaded, and loads more from an empty answer', async () => {
    const { user } = at('#/evals?q=run-00', [paged(many)]);
    await runRow('run-009');
    // Nine of the 50 loaded match; the footer says the 50 are what was looked in, and Load more stays.
    expect(runIds()).toHaveLength(9);
    expect(counted()).toBe('9 of 50 runs loaded');
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
    cleanup();
    at('#/evals?q=run-07', [paged(many)]);
    const none = (await screen.findByText('No match in the 50 runs loaded')).closest('.empty') as HTMLElement;
    expect(none.textContent).toContain('The search looks in the runs loaded so far.');
    // One button and one quiet link.
    expect([...none.querySelectorAll('.empty-a > *')].map((a) => a.textContent)).toEqual(['Search older rows', 'Clear filters']);
    expect(none.querySelectorAll('button')).toHaveLength(1);
    expect(within(none).getByRole('link', { name: 'Clear filters' }).getAttribute('href')).toBe('#/evals');
    await user.click(within(none).getByRole('button', { name: 'Search older rows' }));
    await runRow('run-070');
    expect(runIds()).toHaveLength(10);
    expect(counted()).toBe('10 of 100 runs loaded');
  });
});

// candidateRow is a candidate's row of a run's Candidates table, found by its name; candidateCell is its value under header.
const candidateRow = async (name: string) =>
  within(await screen.findByRole('table', { name: 'Candidates' })).getByRole('rowheader', { name }).closest('tr') as HTMLElement;
function candidateCell(row: HTMLElement, header: string): HTMLElement {
  const heads = within(row.closest('table') as HTMLElement).getAllByRole('columnheader').map((h) => h.textContent);
  return row.children[heads.indexOf(header)].querySelector('.dtbl-v') as HTMLElement;
}

describe('a run', () => {
  it("shows a run's candidates with score, interval, code score, cost and grader errors", async () => {
    at('#/evals/runs/run-q1');
    const row = await candidateRow('variant:default');
    expect(within(row.closest('table') as HTMLElement).getAllByRole('columnheader').map((h) => h.textContent))
      .toEqual(['Candidate', 'Score', 'Passed', 'Notes', 'Cost', 'Latency']);
    expect(within(row).getByText('0.939')).toBeTruthy();
    expect(within(row).getByText('between 0.804 and 0.983').getAttribute('title')).toBe('[0.804, 0.983]');
    expect(within(row).getByText('31 of 33 passed')).toBeTruthy();
    expect(within(row).getByText('code 1.000, 0.898 to 1.000')).toBeTruthy();
    expect(within(row).getByText('1 grader error').getAttribute('data-tone')).toBe('warn');
    expect(candidateCell(row, 'Notes').textContent).toBe('1 grader error');
    expect(candidateCell(row, 'Cost').textContent).toBe('$0.0712');
    expect(candidateCell(row, 'Latency').textContent).toBe('p50 820\u00a0ms · p95 1.4\u00a0s');
    expect(screen.getByText('Cost', { selector: '.rt-props dt' }).nextElementSibling!.textContent).toBe(`$0.0712 of ${money(1)}`);
  });

  it("writes the candidates' costs with one precision, so their digits line up down the column", async () => {
    const run = runs['run-q1'];
    const side = run.summary!.candidates[0];
    const summary = { ...run.summary!, candidates: [{ ...side, cost_usd: 0.03 }, { ...side, candidate: 'variant:brief', cost_usd: 0.0042 }] };
    at('#/evals/runs/run-q1', [answer('GET', '/admin/v1/eval/runs/run-q1', { ...run, summary })]);
    expect(candidateCell(await candidateRow('variant:default'), 'Cost').textContent).toBe('$0.0300');
    expect(candidateCell(await candidateRow('variant:brief'), 'Cost').textContent).toBe('$0.0042');
  });

  it('leaves The numbers out while a run is running and has nothing to show there', async () => {
    at('#/evals/runs/run-q3');
    await screen.findByRole('region', { name: 'Result' });
    expect(screen.queryByRole('heading', { name: 'The numbers' })).toBeNull();
    expect(screen.queryByText(/^No summary yet/)).toBeNull();
  });

  it('links a pairwise judge in the diff to its page', async () => {
    at('#/evals/runs/run-pair-1');
    await waitFor(() => expect(document.querySelector('.ev-pw a.ent')?.getAttribute('href')).toBe('#/judges/helpful-pair'));
  });

  it('shows the paired diff and its flips', async () => {
    at('#/evals/runs/run-q2');
    const lead = (await screen.findByText('code checks, which the result reads')).closest('.ev-dl') as HTMLElement;
    // A diff that rounds to nothing has no sign, as the kit's delta writes a change.
    expect(within(lead).getByText('0.000')).toBeTruthy();
    expect(within(lead).getByText('between 0.000 and 0.000')).toBeTruthy();
    expect(within(lead).getByText('on 33 cases')).toBeTruthy();
    const card = lead.closest('.card') as HTMLElement;
    expect(within(card).getAllByText('No clear difference').map((e) => e.getAttribute('data-tone'))).toEqual(['none', 'none']);
    expect(within(card).getByText('All checks, not counted: +0.030, between \u22120.061 and 0.121, on 33 cases')).toBeTruthy();
    expect(within(card).getByText('Flips on all checks')).toBeTruthy();
    for (const c of ['c12', 'c14', 'c18']) {
      expect(within(card).getByRole('link', { name: c }).getAttribute('href')).toBe(`#/evals/runs/run-q2?case=${c}`);
    }
    expect(within(card).getAllByText('variant:concise passes')).toHaveLength(2);
    expect(within(card).getByText('variant:default passes')).toBeTruthy();
  });

  it('counts held-out flips it does not list', async () => {
    const d = { ...runs['run-q2'].summary!.diffs![0], holdout_flips: 2 };
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/diff', { diffs: [d], pairwise: [] })]);
    expect(await screen.findByText('2 held-out flips')).toBeTruthy();
  });

  it('marks a worse diff', async () => {
    const d = { ...runs['run-q2'].summary!.diffs![0], diff: -0.2, low: -0.3, high: -0.1 };
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/diff', { diffs: [d], pairwise: [] })]);
    expect((await screen.findByText('Worse')).getAttribute('data-tone')).toBe('fail');
    // A real minus sign, not the hyphen a keyboard types.
    expect(screen.getByText('\u22120.200')).toBeTruthy();
  });

  it('reads no gate for a run without a baseline', async () => {
    const { calls } = at('#/evals/runs/run-q1');
    await candidateRow('variant:default');
    await screen.findByRole('table', { name: 'Cases' });
    expect(screen.queryByRole('heading', { name: 'Gate' })).toBeNull();
    expect(calls.some((c) => c.path.endsWith('/gate'))).toBe(false);
  });

  it("opens a judge's calibration run and its cases, which the judges' pages link", async () => {
    at('#/evals/runs/run-cal-t4?case=x-t02');
    const panel = await screen.findByRole('region', { name: 'Case x-t02' });
    expect(await within(panel).findByText('Short and factual, with nothing unkind in it.')).toBeTruthy();
    expect(within(panel).getByText('Can I pay by bank transfer?')).toBeTruthy();
    expect(within(panel).getByText('Bank transfer is not offered.')).toBeTruthy();
    expect(within(panel).getAllByText('neutral').length).toBeGreaterThan(0);
  });

  it('marks an imported run', async () => {
    at('#/evals/runs/run-imp-1');
    expect(await screen.findByText(/Imported from promptfoo \(eval-demo-0001\)/)).toBeTruthy();
    expect(screen.getByText(/never decide a gate/)).toBeTruthy();
  });

  it("shows an imported run's unrecorded cost and latency as not recorded", async () => {
    at('#/evals/runs/run-imp-1');
    const row = await candidateRow('bobr:small-1');
    // Not recorded is the table's own dash for no value, under the column's name: never a hyphen, and nothing in a tooltip.
    for (const header of ['Cost', 'Latency']) {
      const cell = candidateCell(row, header);
      expect(cell.textContent).toBe(NONE);
      expect(cell.querySelector('.none')).toBeTruthy();
      expect(cell.closest('td')!.querySelector('[title]')).toBeNull();
    }
    expect(row.textContent).not.toContain('$0.00');
    expect(row.textContent).not.toContain('0 ms');
  });

  it("shows an imported run's recorded cost", async () => {
    const imp = runs['run-imp-1'];
    const summary = { ...imp.summary!, candidates: imp.summary!.candidates.map((c) => ({ ...c, cost_usd: 0.25, latency_p50_ms: 300, latency_p95_ms: 900 })) };
    at('#/evals/runs/run-imp-1', [answer('GET', '/admin/v1/eval/runs/run-imp-1', { ...imp, summary })]);
    const row = await candidateRow('bobr:small-1');
    expect(within(row).getByText('$0.2500')).toBeTruthy();
    expect(within(row).getByText('p50 300 ms · p95 900 ms')).toBeTruthy();
  });

  it('shows a pairwise summary', async () => {
    at('#/evals/runs/run-pair-1');
    const ties = await screen.findByText('34 ties');
    const line = ties.closest('.ev-pw') as HTMLElement;
    expect(within(line).getByText('100%')).toBeTruthy();
    expect(within(line).getByText('helpful-pair')).toBeTruthy();
    expect(within(line).getByText('model:small-2 vs variant:default')).toBeTruthy();
  });

  it('says when the run does not exist', async () => {
    at('#/evals/runs/missing');
    const none = (await screen.findByText('No run missing')).closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-i')).toBeTruthy();
    expect(screen.getByText('No run of this project has this id.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All evals' }).getAttribute('href')).toBe('#/evals');
  });

  it('keeps the sidebar entry', async () => {
    const current = () => within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Evals' });
    at('#/evals');
    await screen.findByRole('link', { name: 'run-q2' });
    expect(current().getAttribute('aria-current')).toBe('page');
  });

  it('keeps the sidebar entry on a run', async () => {
    at('#/evals/runs/run-q1');
    await candidateRow('variant:default');
    const link = within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Evals' });
    expect(link.getAttribute('aria-current')).toBe('page');
  });
});

describe("a run's cost", () => {
  it('is the cost chip with its icon, also tinted for a run that stopped on its spend', () => {
    const chip = (run: Parameters<typeof RunCost>[0]['run']) => {
      const { container } = render(<RunCost run={run} />);
      const c = container.querySelector('.chip') as HTMLElement;
      cleanup();
      return [c.className, c.textContent, c.querySelectorAll('svg').length, c.getAttribute('title')];
    };
    expect(chip({ status: 'done', stop_reason: '', spent_usd: 0.03 })).toEqual(['chip', '$0.0300', 1, null]);
    expect(chip({ status: 'failed', stop_reason: 'budget', spent_usd: 0.03 })).toEqual(['chip fail', '$0.0300', 1, 'The run stopped on its spend cap']);
    expect(chip({ status: 'paused', stop_reason: 'daily_cap', spent_usd: 1.5 })).toEqual(['chip warn', '$1.50', 1, 'The run stopped on its spend cap']);
  });
});
