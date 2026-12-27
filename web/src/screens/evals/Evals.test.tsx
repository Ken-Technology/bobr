// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { ago, money, NONE, utcStamp } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { RunVerdict } from './evals';
import { calibrationRoute, fixtures, listRuns, runs } from './fixtures';
import { runVerdicts } from './fixtures.verdicts';
import type { RunListItem } from './runs';
import { headlineVerdict } from './verdicts';

// at puts routes before the screen's fixtures, so they answer first; the judges' calibrations come last.
const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });

const RUNS = '/admin/v1/eval/runs';
// READER signs in with the read role: the demo's own session has the admin role.
const READER: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
const runsTable = () => screen.getByRole('table', { name: 'Runs' });
// runIds is the runs shown, by their titles; none while no table is drawn.
const runIds = () => (screen.queryByRole('table', { name: 'Runs' }) ? within(runsTable()).getAllByRole('rowheader').map((h) => h.textContent) : []);
const runHeaders = () => within(runsTable()).getAllByRole('columnheader').map((h) => h.textContent ?? '');
// runRow is a run's row, found by the link its id is.
const runRow = async (id: string) => (await screen.findByRole('link', { name: id })).closest('tr') as HTMLElement;
// cell is a row's value under header, without the label a phone card shows.
function cell(row: HTMLElement, header: string): HTMLElement {
  const c = row.children[runHeaders().indexOf(header)] as HTMLElement;
  return (c.querySelector('.dtbl-v') ?? c) as HTMLElement;
}
const listCalls = (calls: ApiRequest[]) => calls.filter((c) => c.path === RUNS);
type User = ReturnType<typeof at>['user'];
const pick = (dialog: HTMLElement, name: string) => within(dialog).getByRole('combobox', { name }) as HTMLSelectElement;
// addFilter adds one filter through Add filter: a pick from the field's list, or a name typed in.
async function addFilter(user: User, field: string, value: string): Promise<void> {
  await user.click(screen.getByRole('button', { name: 'Add filter' }));
  const dialog = screen.getByRole('dialog', { name: 'Add filter' });
  await user.selectOptions(pick(dialog, 'Field'), field);
  const box = within(dialog).queryByRole('textbox', { name: 'Value' });
  if (box) await user.type(box, `${value}{Enter}`);
  else {
    await user.selectOptions(pick(dialog, 'Value'), value);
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

describe('evals list', () => {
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
    expect(runHeaders()).toEqual(['Status', 'Run', 'Suite', 'Operation', 'Kind', 'Result', 'Cost', 'Started']);
    expect(runIds()).toEqual(['run-q3', 'run-q2', 'run-imp-1', 'run-pair-1', 'run-q1', 'run-smoke-1', 'run-q0', 'run-cal-t4', 'run-cal-h3']);
    expect(listCalls(calls)[0].query.get('limit')).toBe('50');
    expect(screen.queryByRole('button', { name: 'Show older runs' })).toBeNull();
  });

  it("says each run's suite, operation, kind, cost, start and status", async () => {
    at('#/evals');
    const q2 = await runRow('run-q2');
    expect(within(q2).getByRole('link', { name: 'run-q2' }).getAttribute('href')).toBe('#/evals/runs/run-q2');
    expect(within(cell(q2, 'Suite')).getByRole('link', { name: 'support-quality' }).getAttribute('href')).toBe('#/evals?suite=support-quality');
    expect(within(cell(q2, 'Operation')).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(cell(q2, 'Kind').textContent).toBe('Eval');
    expect(cell(q2, 'Cost').textContent).toBe(money(0.1364));
    expect(cell(q2, 'Started').textContent).toBe(ago(runs['run-q2'].created_at));
    expect(cell(q2, 'Started').querySelector('[title]')!.getAttribute('title')).toBe(`${utcStamp(runs['run-q2'].created_at)} UTC`);
    expect(within(q2).getByRole('img', { name: 'Done' }).getAttribute('data-tone')).toBe('ok');
    expect(within(q2).queryByText('done')).toBeNull();
    expect(within(await runRow('run-q3')).getByRole('img', { name: 'Running' }).getAttribute('data-tone')).toBe('run');
    expect(cell(q2, 'Cost').querySelector('.chip')).toBeTruthy();
    expect(within(cell(q2, 'Suite')).getByRole('link', { name: 'support-quality' }).className).toContain('chip');
    expect(within(cell(q2, 'Operation')).getByRole('link', { name: 'support.reply' }).className).toContain('chip');
    expect(cell(await runRow('run-q0'), 'Kind').textContent).toBe('Rescore');
    expect(cell(await runRow('run-pair-1'), 'Kind').textContent).toBe('Pairwise');
    const imp = await runRow('run-imp-1');
    expect(cell(imp, 'Kind').textContent).toBe('Imported from promptfoo');
    expect(cell(imp, 'Suite').textContent).toBe('eval-demo-0001');
    expect(cell(imp, 'Operation').textContent).toBe(NONE);
    // An imported run's 0 means its tool recorded no cost.
    expect(cell(imp, 'Cost').textContent).toBe(NONE);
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
    const words = await Promise.all(['run-a', 'run-b', 'run-c', 'run-d'].map(async (id) => cell(await runRow(id), 'Result').textContent));
    expect(words).toEqual(['Passed', 'Failed', 'Undecided', NONE]);
    expect(cell(await runRow('run-a'), 'Result').querySelector('.rl-res')!.getAttribute('title')).toBe(verdict('passed').sentence);
    // A chip in the verdict's tone, not a second status mark.
    expect(cell(await runRow('run-b'), 'Result').querySelector('.chip.fail')).toBeTruthy();
    expect(cell(await runRow('run-b'), 'Result').querySelector('[role="img"]')).toBeNull();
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
    expect(listCalls(calls).at(-1)!.query.get('suite')).toBe('support-smoke');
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

  it('offers the fields the server filters by, and refuses a suite name that is none', async () => {
    const { user } = at('#/evals');
    await runRow('run-q2');
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const dialog = screen.getByRole('dialog', { name: 'Add filter' });
    expect([...pick(dialog, 'Field').options].map((o) => o.textContent)).toEqual(['Suite', 'Operation', 'Kind', 'Status']);
    await user.selectOptions(pick(dialog, 'Field'), 'status');
    expect([...pick(dialog, 'Value').options].map((o) => o.textContent)).toEqual(['Running', 'Paused', 'Done', 'Stopped', 'Failed']);
    expect(pick(dialog, 'Value').value).toBe('failed');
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
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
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
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
    await runRow('run-100');
    expect(runIds()).toEqual(many.slice(0, 100).map((r) => r.id));
    expect(screen.getByText('100 loaded')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
    await runRow('run-120');
    expect(runIds()).toHaveLength(120);
    expect(screen.queryByRole('button', { name: 'Show older runs' })).toBeNull();
    expect(screen.getByText('120 runs')).toBeTruthy();
    expect(listCalls(calls).map((c) => c.query.get('cursor'))).toEqual([null, 'run-050', 'run-100']);
    expect(listCalls(calls).every((c) => c.query.get('limit') === '50')).toBe(true);
  });

  it('starts over from the newest runs when the filter changes', async () => {
    const { calls, user } = at('#/evals', [paged(many)]);
    await runRow('run-050');
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
    await runRow('run-100');
    await addFilter(user, 'status', 'done');
    await waitFor(() => expect(window.location.hash).toBe('#/evals?status=done'));
    await waitFor(() => expect(runIds()).toHaveLength(50));
    const last = listCalls(calls).at(-1)!.query;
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
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
    await runRow('run-100');
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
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
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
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
    await user.click(screen.getByRole('button', { name: 'Show older runs' }));
    // The footer says the server's message and offers Try again in place of the button; the rows stay.
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Show older runs' })).toBeNull();
    expect(runIds()).toHaveLength(50);
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await runRow('run-100');
    expect(screen.queryByText('boom')).toBeNull();
  });

  it("keeps a failed run's long status whole in the title", async () => {
    const reason = 'scorer exact: type exact is not built in this version';
    const failed = { ...runs['run-q1'], id: 'run-f1', status: 'failed', stop_reason: reason, summary: null };
    at('#/evals', [answer('GET', RUNS, { runs: [failed] })]);
    const icon = within(await runRow('run-f1')).getByRole('img', { name: `Failed: ${reason}` });
    expect(icon.getAttribute('data-tone')).toBe('fail');
    expect(icon.getAttribute('title')).toBe(`Failed: ${reason}`);
  });

  it('says when the runs cannot be read', async () => {
    at('#/evals', [answer('GET', RUNS, { error: { code: 'internal', message: 'boom' } }, 500)]);
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('has one toolbar: the filters as chips, the columns menu and the row height, and no text box', async () => {
    const { calls, user } = at('#/evals?status=done&kind=run');
    await runRow('run-q2');
    const bar = screen.getByRole('toolbar', { name: 'Runs' });
    expect(within(bar).getByRole('button', { name: 'Remove filter: Status is Done' })).toBeTruthy();
    expect(within(bar).queryByRole('textbox')).toBeNull();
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

  it('draws a run as a row that opens it, the id plain, and counts the runs', async () => {
    at('#/evals');
    const row = await runRow('run-q2');
    const title = within(row).getByRole('rowheader');
    expect(title.querySelector('.mono')).toBeNull();
    expect(title.querySelector('a')!.getAttribute('href')).toBe('#/evals/runs/run-q2');
    // Every run is here, so the footer counts them; the server gives no total.
    expect(screen.getByText('9 runs')).toBeTruthy();
  });

  it('lists no suites: they have a tab of their own', async () => {
    const { calls } = at('#/evals');
    await screen.findByRole('link', { name: 'run-q2' });
    expect(screen.queryByText('Suites', { selector: '.card-h h2' })).toBeNull();
    expect(screen.queryByRole('table', { name: 'Suites' })).toBeNull();
    // The suites are read once, for the count on their tab, and by nothing on this page.
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/objects/suite')).toHaveLength(1));
  });
});

describe('a run', () => {
  it("shows a run's candidates with score, interval, code score, cost and grader errors", async () => {
    at('#/evals/runs/run-q1');
    const name = await screen.findByText('variant:default', { selector: '.ev-cn' });
    const row = name.closest('.ev-cr') as HTMLElement;
    expect(within(row).getByText('0.939')).toBeTruthy();
    expect(within(row).getByText('[0.804, 0.983]')).toBeTruthy();
    expect(within(row).getByText('31 of 33 passed')).toBeTruthy();
    expect(within(row).getByText('code 1.000 [0.898, 1.000]')).toBeTruthy();
    expect(within(row).getByText('1 grader error').className).toContain('warn');
    expect(within(row).getByText(money(0.0712))).toBeTruthy();
    expect(within(row).getByText('p50 820 ms · p95 1.4 s')).toBeTruthy();
    expect(screen.getByText(`${money(0.0712)} of ${money(1)}`)).toBeTruthy();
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
    expect(within(lead).getByText('+0.000')).toBeTruthy();
    expect(within(lead).getByText('[0.000, 0.000]')).toBeTruthy();
    expect(within(lead).getByText('on 33 cases')).toBeTruthy();
    const card = lead.closest('.card') as HTMLElement;
    expect(within(card).getAllByText('no clear difference')).toHaveLength(2);
    expect(within(card).getByText('All checks, not counted: +0.030 [-0.061, 0.121] on 33 cases')).toBeTruthy();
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
    expect((await screen.findByText('worse')).className).toContain('fail');
    expect(screen.getByText('-0.200')).toBeTruthy();
  });

  it('reads no gate for a run without a baseline', async () => {
    const { calls } = at('#/evals/runs/run-q1');
    await screen.findByText('variant:default', { selector: '.ev-cn' });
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
    const row = (await screen.findByText('bobr:small-1', { selector: '.ev-cn' })).closest('.ev-cr') as HTMLElement;
    for (const sel of ['.ev-cc', '.ev-cl']) {
      const cell = row.querySelector(sel) as HTMLElement;
      expect(cell.textContent).toBe('-');
      expect(cell.getAttribute('title')).toBe('Not recorded');
    }
    expect(row.textContent).not.toContain('$0.00');
    expect(row.textContent).not.toContain('0 ms');
  });

  it("shows an imported run's recorded cost", async () => {
    const imp = runs['run-imp-1'];
    const summary = { ...imp.summary!, candidates: imp.summary!.candidates.map((c) => ({ ...c, cost_usd: 0.25, latency_p50_ms: 300, latency_p95_ms: 900 })) };
    at('#/evals/runs/run-imp-1', [answer('GET', '/admin/v1/eval/runs/run-imp-1', { ...imp, summary })]);
    const row = (await screen.findByText('bobr:small-1', { selector: '.ev-cn' })).closest('.ev-cr') as HTMLElement;
    expect(within(row).getByText(money(0.25))).toBeTruthy();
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
    await screen.findByText('variant:default', { selector: '.ev-cn' });
    const link = within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Evals' });
    expect(link.getAttribute('aria-current')).toBe('page');
  });
});
