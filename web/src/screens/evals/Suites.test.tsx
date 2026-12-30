// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { RunVerdict } from './evals';
import { calibrationRoute, fixtures, runs } from './fixtures';
import { checksShort, checksWords } from './Suites';

// at puts routes before the screen's fixtures, so they answer first; the judges' calibrations come last.
const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const reply = (path: string) => fixtures.find((r) => r.path === path)!.reply;
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });
// READER signs in with the read role: the demo's own session has the admin role.
const READER: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const table = () => screen.getByRole('table', { name: 'Suites' });
const headers = () => within(table()).getAllByRole('columnheader').map((h) => h.textContent ?? '');
// names are the suites in the order the table draws them.
const names = () => [...table().querySelectorAll('tbody .su-link')].map((a) => a.textContent);
// findSuite is a suite's row, found by the link its name is.
const findSuite = async (name: string) => (await screen.findByRole('link', { name })).closest('tr') as HTMLElement;
// value is a row's cell under header, without the label a phone card shows.
function value(row: HTMLElement, header: string): HTMLElement {
  const c = row.children[headers().indexOf(header)] as HTMLElement;
  return (c.querySelector('.dtbl-v') ?? c) as HTMLElement;
}
// query is the address's filter: each hash parameter by its key.
const query = () => Object.fromEntries(new URLSearchParams(window.location.hash.split('?')[1] ?? ''));
const search = () => screen.getByRole('textbox', { name: 'Search suites' }) as HTMLInputElement;
// cellOf is a row's whole cell under header, with the classes the table gives it.
const cellOf = (row: HTMLElement, header: string) => row.children[headers().indexOf(header)] as HTMLElement;
// counted is what the list's footer says.
const counted = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;
// Where the empty state sends a person to read what a suite is.
const DOCS = 'https://github.com/Ken-Technology/bobr/blob/main/docs/evals.md#suites-and-scorers';
const HELPFUL = [{ name: 'helpful', type: 'judge', judge: 'helpful' }];
const suite = (name: string, scorers: unknown[] = HELPFUL) => ({
  project: 'demo', kind: 'suite', name, version: 1, updated_at: '2026-11-20T00:00:00Z', updated_by: 'ana@example.com',
  spec: { operation: 'support.reply', dataset: 'support-gold', scorers },
});

describe('checksWords', () => {
  it('counts the checks by kind: a judge or pairwise scorer is a judge check, any other a code check', () => {
    expect(checksWords(undefined)).toBe('No checks');
    expect(checksWords({ scorers: [] })).toBe('No checks');
    expect(checksWords({ scorers: [{ name: 'format', type: 'regex', pattern: '^OK' }] })).toBe('1 check: code');
    expect(checksWords({ scorers: [{ name: 'helpful', type: 'judge', judge: 'helpful' }] })).toBe('1 check: judge');
    expect(checksWords({
      scorers: [{ name: 'a', type: 'regex', pattern: 'x' }, { name: 'b', type: 'exact' }, { name: 'c', type: 'pairwise', judge: 'pair' }],
    })).toBe('3 checks: 2 code, 1 judge');
    expect(checksWords({ scorers: [{ name: 'a', type: 'contains' }, { name: 'b', type: 'json_valid' }] })).toBe('2 checks: 2 code');
  });

  it('says them on one line under the column head: the counts by kind, without the total', () => {
    expect(checksShort(undefined)).toBe('No checks');
    expect(checksShort({ scorers: [{ name: 'format', type: 'regex', pattern: '^OK' }] })).toBe('1 code');
    expect(checksShort({ scorers: [{ name: 'helpful', type: 'judge', judge: 'helpful' }] })).toBe('1 judge');
    expect(checksShort({
      scorers: [{ name: 'a', type: 'regex', pattern: 'x' }, { name: 'b', type: 'exact' }, { name: 'c', type: 'pairwise', judge: 'pair' }],
    })).toBe('2 code, 1 judge');
    expect(checksShort({ scorers: [{ name: 'a', type: 'contains' }, { name: 'b', type: 'json_valid' }] })).toBe('2 code');
  });
});

describe('suites tab', () => {
  it('opens after Runs among the Evals tabs', async () => {
    at('#/suites');
    const tabs = await screen.findByRole('navigation', { name: 'Evals' });
    // A tab's label is its first text; a tab over a list has its count after it ("Suites 3").
    expect(within(tabs).getAllByRole('link').map((a) => a.firstChild!.textContent)).toEqual(['Runs', 'Suites', 'Judges', 'Label queues', 'Datasets']);
    const on = within(tabs).getByRole('link', { name: /^Suites( \d+)?$/ });
    expect(on.getAttribute('href')).toBe('#/suites');
    expect(on.getAttribute('aria-current')).toBe('page');
    const sidebar = within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Evals' });
    expect(sidebar.getAttribute('aria-current')).toBe('page');
  });

  it('heads the table with its columns, the suites by name', async () => {
    at('#/suites');
    await findSuite('support-quality');
    // The first column is the selection's: the base session can change suites (SuitesBulk.test.tsx). The second is
    // the status mark's: its header is read, not drawn (the kit's class for hidden text).
    expect(headers()).toEqual(['Select', 'Status', 'Suite', 'Operation', 'Dataset', 'Checks', 'Last result', 'Trend', 'Judges', '']);
    expect(within(table()).getByRole('columnheader', { name: 'Status' }).querySelector('.sr')).toBeTruthy();
    expect(names()).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
    expect(counted()).toBe('3 suites');
  });

  it("says a suite's operation, dataset and checks, each on one line", async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    const op = within(value(quality, 'Operation')).getByRole('link', { name: 'support.reply' });
    expect(op.getAttribute('href')).toBe('#/operations/support.reply');
    // The operation is its tag, in a column of its own: one small outlined chip, the whole of it the link.
    expect(op.className.split(' ')).toEqual(['chip', 'ol', 'sm']);
    // The dataset is its tag too, the shape a dataset has on a run's page: one record, one shape.
    const data = within(value(quality, 'Dataset')).getByRole('link', { name: 'support-gold' });
    expect(data.getAttribute('href')).toBe('#/datasets/support-gold');
    expect(data.className.split(' ')).toEqual(['chip', 'ol', 'sm']);
    // The checks by kind, never broken: the head says they are checks, and the title keeps the count of them all.
    const checks = value(quality, 'Checks').querySelector('.su-nw') as HTMLElement;
    expect(checks.textContent).toBe('1 code, 1 judge');
    expect(checks.getAttribute('title')).toBe('2 checks: 1 code, 1 judge');
    expect(value(await findSuite('support-smoke'), 'Checks').textContent).toBe('1 code');
    expect(value(await findSuite('support-pairwise'), 'Checks').textContent).toBe('1 judge');
    // One line a row: no cell stacks a second line under its first.
    const css = await cssOf('suites.css');
    expect(css).not.toMatch(/flex-direction:column/);
    expect(css).toMatch(/\.ev-page \.su-res\{[^}]*white-space:nowrap/);
    expect(css).toMatch(/\.ev-page \.su-js\{[^}]*white-space:nowrap/);
  });

  it('links a suite to the runs list filtered to it', async () => {
    at('#/suites');
    const link = await screen.findByRole('link', { name: 'support-quality' });
    expect(link.getAttribute('href')).toBe('#/evals?suite=support-quality');
    // A plain name: the code font is for ids.
    expect(link.className.split(' ')).toEqual(['ent', 'su-link']);
    // A long name ends in an ellipsis on a phone card: the title keeps it whole.
    expect(link.getAttribute('title')).toBe('support-quality');
  });

  it("shows a suite's last result on one line: the verdict's word, the score it read, linking the run", async () => {
    const v: RunVerdict = {
      candidate: 'variant:concise', role: 'candidate', result: 'failed', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 34, score: 0.912, low: 0.8, high: 0.97, min_n: 20, reasons: [],
      sentence: 'variant:concise failed: 0.058 below variant:default, more than the 0.02 the gate allows.',
    };
    at('#/suites', [answer('GET', '/admin/v1/eval/runs', { runs: [{ ...runs['run-q3'] }, { ...runs['run-q2'], verdict: v }] })]);
    const row = await findSuite('support-quality');
    // The verdict is the row's status mark, and the cell says its word beside the score, read without a hover.
    const mark = await within(row).findByRole('img', { name: 'Failed' });
    expect(mark.getAttribute('data-tone')).toBe('fail');
    expect(mark.closest('td')!.className).toContain('dtbl-ic');
    const last = value(row, 'Last result');
    const link = within(last).getByRole('link');
    // The result is the part the runs list draws: the word, then the score and its range in words, with the
    // bracket form a report prints on hover.
    expect([...link.querySelectorAll('.resw-w, .resw-d > *')].map((c) => c.textContent)).toEqual(['Failed', '0.912', 'between 0.800 and 0.970']);
    expect(link.querySelector('.resw')!.classList.contains('quiet')).toBe(false);
    expect(link.querySelector('.su-ri')!.getAttribute('title')).toBe('[0.800, 0.970]');
    expect(link.getAttribute('href')).toBe('#/evals/runs/run-q2');
    // The sentence names the candidate: it is the link's title, and the run page's lead.
    expect(link.getAttribute('title')).toBe(v.sentence);
  });

  it('shows the score alone for a run listed without a verdict', async () => {
    at('#/suites', [answer('GET', '/admin/v1/eval/runs', { runs: [runs['run-q2']] })]);
    const last = value(await findSuite('support-quality'), 'Last result');
    expect(await within(last).findByText('0.970', { selector: '.su-res b' })).toBeTruthy();
    expect(within(last).getByText('between 0.847 and 0.995').getAttribute('title')).toBe('[0.847, 0.995]');
    expect(within(last).queryByText(/^(Passed|Failed|Undecided)$/)).toBeNull();
    expect(within(last).queryByText('code checks')).toBeNull();
    expect(within(await findSuite('support-quality')).getByRole('img', { name: 'No verdict' }).getAttribute('data-tone')).toBe('none');
  });

  it('leads each row with its last result as a status mark, named by the word its cell says', async () => {
    at('#/suites');
    const mark = async (name: string, word: string) => within(await findSuite(name)).findByRole('img', { name: word });
    expect((await mark('support-quality', 'Passed')).getAttribute('data-tone')).toBe('ok');
    // An undecided result is neither a warning nor stale: the kit's neutral mark, not the amber dash.
    expect((await mark('support-smoke', 'Undecided')).getAttribute('data-tone')).toBe('none');
    expect((await mark('support-pairwise', 'Undecided')).getAttribute('data-tone')).toBe('none');
    expect((await mark('support-smoke', 'Undecided')).className).toBe('si');
    // The word is the kit's, as text in the cell: no pill and no second mark. Undecided stands back.
    expect(table().querySelector('.pill.green, .pill.red, .pill.amber')).toBeNull();
    const word = async (name: string) => value(await findSuite(name), 'Last result').querySelector('.resw-w')?.textContent;
    expect([await word('support-quality'), await word('support-smoke'), await word('support-pairwise')]).toEqual(['Passed', 'Undecided', 'Undecided']);
    const quiet = async (name: string) => value(await findSuite(name), 'Last result').querySelector('.resw')!.classList.contains('quiet');
    expect([await quiet('support-quality'), await quiet('support-smoke')]).toEqual([false, true]);
    expect(value(await findSuite('support-quality'), 'Last result').querySelector('[role="img"]')).toBeNull();
    // run-q2's score is the code checks' alone, and the cell says so.
    expect(within(value(await findSuite('support-quality'), 'Last result')).getByText('code checks')).toBeTruthy();
    expect(within(value(await findSuite('support-smoke'), 'Last result')).queryByText('code checks')).toBeNull();
    cleanup();
    at('#/suites', [answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    expect((await mark('support-smoke', 'No runs yet')).getAttribute('data-tone')).toBe('none');
    // The cell still says it in words.
    expect(within(value(await findSuite('support-smoke'), 'Last result')).getByText('No runs yet')).toBeTruthy();
  });

  it('docks the bar of the ticked rows under the list', async () => {
    const { user } = at('#/suites');
    await user.click(await screen.findByRole('checkbox', { name: /^Select support-quality/ }));
    const bar = screen.getByRole('group', { name: 'Selected suites' });
    // The list's box comes right before the bar: nothing of the page sits between the list and its actions.
    expect(bar.previousElementSibling?.classList.contains('lbody')).toBe(true);
    // The kit docks it (BulkBar's dock): it keeps its height in the page's column, with its line at its top.
    expect(bar.className.split(' ')).toEqual(['bulk-bar', 'foot']);
    expect(await cssOf('suites.css')).not.toContain('bulk-bar');
  });

  it('reads no gate: the verdict is the result', async () => {
    const { calls } = at('#/suites');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelector('svg.su-trend')).toBeTruthy());
    expect(calls.some((c) => c.path.endsWith('/gate'))).toBe(false);
    expect(screen.queryByText('No gate yet')).toBeNull();
  });

  it("reads a suite's runs once for its last result and its trend", async () => {
    const { calls } = at('#/suites');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelector('svg.su-trend')).toBeTruthy());
    const reads = calls.filter((c) => c.path === '/admin/v1/eval/runs' && c.query.get('suite') === 'support-quality');
    expect(reads).toHaveLength(1);
    expect(reads[0].query.get('limit')).toBe('20');
  });

  it('draws the trend of done runs as one line, on the score their result reads, a dot on the latest', async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelector('svg.su-trend')).toBeTruthy());
    const svg = quality.querySelector('svg.su-trend') as SVGElement;
    // One point a run, oldest left, and no stick per run.
    const xs = svg.querySelector('polyline')!.getAttribute('points')!.split(' ').map((pt) => Number(pt.split(',')[0]));
    expect(xs).toHaveLength(3);
    expect(xs).toEqual([...xs].sort((a, b) => a - b));
    expect(svg.querySelectorAll('line')).toHaveLength(0);
    expect(svg.querySelectorAll('circle')).toHaveLength(1);
    // The dot is run-q2, whose point is its verdict's score, the code checks' 1.000, as its Last result reads.
    expect(svg.querySelector('circle title')!.textContent).toMatch(/^run-q2 · .* · 1\.000 on the code checks$/);
    expect(svg.getAttribute('aria-label')).toBe('Trend of 3 runs, on the code checks');
  });

  it('says the range over the runs in the trend\'s title, and draws one run as a dot with no line', async () => {
    at('#/suites');
    const cell = value(await findSuite('support-quality'), 'Trend');
    await waitFor(() => expect(cell.querySelector('.su-tr')).toBeTruthy());
    expect(cell.querySelector('.su-tr')!.getAttribute('title')).toBe('1.000, 1.000-1.000 over 3 runs, on the code checks');
    // The score itself is Last result's, beside it: the trend does not print it a second time.
    expect([...cell.querySelector('.su-tr')!.children].map((c) => c.tagName)).toEqual(['svg']);
    // One run is one point: a dot at the trend's end, where the latest run's dot is, and no line. A dash there
    // would read as a level line.
    const smoke = value(await findSuite('support-smoke'), 'Trend');
    await waitFor(() => expect(smoke.querySelector('svg.su-trend')).toBeTruthy());
    const one = smoke.querySelector('svg.su-trend') as SVGElement;
    expect(one.querySelector('polyline')).toBeNull();
    expect(one.querySelectorAll('circle.su-tp')).toHaveLength(1);
    expect(one.getAttribute('aria-label')).toMatch(/^Trend of 1 run(,|$)/);
    expect(smoke.querySelector('.su-tr')!.getAttribute('title')).toMatch(/^\d\.\d{3}/);
    expect(smoke.textContent).not.toContain(NONE);
  });

  it('shows each judge as its tag, the link to its page, and the word the Judges tab says in plain text', async () => {
    at('#/suites');
    const chip = async (name: string, judge: string) =>
      (await within(await findSuite(name)).findByRole('link', { name: judge })).closest('.su-jc') as HTMLElement;
    const helpful = await chip('support-quality', 'helpful');
    expect(await within(helpful).findByText('Not trusted yet')).toBeTruthy();
    // The judge is the kit's tag for a judge, the shape it has in every list's cell: one outlined chip with the
    // kind's icon, the whole chip the link, the name in the text face. The row's one mark is the suite's last
    // result, so the judge's state is a plain word in the secondary tone, with why on hover: no second mark.
    const link = within(helpful).getByRole('link', { name: 'helpful' });
    expect(link.getAttribute('href')).toBe('#/judges/helpful');
    expect(link.className.split(' ')).toEqual(['chip', 'ol', 'sm', 'su-jn']);
    expect(link.querySelector('svg')).toBeTruthy();
    expect(helpful.className).toBe('su-jc');
    expect(helpful.querySelector('.pill, .mono, .si')).toBeNull();
    expect(within(helpful).getByText('Not trusted yet').getAttribute('title')).toBe('too few held-out labels');
    expect(within(helpful).getByText('Not trusted yet').className).toBe('su-jw');
    const pair = await chip('support-pairwise', 'helpful-pair');
    expect(await within(pair).findByText('Not calibrated')).toBeTruthy();
    expect(pair.querySelector('.si')).toBeNull();
    // A suite with no judge shows the table's dash.
    expect(value(await findSuite('support-smoke'), 'Judges').textContent).toBe(NONE);
  });

  it('shows a judge at gate', async () => {
    at('#/suites', [answer('GET', '/admin/v1/eval/judges/helpful/calibration', { judge: 'helpful', version: 3, status: 'gate', calibration: null, history: [] })]);
    const quality = await findSuite('support-quality');
    const helpful = (await within(quality).findByRole('link', { name: 'helpful' })).closest('.su-jc') as HTMLElement;
    expect((await within(helpful).findByText('Trusted')).className).toBe('su-jw');
    expect(helpful.querySelector('.si')).toBeNull();
  });

  it('names the first judge of a suite and cuts the rest to "+N"', async () => {
    const three = suite('s-many', [
      { name: 'a', type: 'judge', judge: 'helpful' }, { name: 'b', type: 'judge', judge: 'tone' }, { name: 'c', type: 'pairwise', judge: 'helpful-pair' },
    ]);
    at('#/suites', [answer('GET', '/admin/v1/objects/suite', [three])]);
    const cell = value(await findSuite('s-many'), 'Judges');
    await waitFor(() => expect(cell.querySelector('.su-jc')).toBeTruthy());
    expect([...cell.querySelectorAll('.su-jc > a')].map((n) => n.textContent)).toEqual(['helpful']);
    const more = within(cell).getByText('+2');
    expect(more.className).toContain('chip');
    // The rest are named for a screen reader and in the chip's title.
    expect(more.getAttribute('title')).toBe('tone, helpful-pair');
    expect(more.getAttribute('aria-label')).toBe('and tone, helpful-pair');
  });

  it("keeps the table when one suite's reads fail", async () => {
    const list = reply('/admin/v1/eval/runs');
    const failing: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/eval/runs',
      reply: (req, m) =>
        req.query.get('suite') === 'support-smoke' ? { status: 500, body: { error: { code: 'internal', message: 'boom' } } } : list(req, m),
    };
    at('#/suites', [failing]);
    const smoke = await findSuite('support-smoke');
    expect(await within(value(await findSuite('support-quality'), 'Last result')).findByText('1.000', { selector: '.su-res b' })).toBeTruthy();
    expect(names()).toHaveLength(3);
    await waitFor(() => expect(within(value(smoke, 'Last result')).getByTitle('Could not be read').textContent).toBe(NONE));
    expect(within(value(smoke, 'Trend')).getByTitle('Could not be read')).toBeTruthy();
    expect(within(smoke).getByRole('img', { name: 'Could not be read' }).getAttribute('data-tone')).toBe('none');
    expect(within(smoke).queryByText('No runs yet')).toBeNull();
  });

  it('reads each judge once, however many suites name it', async () => {
    const { calls } = at('#/suites', [answer('GET', '/admin/v1/objects/suite', ['s-a', 's-b', 's-c'].map((n) => suite(n)))]);
    await waitFor(() => expect(screen.getAllByText('Not trusted yet')).toHaveLength(3));
    expect(calls.filter((c) => c.path === '/admin/v1/eval/judges/helpful/calibration')).toHaveLength(1);
  });

  it('lists every suite, past 50', async () => {
    const many = Array.from({ length: 53 }, (_, i) => suite(`suite-${String(i).padStart(2, '0')}`, []));
    at('#/suites', [answer('GET', '/admin/v1/objects/suite', many), answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    await findSuite('suite-52');
    expect(names()).toHaveLength(53);
    expect(screen.queryByText(/use bobr eval list/)).toBeNull();
  });

  it('draws 200 suites at a time, and only a drawn row reads its runs', async () => {
    const many = Array.from({ length: 205 }, (_, i) => suite(`suite-${String(i).padStart(3, '0')}`, []));
    const { calls } = at('#/suites', [answer('GET', '/admin/v1/objects/suite', many), answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    await findSuite('suite-199');
    // A row reads the runs of its suite; the read with no suite is the shell's, for the Runs tab's count.
    const runReads = () => calls.filter((c) => c.path === '/admin/v1/eval/runs' && c.query.has('suite')).map((c) => c.query.get('suite'));
    expect(names()).toHaveLength(200);
    expect(screen.queryByRole('link', { name: 'suite-200' })).toBeNull();
    await waitFor(() => expect(runReads()).toHaveLength(200));
    expect(runReads()).not.toContain('suite-200');
    fireEvent.click(screen.getByRole('button', { name: 'Show 5 more' }));
    await findSuite('suite-204');
    expect(names()).toHaveLength(205);
    await waitFor(() => expect(runReads()).toHaveLength(205));
  });

  it("holds a row's two actions in its More menu, and New suite in the header", async () => {
    const { user } = at('#/suites');
    const quality = await findSuite('support-quality');
    // One small button a row, named for its suite: the row stays one line.
    expect(within(quality).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual(['More for suite support-quality']);
    await user.click(within(quality).getByRole('button', { name: 'More for suite support-quality' }));
    expect(within(screen.getByRole('menu', { name: 'More for suite support-quality' })).getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Start a run', 'Edit']);
    const header = screen.getByRole('navigation', { name: 'Evals' }).closest('header') ?? document.body;
    expect(within(header as HTMLElement).getByRole('button', { name: 'New suite' })).toBeTruthy();
  });

  it('opens Edit and Start a run from the menu by keyboard, and gives the focus back to the menu button', async () => {
    const { user } = at('#/suites');
    const more = within(await findSuite('support-quality')).getByRole('button', { name: 'More for suite support-quality' });
    more.focus();
    await user.keyboard('{Enter}');
    // The menu opens on its first row; the arrow moves to Edit.
    expect(document.activeElement?.textContent).toBe('Start a run');
    await user.keyboard('{ArrowDown}{Enter}');
    const editor = await screen.findByRole('dialog', { name: 'suite support-quality' });
    // The sheet is the page's own, not a table cell's: no cell's alignment or text size reaches it.
    expect(editor.closest('td')).toBeNull();
    await user.click(within(editor).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'suite support-quality' })).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(within(screen.getByRole('link', { name: 'support-quality' }).closest('tr') as HTMLElement).getByRole('button', { name: 'More for suite support-quality' })));
    await user.keyboard('{Enter}{Enter}');
    const run = await screen.findByRole('dialog', { name: 'Start a run' });
    // It opens on the row's suite, fixed.
    expect(within(run).getByText('support-quality', { selector: '.mono' })).toBeTruthy();
  });

  it('draws no menu in a row for a person who may only read', async () => {
    at('#/suites', [READER]);
    const quality = await findSuite('support-quality');
    expect(within(quality).queryAllByRole('button')).toHaveLength(0);
  });

  it('shows the empty state with New suite in it, and who may add one to a person who may only read', async () => {
    const { user } = at('#/suites', [answer('GET', '/admin/v1/objects/suite', [])]);
    const empty = (await screen.findByText('No suites yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(within(empty).getByText(/^A suite says/).textContent).toBe(
      'A suite says what good means for an operation: the cases it runs and the checks each answer must pass.');
    // The page's one New suite is the empty state's: the header drops its own, and there is no toolbar and no table.
    expect(screen.getAllByRole('button', { name: 'New suite' })).toHaveLength(1);
    const add = within(empty).getByRole('button', { name: 'New suite' });
    // Its sheet is drawn here, inside the empty state's centered, muted text, and takes none of it: every sheet
    // starts its own text over, so the page needs no wrapper and no rule for that.
    expect(add.parentElement!.className).toBe('empty-a');
    expect(await cssOf('suites.css')).not.toContain('su-new');
    expect(await cssOf('suite-editor.css')).not.toContain('se-host');
    // Beside the button, the quiet link to what a suite is, in a new tab.
    const how = within(empty).getByRole('link', { name: 'How suites work' });
    expect(how.getAttribute('href')).toBe(DOCS);
    expect(how.getAttribute('target')).toBe('_blank');
    expect(screen.queryByRole('toolbar', { name: 'Suites' })).toBeNull();
    expect(screen.queryByRole('table', { name: 'Suites' })).toBeNull();
    await user.click(add);
    const sheet = await screen.findByRole('dialog');
    expect([sheet.classList.contains('sht'), empty.contains(sheet)]).toEqual([true, true]);
    cleanup();
    // A filter left in the address does not turn "none yet" into "none match".
    at('#/suites?q=smoke', [READER, answer('GET', '/admin/v1/objects/suite', [])]);
    const read = (await screen.findByText('No suites yet')).closest('.empty') as HTMLElement;
    expect(read.querySelector('.empty-i svg')).toBeTruthy();
    expect(within(read).getByText(/^A person with the change role/).textContent).toBe(
      'A person with the change role adds the first suite: the cases an operation runs and the checks each answer must pass.');
    expect(screen.queryByRole('button', { name: 'New suite' })).toBeNull();
    // The reader's one action is the docs, as the kit's outline button that is a link.
    expect(within(read).getAllByRole('link')).toHaveLength(1);
    const docs = within(read).getByRole('link', { name: 'Read about suites' });
    expect(docs.getAttribute('href')).toBe(DOCS);
    expect(docs.getAttribute('target')).toBe('_blank');
    expect(docs.className.split(' ')).toEqual(['btn', 'out']);
    expect(screen.queryByText('bobr apply <file>')).toBeNull();
    expect(screen.queryByText(/bobr eval run/)).toBeNull();
  });

  it('draws one toolbar over the list: the search, Add filter, then the columns and the row height', async () => {
    at('#/suites');
    await findSuite('support-quality');
    const bar = screen.getByRole('toolbar', { name: 'Suites' });
    expect(within(bar).getByRole('textbox', { name: 'Search suites' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Search help' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    const end = within(bar).getByRole('button', { name: 'Columns' }).closest('.tb-r') as HTMLElement;
    expect(within(end).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    expect(screen.queryByLabelText('Filter suites')).toBeNull();
    // Edge to edge, in the list's own scroll box, under a header that stays: no card, no page column.
    expect(table().closest('.card')).toBeNull();
    expect(table().closest('.content')).toBeNull();
    expect(table().closest('.lbody')!.className).toContain('su-list');
    expect(table().className).toContain('sticky');
  });

  it('filters by operation, dataset and text, in the address', async () => {
    const mixed = [
      { ...suite('reply-smoke'), spec: { operation: 'support.reply', dataset: 'support-gold', scorers: [] } },
      { ...suite('reply-judged'), spec: { operation: 'support.reply', dataset: 'from-prod', scorers: HELPFUL } },
      { ...suite('rerank-smoke'), spec: { operation: 'search.rerank', dataset: 'search-gold', scorers: [] } },
    ];
    const { user } = at('#/suites', [answer('GET', '/admin/v1/objects/suite', mixed), answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    await findSuite('rerank-smoke');
    // A typed key:value becomes the field's chip on Enter, and leaves the search.
    await user.type(search(), 'operation:support.reply{Enter}');
    await waitFor(() => expect(names()).toEqual(['reply-judged', 'reply-smoke']));
    expect(window.location.hash).toBe('#/suites?operation=support.reply');
    expect(search().value).toBe('');
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByRole('button', { name: 'Remove filter: Operation is support.reply' })).toBeTruthy();
    expect(counted()).toBe('2 of 3 suites');
    // Plain words narrow the rows with every key, and keep the chip.
    await user.type(search(), 'judged');
    await waitFor(() => expect(names()).toEqual(['reply-judged']));
    expect(query()).toEqual({ operation: 'support.reply', q: 'judged' });
    // A chip's remove button drops its field and keeps the words. (The focus leaving the search commits its text
    // first: the address ends the same.)
    await user.click(screen.getByRole('button', { name: 'Remove filter: Operation is support.reply' }));
    await waitFor(() => expect(query()).toEqual({ q: 'judged' }));
    // Add filter writes the same address a typed term does.
    window.location.hash = '#/suites';
    await waitFor(() => expect(names()).toHaveLength(3));
    expect(search().value).toBe('');
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const pop = await screen.findByRole('dialog', { name: 'Add filter' });
    await user.selectOptions(within(pop).getByRole('combobox', { name: 'Field' }), 'dataset');
    await user.selectOptions(within(pop).getByRole('combobox', { name: 'Value' }), 'search-gold');
    await user.click(within(pop).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(names()).toEqual(['rerank-smoke']));
    expect(window.location.hash).toBe('#/suites?dataset=search-gold');
    // The address alone filters too, and the field shows its words.
    window.location.hash = '#/suites?q=helpful';
    await waitFor(() => expect(names()).toEqual(['reply-judged'])); // by the judge it names
    expect(search().value).toBe('helpful');
  });

  it('says so when no suite matches, with the way back', async () => {
    const { user } = at('#/suites?q=nothing-like-this');
    const none = (await screen.findByText('No suites match')).closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-i svg')).toBeTruthy();
    expect(within(none).getByText('Nothing matches these filters.')).toBeTruthy();
    expect(screen.queryByText('No suites yet')).toBeNull();
    // The toolbar stays, the search holding the text, and New suite stays in the header.
    expect(search().value).toBe('nothing-like-this');
    expect(screen.getAllByRole('button', { name: 'New suite' })).toHaveLength(1);
    await user.click(within(none).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(names()).toHaveLength(3));
    expect(window.location.hash).toBe('#/suites');
    expect(search().value).toBe('');
  });

  it('says why a typed term is refused, and searches a word with a colon as text', async () => {
    const { user } = at('#/suites');
    await findSuite('support-quality');
    await user.type(search(), 'operation:nope{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe('Operation takes support.reply.');
    expect(window.location.hash).toBe('#/suites');
    expect(names()).toHaveLength(3);
    // A word before a colon that is no field of the list is plain text: it finds nothing here.
    await user.clear(search());
    await user.type(search(), 'colour:red');
    expect(await screen.findByText('No suites match')).toBeTruthy();
    expect(query()).toEqual({ q: 'colour:red' });
  });

  it('hides a column from the columns menu, and keeps it hidden for this list', async () => {
    const { user } = at('#/suites');
    await findSuite('support-quality');
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const trend = await screen.findByRole('checkbox', { name: 'Trend' });
    for (const fixed of ['Status', 'Suite', 'Actions']) expect((screen.getByRole('checkbox', { name: fixed }) as HTMLInputElement).disabled).toBe(true);
    await user.click(trend);
    await waitFor(() => expect(headers()).not.toContain('Trend'));
    expect(localStorage.getItem('bobr-cols:suites')).toContain('trend');
    expect(screen.getByRole('button', { name: 'Columns, 1 hidden' })).toBeTruthy();
  });

  it('draws shorter rows from the row height menu, and keeps them for this list', async () => {
    const { user } = at('#/suites');
    await findSuite('support-quality');
    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    await waitFor(() => expect(table().className).toContain('compact'));
    expect(localStorage.getItem('bobr-density:suites')).toContain('compact');
    expect(screen.getByRole('button', { name: 'Row height: Compact' })).toBeTruthy();
  });

  it('says where each cell goes in a phone row: the name and the menu, then the operation and the last result', async () => {
    at('#/suites');
    const row = await findSuite('support-quality');
    // Under the name a phone card holds what a person scans a list of suites for, the operation and the last result,
    // each after its label; the rest is one tap away, in the editor and on the run.
    for (const off of ['Dataset', 'Checks', 'Trend', 'Judges']) expect(cellOf(row, off).className).toContain('hide-phone');
    for (const line of ['Operation', 'Last result']) {
      expect(cellOf(row, line).className).not.toContain('hide-phone');
      expect(cellOf(row, line).className).toContain('dtbl-named');
    }
    // The row's menu stays, at the end of the first line.
    expect(cellOf(row, '').className).not.toContain('hide-phone');
    expect(within(cellOf(row, '')).getByRole('button', { name: 'More for suite support-quality' })).toBeTruthy();
    expect(await within(cellOf(row, 'Last result')).findByRole('link')).toBe(cellOf(row, 'Last result').querySelector('a.su-res'));
  });

  it('keeps violet for selection and focus: the trend and a hovered score are the text\'s own', async () => {
    const css = await cssOf('suites.css');
    expect(css).toContain('.ev-page .su-tl{fill:none;stroke:var(--text-2)');
    expect(css).toContain('.ev-page .su-tp{fill:var(--text-2)}');
    expect(css).toContain('.ev-page .su-res:hover b{text-decoration:underline;text-decoration-thickness:1px;text-underline-offset:3px}');
    expect(css).not.toMatch(/var\(--(violet|accent|amber|warn)/);
  });

  it('draws the skeleton of a list while the suites load', async () => {
    at('#/suites', [{ method: 'GET', path: '/admin/v1/objects/suite', reply: () => new Promise<never>(() => undefined) }]);
    expect(await screen.findByRole('status', { name: 'Loading suites' })).toBeTruthy();
    // Nothing says yet that the project has no suite: the header keeps New suite, and the toolbar is there.
    expect(await screen.findByRole('button', { name: 'New suite' })).toBeTruthy();
    expect(screen.getByRole('toolbar', { name: 'Suites' })).toBeTruthy();
    expect(screen.queryByText('No suites yet')).toBeNull();
  });

  it('says when the suites cannot be read', async () => {
    at('#/suites', [answer('GET', '/admin/v1/objects/suite', { error: { code: 'internal', message: 'boom' } }, 500)]);
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.getByText('Suites did not load')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'New suite' })).toBeTruthy();
  });
});
