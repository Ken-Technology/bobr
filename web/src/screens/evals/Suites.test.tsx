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
    expect(within(tabs).getAllByRole('link').map((a) => a.textContent)).toEqual(['Runs', 'Suites', 'Judges', 'Labels', 'Datasets']);
    const on = within(tabs).getByRole('link', { name: 'Suites' });
    expect(on.getAttribute('href')).toBe('#/suites');
    expect(on.getAttribute('aria-current')).toBe('page');
    const sidebar = within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Evals' });
    expect(sidebar.getAttribute('aria-current')).toBe('page');
  });

  it('heads the table with its columns, the suites by name', async () => {
    at('#/suites');
    await findSuite('support-quality');
    // The first column is the selection's: the base session can change suites (SuitesBulk.test.tsx).
    expect(headers()).toEqual(['Select', 'Suite', 'Dataset', 'Checks', 'Last result', 'Trend', 'Judges', '']);
    expect(names()).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
  });

  it("says a suite's operation, dataset and checks", async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    expect(within(quality).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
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
    expect(link.className).toContain('mono');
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
    const last = value(await findSuite('support-quality'), 'Last result');
    expect(await within(last).findByText('Failed')).toBeTruthy();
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
    // The page body is the app's width (1000 px), not a wider one: the Trend column gives up the latest score's
    // width beside the line, as a judge chip drops its state, so Start a run stays inside the card.
    const wide = (await cssOf('suites.css')).split('@media (min-width:768px)')[1].split('@media')[0];
    expect(wide).toMatch(/\.ev-page \.su-card \.ev-tr\{flex-wrap:wrap;row-gap:2px\}/);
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
    expect(await within(helpful).findByText('advisory')).toBeTruthy();
    expect(helpful.getAttribute('title')).toBe('too few held-out labels');
    expect(await within(await chip('support-pairwise', 'helpful-pair')).findByText('uncalibrated')).toBeTruthy();
    expect((await findSuite('support-smoke')).querySelectorAll('.ev-jc')).toHaveLength(0);
  });

  it('shows a judge at gate', async () => {
    at('#/suites', [answer('GET', '/admin/v1/eval/judges/helpful/calibration', { judge: 'helpful', version: 3, status: 'gate', calibration: null, history: [] })]);
    const quality = await findSuite('support-quality');
    const helpful = (await within(quality).findByText('helpful', { selector: '.ev-jc > .mono' })).closest('.ev-jc') as HTMLElement;
    expect(await within(helpful).findByText('gate')).toBeTruthy();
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
    expect(within(smoke).queryByText('No runs yet')).toBeNull();
  });

  it('reads each judge once, however many suites name it', async () => {
    const { calls } = at('#/suites', [answer('GET', '/admin/v1/objects/suite', ['s-a', 's-b', 's-c'].map((n) => suite(n)))]);
    await waitFor(() => expect(screen.getAllByText('advisory')).toHaveLength(3));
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

  it('shows the empty state: New suite for a person who may, who may for one who may only read', async () => {
    at('#/suites', [answer('GET', '/admin/v1/objects/suite', [])]);
    expect(await screen.findByText('No suites yet')).toBeTruthy();
    expect(screen.getByText(/^A suite says what good means for an operation/).textContent).toBe(
      'A suite says what good means for an operation: the cases it runs and the checks each answer must pass. Add one with New suite, then start a run on it from its row.');
    expect(screen.queryByText('bobr apply <file>')).toBeNull();
    cleanup();
    at('#/suites', [READER, answer('GET', '/admin/v1/objects/suite', [])]);
    expect((await screen.findByText(/^A suite says what good means for an operation/)).textContent).toBe(
      'A suite says what good means for an operation: the cases it runs and the checks each answer must pass. A person with the change role adds one with New suite.');
    expect(screen.queryByText('bobr apply <file>')).toBeNull();
    expect(screen.queryByText(/bobr eval run/)).toBeNull();
  });

  it('filters by operation, dataset and text, in the address', async () => {
    const mixed = [
      { ...suite('reply-smoke'), spec: { operation: 'support.reply', dataset: 'support-gold', scorers: [] } },
      { ...suite('reply-judged'), spec: { operation: 'support.reply', dataset: 'from-prod', scorers: HELPFUL } },
      { ...suite('rerank-smoke'), spec: { operation: 'search.rerank', dataset: 'search-gold', scorers: [] } },
    ];
    const { user } = at('#/suites', [answer('GET', '/admin/v1/objects/suite', mixed), answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    await findSuite('rerank-smoke');
    await user.type(screen.getByLabelText('Filter suites'), 'operation:support.reply{Enter}');
    await waitFor(() => expect(names()).toEqual(['reply-judged', 'reply-smoke']));
    expect(window.location.hash).toBe('#/suites?operation=support.reply');
    window.location.hash = '#/suites?dataset=search-gold';
    await waitFor(() => expect(names()).toEqual(['rerank-smoke']));
    window.location.hash = '#/suites?q=helpful';
    await waitFor(() => expect(names()).toEqual(['reply-judged'])); // by the judge it names
    window.location.hash = '#/suites?q=nothing-like-this';
    expect(await screen.findByText('No suites match.')).toBeTruthy();
    // In the card, under the table's header, as every other list says it.
    expect(within(screen.getByRole('table', { name: 'Suites' })).getByText('No suites match.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Clear the filter' }).getAttribute('href')).toBe('#/suites');
    expect(screen.queryByText('No suites yet')).toBeNull();
  });

  it('says when the suites cannot be read', async () => {
    at('#/suites', [answer('GET', '/admin/v1/objects/suite', { error: { code: 'internal', message: 'boom' } }, 500)]);
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
