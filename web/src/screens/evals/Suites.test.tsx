// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { RunVerdict } from './evals';
import { calibrationRoute, fixtures, runs } from './fixtures';
import { checksWords } from './Suites';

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
});

describe('suites tab', () => {
  it('opens after Runs among the Evals tabs', async () => {
    at('#/suites');
    const tabs = await screen.findByRole('navigation', { name: 'Evals' });
    // A tab's label is its first text; a tab over a list has its count after it ("Suites 3").
    expect(within(tabs).getAllByRole('link').map((a) => a.firstChild!.textContent)).toEqual(['Runs', 'Suites', 'Judges', 'Labels', 'Datasets']);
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
    expect(headers()).toEqual(['Select', 'Status', 'Suite', 'Dataset', 'Checks', 'Last result', 'Trend', 'Judges', '']);
    expect(within(table()).getByRole('columnheader', { name: 'Status' }).querySelector('.sr')).toBeTruthy();
    expect(names()).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
    expect(counted()).toBe('3 suites');
  });

  it("says a suite's operation, dataset and checks", async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    const op = within(quality).getByRole('link', { name: 'support.reply' });
    expect(op.getAttribute('href')).toBe('#/operations/support.reply');
    // The operation is its tag under the name: one small outlined chip, the whole of it the link.
    expect(op.className.split(' ')).toEqual(['chip', 'ol', 'sm']);
    expect(op.closest('.su-name')).toBeTruthy();
    expect(within(value(quality, 'Dataset')).getByRole('link', { name: 'support-gold' }).getAttribute('href')).toBe('#/datasets/support-gold');
    expect(value(quality, 'Checks').textContent).toBe('2 checks: 1 code, 1 judge');
    // The phrase breaks only after its count, so a narrow column never breaks it word by word.
    expect([...value(quality, 'Checks').querySelectorAll('.su-nw')].map((e) => e.textContent)).toEqual(['2 checks:', '1 code, 1 judge']);
    expect(value(await findSuite('support-smoke'), 'Checks').textContent).toBe('1 check: code');
    expect(value(await findSuite('support-pairwise'), 'Checks').textContent).toBe('1 check: judge');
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

  it("shows a suite's last result: its newest done run's verdict, linking the run", async () => {
    const v: RunVerdict = {
      candidate: 'variant:concise', role: 'candidate', result: 'failed', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 34, score: 0.912, low: 0.8, high: 0.97, min_n: 20, reasons: [],
      sentence: 'variant:concise failed: 0.058 below variant:default, more than the 0.02 the gate allows.',
    };
    at('#/suites', [answer('GET', '/admin/v1/eval/runs', { runs: [{ ...runs['run-q3'] }, { ...runs['run-q2'], verdict: v }] })]);
    const row = await findSuite('support-quality');
    // The verdict's word is the row's status mark; the cell keeps the score it read.
    const mark = await within(row).findByRole('img', { name: 'Failed' });
    expect(mark.getAttribute('data-tone')).toBe('fail');
    expect(mark.closest('td')!.className).toContain('dtbl-ic');
    const last = value(row, 'Last result');
    expect(within(last).queryByText('Failed')).toBeNull();
    expect(within(last).getByText('0.912', { selector: '.ev-lsv b' })).toBeTruthy();
    expect(within(last).getByText('[0.800, 0.970]')).toBeTruthy();
    expect(within(last).getByText('variant:concise')).toBeTruthy();
    const link = within(last).getByRole('link');
    expect(link.getAttribute('href')).toBe('#/evals/runs/run-q2');
    expect(link.getAttribute('title')).toBe(v.sentence);
  });

  it('shows the score alone for a run listed without a verdict', async () => {
    at('#/suites', [answer('GET', '/admin/v1/eval/runs', { runs: [runs['run-q2']] })]);
    const last = value(await findSuite('support-quality'), 'Last result');
    expect(await within(last).findByText('0.970', { selector: '.ev-lsv b' })).toBeTruthy();
    expect(within(last).getByText('[0.847, 0.995]')).toBeTruthy();
    expect(within(last).queryByText(/^(Passed|Failed|Undecided)$/)).toBeNull();
    expect(within(last).queryByText('on the code checks')).toBeNull();
    expect(within(await findSuite('support-quality')).getByRole('img', { name: 'No verdict' }).getAttribute('data-tone')).toBe('none');
  });

  it('leads each row with its last result as a status mark, named by its word', async () => {
    at('#/suites');
    const mark = async (name: string, word: string) => within(await findSuite(name)).findByRole('img', { name: word });
    expect((await mark('support-quality', 'Passed')).getAttribute('data-tone')).toBe('ok');
    expect((await mark('support-smoke', 'Undecided')).getAttribute('data-tone')).toBe('warn');
    expect((await mark('support-pairwise', 'Undecided')).getAttribute('data-tone')).toBe('warn');
    // No cell says the word again in a pill.
    expect(table().querySelector('.pill.green, .pill.red')).toBeNull();
    expect(within(table()).queryByText(/^(Passed|Failed|Undecided)$/)).toBeNull();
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
    await waitFor(() => expect(quality.querySelectorAll('svg.ev-trend circle')).toHaveLength(3));
    expect(calls.some((c) => c.path.endsWith('/gate'))).toBe(false);
    expect(screen.queryByText('No gate yet')).toBeNull();
  });

  it("reads a suite's runs once for its last result and its trend", async () => {
    const { calls } = at('#/suites');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelectorAll('svg.ev-trend circle')).toHaveLength(3));
    const reads = calls.filter((c) => c.path === '/admin/v1/eval/runs' && c.query.get('suite') === 'support-quality');
    expect(reads).toHaveLength(1);
    expect(reads[0].query.get('limit')).toBe('20');
  });

  it('draws the trend of done runs, on the score their result reads', async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelectorAll('svg.ev-trend circle')).toHaveLength(3));
    const titles = [...quality.querySelectorAll('svg.ev-trend title')].map((t) => t.textContent ?? '');
    expect(titles.map((t) => t.split(' · ')[0])).toEqual(['run-q0', 'run-q1', 'run-q2']);
    // run-q2's point is its verdict's score, the code checks' 1.000, as its Last result reads.
    expect(titles[2]).toMatch(/1\.000 on the code checks$/);
    expect(quality.querySelector('svg.ev-trend')!.getAttribute('aria-label')).toBe('Trend of 3 runs, on the code checks');
    const xs = [...quality.querySelectorAll('svg.ev-trend circle')].map((c) => Number(c.getAttribute('cx')));
    expect(xs).toEqual([...xs].sort((a, b) => a - b));
  });

  it('drops the latest score under the trend when the table is short of room, so it fits the page width at 1280', async () => {
    // The Trend column gives up the latest score's width beside the line, as a judge chip drops its state, so
    // Start a run stays inside the page at 1280 wide.
    const wide = (await cssOf('suites.css')).split('@media (min-width:768px)')[1].split('@media')[0];
    expect(wide).toMatch(/\.ev-page \.su-list \.ev-tr\{flex-wrap:wrap;row-gap:2px\}/);
    at('#/suites');
    const cell = value(await findSuite('support-quality'), 'Trend');
    await waitFor(() => expect(cell.querySelector('.ev-tr svg.ev-trend')).toBeTruthy());
    expect(cell.querySelector('.ev-tr')!.lastElementChild!.className).toBe('ev-tv');
  });

  it('prints the latest score by the trend, the range over its runs in the title', async () => {
    at('#/suites');
    const trend = async (name: string) => {
      const cell = value(await findSuite(name), 'Trend');
      await waitFor(() => expect(cell.querySelector('.ev-tr')).toBeTruthy());
      return cell.querySelector('.ev-tr') as HTMLElement;
    };
    const quality = await trend('support-quality');
    expect(quality.querySelector('.ev-tv')!.textContent).toBe('1.000');
    expect(quality.getAttribute('title')).toBe('1.000, 1.000-1.000 over 3 runs, on the code checks');
    const last = value(await findSuite('support-quality'), 'Last result');
    expect(within(last).getByText('1.000', { selector: '.ev-lsv b' })).toBeTruthy();
    expect(within(last).getByText('on the code checks')).toBeTruthy();
    // One run: only its score, no lone dot. Its verdict reads the full score.
    const smoke = await trend('support-smoke');
    expect(smoke.textContent).toBe('1.000');
    expect(smoke.getAttribute('title')).toBe('1.000');
    expect(smoke.querySelector('svg')).toBeNull();
  });

  it('shows the status of each judge the suite names', async () => {
    at('#/suites');
    const chip = async (name: string, judge: string) =>
      (await within(await findSuite(name)).findByText(judge, { selector: '.ev-jc > .mono' })).closest('.ev-jc') as HTMLElement;
    const helpful = await chip('support-quality', 'helpful');
    // The judge's status in the kit's words and tone (ui/status.ts), as the Judges list says it.
    expect((await within(helpful).findByText('Not trusted yet')).className).toBe('chip warn sm');
    expect(helpful.getAttribute('title')).toBe('too few held-out labels');
    expect((await within(await chip('support-pairwise', 'helpful-pair')).findByText('Not calibrated')).className).toBe('chip sm');
    expect((await findSuite('support-smoke')).querySelectorAll('.ev-jc')).toHaveLength(0);
  });

  it('shows a judge at gate', async () => {
    at('#/suites', [answer('GET', '/admin/v1/eval/judges/helpful/calibration', { judge: 'helpful', version: 3, status: 'gate', calibration: null, history: [] })]);
    const quality = await findSuite('support-quality');
    const helpful = (await within(quality).findByText('helpful', { selector: '.ev-jc > .mono' })).closest('.ev-jc') as HTMLElement;
    expect((await within(helpful).findByText('Trusted')).className).toBe('chip ok sm');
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
    expect(await within(value(await findSuite('support-quality'), 'Last result')).findByText('1.000', { selector: '.ev-lsv b' })).toBeTruthy();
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
    const runReads = () => calls.filter((c) => c.path === '/admin/v1/eval/runs').map((c) => c.query.get('suite'));
    expect(names()).toHaveLength(200);
    expect(screen.queryByRole('link', { name: 'suite-200' })).toBeNull();
    await waitFor(() => expect(runReads()).toHaveLength(200));
    expect(runReads()).not.toContain('suite-200');
    fireEvent.click(screen.getByRole('button', { name: 'Show 5 more' }));
    await findSuite('suite-204');
    expect(names()).toHaveLength(205);
    await waitFor(() => expect(runReads()).toHaveLength(205));
  });

  it('draws Start a run and Edit in a row, and New suite in the header', async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    expect(within(quality).getAllByRole('button').map((b) => b.textContent)).toEqual(['Start a run', 'Edit']);
    const header = screen.getByRole('navigation', { name: 'Evals' }).closest('header') ?? document.body;
    expect(within(header as HTMLElement).getByRole('button', { name: 'New suite' })).toBeTruthy();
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

  it('says where each cell goes in a phone row', async () => {
    at('#/suites');
    const row = await findSuite('support-quality');
    // The trend stays off a phone. A second-line cell shows its header before the value, unless the cell says
    // what it is by itself.
    expect(cellOf(row, 'Trend').className).toContain('hide-phone');
    for (const named of ['Dataset', 'Last result', 'Judges']) expect(cellOf(row, named).className).toContain('dtbl-named');
    expect(cellOf(row, 'Checks').className).not.toContain('dtbl-named');
    // The judges and the row's buttons stay in the row.
    for (const kept of ['Dataset', 'Checks', 'Last result', 'Judges', '']) expect(cellOf(row, kept).className).not.toContain('hide-phone');
    // The Last result reads as a phone row's other pairs do, its parts on one line after its label, and they wrap
    // part by part when the row is short of room. The link is still the screen's own su-res.
    expect(await within(cellOf(row, 'Last result')).findByRole('link')).toBe(cellOf(row, 'Last result').querySelector('.dtbl-v > a.su-res'));
    const phone = (await cssOf('suites.css')).split('@media (max-width:767px)')[1];
    expect(phone).toContain('.ev-page .su-list .su-res{flex-direction:row;flex-wrap:wrap;align-items:baseline;gap:0 8px}');
  });

  it('keeps violet for selection and focus: the trend and a hovered score are the text\'s own', async () => {
    // The rules are the evals sheet's own: the trend's points are the text's grey, and a hovered result underlines
    // its score. The Suites sheet has nothing to undo.
    const css = await cssOf('evals.css');
    expect(css).toContain('.ev-page .ev-tp circle{fill:var(--text-2)}');
    expect(css).toContain('.ev-page .ev-ls:hover b{text-decoration:underline;text-decoration-thickness:1px;text-underline-offset:3px}');
    for (const rule of css.split('}')) if (/\.ev-(ls|tp)\b/.test(rule)) expect(rule).not.toContain('violet');
    const own = await cssOf('suites.css');
    expect(own).not.toContain('violet');
    expect(own).not.toMatch(/\.ev-tp|\.su-res:hover/);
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
