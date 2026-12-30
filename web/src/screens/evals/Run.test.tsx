// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { api, ApiError, setTransport } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { utcStamp } from '../../lib/format';
import { recent } from '../../shell/recent';
import { renderWithApp } from '../../test/render';
import type { EvalRunDetail, PairedDiff, RunDiff, RunList, RunTested, RunVerdict } from './evals';
import { fixtures, runs } from './fixtures';
import { runTested } from './fixtures.tested';
import { runVerdicts } from './fixtures.verdicts';
import { runHref } from './RunState';

const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures] });
afterEach(() => vi.unstubAllGlobals());
const diffAnswer = (body: RunDiff): FixtureRoute => ({ method: 'GET', path: '/admin/v1/eval/runs/run-q2/diff', reply: () => ({ body }) });

describe('a run: the code diff', () => {
  const d = runs['run-q2'].summary!.diffs![0];
  const code: PairedDiff = {
    ...d, diff: -0.1, low: -0.2, high: 0, holdout_flips: 3,
    flips: [
      { case_id: 'c05', split: 'dev', passes: 'variant:default' },
      { case_id: 'c09', split: 'holdout', passes: 'variant:default' },
    ],
  };

  // run-q2's result reads the code checks: their diff leads, with its flips, and the diff on every check follows,
  // not counted. The diff answer holds the held-out flips a person may see, which the stored summary never lists.
  it('leads with the code diff the result reads, then the diff on all checks', async () => {
    at('#/evals/runs/run-q2', [diffAnswer({ diffs: [d], code_diffs: [code], pairwise: [] })]);
    const lead = (await screen.findByText('code checks, which the result reads')).closest('.ev-dl') as HTMLElement;
    expect(within(lead).getByText('variant:concise vs variant:default')).toBeTruthy();
    expect(within(lead).getByText('\u22120.100')).toBeTruthy();
    expect(within(lead).getByText('between \u22120.200 and 0.000').getAttribute('title')).toBe('[\u22120.200, 0.000]');
    const card = lead.closest('.card') as HTMLElement;
    const flips = within(card).getByText('Flips').closest('.ev-flips') as HTMLElement;
    for (const c of ['c05', 'c09']) {
      expect(within(flips).getByRole('link', { name: c }).getAttribute('href')).toBe(`#/evals/runs/run-q2?case=${c}`);
    }
    expect(within(flips).getAllByText('variant:default passes')).toHaveLength(2);
    expect(within(card).getByText('3 held-out flips')).toBeTruthy();
    expect(within(card).getByText(/^All checks, not counted: /)).toBeTruthy();
    expect(within(card).queryByText(/^Code score /)).toBeNull();
    expect(within(card).queryByText('Code flips')).toBeNull();
  });

  // A result on every check keeps the full diff first and the code diff after it.
  it('leads with the full diff when the result reads every check', async () => {
    const onScore: FixtureRoute = {
      method: 'GET', path: '/admin/v1/eval/runs/run-q2',
      reply: () => ({ body: { ...runs['run-q2'], tested: runTested['run-q2'], verdicts: runVerdicts['run-q2'].map((v) => ({ ...v, measure: 'score' as const })) } }),
    };
    at('#/evals/runs/run-q2', [onScore, diffAnswer({ diffs: [d], code_diffs: [code], pairwise: [] })]);
    const line = await screen.findByText('Code score \u22120.100, between \u22120.200 and 0.000, on 33 cases');
    const card = line.closest('.card') as HTMLElement;
    const codeFlips = within(card).getByText('Code flips').closest('.ev-flips') as HTMLElement;
    for (const c of ['c05', 'c09']) {
      expect(within(codeFlips).getByRole('link', { name: c }).getAttribute('href')).toBe(`#/evals/runs/run-q2?case=${c}`);
    }
    expect(within(card).getByText('3 held-out code flips')).toBeTruthy();
    expect(within(card).queryByText('code checks, which the result reads')).toBeNull();
  });

  it('shows no code diff when the answer has none', async () => {
    at('#/evals/runs/run-q2', [diffAnswer({ diffs: [d], code_diffs: [], pairwise: [] })]);
    await screen.findByText('variant:concise vs variant:default');
    expect(screen.queryByText(/^Code score /)).toBeNull();
    expect(screen.queryByText('Code flips')).toBeNull();
    expect(screen.getByText('all checks, not counted')).toBeTruthy();
  });
});

// before says a comes before b in the page.
const before = (a: Node, b: Node) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

describe('a run: the order of its sections', () => {
  // The Gate card is left out of this test on purpose: a later change replaces it with the result at the
  // top, and this test must keep passing then. Evals.test.tsx covers the Gate card while it lasts.
  it('reads the facts, then the cases, then the numbers: candidates and diff', async () => {
    at('#/evals/runs/run-q2');
    const numbers = await screen.findByRole('heading', { name: 'The numbers' });
    const candidates = await screen.findByRole('heading', { name: 'Candidates' });
    const diff = await screen.findByRole('heading', { name: 'Diff' });
    const facts = screen.getByRole('region', { name: 'What was tested' });
    const cases = screen.getByRole('heading', { name: 'Cases' });
    expect(before(facts, cases)).toBe(true);
    expect(before(cases, numbers)).toBe(true);
    expect(before(numbers, candidates)).toBe(true);
    expect(before(candidates, diff)).toBe(true);
    // One heading stands over cards, the group's: every section's own title is in its card's header.
    expect([...document.querySelectorAll('.ev-h2')].map((h) => h.textContent)).toEqual(['The numbers']);
  });

  // A run's detail from a server that leaves out its verdicts, and a checks answer with no check: the
  // sections with nothing to say draw nothing, and no heading stands over nothing.
  it('draws no result, no results by check and no empty heading for a run that has none', async () => {
    at('#/evals/runs/run-q1', [
      { method: 'GET', path: '/admin/v1/eval/runs/run-q1', reply: () => ({ body: runs['run-q1'] }) },
      { method: 'GET', path: '/admin/v1/eval/runs/run-q1/checks', reply: () => ({ body: { run: 'run-q1', item_pass: 0.5, checks: [] } }) },
    ]);
    await screen.findByRole('heading', { name: 'Candidates' });
    expect(screen.queryByRole('region', { name: 'Result' })).toBeNull();
    expect(screen.queryByText('Results by check')).toBeNull();
    await screen.findByRole('table', { name: 'Cases' });
    for (const h of document.querySelectorAll('.ev-h2')) {
      expect(h.nextElementSibling).not.toBeNull();
      expect(h.nextElementSibling!.classList.contains('ev-h2')).toBe(false);
    }
  });
});

// withParts sets the run's entries in the verdicts and tested parts for fn, then puts back what was there,
// so this test holds whatever demo data a part has.
async function withParts(id: string, v: RunVerdict[] | undefined, t: RunTested | undefined, fn: () => Promise<void>) {
  const kept = { v: runVerdicts[id], t: runTested[id] };
  const set = <T,>(m: Record<string, T>, x: T | undefined) => (x === undefined ? delete m[id] : (m[id] = x));
  set(runVerdicts, v);
  set(runTested, t);
  try {
    await fn();
  } finally {
    set(runVerdicts, kept.v);
    set(runTested, kept.t);
  }
}

describe('the run fixtures', () => {
  const verdict: RunVerdict = {
    candidate: 'variant:concise', role: 'candidate', result: 'passed', against: 'baseline', baseline: 'variant:default',
    n: 33, score: 1, low: 0.898, high: 1, min_n: 20, sentence: 'variant:concise passed.', reasons: [],
  };
  const tested: RunTested = { split: 'dev', cases: 34, repeats: 1, item_pass: 0.5, checks: [], sides: [] };

  it("answers a run with its parts' verdicts and what it tested", async () => {
    setTransport(fixtureTransport(fixtures));
    await withParts('run-q2', [verdict], tested, async () => {
      const got = await api.get<EvalRunDetail>('/admin/v1/eval/runs/run-q2');
      expect(got.id).toBe('run-q2');
      expect(got.summary).toEqual(runs['run-q2'].summary);
      expect(got.verdicts).toEqual([verdict]);
      expect(got.tested).toEqual(tested);
    });
  });

  it('leaves the verdicts out when the part has no entry for the run, and says what it tested as the server does with no suite', async () => {
    setTransport(fixtureTransport(fixtures));
    await withParts('run-q2', undefined, undefined, async () => {
      const got = await api.get<EvalRunDetail>('/admin/v1/eval/runs/run-q2');
      expect('verdicts' in got).toBe(false);
      expect(got.tested).toEqual({
        dataset: 'support-gold', dataset_as_of: runs['run-q2'].dataset_as_of, split: 'dev', repeats: 1, cases: 34, item_pass: 0.5, checks: [],
        sides: [
          { candidate: 'variant:default', role: 'baseline', kind: 'variant' },
          { candidate: 'variant:concise', role: 'candidate', kind: 'variant' },
        ],
      });
    });
  });
});

describe('a run: what the split keeps', () => {
  const verdict: RunVerdict = {
    candidate: 'variant:concise', role: 'candidate', result: 'passed', against: 'baseline', baseline: 'variant:default',
    n: 33, score: 1, low: 0.898, high: 1, min_n: 20, sentence: 'variant:concise passed.', reasons: [],
  };
  const tested: RunTested = { split: 'dev', cases: 34, repeats: 1, item_pass: 0.5, checks: [], sides: [] };

  // The title and the end of the crumb line name the same thing, the run: the title is the run's own name, the
  // suite it ran and when it started, and the chip beside it holds its id, which the crumb line ends with. The
  // suite is the crumb before it too, a link to the suite's runs. The shell's list of viewed pages names the run.
  const named = (id: string, what: string) => `${what}, ${utcStamp(runs[id].created_at)} UTC`;

  it("names the run in the title and at the end of the crumb line, with its suite as the crumb before it", async () => {
    at('#/evals/runs/run-q3');
    const title = await screen.findByRole('heading', { level: 1 });
    await waitFor(() => expect(title.textContent).toBe(named('run-q3', 'support-quality')));
    expect(title.textContent).not.toMatch(/Eval run/);
    const header = title.closest('header') as HTMLElement;
    expect(within(header).getByRole('button', { name: 'Copy the id run-q3' })).toBeTruthy();
    const line = header.querySelector('.hdr-crumbs') as HTMLElement;
    const suite = within(line).getByRole('link', { name: 'support-quality' });
    expect(suite.getAttribute('href')).toBe('#/evals?suite=support-quality');
    const read = [...line.children].map((c) => c.getAttribute('data-label') ?? c.textContent).join(' ');
    expect(read).toMatch(/(^| )Evals \/ support-quality \/ run-q3$/);
  });

  it('leaves the time out of the title on a phone, whose bar has no room for it, and says it first under the bar', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    const heads = async (hash: string, name: string) => {
      at(hash);
      const title = await screen.findByRole('heading', { level: 1, name });
      const when = title.closest('header')!.querySelector('.ev-when');
      const read = [when?.textContent, when?.nextElementSibling?.textContent];
      cleanup();
      return read;
    };
    const time = (id: string) => `${utcStamp(runs[id].created_at)} UTC`;
    expect(await heads('#/evals/runs/run-q2', 'support-quality')).toEqual([time('run-q2'), undefined]);
    expect(await heads('#/evals/runs/run-pair-1', 'support-pairwise')).toEqual([time('run-pair-1'), 'Pairwise']);
    expect(await heads('#/evals/runs/run-imp-1', 'Imported run')).toEqual([time('run-imp-1'), undefined]);
  });

  it("says a suite run's kind under the bar when it is no plain eval, titles a run of no suite by what it is, and heads it under Evals alone", async () => {
    const kindOf = (title: HTMLElement) => title.closest('header')!.querySelector('.ev-kind')?.textContent;
    at('#/evals/runs/run-pair-1');
    expect(kindOf(await screen.findByRole('heading', { level: 1, name: named('run-pair-1', 'support-pairwise') }))).toBe('Pairwise');
    cleanup();
    at('#/evals/runs/run-q0');
    expect(kindOf(await screen.findByRole('heading', { level: 1, name: named('run-q0', 'support-quality') }))).toBe('Rescore');
    cleanup();
    // A plain eval run is what a suite's run is: nothing under the bar says so.
    at('#/evals/runs/run-q2');
    expect(kindOf(await screen.findByRole('heading', { level: 1, name: named('run-q2', 'support-quality') }))).toBeUndefined();
    cleanup();
    at('#/evals/runs/run-cal-h3');
    const title = await screen.findByRole('heading', { level: 1, name: named('run-cal-h3', 'Calibration run') });
    expect(kindOf(title)).toBeUndefined();
    const line = title.closest('header')!.querySelector('.hdr-crumbs') as HTMLElement;
    const read = [...line.children].map((c) => c.getAttribute('data-label') ?? c.textContent).join(' ');
    expect(read).toMatch(/(^| )Evals \/ run-cal-h3$/);
  });

  // The header shows the status as the kit's mark with its word, and the stop reason after it.
  it("shows a failed run's status and stop reason in the header", async () => {
    const failed = { ...runs['run-q1'], status: 'failed', stop_reason: 'spend cap reached' };
    at('#/evals/runs/run-q1', [{ method: 'GET', path: '/admin/v1/eval/runs/run-q1', reply: () => ({ body: failed }) }]);
    const header = (await screen.findByRole('heading', { level: 1 })).closest('header') as HTMLElement;
    const mark = await within(header).findByText('Failed');
    expect(mark.getAttribute('data-tone')).toBe('fail');
    // Why it stopped is under the bar, whole, as text: nothing to hover for.
    // The red is the mark's: the sentence is plain text, not a second red thing.
    const why = within(header).getByText('Failed: spend cap reached');
    expect(why.className).toBe('rl-why whole');
    expect(why.getAttribute('title')).toBeNull();
  });

  it('heads a run with its own name, its id as a chip that copies, and its status mark', async () => {
    at('#/evals/runs/run-q2');
    const title = await screen.findByRole('heading', { level: 1, name: named('run-q2', 'support-quality') });
    expect(title.querySelector('.mono')).toBeNull();
    const header = title.closest('header') as HTMLElement;
    expect(within(header).getByRole('button', { name: 'Copy the id run-q2' })).toBeTruthy();
    expect(within(header).getByText('Done').getAttribute('data-tone')).toBe('ok');
    expect(within(header).queryByText('done')).toBeNull();
    // No filled button here: the page's one is Make it the default, under a passed candidate.
    expect([...header.querySelectorAll('.acts button')].map((b) => b.textContent)).toEqual(['Rescore', 'Run again']);
    expect(header.querySelector('.acts .btn.pri')).toBeNull();
  });

  it('titles an imported run and a run still being read', async () => {
    at('#/evals/runs/run-imp-1');
    expect(await screen.findByRole('heading', { level: 1, name: named('run-imp-1', 'Imported run') })).toBeTruthy();
    cleanup();
    at('#/evals/runs/missing');
    expect(await screen.findByRole('heading', { level: 1, name: 'Run' })).toBeTruthy();
    await screen.findByText('No run missing');
    expect(screen.getByRole('heading', { level: 1, name: 'Run' })).toBeTruthy();
    // A run that is not there is no page to come back to: Search does not list it under Recently viewed.
    await waitFor(() => expect(recent('demo', 'ana@example.com')).toEqual([]));
  });

  // A server that answers verdicts and what was tested must not break the page before the sections that
  // draw them land: what was tested, the cases and the numbers are all still there.
  it('draws the page whole for a run whose detail carries verdicts and what it tested', async () => {
    await withParts('run-q2', [verdict], tested, async () => {
      at('#/evals/runs/run-q2');
      expect(await screen.findByRole('heading', { name: 'Candidates' })).toBeTruthy();
      expect(screen.getByRole('heading', { name: 'Cases' })).toBeTruthy();
      expect(screen.getByRole('region', { name: 'What was tested' })).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    });
  });

  it('answers an unknown run with a worded 404, and lists runs without the detail fields', async () => {
    setTransport(fixtureTransport(fixtures));
    const err = await api.get('/admin/v1/eval/runs/nope').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).status).toBe(404);
    expect((err as ApiError).message).toBe('no run nope');
    await withParts('run-q2', [verdict], tested, async () => {
      const list = await api.get<RunList>('/admin/v1/eval/runs');
      const q2 = list.runs.find((r) => r.id === 'run-q2')!;
      expect('verdicts' in q2).toBe(false);
      expect('tested' in q2).toBe(false);
    });
  });

  it("keeps a run's address and its case's", () => {
    expect(runHref('run-q2')).toBe('#/evals/runs/run-q2');
    expect(runHref('run q2', 'c/12')).toBe('#/evals/runs/run%20q2?case=c%2F12');
  });
});

describe('a run: the gate it reads', () => {
  const gateCalls = (calls: { path: string }[]) => calls.filter((c) => c.path === '/admin/v1/eval/runs/run-q2/gate').length;
  const detail = (run: EvalRunDetail): FixtureRoute => ({ method: 'GET', path: '/admin/v1/eval/runs/run-q2', reply: () => ({ body: run }) });

  // The server compares with the first candidate when the run names no baseline, so the page reads the gate then too.
  it('reads the gate of a run with two candidates and no baseline', async () => {
    const { calls } = at('#/evals/runs/run-q2', [detail({ ...runs['run-q2'], baseline: undefined })]);
    await screen.findByRole('heading', { name: 'Cases' });
    await waitFor(() => expect(gateCalls(calls)).toBe(1));
  });

  it('reads no gate for a lone candidate or an imported run', async () => {
    const lone = { ...runs['run-q2'], baseline: undefined, candidates: runs['run-q2'].candidates.slice(0, 1) };
    for (const run of [lone, { ...runs['run-q2'], kind: 'import' as const }]) {
      const { calls } = at('#/evals/runs/run-q2', [detail(run)]);
      await screen.findByRole('heading', { name: 'Cases' });
      await screen.findByRole('table', { name: 'Cases' });
      expect(gateCalls(calls)).toBe(0);
      cleanup();
    }
  });
});
