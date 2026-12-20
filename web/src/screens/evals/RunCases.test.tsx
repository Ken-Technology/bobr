// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { candidatesOf, type RunCasePage } from './evals';
import { calibrationRoute, explains, fixtures, runs } from './fixtures';
import { casePage } from './fixtures.cases';

const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });
const rows = () => [...document.querySelectorAll<HTMLElement>('.cs-table tbody tr.dtbl-row')];
const ids = () => rows().map((r) => r.querySelector('.cs-id')!.textContent);
const row = (id: string) => rows().find((r) => r.querySelector('.cs-id')!.textContent === id)!;
const cell = (r: HTMLElement, i: number) => r.children[i].querySelector('.dtbl-v')!.textContent;
const detail = (id: string) => screen.findByRole('region', { name: `Case ${id}` });
const caseCalls = (calls: ApiRequest[], runId: string) => calls.filter((c) => c.path === `/admin/v1/eval/runs/${runId}/cases`);
// paged answers a run's cases 20 to a page whatever the limit asked, so 34 cases take two pages.
const paged = (runId: string, hidden = 0, measure?: RunCasePage['measure']): FixtureRoute => ({
  method: 'GET',
  path: `/admin/v1/eval/runs/${runId}/cases`,
  reply: (req) => ({ body: casePage(runId, { show: req.query.get('show') ?? undefined, cursor: req.query.get('cursor') ?? undefined, limit: 20 }, hidden, measure) }),
});
// judged answers a run's cases as the server does once its judge counts: pass and fail on the full score, so on
// run-q2 c12 and c18 fail on the default variant and c14 on the concise one. The demo's run-q2 reads the code score.
const judged = (runId: string): FixtureRoute => ({
  method: 'GET',
  path: `/admin/v1/eval/runs/${runId}/cases`,
  reply: (req) => ({
    body: casePage(runId, { show: req.query.get('show') ?? undefined, cursor: req.query.get('cursor') ?? undefined, limit: Number(req.query.get('limit') || 50) }, 0, 'score'),
  }),
});

describe('a run: cases', () => {
  it('shows each case with its input, expected answer and each answer on one line', async () => {
    at('#/evals/runs/run-q2', [judged('run-q2')]);
    const table = await screen.findByRole('table', { name: 'Cases' });
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(ids().slice(0, 3)).toEqual(['c01', 'c02', 'c03']);
    const cands = candidatesOf(runs['run-q2']);
    expect([...table.querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['Case', 'Input', 'Expected', ...cands]);
    expect(cell(row('c11'), 2)).toBe('[q11] Can I change my billing address?');
    expect(cell(row('c11'), 3)).toBe('Answer 11: point to the help page.');
    expect(cell(row('c12'), 3)).toBe(NONE);

    const c12 = row('c12');
    expect(within(c12).getByText('Changed')).toBeTruthy();
    expect(within(row('c01')).queryByText('Changed')).toBeNull();
    const base = c12.children[4 + cands.indexOf('variant:default')] as HTMLElement;
    expect(base.querySelector('.cs-1')!.textContent).toBe('GOOD question. I cannot help with that.');
    expect(within(base).getByText('0.000').closest('.st')!.className).toBe('st fail');
    expect(base.querySelector('.cs-fl')!.textContent).toBe('did not pass helpful/helpful');
    const other = c12.children[4 + cands.indexOf('variant:concise')] as HTMLElement;
    expect(other.querySelector('.cs-1')!.textContent).toBe('GOOD reply');
    expect(within(other).getByText('1.000').closest('.st')!.className).toBe('st ok');
    expect(other.querySelector('.cs-fl')).toBeNull();

    const c05 = row('c05').children[4] as HTMLElement;
    expect(within(c05).getByText('no score').className).toBe('st warn');
    expect(c05.querySelector('.cs-fl')!.textContent).toBe('could not grade helpful/helpful');
    expect(screen.queryByText(/^Showing /)).toBeNull();
  });

  it('keeps a long case id in its column, whole in its title', async () => {
    at('#/evals/runs/run-q2', [judged('run-q2')]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(row('c01').querySelector('.cs-id')!.getAttribute('title')).toBe('c01');
  });

  it('keeps the cases that changed, failed or errored, with a count for each, and leaves the address alone', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', [judged('run-q2')]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    const seg = screen.getByRole('group', { name: 'Show cases' });
    expect([...seg.querySelectorAll('button')].map((b) => b.textContent)).toEqual(['All 34', 'Changed 3', 'Failed 3', 'Errors 1']);
    expect(caseCalls(calls, 'run-q2')[0].query.get('show')).toBe('all');

    await user.click(within(seg).getByRole('button', { name: 'Changed 3' }));
    await waitFor(() => expect(ids()).toEqual(['c12', 'c14', 'c18']));
    expect(caseCalls(calls, 'run-q2').at(-1)!.query.get('show')).toBe('changed');
    await user.click(within(seg).getByRole('button', { name: 'Errors 1' }));
    await waitFor(() => expect(ids()).toEqual(['c05']));
    expect(window.location.hash).toBe('#/evals/runs/run-q2');
  });

  it('says which checks did not pass and which could not grade, apart', async () => {
    const cands = candidatesOf(runs['run-q2']);
    const page = casePage('run-q2');
    const first = page.cases[0];
    page.cases = [{
      ...first,
      answers: first.answers.map((a) => (a.candidate === cands[0]
        ? { ...a, score: 0.5, passed: false, failed: ['good'], grader_errors: ['helpful/answers'] }
        : { ...a, score: 1, passed: true, failed: undefined, grader_errors: ['tone'] })),
    }];
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/cases', page)]);
    await waitFor(() => expect(ids()).toEqual([first.case]));
    const words = (i: number) => [...(row(first.case).children[4 + i] as HTMLElement).querySelectorAll('.cs-fl')].map((e) => e.textContent);
    expect(words(0)).toEqual(['did not pass good', 'could not grade helpful/answers']);
    expect(words(1)).toEqual(['could not grade tone']);
  });

  // While a judge does not count, the result reads the code checks, and the cases answer says it read them too.
  it('says in its heading when pass and fail read the code checks', async () => {
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/cases', { ...casePage('run-q2'), measure: 'code_score' })]);
    const heading = await screen.findByRole('heading', { name: 'Cases' });
    expect(await within(heading.parentElement!).findByText('Pass and fail on the code checks')).toBeTruthy();
  });

  // The demo's run-q2 passed on the code checks while helpful is advisory: its cases say the same, every case
  // passing on its code score. A judge's error is shown on its case but not counted, so no case errs.
  it('passes and fails the demo run on the measure its result reads', async () => {
    at('#/evals/runs/run-q2');
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect([...screen.getByRole('group', { name: 'Show cases' }).querySelectorAll('button')].map((b) => b.textContent))
      .toEqual(['All 34', 'Changed 0', 'Failed 0', 'Errors 0']);
    expect(screen.getByText('Pass and fail on the code checks')).toBeTruthy();
    const c05 = row('c05').children[4] as HTMLElement;
    expect(within(c05).getByText('1.000').closest('.st')!.className).toBe('st ok');
  });

  it('says nothing of the score it read when it is the full score', async () => {
    at('#/evals/runs/run-q2', [judged('run-q2')]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(screen.queryByText('Pass and fail on the code checks')).toBeNull();
  });

  it('says when no case is left by the filter', async () => {
    const { user } = at('#/evals/runs/run-q3');
    await waitFor(() => expect(ids()).toHaveLength(9));
    await user.click(screen.getByRole('button', { name: 'Changed 0' }));
    expect(await screen.findByText('No case changed against the baseline.')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Cases' })).toBeNull();
  });

  it('reads 50 cases at a time, adds the next page, and starts again for a new filter', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', [paged('run-q2', 0, 'score')]);
    await waitFor(() => expect(ids()).toHaveLength(20));
    const first = caseCalls(calls, 'run-q2')[0];
    expect(first.query.get('limit')).toBe('50');
    expect(first.query.get('cursor')).toBeNull();
    expect(screen.getByText('Showing 20 of 34')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Show 14 more' }));
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(caseCalls(calls, 'run-q2')[1].query.get('cursor')).toBe(casePage('run-q2', { limit: 20 }).next_cursor);
    expect(screen.queryByRole('button', { name: /^Show \d+ more$/ })).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Failed 3' }));
    await waitFor(() => expect(ids()).toEqual(['c12', 'c14', 'c18']));
    expect(caseCalls(calls, 'run-q2').at(-1)!.query.get('cursor')).toBeNull();
  });

  it('offers at most 50 more cases at a time', async () => {
    const page = casePage('run-q2');
    const many = { ...page, counts: { ...page.counts, all: 120 }, next_cursor: 'c40' };
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/cases', many)]);
    expect(await screen.findByRole('button', { name: 'Show 50 more' })).toBeTruthy();
    expect(screen.getByText('Showing 34 of 120')).toBeTruthy();
  });

  it('drops the answer to an older filter, and keeps the counts while a new one reads', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const slowChanged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/eval/runs/run-q2/cases',
      reply: async (req) => {
        const show = req.query.get('show') ?? undefined;
        if (show === 'changed') await held;
        return { body: casePage('run-q2', { show }, 0, 'score') };
      },
    };
    const { user } = at('#/evals/runs/run-q2', [slowChanged]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    const seg = screen.getByRole('group', { name: 'Show cases' });

    await user.click(within(seg).getByRole('button', { name: 'Changed 3' }));
    // The loaded pages go at once; the filter and its counts stay, and no empty state shows while it reads.
    await waitFor(() => expect(ids()).toEqual([]));
    expect([...screen.getByRole('group', { name: 'Show cases' }).querySelectorAll('button')].map((b) => b.textContent))
      .toEqual(['All 34', 'Changed 3', 'Failed 3', 'Errors 1']);
    expect(screen.queryByText('No case changed against the baseline.')).toBeNull();

    await user.click(within(seg).getByRole('button', { name: 'Errors 1' }));
    await waitFor(() => expect(ids()).toEqual(['c05']));
    release();
    await held;
    await new Promise((r) => setTimeout(r, 20));
    expect(ids()).toEqual(['c05']);
    expect(within(seg).getByRole('button', { name: 'Errors 1' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('opens a case in place under its row, without a new history entry', async () => {
    const { user } = at('#/evals/runs/run-q1');
    await waitFor(() => expect(ids()).toHaveLength(34));
    const depth = history.length;
    await user.click(within(row('c12')).getByRole('button', { name: 'Show case c12' }));
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c12');
    expect(history.length).toBe(depth);
    const d = await detail('c12');
    expect(row('c12').nextElementSibling!.contains(d)).toBe(true);
    expect(row('c12').className).toContain('on');
    expect(within(row('c12')).getByRole('button', { name: 'Show case c12' }).getAttribute('aria-expanded')).toBe('true');

    // The case as dataset support-gold holds it: c12 asks its question and expects nothing.
    expect(await within(d).findByText('[q12] How do I cancel my plan?')).toBeTruthy();
    expect(d.querySelector('.ev-expected')).toBeNull();
    expect(within(d).getByRole('heading', { name: 'Answers', level: 3 })).toBeTruthy();
    const text = within(d).getByText('GOOD question. I cannot help with that.');
    const helpful = within(d).getByText('helpful', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(within(helpful).getByRole('img', { name: 'Failed' })).toBeTruthy();
    expect(within(helpful).getByText('Judge')).toBeTruthy();
    expect(within(helpful).getByText('0.000')).toBeTruthy();
    expect(within(helpful).queryByText('The reply does not answer the question.')).toBeNull();
    const format = within(d).getByText('format', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(within(format).getByRole('img', { name: 'Passed' })).toBeTruthy();
    expect(within(format).getByText('Code')).toBeTruthy();
    // run-q1 has no baseline, so no gate to say the judge is left out of.
    expect(within(d).getByText('scored by helpful')).toBeTruthy();
    // The result's status and state in words.
    expect(within(d).getAllByText('Answered').length).toBeGreaterThan(0);
    expect(within(d).getAllByText('Scored').length).toBeGreaterThan(0);

    // The judge's reasons come after the answer and its checks, labelled.
    const why = within(d).getByRole('heading', { name: 'Why the judge scored it this way', level: 4 }).parentElement as HTMLElement;
    expect(text.compareDocumentPosition(why) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(helpful.compareDocumentPosition(why) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(why).getByText('helpful v2')).toBeTruthy();
    expect(within(why).getByText('helpful')).toBeTruthy();
    expect(within(why).getByText('model v1')).toBeTruthy();
    expect(within(why).getByText('The reply does not answer the question.')).toBeTruthy();

    // One case is open at a time; a click on the open row closes it.
    await user.click(within(row('c18')).getByRole('button', { name: 'Show case c18' }));
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c18');
    expect(await detail('c18')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Case c12' })).toBeNull();
    await user.click(row('c18').children[2] as HTMLElement);
    expect(window.location.hash).toBe('#/evals/runs/run-q1');
    await waitFor(() => expect(screen.queryByRole('region', { name: /^Case / })).toBeNull());
    expect(history.length).toBe(depth);
  });

  it('words a failed answer and its kind in the opened case', async () => {
    const e = explains['run-q1']['c12'];
    const failed = { ...e, results: e.results.map((r) => ({ ...r, status: 'error' as const, error_kind: 'rate_limit', state: 'unscored' as const, score: null })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', failed)]);
    const d = await detail('c12');
    expect((await within(d).findAllByText('Failed: rate limit')).length).toBeGreaterThan(0);
    expect(within(d).getAllByText('Not scored').length).toBeGreaterThan(0);
    expect(within(d).queryByText('error: rate_limit')).toBeNull();
  });

  it('opens a case on Enter on its chevron', async () => {
    const { user } = at('#/evals/runs/run-q1');
    await waitFor(() => expect(ids()).toHaveLength(34));
    within(row('c07')).getByRole('button', { name: 'Show case c07' }).focus();
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c07');
  });

  it('opens the case the address names and scrolls to it', async () => {
    const before = Element.prototype.scrollIntoView;
    const scrolled = vi.fn();
    Element.prototype.scrollIntoView = scrolled;
    try {
      at('#/evals/runs/run-q1?case=c18');
      await detail('c18');
      await waitFor(() => expect(scrolled.mock.contexts).toContain(row('c18')));
    } finally {
      Element.prototype.scrollIntoView = before;
    }
  });

  it("scrolls nowhere on a person's own open or close, and to a case a flip's link names", async () => {
    const before = Element.prototype.scrollIntoView;
    const scrolled = vi.fn();
    Element.prototype.scrollIntoView = scrolled;
    try {
      const { user } = at('#/evals/runs/run-q2');
      await waitFor(() => expect(ids()).toHaveLength(34));
      await user.click(within(row('c03')).getByRole('button', { name: 'Show case c03' }));
      await detail('c03');
      await user.click(row('c03').children[2] as HTMLElement);
      expect(window.location.hash).toBe('#/evals/runs/run-q2');
      expect(scrolled).not.toHaveBeenCalled();

      // The paired diff's flips link to their cases: the case opens in place and is scrolled to.
      await user.click(await screen.findByRole('link', { name: 'c14' }));
      expect(window.location.hash).toBe('#/evals/runs/run-q2?case=c14');
      await detail('c14');
      await waitFor(() => expect(scrolled.mock.contexts).toContain(row('c14')));
    } finally {
      Element.prototype.scrollIntoView = before;
    }
  });

  it('pins an open case the list leaves out above the table, and closes it', async () => {
    const { user } = at('#/evals/runs/run-q2?case=c01', [judged('run-q2')]);
    const inRow = await detail('c01');
    expect(row('c01').nextElementSibling!.contains(inRow)).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Changed 3' }));
    await waitFor(() => expect(ids()).toEqual(['c12', 'c14', 'c18']));
    const pin = (await detail('c01')).closest('.cs-pin') as HTMLElement;
    expect(within(pin).getByText('Not in the list below')).toBeTruthy();
    await user.click(within(pin).getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/evals/runs/run-q2');
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Case c01' })).toBeNull());
  });

  it('says when a case has no result', async () => {
    at('#/evals/runs/run-q1?case=c99');
    expect(await within(await detail('c99')).findByText('No result for case c99 in this run')).toBeTruthy();
  });

  it('explains a held-out case it may not show', async () => {
    at('#/evals/runs/run-q1?case=c09', [
      answer('GET', '/admin/v1/eval/runs/run-q1/results/c09', { error: { code: 'forbidden', message: 'held-out case' } }, 403),
    ]);
    const d = await detail('c09');
    expect(await within(d).findByText('This is a held-out case. Its detail is for people signed in and admin keys.')).toBeTruthy();
    expect(d.querySelector('.ev-out')).toBeNull();
    expect(within(d).queryByText('held-out case')).toBeNull();
  });

  it('says how many held-out cases are left out', async () => {
    at('#/evals/runs/run-q1', [paged('run-q1', 6)]);
    expect(await screen.findByText('6 held-out cases are left out: their ids and detail are for people signed in and admin keys.')).toBeTruthy();
    cleanup();
    at('#/evals/runs/run-q1');
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(screen.queryByText(/held-out cases? (is|are) left out/)).toBeNull();
  });
});

describe('a run: one case opened', () => {
  it("shows a case's expected answer", async () => {
    at('#/evals/runs/run-q1?case=c11');
    const d = await detail('c11');
    expect(await within(d).findByText('[q11] Can I change my billing address?')).toBeTruthy();
    expect(within(d.querySelector('.ev-expected') as HTMLElement).getByText('Answer 11: point to the help page.')).toBeTruthy();
  });

  it('says a judge the gate leaves out scored the case, not that it decided it', async () => {
    at('#/evals/runs/run-q2?case=c12');
    const d = await detail('c12');
    expect(await within(d).findAllByText('scored by helpful (advisory, not in the gate)')).toHaveLength(2);
    expect(within(d).queryByText(/decided by/)).toBeNull();
  });

  it('says a code scorer decided the case', async () => {
    at('#/evals/runs/run-smoke-1?case=c01');
    expect(await within(await detail('c01')).findByText('decided by format')).toBeTruthy();
  });

  it('shows a grader error as a grader error, never as a pass or a fail', async () => {
    at('#/evals/runs/run-q1?case=c05');
    const d = await detail('c05');
    expect(await within(d).findByText('the judge answered text that is not JSON')).toBeTruthy();
    expect(within(d).getAllByText('grader error').length).toBeGreaterThan(0);
    const helpful = within(d).getByText('helpful', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(within(helpful).queryByRole('img')).toBeNull();
    expect(within(d).queryByRole('heading', { name: 'Why the judge scored it this way' })).toBeNull();
    expect(d.textContent).not.toMatch(/\b(pass|passed|passes|fail|failed|fails)\b/i);
  });

  it('renders text as text', async () => {
    const bad = '<img src=x onerror=alert(1)>';
    const e = explains['run-q1'].c12;
    const evil = { ...e, results: e.results.map((r) => ({ ...r, output: { ...r.output!, content: [{ type: 'text', text: bad }] } })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', evil)]);
    const d = await detail('c12');
    expect(await within(d).findByText(bad)).toBeTruthy();
    expect(d.querySelector('img')).toBeNull();
  });

  it("shows an expected answer that is not text as rows, never as JSON", async () => {
    const e = explains['run-q1'].c12;
    const withExpected = { ...e, case: { ...e.case!, expected: { intent: 'cancel', steps: ['open settings', 'press cancel'] } } };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', withExpected)]);
    const d = await detail('c12');
    const box = (await within(d).findByRole('heading', { name: 'Expected', level: 3 })).closest('.ev-expected') as HTMLElement;
    expect(within(box).getByText('intent', { selector: 'dt' }).nextElementSibling!.textContent).toBe('cancel');
    expect([...box.querySelectorAll('.vr-list > .vr-row > dd')].map((x) => x.textContent)).toEqual(['open settings', 'press cancel']);
    expect(box.textContent).not.toMatch(/[{}[\]]|":/);
  });

  it('shows another output as not stored', async () => {
    const e = explains['run-q1'].c12;
    const none = { ...e, results: e.results.map((r) => ({ ...r, output: null })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', none)]);
    expect(await within(await detail('c12')).findByText('Output not stored')).toBeTruthy();
  });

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
    const d = await detail(`t-${id}`);
    const steps = await within(d).findByRole('list', { name: 'Steps' });
    expect(within(d).getByRole('heading', { name: 'Steps', level: 3 })).toBeTruthy();
    expect(within(steps).getAllByRole('listitem')).toHaveLength(2);
    const open = await within(d).findByRole('link', { name: 'Open trace' });
    expect(open.getAttribute('href')).toBe(`#/traces/t/${id}`);
    const read = calls.find((c) => c.path === '/admin/v1/traces');
    expect(read?.query.get('q')).toBe(`trace_id:${id}`);
    expect(read?.query.get('limit')).toBe('1');

    cleanup();
    at(hash, [explainRoute, answer('GET', '/admin/v1/traces', { traces: [] })]);
    const gone = await detail(`t-${id}`);
    expect(await within(gone).findByText('Trace no longer kept')).toBeTruthy();
    expect(within(gone).queryByRole('link', { name: 'Open trace' })).toBeNull();
  });
});
