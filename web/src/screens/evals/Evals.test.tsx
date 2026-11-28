// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { money } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { calibrationRoute, DEV_CASES, explains, fixtures, results, runs } from './fixtures';

// at puts routes before the screen's fixtures, so they answer first; the judges' calibrations come last.
const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const reply = (path: string) => fixtures.find((r) => r.path === path)!.reply;
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });

const suiteRows = () => [...document.querySelectorAll<HTMLElement>('.ev-sr:not(.th)')];
const findSuite = async (name: string) => (await screen.findByText(name, { selector: '.ev-name' })).closest('.ev-sr') as HTMLElement;
const caseIds = () => [...document.querySelectorAll('.ev-case:not(.th) .ev-cid > .mono')].map((e) => e.textContent);
const caseRow = (id: string) => [...document.querySelectorAll<HTMLElement>('.ev-case:not(.th)')].find((r) => r.querySelector('.ev-cid > .mono')?.textContent === id)!;
const panel = () => screen.findByRole('complementary', { name: /^Case / });
const resultCalls = (calls: ApiRequest[], runId: string) => calls.filter((c) => c.path === `/admin/v1/eval/runs/${runId}/results`);

describe('evals list', () => {
  it('lists each suite with its last score and interval', async () => {
    at('#/evals');
    const quality = await findSuite('support-quality');
    expect(suiteRows().map((r) => r.dataset.suite)).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
    expect(within(quality).getByText('support.reply')).toBeTruthy();
    // From run-q2, the newest done run, not the running run-q3: its challenger, not the baseline
    // variant:default the server lists first.
    expect(await within(quality).findByText('variant:concise')).toBeTruthy();
    expect(within(quality).getByText('0.970', { selector: '.ev-lsv b' })).toBeTruthy();
    expect(within(quality).getByText('[0.847, 0.995]')).toBeTruthy();
    expect(within(quality).getByRole('link', { name: /variant:concise/ }).getAttribute('href')).toBe('#/evals/runs/run-q2');
    expect(await within(await findSuite('support-smoke')).findByText('1.000', { selector: '.ev-lsv b' })).toBeTruthy();
  });

  it('draws the trend of done runs', async () => {
    const { calls } = at('#/evals');
    const quality = await findSuite('support-quality');
    await waitFor(() => expect(quality.querySelectorAll('svg.ev-trend circle')).toHaveLength(3));
    const titles = [...quality.querySelectorAll('svg.ev-trend title')].map((t) => t.textContent ?? '');
    expect(titles.map((t) => t.split(' · ')[0])).toEqual(['run-q0', 'run-q1', 'run-q2']);
    expect(titles[1]).toContain('0.939');
    // run-q2's point is its challenger's score, not its baseline's 0.939.
    expect(titles[2]).toContain('0.970');
    const xs = [...quality.querySelectorAll('svg.ev-trend circle')].map((c) => Number(c.getAttribute('cx')));
    expect(xs).toEqual([...xs].sort((a, b) => a - b));
    // The row read its own runs.
    expect(calls.some((c) => c.path === '/admin/v1/eval/runs' && c.query.get('suite') === 'support-quality' && c.query.get('limit') === '20')).toBe(true);
  });

  it('prints the latest score by the trend, the range over its runs in the title', async () => {
    at('#/evals');
    const trend = async (suite: string) => {
      const cell = (await findSuite(suite)).querySelector('.ev-st') as HTMLElement;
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
    at('#/evals');
    const quality = await findSuite('support-quality');
    const pass = await within(quality).findByText('pass');
    expect(pass.className).toContain('ok');
    const reason = within(quality).getByRole('link', { name: 'decided on the code checks' });
    expect(reason.getAttribute('href')).toBe('#/evals/runs/run-q2');
    expect(reason.getAttribute('title')).toBe('decided on the code checks');
    expect(await within(await findSuite('support-smoke')).findByText('No gate yet')).toBeTruthy();
  });

  it('shows a regression and an undecided gate', async () => {
    at('#/evals', [answer('GET', '/admin/v1/eval/runs/run-q2/gate', { answer: 'regression', reasons: ['the score dropped'] })]);
    const regression = await within(await findSuite('support-quality')).findByText('regression');
    expect(regression.className).toContain('fail');
  });

  it('shows an undecided gate with its reason', async () => {
    at('#/evals', [answer('GET', '/admin/v1/eval/runs/run-q2/gate', { answer: 'undecided', reasons: ['too few scored cases'], need_more: 12 })]);
    const quality = await findSuite('support-quality');
    const undecided = await within(quality).findByText('undecided');
    expect(undecided.className).toContain('warn');
    expect(within(quality).getByText('too few scored cases')).toBeTruthy();
  });

  it('shows the status of each judge the suite names', async () => {
    at('#/evals');
    const chip = async (suite: string, judge: string) =>
      (await within(await findSuite(suite)).findByText(judge, { selector: '.ev-jc > .mono' })).closest('.ev-jc') as HTMLElement;
    const helpful = await chip('support-quality', 'helpful');
    expect(await within(helpful).findByText('advisory')).toBeTruthy();
    expect(helpful.getAttribute('title')).toBe('too few held-out labels');
    expect(await within(await chip('support-pairwise', 'helpful-pair')).findByText('uncalibrated')).toBeTruthy();
    expect((await findSuite('support-smoke')).querySelectorAll('.ev-jc')).toHaveLength(0);
  });

  it('shows a judge at gate', async () => {
    at('#/evals', [answer('GET', '/admin/v1/eval/judges/helpful/calibration', { judge: 'helpful', version: 3, status: 'gate', calibration: null, history: [] })]);
    const quality = await findSuite('support-quality');
    const helpful = (await within(quality).findByText('helpful', { selector: '.ev-jc > .mono' })).closest('.ev-jc') as HTMLElement;
    expect(await within(helpful).findByText('gate')).toBeTruthy();
  });

  it("keeps the list when one suite's reads fail", async () => {
    const list = reply('/admin/v1/eval/runs');
    const failing: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/eval/runs',
      reply: (req, m) =>
        req.query.get('suite') === 'support-smoke' ? { status: 500, body: { error: { code: 'internal', message: 'boom' } } } : list(req, m),
    };
    at('#/evals', [failing]);
    const smoke = await findSuite('support-smoke');
    expect(await within(await findSuite('support-quality')).findByText('0.970', { selector: '.ev-lsv b' })).toBeTruthy();
    expect(suiteRows()).toHaveLength(3);
    await waitFor(() => expect(within(smoke).getAllByText('-').length).toBeGreaterThan(0));
    expect(within(smoke).queryByText('No runs yet')).toBeNull();
  });

  it('lists recent runs, imported ones marked', async () => {
    at('#/evals');
    const card = (await screen.findByText('Recent runs')).closest('.card') as HTMLElement;
    const link = await within(card).findByRole('link', { name: 'run-imp-1' });
    expect(link.getAttribute('href')).toBe('#/evals/runs/run-imp-1');
    const row = link.closest('.ev-rr') as HTMLElement;
    expect(row.textContent).toContain('imported');
    expect(row.textContent).toContain('promptfoo');
    expect(row.textContent).toContain('eval-demo-0001');
    expect(within(card).getByRole('link', { name: 'run-q3' })).toBeTruthy();
  });

  it('heads the recent runs with their columns', async () => {
    at('#/evals');
    const card = (await screen.findByText('Recent runs')).closest('.card') as HTMLElement;
    await within(card).findByRole('link', { name: 'run-q2' });
    const head = card.querySelector('.ev-rr.th') as HTMLElement;
    expect([...head.children].map((c) => c.textContent)).toEqual(['Run', 'Kind', 'Suite', 'State', 'Score', 'When']);
    // The header comes first, then a row per run.
    expect(card.querySelectorAll('.ev-rr')[0]).toBe(head);
    expect(card.querySelectorAll('.ev-rr:not(.th)')).toHaveLength(7);
  });

  it("shows a recent run's challenger score, not its baseline's", async () => {
    at('#/evals');
    const card = (await screen.findByText('Recent runs')).closest('.card') as HTMLElement;
    const row = (id: string) => within(card).getByRole('link', { name: id }).closest('.ev-rr') as HTMLElement;
    await within(card).findByRole('link', { name: 'run-q2' });
    expect(row('run-q2').querySelector('.ev-rsc')!.textContent).toBe('0.970 variant:concise');
    expect(row('run-pair-1').querySelector('.ev-rsc')!.textContent).toBe('0.500 model:small-2');
    // A run without a baseline shows its first candidate.
    expect(row('run-imp-1').querySelector('.ev-rsc')!.textContent).toBe('0.800 bobr:small-1');
  });

  it("keeps a failed run's long status in its column, whole in the title", async () => {
    const reason = 'scorer exact: type exact is not built in this version';
    const failed = { ...runs['run-q1'], id: 'run-f1', status: 'failed', stop_reason: reason, summary: null };
    at('#/evals', [answer('GET', '/admin/v1/eval/runs', { runs: [failed] })]);
    const card = (await screen.findByText('Recent runs')).closest('.card') as HTMLElement;
    const row = (await within(card).findByRole('link', { name: 'run-f1' })).closest('.ev-rr') as HTMLElement;
    const cell = row.querySelector('.ev-rst') as HTMLElement;
    expect(cell.getAttribute('title')).toBe(`failed: ${reason}`);
    const text = within(cell).getByText(`failed: ${reason}`);
    expect(text.className).toContain('ev-ell');
    expect(text.parentElement!.className).toContain('fail');
  });

  it('reads each judge once, however many suites name it', async () => {
    const suite = (name: string) => ({
      project: 'demo', kind: 'suite', name, version: 1, updated_at: '2026-11-20T00:00:00Z', updated_by: 'ana@example.com',
      spec: { operation: 'support.reply', dataset: 'support-gold', scorers: [{ name: 'helpful', type: 'judge', judge: 'helpful' }] },
    });
    const { calls } = at('#/evals', [answer('GET', '/admin/v1/objects/suite', ['s-a', 's-b', 's-c'].map(suite))]);
    await waitFor(() => expect(screen.getAllByText('advisory')).toHaveLength(3));
    expect(calls.filter((c) => c.path === '/admin/v1/eval/judges/helpful/calibration')).toHaveLength(1);
  });

  it('shows the empty state', async () => {
    at('#/evals', [answer('GET', '/admin/v1/objects/suite', []), answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    expect(await screen.findByText('No evals yet')).toBeTruthy();
    expect(screen.getByText('bobr eval run --suite <name> --candidate variant:default')).toBeTruthy();
    expect(screen.getByText('bobr apply <file>')).toBeTruthy();
  });

  it('says how many more suites there are past 50', async () => {
    const suites = Array.from({ length: 53 }, (_, i) => ({
      project: 'demo', kind: 'suite', name: `suite-${String(i).padStart(2, '0')}`, version: 1,
      spec: { operation: 'support.reply', dataset: 'support-gold', scorers: [] }, updated_at: '2026-11-20T00:00:00Z', updated_by: 'ana@example.com',
    }));
    at('#/evals', [answer('GET', '/admin/v1/objects/suite', suites)]);
    expect(await screen.findByText('3 more suites: use bobr eval list')).toBeTruthy();
    expect(suiteRows()).toHaveLength(50);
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

  it('says when a run has no summary yet', async () => {
    at('#/evals/runs/run-q3');
    expect(await screen.findByText('No summary yet: the run is running.')).toBeTruthy();
  });

  it('shows the paired diff and its flips', async () => {
    at('#/evals/runs/run-q2');
    const card = (await screen.findByText('variant:concise vs variant:default')).closest('.card') as HTMLElement;
    expect(within(card).getByText('+0.030')).toBeTruthy();
    expect(within(card).getByText('[-0.061, 0.121]')).toBeTruthy();
    expect(within(card).getByText('on 33 cases')).toBeTruthy();
    expect(within(card).getAllByText('no clear difference')).toHaveLength(2);
    expect(within(card).getByText('Code score +0.000 [0.000, 0.000] on 33 cases')).toBeTruthy();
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

  it('lists cases with flips first', async () => {
    const { user } = at('#/evals/runs/run-q2');
    await waitFor(() => expect(caseIds()).toHaveLength(34));
    const rest = DEV_CASES.filter((c) => !['c12', 'c18', 'c14', 'c05'].includes(c));
    expect(caseIds()).toEqual(['c12', 'c18', 'c14', 'c05', ...rest]);
    // The first candidate in summary order is the baseline, variant:default.
    expect(caseRow('c12').querySelectorAll('.ev-cell')[0].textContent).toContain('0.00');
    expect(caseRow('c12').querySelectorAll('.ev-cell')[1].textContent).toContain('1.00');
    expect(caseRow('c05').querySelectorAll('.ev-cell')[0].textContent).toContain('grader error');
    expect(caseRow('c12').querySelector('.ev-flip')).toBeTruthy();
    expect(caseRow('c01').querySelector('.ev-flip')).toBeNull();

    await user.click(screen.getByRole('button', { name: /^Flips/ }));
    expect(caseIds()).toEqual(['c12', 'c18', 'c14']);
    await user.click(screen.getByRole('button', { name: /^Grader errors/ }));
    expect(caseIds()).toEqual(['c05']);
    await user.click(screen.getByRole('button', { name: /^Errors/ }));
    expect(caseIds()).toEqual([]);
    expect(screen.getByRole('button', { name: /^All/ }).textContent).toBe('All 34');
  });

  it('pages the results', async () => {
    const all = results['run-q1'];
    const paged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/eval/runs/run-q1/results',
      reply: (req) => (req.query.get('cursor')
        ? { body: { results: all.slice(20) } }
        : { body: { results: all.slice(0, 20), next_cursor: all[19].id } }),
    };
    const { calls } = at('#/evals/runs/run-q1', [paged]);
    await waitFor(() => expect(caseIds()).toHaveLength(34));
    const asks = resultCalls(calls, 'run-q1');
    expect(asks).toHaveLength(2);
    expect(asks[0].query.get('limit')).toBe('1000');
    expect(asks[0].query.get('cursor')).toBeNull();
    expect(asks[1].query.get('cursor')).toBe(all[19].id);
    expect(asks[1].query.get('limit')).toBe('1000');
  });

  it('stops at 2,000 results', async () => {
    const page = (from: number) => Array.from({ length: 1000 }, (_, i) => ({ ...results['run-q1'][0], id: `x${from + i}`, case_id: `k${String(from + i).padStart(4, '0')}` }));
    const many: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/eval/runs/run-q1/results',
      reply: (req) => {
        const from = Number(req.query.get('cursor')?.slice(1) ?? -1) + 1;
        return { body: { results: page(from), next_cursor: `x${from + 999}` } };
      },
    };
    const { calls } = at('#/evals/runs/run-q1', [many]);
    expect(await screen.findByText('Showing the first 2,000 results')).toBeTruthy();
    expect(resultCalls(calls, 'run-q1')).toHaveLength(2);
    expect(caseIds()).toHaveLength(2000);
  });

  it('opens the case panel with outputs, scores and reasons', async () => {
    const { user } = at('#/evals/runs/run-q1?case=c12');
    const p = await panel();
    expect(p.getAttribute('aria-label')).toBe('Case c12');
    // The case as dataset support-gold holds it: c12 asks its question and expects nothing.
    expect(await within(p).findByText('[q12] How do I cancel my plan?')).toBeTruthy();
    expect(p.querySelector('.ev-expected')).toBeNull();
    expect(within(p).getByText('BAD reply')).toBeTruthy();
    const helpful = within(p).getByText('helpful', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(within(helpful).getByText('no')).toBeTruthy();
    expect(within(helpful).getByText('The reply does not answer the question.')).toBeTruthy();
    expect(within(helpful).getByText('helpful v2')).toBeTruthy();
    expect(within(helpful).getByText('model v1')).toBeTruthy();
    expect(within(helpful).getByText('judge')).toBeTruthy();
    const format = within(p).getByText('format', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(within(format).getByText('code')).toBeTruthy();
    // run-q1 has no baseline, so no gate to say the judge is left out of.
    expect(within(p).getByText('scored by helpful')).toBeTruthy();

    await waitFor(() => expect(caseIds()).toHaveLength(34));
    expect(caseRow('c12').getAttribute('aria-current')).toBe('true');
    await user.click(caseRow('c18'));
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c18');
    expect(await screen.findByRole('complementary', { name: 'Case c18' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/evals/runs/run-q1');
    await waitFor(() => expect(screen.queryByRole('complementary', { name: /^Case / })).toBeNull());
  });

  it("shows a case's expected answer", async () => {
    at('#/evals/runs/run-q1?case=c11');
    const p = await panel();
    expect(await within(p).findByText('[q11] Can I change my billing address?')).toBeTruthy();
    expect(within(p.querySelector('.ev-expected') as HTMLElement).getByText('Answer 11: point to the help page.')).toBeTruthy();
  });

  it('says a judge the gate leaves out scored the case, not that it decided it', async () => {
    at('#/evals/runs/run-q2?case=c12');
    const p = await panel();
    expect(await within(p).findAllByText('scored by helpful (advisory, not in the gate)')).toHaveLength(2);
    expect(within(p).queryByText(/decided by/)).toBeNull();
  });

  it('says a code scorer decided the case', async () => {
    at('#/evals/runs/run-smoke-1?case=c01');
    expect(await within(await panel()).findByText('decided by format')).toBeTruthy();
  });

  it('shows the gate with every reason', async () => {
    const { calls } = at('#/evals/runs/run-q2');
    const card = (await screen.findByRole('heading', { name: 'Gate' })).closest('.card') as HTMLElement;
    expect(within(card).getByText('pass').className).toContain('ok');
    expect([...card.querySelectorAll('li')].map((l) => l.textContent)).toEqual([
      'decided on the code checks',
      'judge helpful v2 is advisory (too few held-out labels): its scores are shown, not counted',
      'diff 0.000 [0.000, 0.000] on 33 cases, max_drop 0.020',
    ]);
    expect(calls.filter((c) => c.path === '/admin/v1/eval/runs/run-q2/gate')).toHaveLength(1);
  });

  it('reads no gate for a run without a baseline', async () => {
    const { calls } = at('#/evals/runs/run-q1');
    await screen.findByText('variant:default', { selector: '.ev-cn' });
    await waitFor(() => expect(caseIds()).toHaveLength(34));
    expect(screen.queryByRole('heading', { name: 'Gate' })).toBeNull();
    expect(calls.some((c) => c.path.endsWith('/gate'))).toBe(false);
  });

  it('opens a case on Enter', async () => {
    const { user } = at('#/evals/runs/run-q1');
    await waitFor(() => expect(caseIds()).toHaveLength(34));
    caseRow('c07').focus();
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c07');
  });

  it('shows a grader error as a grader error', async () => {
    at('#/evals/runs/run-q1?case=c05');
    const p = await panel();
    expect(await within(p).findByText('the judge answered text that is not JSON')).toBeTruthy();
    expect(within(p).getAllByText('grader error').length).toBeGreaterThan(0);
    expect(p.textContent).not.toMatch(/\b(pass|passed|passes|fail|failed|fails)\b/i);
  });

  it('explains a held-out case it may not show', async () => {
    at('#/evals/runs/run-q1?case=c09', [
      answer('GET', '/admin/v1/eval/runs/run-q1/results/c09', { error: { code: 'forbidden', message: 'held-out case' } }, 403),
    ]);
    const p = await panel();
    expect(await within(p).findByText('This is a held-out case. Its detail is for people signed in and admin keys.')).toBeTruthy();
    expect(p.querySelector('.ev-out')).toBeNull();
    expect(within(p).queryByText('held-out case')).toBeNull();
  });

  it('says when a case has no result', async () => {
    at('#/evals/runs/run-q1?case=c99');
    expect(await within(await panel()).findByText('No result for case c99 in this run')).toBeTruthy();
  });

  it('says when held-out cases are left out', async () => {
    const all = { ...runs['run-q1'], split: 'all' };
    const asKey = answer('GET', '/admin/v1/me', { project: 'demo', name: 'ci', kind: 'key', role: 'read' });
    at('#/evals/runs/run-q1', [asKey, answer('GET', '/admin/v1/eval/runs/run-q1', all)]);
    expect(await screen.findByText(/^Held-out cases are left out/)).toBeTruthy();
  });

  it('shows no held-out note to a person', async () => {
    const all = { ...runs['run-q1'], split: 'all' };
    at('#/evals/runs/run-q1', [answer('GET', '/admin/v1/eval/runs/run-q1', all)]);
    await waitFor(() => expect(caseIds()).toHaveLength(34));
    expect(screen.queryByText(/^Held-out cases are left out/)).toBeNull();
  });

  it('renders text as text', async () => {
    const bad = '<img src=x onerror=alert(1)>';
    const e = explains['run-q1'].c12;
    const evil = { ...e, results: e.results.map((r) => ({ ...r, output: { ...r.output!, content: [{ type: 'text', text: bad }] } })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', evil)]);
    const p = await panel();
    expect(await within(p).findByText(bad)).toBeTruthy();
    expect(p.querySelector('img')).toBeNull();
  });

  it('shows another output as not stored', async () => {
    const e = explains['run-q1'].c12;
    const none = { ...e, results: e.results.map((r) => ({ ...r, output: null })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', none)]);
    expect(await within(await panel()).findByText('Output not stored')).toBeTruthy();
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
    expect(await screen.findByText('No run missing')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All evals' }).getAttribute('href')).toBe('#/evals');
  });

  it('keeps the sidebar entry', async () => {
    const current = () => within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Evals' });
    at('#/evals');
    await findSuite('support-quality');
    expect(current().getAttribute('aria-current')).toBe('page');
  });

  it('keeps the sidebar entry on a run', async () => {
    at('#/evals/runs/run-q1');
    await screen.findByText('variant:default', { selector: '.ev-cn' });
    const link = within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Evals' });
    expect(link.getAttribute('aria-current')).toBe('page');
  });
});

describe('a run: trace cases', () => {
  it('a trace case shows its steps and opens the trace', async () => {
    const id = '0af7651916cd43dd8448eb211c80319c';
    const base = explains['run-q1']['c12'];
    const explain = {
      case: {
        ...base.case, id: `t-${id}`, meta: { trace_id: id },
        trace: {
          trace_id: id, input: 'Where is order 1234?', output: 'Order 1234 ships today.', duration_ms: 2000, cost_usd: 0.5,
          steps: [
            { span_id: '00f067aa0ba90202', depth: 1, type: 'tool', name: 'execute_tool lookup_order', status: 'ok', latency_ms: 300, cost_usd: 0 },
            { span_id: '00f067aa0ba90204', depth: 1, type: 'tool', name: 'execute_tool refund', status: 'error', latency_ms: 500, cost_usd: 0 },
          ],
        },
      },
      results: base.results.map((r) => ({ ...r, case_id: `t-${id}` })),
    };
    const hash = `#/evals/runs/run-q1?case=t-${id}`;
    const explainRoute = answer('GET', `/admin/v1/eval/runs/run-q1/results/t-${id}`, explain);
    const { calls } = at(hash, [explainRoute, answer('GET', '/admin/v1/traces', { traces: [{ trace_id: id }] })]);
    const p = await panel();
    const steps = await within(p).findByRole('list', { name: 'Steps' });
    expect(within(p).getByRole('heading', { name: 'Steps', level: 3 })).toBeTruthy();
    expect(within(steps).getAllByRole('listitem')).toHaveLength(2);
    const open = await within(p).findByRole('link', { name: 'Open trace' });
    expect(open.getAttribute('href')).toBe(`#/traces/t/${id}`);
    const read = calls.find((c) => c.path === '/admin/v1/traces');
    expect(read?.query.get('q')).toBe(`trace_id:${id}`);
    expect(read?.query.get('limit')).toBe('1');

    cleanup();
    at(hash, [explainRoute, answer('GET', '/admin/v1/traces', { traces: [] })]);
    const gone = await panel();
    expect(await within(gone).findByText('Trace no longer kept')).toBeTruthy();
    expect(within(gone).queryByRole('link', { name: 'Open trace' })).toBeNull();
  });
});
