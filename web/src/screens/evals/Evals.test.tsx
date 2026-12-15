// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { money } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { calibrationRoute, fixtures, runs } from './fixtures';

// at puts routes before the screen's fixtures, so they answer first; the judges' calibrations come last.
const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });

describe('evals list', () => {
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

  it('shows the empty state', async () => {
    at('#/evals', [answer('GET', '/admin/v1/eval/runs', { runs: [] })]);
    expect(await screen.findByText('No runs yet')).toBeTruthy();
    expect(screen.getByText('bobr eval run --suite <name> --candidate variant:default')).toBeTruthy();
  });

  it('says when the runs cannot be read, in the recent runs card', async () => {
    at('#/evals', [answer('GET', '/admin/v1/eval/runs', { error: { code: 'internal', message: 'boom' } }, 500)]);
    const card = (await screen.findByText('Recent runs')).closest('.card') as HTMLElement;
    expect(await within(card).findByText('boom')).toBeTruthy();
    expect(within(card).getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByText('No runs yet')).toBeNull();
  });

  it('lists no suites: they have a tab of their own', async () => {
    const { calls } = at('#/evals');
    await screen.findByRole('link', { name: 'run-q2' });
    expect(screen.queryByText('Suites', { selector: '.card-h h2' })).toBeNull();
    expect(screen.queryByRole('table', { name: 'Suites' })).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/objects/suite')).toBe(false);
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
    await screen.findByRole('table', { name: 'Cases' });
    expect(screen.queryByRole('heading', { name: 'Gate' })).toBeNull();
    expect(calls.some((c) => c.path.endsWith('/gate'))).toBe(false);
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
