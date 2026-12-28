// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import type { EvalRunDetail, RunVerdict, VerdictReason } from './evals';
import { fixtures, runs } from './fixtures';
import { runTested } from './fixtures.tested';
import { runVerdicts } from './fixtures.verdicts';
import { ResultPill } from './RunResult';

// cssOf is a stylesheet beside this test, without its comments: jsdom lays nothing out, so a layout rule is read
// from the file.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures] });
const runAnswer = (run: EvalRunDetail): FixtureRoute => ({ method: 'GET', path: `/admin/v1/eval/runs/${run.id}`, reply: () => ({ body: run }) });
const banner = () => screen.findByRole('region', { name: 'Result' });
const title = (b: HTMLElement) => within(b).getByRole('heading', { level: 2 });
const texts = (b: HTMLElement, sel: string) => [...b.querySelectorAll(sel)].map((e) => e.textContent);
// tiles are the numbers strip's tiles, each as its label, its value and the line under it.
const tiles = (b: HTMLElement) => [...b.querySelectorAll('.rr-num')].map((t) => [
  t.querySelector('.k')!.textContent, t.querySelector('.v')!.textContent, t.querySelector('.s')?.textContent ?? '',
]);

const BASELINE: RunVerdict = {
  candidate: 'variant:default', role: 'baseline', result: 'undecided', against: 'none', measure: 'score',
  n: 0, score: 0.939, low: 0.804, high: 0.983, min_n: 20,
  sentence: 'variant:default is the baseline the other candidates are compared with.',
  reasons: [{ code: 'is_baseline', effect: 'info', text: 'variant:default is the baseline: the other candidates are compared with it' }],
};
const HELPFUL: VerdictReason = {
  code: 'judge_not_counted', effect: 'info', judge: 'helpful', judge_version: 2, judge_status: 'advisory', why: 'too few held-out labels',
  text: 'judge helpful v2 is advisory (too few held-out labels): its scores are shown, not counted',
};
const RUNNING: VerdictReason = { code: 'run_running', effect: 'blocks', text: 'the run is still running' };
const NO_SUMMARY: VerdictReason = { code: 'no_summary', effect: 'blocks', text: 'the run has no summary yet' };

describe('a run: the result', () => {
  it("leads the page with the lead verdict's sentence, names in the text face, after the verdict's status mark", async () => {
    at('#/evals/runs/run-q2');
    const b = await banner();
    expect(document.querySelector('.ev-content')!.firstElementChild).toBe(b);
    const lead = runVerdicts['run-q2'].find((v) => v.role === 'candidate')!;
    // The sentence is the server's, less the numbers the score's tile holds: the headline is one short line.
    expect(lead.sentence).toContain('(1.000 vs 1.000, +0.000; a drop of at most 0.020 is allowed)');
    expect(title(b).textContent).toBe('variant:concise passed: as good as variant:default on the code checks.');
    // A candidate is a name: the text face, as an experiment's headline writes a variant, here and in the line
    // about the baseline under the numbers.
    expect(texts(title(b), '.nm')).toEqual(['variant:concise', 'variant:default']);
    expect(title(b).querySelector('.mono')).toBeNull();
    expect(b.querySelector('.rr-others .mono')).toBeNull();
    expect(b.querySelector('.rr-hl')!.className).toContain('ok');
    // The card leads with the kit's status mark of the verdict, the one the runs list draws: the green check.
    const mark = b.querySelector('.rr-ic [role="img"]')!;
    expect([mark.className, mark.getAttribute('data-tone'), mark.getAttribute('aria-label')]).toEqual(['si s20', 'ok', 'Passed']);
    expect(b.querySelector('.rr-ic > svg')).toBeNull();
  });

  it('leads a failed and an undecided result with their status marks: the red cross, and the neutral ring', async () => {
    const failed: RunVerdict = { ...runVerdicts['run-q2'].find((v) => v.role === 'candidate')!, result: 'failed', sentence: 'variant:concise failed: it did not clear the suite\'s bar.' };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], verdicts: [BASELINE, failed] })]);
    const tone = (b: HTMLElement) => [b.querySelector('.rr-ic [role="img"]')!.getAttribute('data-tone'), b.querySelector('.rr-ic [role="img"]')!.getAttribute('aria-label')];
    expect(tone(await banner())).toEqual(['fail', 'Failed']);
    cleanup();
    at('#/evals/runs/run-q1');
    expect(tone(await banner())).toEqual(['none', 'Undecided']);
  });

  // This card said "a drop of at most 0.020 is allowed" three times: in the headline, in a grey line under it
  // and in the score's tile. The tile holds the numbers, so it alone says it.
  it('says the allowed drop once, in the tile of the score', async () => {
    at('#/evals/runs/run-q2');
    const b = await banner();
    expect(b.textContent!.match(/a drop of (at most )?0\.020/g)).toHaveLength(1);
    // The difference reads as a value with its range in words; the bracket form a report prints is on hover.
    expect(tiles(b)[0][2]).toBe('Difference 0.000 (range 0.000 to 0.000). The bar allows a drop of 0.020.');
    expect(b.querySelector('.rr-num .s')!.getAttribute('title')).toBe('0.000 [0.000, 0.000]');
    // One grey line is left between the headline and the button: why the judge does not count, with its link.
    // That the result reads the code checks is said by the headline and by the tile's name.
    expect(texts(b, '.rr-info li')).toEqual(['helpful v2 is not trusted yet, so its scores do not count: too few held-out labels. See where it disagreed with people']);
    expect(texts(b, '.rr-why li')).toEqual([]);
  });

  it('keeps a sentence whole when no tile holds its numbers, and never says the drop twice', async () => {
    // A verdict with no difference yet has no numbers beside the baseline's: its sentence is the only place.
    const early: RunVerdict = {
      candidate: 'variant:concise', role: 'candidate', result: 'passed', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 33, score: 0.95, low: 0.9, high: 1, max_drop: 0.02, min_n: 20,
      sentence: 'variant:concise passed: as good as variant:default (0.950 vs 0.940, +0.010; a drop of at most 0.020 is allowed).',
      reasons: [],
    };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], verdicts: [BASELINE, early] })]);
    const b = await banner();
    expect(title(b).textContent).toBe(early.sentence);
    expect(b.textContent!.match(/a drop of (at most )?0\.020/g)).toHaveLength(1);
  });

  it('lets the headline use the width of the card before it wraps', async () => {
    const css = await cssOf('run-result.css');
    expect(css).not.toMatch(/\.rr-title\{[^}]*text-wrap:balance/);
  });

  it('shows the numbers beside the baseline: score, cases, cost and latency', async () => {
    at('#/evals/runs/run-q2');
    const b = await banner();
    expect(tiles(b)).toEqual([
      ['Code checks score, against the baseline', '1.000 vs 1.000', 'Difference 0.000 (range 0.000 to 0.000). The bar allows a drop of 0.020.'],
      ['Cases scored', '33', 'on both sides'],
      ['Cost per answer', '$0.0012 vs $0.0012', 'about the same as variant:default'],
      ['Latency, p95', '1.2\u00a0s vs 1.4\u00a0s', ''],
    ]);
  });

  it('lists what else failed it under the sentence, and what only explains it, muted', async () => {
    const failed: RunVerdict = {
      candidate: 'variant:concise', role: 'candidate', result: 'failed', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 33, score: 0.879, low: 0.78, high: 0.95, baseline_score: 0.939, diff: -0.06, diff_low: -0.11,
      diff_high: -0.03, max_drop: 0.02, min_n: 20, cost_per_item_usd: 0.0031, baseline_cost_per_item_usd: 0.00209,
      sentence: 'variant:concise failed: 0.060 worse than variant:default (0.879 vs 0.939; a drop of at most 0.020 is allowed). It costs 48% more per item.',
      reasons: [
        HELPFUL,
        { code: 'diff', effect: 'fails', value: -0.06, limit: 0.02, text: 'diff -0.060 [-0.110, -0.030] on 33 cases, max_drop 0.020' },
        { code: 'cost_over', effect: 'fails', candidate: 'variant:concise', value: 0.0031, limit: 0.0025, text: 'cost per item 0.0031 above max_cost_usd 0.0025' },
      ],
    };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], verdicts: [BASELINE, failed] })]);
    const b = await banner();
    expect(title(b).textContent).toBe('variant:concise failed: 0.060 worse than variant:default. It costs 48% more per item.');
    expect(b.querySelector('.rr-hl')!.className).toContain('fail');
    expect(texts(b, '.rr-why li')).toEqual(['variant:concise costs $0.0031 per answer, above the $0.0025 limit.']);
    expect(texts(b, '.rr-info li')).toEqual(['helpful v2 is not trusted yet, so its scores do not count: too few held-out labels. See where it disagreed with people']);
    expect(within(b).getByRole('link', { name: 'See where it disagreed with people' }).classList.contains('rr-see')).toBe(true);
    const css = await cssOf('run-result.css');
    expect(css).toMatch(/\.ev-page \.rr-why,\.ev-page \.rr-info\{[^}]*max-width:68ch/);
    expect(css).toMatch(/\.ev-page \.rr-see\{display:block;width:fit-content;margin-top:4px\}/);
    expect(texts(b, '.rr-why .nm')).toEqual(['variant:concise']);
    expect(tiles(b)).toEqual([
      ['Score, against the baseline', '0.879 vs 0.939', 'Difference \u22120.060 (range \u22120.110 to \u22120.030). The bar allows a drop of 0.020.'],
      ['Cases scored', '33', 'on both sides'],
      ['Cost per answer', '$0.0031 vs $0.0021', '48% more than variant:default'],
    ]);
  });

  it('says a gate that allows no drop under the score', async () => {
    const tie: RunVerdict = {
      candidate: 'variant:concise', role: 'candidate', result: 'undecided', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 40, score: 0.9, low: 0.8, high: 0.95, baseline_score: 0.9, diff: 0, diff_low: -0.03,
      diff_high: 0.03, max_drop: 0, min_n: 20, need_more: 0,
      sentence: "variant:concise is undecided: the difference +0.000 [-0.030, +0.030] on 40 cases could still be a drop, and this suite's gate allows no drop; more cases will not settle a tie: allow a small drop with max_drop in the suite's gate, such as 0.02.",
      reasons: [{ code: 'diff', effect: 'info', value: 0, limit: 0, text: 'diff +0.000 [-0.030, +0.030] on 40 cases, max_drop 0.000' }],
    };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], verdicts: [BASELINE, tie] })]);
    const b = await banner();
    // This sentence has no numbers in brackets to leave to the tile: it stays whole and says that no drop is
    // allowed, so the tile under it does not say it again.
    expect(title(b).textContent).toBe(tie.sentence);
    expect(tiles(b)[0]).toEqual(['Score, against the baseline', '0.900 vs 0.900', 'Difference 0.000 (range \u22120.030 to 0.030).']);
    expect(b.textContent!.match(/no drop/g)).toHaveLength(1);
  });

  it('gives every other candidate a line with its result, and the baseline a muted line', async () => {
    const passed: RunVerdict = {
      candidate: 'model:small-2', role: 'candidate', result: 'passed', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 33, score: 0.952, low: 0.84, high: 0.99, baseline_score: 0.939, diff: 0.013, diff_low: -0.01,
      diff_high: 0.04, max_drop: 0.02, min_n: 20,
      sentence: 'model:small-2 passed: as good as variant:default (0.952 vs 0.939, +0.013; a drop of at most 0.020 is allowed).',
      reasons: [{ code: 'diff', effect: 'info', value: 0.013, limit: 0.02, text: 'diff 0.013 [-0.010, 0.040] on 33 cases, max_drop 0.020' }],
    };
    const undecided: RunVerdict = {
      candidate: 'model:large-1', role: 'candidate', result: 'undecided', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 12, score: 0.917, low: 0.65, high: 0.99, baseline_score: 0.939, max_drop: 0.02, min_n: 20, need_more: 9,
      sentence: 'model:large-1 is undecided: only 12 cases were scored by both sides; the gate needs 20.',
      reasons: [{ code: 'too_few_cases', effect: 'blocks', count: 12, limit: 20, text: '12 cases scored by both sides, fewer than min_n 20' }],
    };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], verdicts: [BASELINE, passed, undecided] })]);
    const b = await banner();
    // The headline leaves the numbers to the score's tile.
    expect(title(b).textContent).toBe('model:small-2 passed: as good as variant:default.');
    const lines = [...b.querySelectorAll<HTMLElement>('.rr-others li')];
    expect(lines).toHaveLength(2);
    expect(lines[0].className).toContain('rr-base');
    expect(lines[0].textContent).toBe('variant:default is the baseline');
    expect(texts(lines[0], '.nm')).toEqual(['variant:default']);
    // Undecided is not a warning: the kit's mark in its empty ring, with the kit's word.
    expect(within(lines[1]).getByText('Undecided').getAttribute('data-tone')).toBe('none');
    expect(lines[1].querySelector('.rr-line')!.textContent).toBe(undecided.sentence);
    expect(texts(lines[1], '.nm')).toEqual(['model:large-1']);
  });

  it('gives a baseline judged against the suite minimum a line with its result', async () => {
    const base: RunVerdict = {
      ...BASELINE, against: 'min', result: 'passed', min: 0.8, n: 34,
      sentence: "variant:default passed: its score 0.939 [0.804, 0.983] clears the suite's min 0.800.", reasons: [],
    };
    const cand: RunVerdict = {
      candidate: 'variant:concise', role: 'candidate', result: 'passed', against: 'baseline', baseline: 'variant:default',
      measure: 'score', n: 33, score: 0.97, low: 0.847, high: 0.995, baseline_score: 0.939, diff: 0.03, diff_low: -0.061,
      diff_high: 0.121, max_drop: 0.1, min: 0.8, min_n: 20, cost_per_item_usd: 0.001208, baseline_cost_per_item_usd: 0.0012,
      sentence: 'variant:concise passed: as good as variant:default (0.970 vs 0.939, +0.030; a drop of at most 0.100 is allowed).',
      reasons: [],
    };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], verdicts: [base, cand] })]);
    const b = await banner();
    const line = b.querySelector<HTMLElement>('.rr-others li')!;
    expect(line.className).not.toContain('rr-base');
    expect(within(line).getByText('Passed').getAttribute('data-tone')).toBe('ok');
    expect(line.querySelector('.rr-line')!.textContent).toBe(base.sentence);
    // Under 1% more per answer, the sentence says nothing of cost, and the tile says about the same.
    expect(tiles(b)[2]).toEqual(['Cost per answer', '$0.0012 vs $0.0012', 'about the same as variant:default']);
  });

  it("judges a lone candidate against the suite's minimum, in red, its bar beside its score", async () => {
    const below: RunVerdict = {
      ...BASELINE, against: 'min', result: 'failed', n: 34, score: 0.71, low: 0.6, high: 0.79, min: 0.8,
      cost_per_item_usd: 0.0012, latency_p95_ms: 1400,
      sentence: "variant:default failed: its score 0.710 [0.600, 0.790] is below the suite's min 0.800.",
      reasons: [{ code: 'score_vs_min', effect: 'fails', value: 0.71, limit: 0.8, text: 'variant:default 0.710 [0.600, 0.790], min 0.800' }],
    };
    at('#/evals/runs/run-q1', [runAnswer({ ...runs['run-q1'], verdicts: [below] })]);
    const b = await banner();
    expect(title(b).textContent).toBe(below.sentence);
    expect(b.querySelector('.rr-hl')!.className).toContain('fail');
    // The sentence says the one line that failed it, so no list repeats it.
    expect(b.querySelector('.rr-why')).toBeNull();
    expect(tiles(b)).toEqual([
      ["Score, against the suite's minimum", '0.710 vs 0.800', 'between 0.600 and 0.790'],
      ['Cases scored', '34', ''],
      ['Cost per answer', '$0.0012', ''],
      ['Latency, p95', '1.4\u00a0s', ''],
    ]);
    expect(b.querySelector('.rr-others')).toBeNull();
  });

  it("says how much less an answer costs than the baseline's, to a whole percent", async () => {
    const cheaper: RunVerdict = {
      ...runVerdicts['run-q2'][1], cost_per_item_usd: 0.001, baseline_cost_per_item_usd: 0.0012,
      sentence: `${runVerdicts['run-q2'][1].sentence} It costs 17% less per item.`,
    };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], verdicts: [runVerdicts['run-q2'][0], cheaper] })]);
    const b = await banner();
    expect(title(b).textContent).toBe('variant:concise passed: as good as variant:default on the code checks. It costs 17% less per item.');
    expect(tiles(b)[2]).toEqual(['Cost per answer', '$0.0010 vs $0.0012', '17% less than variant:default']);
  });

  it('leaves out a number the run did not measure', async () => {
    at('#/evals/runs/run-imp-1');
    const b = await banner();
    expect(title(b).textContent).toBe('bobr:small-2 is undecided: the run is imported, and imported scores never decide a result.');
    expect(tiles(b)).toEqual([['Score, against the baseline', '0.600 vs 0.800', '']]);
  });

  it('says a run still running is undecided, in the plain grey of no result, with what else is missing, and no numbers yet', async () => {
    at('#/evals/runs/run-q3');
    const b = await banner();
    expect(title(b).textContent).toBe('variant:concise is undecided: the run is still running.');
    expect(b.querySelector('.rr-hl')!.className.split(' ')).toEqual(['rr-hl', 'neutral']);
    expect(texts(b, '.rr-why li')).toEqual(['So far 9 cases have a result.']);
    expect(b.querySelector('.rr-nums')).toBeNull();
    const judge = [...b.querySelectorAll('.rr-info li')].find((li) => li.textContent!.startsWith('helpful v2')) as HTMLElement;
    // The judge is its tag with its version, the shape an opened case names it in.
    const tag = within(judge).getByRole('link', { name: 'helpful v2' });
    expect(tag.getAttribute('href')).toBe('#/judges/helpful');
    expect(tag.className).toBe('chip ol sm');
    expect(within(judge).getByRole('link', { name: 'See where it disagreed with people' }).getAttribute('href')).toBe('#/judges/helpful?show=disagreements');
  });

  it('links an uncalibrated judge but not its disagreements, which it has none of', async () => {
    const r: VerdictReason = { code: 'judge_not_counted', effect: 'info', text: '', judge: 'tone', judge_version: 1, judge_status: 'uncalibrated' };
    const v = runVerdicts['run-q3'][1];
    at('#/evals/runs/run-q3', [runAnswer({ ...runs['run-q3'], verdicts: [runVerdicts['run-q3'][0], { ...v, reasons: [...v.reasons, r] }] })]);
    const b = await banner();
    const li = [...b.querySelectorAll('.rr-info li')].find((x) => x.textContent!.startsWith('tone v1')) as HTMLElement;
    expect(within(li).getByRole('link', { name: 'tone v1' }).getAttribute('href')).toBe('#/judges/tone');
    expect(within(li).queryByRole('link', { name: 'See where it disagreed with people' })).toBeNull();
  });

  it("draws a running run's status in the header as the kit's running mark", async () => {
    at('#/evals/runs/run-q3');
    const header = (await screen.findByRole('heading', { level: 1 })).closest('header') as HTMLElement;
    expect((await within(header).findByText(/^Running/)).getAttribute('data-tone')).toBe('run');
  });

  it('words the result itself, and lists every line, for a verdict from a server that writes no sentence', async () => {
    const quiet: RunVerdict = {
      candidate: 'variant:concise', role: 'candidate', result: 'undecided', against: 'baseline', baseline: 'variant:default',
      n: 0, score: null, low: null, high: null, max_drop: 0.02, min_n: 20, sentence: '', reasons: [RUNNING, NO_SUMMARY],
    };
    at('#/evals/runs/run-q3', [runAnswer({ ...runs['run-q3'], verdicts: [{ ...BASELINE, sentence: '' }, quiet] })]);
    const b = await banner();
    expect(title(b).textContent).toBe('variant:concise: undecided.');
    expect(texts(title(b), '.nm')).toEqual(['variant:concise']);
    expect(texts(b, '.rr-why li')).toEqual(['The run is still running, so its numbers can still change.', 'The run has no numbers yet.']);
  });

  it("leads a lone candidate's run with its own sentence, its own numbers and no other line", async () => {
    at('#/evals/runs/run-q1');
    const b = await banner();
    expect(title(b).textContent).toBe('variant:default has no result: the run has no other candidate to compare it with, and the suite sets no minimum score.');
    expect(b.querySelector('.rr-hl')!.className.split(' ')).toEqual(['rr-hl', 'neutral']);
    expect(b.querySelector('.rr-why')).toBeNull();
    expect(tiles(b)).toEqual([
      ['Code checks score', '1.000', 'between 0.898 and 1.000'],
      ['Cases scored', '34', ''],
      ['Cost per answer', '$0.0012', ''],
      ['Latency, p95', '1.4\u00a0s', ''],
    ]);
    expect(b.querySelector('.rr-others')).toBeNull();
  });

  it('lists what else blocks a lone candidate, not the missing bar its sentence says', async () => {
    at('#/evals/runs/run-smoke-1');
    const b = await banner();
    expect(title(b).textContent).toBe('variant:default has no result: the run has no other candidate to compare it with, and the suite sets no minimum score.');
    expect(texts(b, '.rr-why li')).toEqual(['The run used the dev split, and the result reads the holdout split.']);
  });

  it('draws nothing for a run with no verdicts', async () => {
    at('#/evals/runs/run-q1', [runAnswer(runs['run-q1'])]);
    await screen.findByRole('heading', { name: 'Candidates' });
    expect(screen.queryByRole('region', { name: 'Result' })).toBeNull();
  });

  it('says what a calibration run measures and links the judges', async () => {
    at('#/evals/runs/run-q1', [runAnswer({ ...runs['run-q1'], kind: 'calibration' })]);
    const note = await screen.findByText(/^A calibration run measures a judge against people's labels\./);
    expect(within(note).getByRole('link', { name: 'See the judges' }).getAttribute('href')).toBe('#/judges');
    expect(screen.queryByRole('region', { name: 'Result' })).toBeNull();
  });

  it('shows no gate card, and still reads the gate once for the case panel', async () => {
    const { calls } = at('#/evals/runs/run-q2');
    await banner();
    await screen.findByRole('heading', { name: 'Candidates' });
    expect(screen.queryByRole('heading', { name: 'Gate' })).toBeNull();
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/eval/runs/run-q2/gate')).toHaveLength(1));
  });

  it('says how many cases have a result while a run is paused too, and leaves The numbers out', async () => {
    at('#/evals/runs/run-q3', [runAnswer({ ...runs['run-q3'], status: 'paused', verdicts: runVerdicts['run-q3'], tested: runTested['run-q3'] })]);
    const b = await banner();
    expect(texts(b, '.rr-why li')).toContain('So far 9 cases have a result.');
    expect(screen.queryByRole('heading', { name: 'The numbers' })).toBeNull();
  });

  it('keeps "The run has no numbers yet." for a run that is not running or paused', async () => {
    at('#/evals/runs/run-q3', [runAnswer({ ...runs['run-q3'], status: 'failed', verdicts: runVerdicts['run-q3'], tested: runTested['run-q3'] })]);
    const b = await banner();
    expect(texts(b, '.rr-why li')).toContain('The run has no numbers yet.');
    expect(await screen.findByRole('heading', { name: 'The numbers' })).toBeTruthy();
  });
});

describe('ResultPill', () => {
  it('words each result in its tone, and a faint dash with none', () => {
    const v = (result: RunVerdict['result']): RunVerdict => ({ ...BASELINE, role: 'candidate', against: 'baseline', result });
    render(<div><ResultPill verdict={v('passed')} /><ResultPill verdict={v('failed')} /><ResultPill verdict={v('undecided')} /><ResultPill /><ResultPill verdict={null} /></div>);
    // Each is the kit's status mark with the kit's word: no pill of the screen's own.
    const tone = (word: string) => [screen.getByText(word).className, screen.getByText(word).getAttribute('data-tone')];
    expect(tone('Passed')).toEqual(['si-w', 'ok']);
    expect(tone('Failed')).toEqual(['si-w', 'fail']);
    // Amber is for a warning or something stale; a result the interval leaves open is neither.
    expect(tone('Undecided')).toEqual(['si-w', 'none']);
    expect(document.querySelector('.pill')).toBeNull();
    expect(screen.getAllByText(NONE).map((e) => e.className)).toEqual(['faint', 'faint']);
  });
});

describe('the fixture verdicts', () => {
  // Each fixture run's verdicts agree with the run: one per candidate, in the run's order, its baseline marked.
  it('give each run one verdict per candidate, in its order', () => {
    for (const [id, vs] of Object.entries(runVerdicts)) {
      const run = runs[id];
      expect(run, id).toBeTruthy();
      expect(vs.map((v) => v.candidate), id).toEqual(run.candidates.map((c) => c.raw));
      const base = run.baseline ?? run.candidates[0].raw;
      for (const v of vs) expect(v.role, `${id} ${v.candidate}`).toBe(v.candidate === base ? 'baseline' : 'candidate');
    }
  });
});
