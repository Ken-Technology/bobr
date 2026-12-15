// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { calibrationRoute, fixtures } from './fixtures';
import { checksWords } from './Suites';

// at puts routes before the screen's fixtures, so they answer first; the judges' calibrations come last.
const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const reply = (path: string) => fixtures.find((r) => r.path === path)!.reply;
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });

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
    expect(headers()).toEqual(['Suite', 'Dataset', 'Checks', 'Last result', 'Trend', 'Judges', '']);
    expect(names()).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
  });

  it("says a suite's operation, dataset and checks", async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    expect(within(quality).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(within(value(quality, 'Dataset')).getByRole('link', { name: 'support-gold' }).getAttribute('href')).toBe('#/datasets/support-gold');
    expect(value(quality, 'Checks').textContent).toBe('2 checks: 1 code, 1 judge');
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

  it("shows a suite's last score and interval, linking its run", async () => {
    at('#/suites');
    const last = value(await findSuite('support-quality'), 'Last result');
    // From run-q2, the newest done run, not the running run-q3: its challenger, not the baseline
    // variant:default the server lists first.
    expect(await within(last).findByText('variant:concise')).toBeTruthy();
    expect(within(last).getByText('0.970', { selector: '.ev-lsv b' })).toBeTruthy();
    expect(within(last).getByText('[0.847, 0.995]')).toBeTruthy();
    expect(within(last).getByRole('link', { name: /variant:concise/ }).getAttribute('href')).toBe('#/evals/runs/run-q2');
    const smoke = value(await findSuite('support-smoke'), 'Last result');
    expect(await within(smoke).findByText('1.000', { selector: '.ev-lsv b' })).toBeTruthy();
  });

  it("reads a suite's runs once for its last result and its trend", async () => {
    const { calls } = at('#/suites');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelectorAll('svg.ev-trend circle')).toHaveLength(3));
    const reads = calls.filter((c) => c.path === '/admin/v1/eval/runs' && c.query.get('suite') === 'support-quality');
    expect(reads).toHaveLength(1);
    expect(reads[0].query.get('limit')).toBe('20');
  });

  it('draws the trend of done runs', async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelectorAll('svg.ev-trend circle')).toHaveLength(3));
    const titles = [...quality.querySelectorAll('svg.ev-trend title')].map((t) => t.textContent ?? '');
    expect(titles.map((t) => t.split(' · ')[0])).toEqual(['run-q0', 'run-q1', 'run-q2']);
    expect(titles[1]).toContain('0.939');
    // run-q2's point is its challenger's score, not its baseline's 0.939.
    expect(titles[2]).toContain('0.970');
    const xs = [...quality.querySelectorAll('svg.ev-trend circle')].map((c) => Number(c.getAttribute('cx')));
    expect(xs).toEqual([...xs].sort((a, b) => a - b));
  });

  it('prints the latest score by the trend, the range over its runs in the title', async () => {
    at('#/suites');
    const trend = async (name: string) => {
      const cell = value(await findSuite(name), 'Trend');
      await waitFor(() => expect(cell.querySelector('.ev-tr')).toBeTruthy());
      return cell.querySelector('.ev-tr') as HTMLElement;
    };
    const quality = await trend('support-quality');
    expect(quality.querySelector('.ev-tv')!.textContent).toBe('0.970');
    expect(quality.getAttribute('title')).toBe('0.970, 0.909-0.970 over 3 runs');
    // One run: only its score, no lone dot.
    const smoke = await trend('support-smoke');
    expect(smoke.textContent).toBe('1.000');
    expect(smoke.getAttribute('title')).toBe('1.000');
    expect(smoke.querySelector('svg')).toBeNull();
  });

  it('shows the last gate answer, its reason a link to the run', async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    const pass = await within(quality).findByText('pass');
    expect(pass.className).toContain('ok');
    const reason = within(quality).getByRole('link', { name: 'decided on the code checks' });
    expect(reason.getAttribute('href')).toBe('#/evals/runs/run-q2');
    expect(reason.getAttribute('title')).toBe('decided on the code checks');
    expect(await within(await findSuite('support-smoke')).findByText('No gate yet')).toBeTruthy();
  });

  it('shows a regression gate', async () => {
    at('#/suites', [answer('GET', '/admin/v1/eval/runs/run-q2/gate', { answer: 'regression', reasons: ['the score dropped'] })]);
    const regression = await within(await findSuite('support-quality')).findByText('regression');
    expect(regression.className).toContain('fail');
  });

  it('shows an undecided gate with its reason', async () => {
    at('#/suites', [answer('GET', '/admin/v1/eval/runs/run-q2/gate', { answer: 'undecided', reasons: ['too few scored cases'], need_more: 12 })]);
    const quality = await findSuite('support-quality');
    const undecided = await within(quality).findByText('undecided');
    expect(undecided.className).toContain('warn');
    expect(within(quality).getByText('too few scored cases')).toBeTruthy();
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
    expect(await within(value(await findSuite('support-quality'), 'Last result')).findByText('0.970', { selector: '.ev-lsv b' })).toBeTruthy();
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

  it('draws no buttons in a row or the header until their forms are built', async () => {
    at('#/suites');
    const quality = await findSuite('support-quality');
    expect(value(quality, '').textContent).toBe('');
    expect(within(quality).queryAllByRole('button')).toHaveLength(0);
    const header = screen.getByRole('navigation', { name: 'Evals' }).closest('header') ?? document.body;
    expect(within(header as HTMLElement).queryByRole('button', { name: /suite|run/i })).toBeNull();
  });

  it('shows the empty state', async () => {
    at('#/suites', [answer('GET', '/admin/v1/objects/suite', [])]);
    expect(await screen.findByText('No suites yet')).toBeTruthy();
    expect(screen.getByText('bobr apply <file>')).toBeTruthy();
    expect(screen.getByText('bobr eval run --suite <name> --candidate variant:default')).toBeTruthy();
  });

  it('says when the suites cannot be read', async () => {
    at('#/suites', [answer('GET', '/admin/v1/objects/suite', { error: { code: 'internal', message: 'boom' } }, 500)]);
    expect(await screen.findByText('boom')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
