// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { baseFixtures } from '../../fixtures/base';
import { dateShort } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { calibrations, fixtures, judgeObjects, overviews } from './fixtures';
import { type CalibrationAnswer, fewestLabels, type JudgeObject, type JudgeOverview, lowestBound, weakestCriterion } from './judges';

const calRoute = (name: string, reply: { status?: number; body?: unknown }): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/eval/judges/${name}/calibration`, reply: () => reply,
});

const overviewRoute = (name: string, reply: { status?: number; body?: unknown }): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/eval/judges/${name}`, reply: () => reply,
});

// gateHelpful is helpful's answer at gate, with 34 held-out labels.
const gateHelpful: CalibrationAnswer = {
  ...calibrations.helpful,
  status: 'gate',
  reason: '',
  calibration: {
    ...calibrations.helpful.calibration,
    status: 'gate',
    reason: '',
    metrics: {
      ...calibrations.helpful.calibration.metrics,
      criteria: [{ ...calibrations.helpful.calibration.metrics.criteria[0], held_out: 34, confusion: [[30, 0], [0, 4]] }],
    },
  },
};

// gateOverview is helpful's overview at gate: 34 held-out labels, all agreed.
const gateOverview: JudgeOverview = {
  ...overviews.helpful,
  trust: { ...overviews.helpful.trust, counts: true, status: 'gate', reason: '', labels: 34, agreed: 34, to_go: 0 },
  calibration: gateHelpful,
};

const runner: JudgeObject = {
  project: 'demo', kind: 'judge', name: 'helpful-runner', version: 1, updated_at: '2026-11-20T09:00:00Z', updated_by: 'ana@example.com',
  spec: { rubric: 'helpful', kind: 'classify', runner: 'claude/sonnet' },
};
const runnerRoutes: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: [...judgeObjects, runner] }) },
  { method: 'GET', path: '/admin/v1/objects/judge/helpful-runner', reply: () => ({ body: runner }) },
  overviewRoute('helpful-runner', {
    body: {
      judge: 'helpful-runner', version: 1, used_by: [],
      trust: {
        counts: false, status: 'uncalibrated', reason: '', labels: 0, agreed: 0, min_labels: 30, kappa: null, kappa_estimate: null, min_kappa: 0.6,
        labels_now: 34, to_go: 30,
      },
      what: { rubric: 'helpful', rubric_version: 1, criteria: overviews.helpful.what.criteria, kind: 'classify', runner: 'claude/sonnet', reasoning: false },
      calibration: { judge: 'helpful-runner', version: 1, status: 'uncalibrated', calibration: null, history: [] },
    } satisfies JudgeOverview,
  }),
  calRoute('helpful-runner', { body: { judge: 'helpful-runner', version: 1, status: 'uncalibrated', calibration: null, history: [] } }),
];

// row is the list row of a judge, found by its name's link.
async function row(name: string): Promise<HTMLElement> {
  const link = await screen.findByRole('link', { name });
  return link.closest('tr') as HTMLElement;
}

// card is the card under a section's heading.
async function card(title: string): Promise<HTMLElement> {
  return (await screen.findByRole('heading', { name: title })).closest('.card') as HTMLElement;
}

// criterionRow is one criterion's row in Agreement by criterion.
// cssOf is a stylesheet beside this test, without its comments: jsdom lays nothing out, so a layout rule is read
// from the file.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

async function criterionRow(name: string): Promise<HTMLElement> {
  const agreement = await card('Agreement by criterion');
  return within(agreement).getByText(name).closest('.jg-crit') as HTMLElement;
}

const rowNames = () => [...document.querySelectorAll('tbody a.jg-name')].map((a) => a.textContent);

describe('judges list', () => {
  it('lists each judge with its status and distance from the bar', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const helpful = await row('helpful');
    expect(rowNames()).toEqual(['helpful', 'helpful-pair', 'tone']);
    expect(within(helpful).getByText('v2')).toBeTruthy();
    expect(within(helpful).getByText('classify')).toBeTruthy();
    expect(within(helpful).getByText('small-2')).toBeTruthy();
    expect(await within(helpful).findByText('advisory')).toBeTruthy();
    expect(within(helpful).getByText('too few held-out labels')).toBeTruthy();
    expect(within(helpful).getByText('19 of 30 held-out labels')).toBeTruthy();
    expect(within(helpful).getByText('Agreement 1.00, lowest likely 1.00, needs 0.60')).toBeTruthy();
    const tone = await row('tone');
    expect(within(tone).getByText('advisory')).toBeTruthy();
    expect(within(tone).getByText('12 of 30 held-out labels')).toBeTruthy();
    expect(within(tone).getByText('Agreement 0.71, lowest likely 0.42, needs 0.60')).toBeTruthy();
    const pair = await row('helpful-pair');
    expect(within(pair).getByText('pairwise')).toBeTruthy();
    expect(within(pair).getByText('uncalibrated').className).toBe('pill nt');
    expect(within(pair).queryByText(/held-out labels/)).toBeNull();
  });

  it('draws the shared dash, not a blank, where a judge has no calibration to hold against the bar', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const pair = await row('helpful-pair');
    await within(pair).findByText('uncalibrated');
    const dist = [...pair.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Against the bar')!;
    expect(dist.querySelector('.dtbl-v')!.textContent).toBe('–');
  });

  it('links each judge to its page', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    expect((await screen.findByRole('link', { name: 'tone' })).getAttribute('href')).toBe('#/judges/tone');
  });

  it('keeps the list when one calibration read fails', async () => {
    renderWithApp({ routes: [calRoute('tone', { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }), ...fixtures], hash: '#/judges' });
    await within(await row('helpful')).findByText('advisory');
    expect(rowNames()).toEqual(['helpful', 'helpful-pair', 'tone']);
    const tone = await row('tone');
    expect(within(tone).getByText('-')).toBeTruthy();
    expect(within(tone).queryByText('advisory')).toBeNull();
    expect(screen.queryByText('the store is down')).toBeNull();
  });

  it('reads at most 50 calibrations, and a row past 50 shows "-"', async () => {
    const many = Array.from({ length: 52 }, (_, i) => ({ ...judgeObjects[1], name: `j-${String(i).padStart(2, '0')}` }));
    const { calls } = renderWithApp({
      routes: [
        { method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: many }) },
        { method: 'GET', path: /^\/admin\/v1\/eval\/judges\/([^/]+)\/calibration$/, reply: () => ({ body: calibrations.tone }) },
        ...fixtures,
      ],
      hash: '#/judges',
    });
    await within(await row('j-49')).findByText('advisory');
    expect(within(await row('j-50')).getByText('-')).toBeTruthy();
    expect(within(await row('j-51')).queryByText('advisory')).toBeNull();
    expect(calls.filter((c) => c.path.endsWith('/calibration'))).toHaveLength(50);
    expect(calls.filter((c) => c.path === '/admin/v1/objects/rubric/tone')).toHaveLength(1);
  });

  it('shows the empty state', async () => {
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: [] }) }, ...fixtures], hash: '#/judges' });
    expect(await screen.findByText('No judges yet')).toBeTruthy();
    expect(screen.getByText('A judge grades answers with a rubric. Create one with New judge.')).toBeTruthy();
    expect(screen.queryByText(/kind: judge/)).toBeNull();
  });

  it('tells a reader who may create a judge', async () => {
    renderWithApp({
      routes: [
        { method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: [] }) },
        { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) },
        ...fixtures,
      ],
      hash: '#/judges',
    });
    expect(await screen.findByText('A judge grades answers with a rubric. Someone with the change role creates one here.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New judge' })).toBeNull();
  });

  it('names what a judge runs, with the whole name on hover', async () => {
    const panel: JudgeObject = { ...runner, name: 'helpful-panel', spec: { rubric: 'helpful', kind: 'classify', panel: ['m1', 'm2'] } };
    renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: [...judgeObjects, runner, panel] }) }, ...runnerRoutes, ...fixtures],
      hash: '#/judges',
    });
    const runs = async (name: string, text: string) => within(await row(name)).getByText(text).getAttribute('title');
    expect(await runs('helpful-panel', 'panel m1, m2')).toBe('panel m1, m2');
    expect(await runs('helpful-runner', 'runner claude/sonnet')).toBe('runner claude/sonnet');
    expect(await runs('helpful', 'small-2')).toBe('small-2');
  });

  it("reads each judge's calibration as before, never its overview", async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    expect(await within(await row('tone')).findByText('advisory')).toBeTruthy();
    const paths = calls.map((c) => c.path);
    for (const name of ['helpful', 'tone', 'helpful-pair']) {
      expect(paths).toContain(`/admin/v1/eval/judges/${name}/calibration`);
      expect(paths).not.toContain(`/admin/v1/eval/judges/${name}`);
    }
  });

  it('filters by kind, status, rubric and text, in the address', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    await user.type(screen.getByLabelText('Filter judges'), 'kind:pairwise{Enter}');
    await waitFor(() => expect(rowNames()).toEqual(['helpful-pair']));
    expect(window.location.hash).toBe('#/judges?kind=pairwise');

    window.location.hash = '#/judges?rubric=helpful';
    await waitFor(() => expect(rowNames()).toEqual(['helpful', 'helpful-pair']));
    window.location.hash = '#/judges?q=mid-1';
    await waitFor(() => expect(rowNames()).toEqual(['tone']));
    window.location.hash = '#/judges?status=uncalibrated';
    await waitFor(() => expect(rowNames()).toEqual(['helpful-pair']));
    window.location.hash = '#/judges?status=gate';
    expect(await screen.findByText('No judges match.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Clear the filter' }).getAttribute('href')).toBe('#/judges');
  });

  it('refuses a status it does not know, and says a status filter reads only the first 50 judges', async () => {
    const many: JudgeObject[] = Array.from({ length: 51 }, (_, i) => ({
      ...judgeObjects[0], name: `judge-${String(i).padStart(2, '0')}`,
    }));
    const { user } = renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: many }) }, ...fixtures],
      hash: '#/judges',
    });
    await row('judge-50');
    await user.type(screen.getByLabelText('Filter judges'), 'status:great{Enter}');
    expect(await screen.findByText(/"great" is not a status/)).toBeTruthy();
    window.location.hash = '#/judges?status=advisory';
    expect(await screen.findByText('Status is read for the first 50 judges by name; a judge past them never matches a status filter.')).toBeTruthy();
    await waitFor(() => expect(rowNames()).not.toContain('judge-50'));
  });

  it('reads status for the first 50 judges of the whole list, whatever else the filter holds', async () => {
    const many: JudgeObject[] = Array.from({ length: 51 }, (_, i) => ({
      ...judgeObjects[0], name: `judge-${String(i).padStart(2, '0')}`,
    }));
    // Every judge-NN calibration answers advisory, so only the cap on reads keeps a judge out.
    const advisory: FixtureRoute = {
      method: 'GET', path: /^\/admin\/v1\/eval\/judges\/(judge-\d\d)\/calibration$/,
      reply: (_req, m) => ({ body: { ...calibrations.helpful, judge: m![1] } }),
    };
    renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: many }) }, advisory, ...fixtures],
      hash: '#/judges?status=advisory',
    });
    await waitFor(() => expect(rowNames()).toHaveLength(50));
    expect(rowNames()).toContain('judge-49');
    expect(rowNames()).not.toContain('judge-50');
    // judge-50 holds the text too, but it is past the first 50 of the whole list, so its status is never read.
    window.location.hash = '#/judges?status=advisory&q=5';
    await waitFor(() => expect(rowNames()).toEqual(['judge-05', 'judge-15', 'judge-25', 'judge-35', 'judge-45']));
  });

  it('waits for the calibrations before a status filter says no judge matches', async () => {
    let answer = () => {};
    const held = new Promise<void>((r) => {
      answer = r;
    });
    const slow: FixtureRoute = {
      method: 'GET', path: /^\/admin\/v1\/eval\/judges\/[^/]+\/calibration$/,
      reply: async () => {
        await held;
        return { status: 404, body: { error: { code: 'not_found', message: 'no calibration' } } };
      },
    };
    renderWithApp({ routes: [slow, ...fixtures], hash: '#/judges?status=gate' });
    await screen.findByLabelText('Filter judges');
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText('No judges match.')).toBeNull();
    expect(screen.queryByRole('table', { name: 'Judges' })).toBeNull();
    answer();
    expect(await screen.findByText('No judges match.')).toBeTruthy();
  });

  it('ticks only the judges a filter shows', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges?rubric=helpful' });
    await waitFor(() => expect(rowNames()).toEqual(['helpful', 'helpful-pair']));
    await user.click(screen.getByRole('checkbox', { name: 'Select all shown rows' }));
    expect(within(screen.getByRole('group', { name: 'Selected judges' })).getByText('2 selected')).toBeTruthy();
    window.location.hash = '#/judges';
    await waitFor(() => expect(rowNames()).toEqual(['helpful', 'helpful-pair', 'tone']));
    expect(screen.queryByRole('group', { name: 'Selected judges' })).toBeNull();
  });

  it('shows a runner judge as not run', async () => {
    renderWithApp({ routes: [...runnerRoutes, ...fixtures], hash: '#/judges' });
    const r = await row('helpful-runner');
    expect(within(r).getByText('runner claude/sonnet')).toBeTruthy();
    expect(within(r).getByText('not run')).toBeTruthy();
    window.location.hash = '#/judges/helpful-runner';
    expect(await screen.findByText(/This version runs no runner judge/)).toBeTruthy();
    expect(await screen.findByRole('heading', { name: 'Not run: bobr runs no runner judge' })).toBeTruthy();
    expect(screen.getByText('A runner, which bobr does not run')).toBeTruthy();
    expect(screen.queryByText(/only from the CLI/)).toBeNull();
    expect(screen.queryByRole('link', { name: /^Label (answers|[\d,]+ more)$/ })).toBeNull();
    expect(screen.queryByText(/bobr judge calibrate/)).toBeNull();
    expect(screen.queryByText('Not calibrated yet')).toBeNull();
    expect(within(await card('Versions')).getByText('not calibrated')).toBeTruthy();
    expect(within(await card('Versions')).getByText('not calibrated').className).toBe('pill nt');
  });
});

describe('judge page', () => {
  it('shows the status of every version', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const versions = await card('Versions');
    const v2 = within(versions).getByText('v2').closest('.jg-ver') as HTMLElement;
    expect(within(v2).getByText('not trusted yet')).toBeTruthy();
    expect(within(v2).getByText('not trusted yet').className).toContain('am');
    expect(within(v2).getByText(`Calibrated ${dateShort(calibrations.helpful.calibration.created_at)}`)).toBeTruthy();
    const v1 = within(versions).getByText('v1').closest('.jg-ver') as HTMLElement;
    expect(within(v1).getByText('not calibrated')).toBeTruthy();
    expect(within(v1).getByText('Never calibrated')).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Judges' }).getAttribute('href')).toBe('#/judges');
    expect(within(header).getByText('v2')).toBeTruthy();
    expect(within(header).queryByText('advisory')).toBeNull();
  });

  it('says each criterion in two labelled lines: its agreement against the bar, and its held-out labels', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const warmth = await criterionRow('warmth');
    expect(within(warmth).getByText('How warm is the reply?')).toBeTruthy();
    expect(within(warmth).getByText('weighted')).toBeTruthy();
    const lines = () => [...document.querySelectorAll('.jg-crit .jg-line > span:first-child')].map((s) => s.textContent);
    expect([...warmth.querySelectorAll('.jg-line > span:first-child')].map((s) => s.textContent)).toEqual([
      'Agreement 0.71, lowest likely 0.42, needs 0.60',
      'Held-out labels 12 of 30, 18 to go',
    ]);
    // The range it likely lies in stays drawn under the agreement: no line says its upper end.
    expect(warmth.querySelector('.jg-line .jg-iv')!.getAttribute('aria-label')).toBe('Interval 0.42 to 0.88 on -1 to 1, the bar at 0.60');
    for (const gone of ['75%', 'accuracy', 'below the bar', 'too few labels', 'likely between 0.42 and 0.88']) {
      expect(within(warmth).queryByText(gone)).toBeNull();
    }
    expect(screen.getByText('Held-out labels; the bar is 30 labels and a lowest likely agreement of 0.60')).toBeTruthy();
    window.location.hash = '#/judges/helpful';
    await screen.findAllByText('Does the reply answer what the customer asked?');
    await criterionRow('helpful');
    expect(lines()).toEqual(['Agreement 1.00, lowest likely 1.00, needs 0.60', 'Held-out labels 19 of 30, 11 to go']);
  });

  it('draws the label bar near-black on its track, as the trust card does, and the agreement range dark grey', async () => {
    const css = await cssOf('judges.css');
    expect(css).toMatch(/\.jg \.jg-track \.jg-fill\{[^}]*background:var\(--text\)\}/);
    expect(css).toMatch(/\.jg \.jg-iv \.jg-fill,\.jg \.jg-iv \.jg-dot\{background:var\(--text-2\)\}/);
    expect(css).not.toMatch(/jg-pb\.short|--amber-dot/);
    expect(css).not.toMatch(/\.jg-(fill|dot)\{[^}]*--violet/);
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    expect((await criterionRow('warmth')).querySelector('.jg-line .jg-pb')!.className).toBe('jg-track jg-pb'); // 12 of 30, no amber part
  });

  it('draws the matrix in hairline rows beside Precision and Recall, an agreeing count green with a dot', async () => {
    const css = await cssOf('judges.css');
    expect(css).toMatch(/\.jg \.jg-cmbox\{display:grid;grid-template-columns:minmax\(0,1fr\) minmax\(0,1fr\);gap:32px;align-items:start\}/);
    expect(css).toMatch(/\.jg \.jg-cm th,\.jg \.jg-cm td\{padding:8px 12px;border-bottom:1px solid var\(--line\)\}/);
    expect(css).toMatch(/\.jg \.jg-cm\{width:100%;border-collapse:collapse;font-size:14px\}/);
    expect(css).toMatch(/\.jg \.jg-cm td\.jg-agree\{color:var\(--green\);font-weight:600\}/);
    expect(css).toMatch(/\.jg \.jg-adot\{[^}]*width:6px;height:6px;[^}]*background:var\(--green-dot\)/);
    expect(css).not.toMatch(/\.jg-cm[^{]*\{[^}]*(border:1px|background)/);
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.jg \.jg-cmbox\{grid-template-columns:minmax\(0,1fr\);gap:16px\}/);
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const table = await screen.findByRole('table', { name: 'Confusion matrix of helpful' });
    expect([...table.closest('.jg-cmbox')!.children].map((c) => c.className)).toEqual(['jg-wide', 'jg-kv']);
    const agree = [...table.querySelectorAll('td.jg-agree')];
    expect(agree.map((td) => td.querySelector('i.jg-adot')?.getAttribute('aria-hidden'))).toEqual(['true', 'true']);
  });

  it('shows a judge at gate', async () => {
    renderWithApp({ routes: [calRoute('helpful', { body: gateHelpful }), overviewRoute('helpful', { body: gateOverview }), ...fixtures], hash: '#/judges' });
    const helpful = await row('helpful');
    const pill = await within(helpful).findByText('gate');
    expect(pill.className).toContain('gr');
    expect(within(helpful).getByText('34 held-out labels (30 needed)')).toBeTruthy();
    window.location.hash = '#/judges/helpful';
    expect(await screen.findByRole('heading', { name: 'Trusted: its scores count' })).toBeTruthy();
    await screen.findAllByText('Does the reply answer what the customer asked?');
    const c = await criterionRow('helpful');
    expect(within(c).getByText('Held-out labels 34 (30 needed)')).toBeTruthy();
  });

  it('shows the confusion matrix with people as rows', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const table = await screen.findByRole('table', { name: 'Confusion matrix of helpful' });
    expect(within(table).getAllByRole('rowheader').map((h) => h.textContent)).toEqual(['People: yes', 'People: no']);
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Judge: yes', 'Judge: no']);
    expect([...table.querySelectorAll('tbody td')].map((td) => td.textContent)).toEqual(['17', '0', '0', '2']);
    expect([...table.querySelectorAll('td.jg-agree')].map((td) => td.textContent)).toEqual(['17', '2']);
    const matrix = table.closest('.card') as HTMLElement;
    expect(within(matrix).getAllByText('100%')).toHaveLength(4);
  });

  it('orders the matrix by the rubric and shows agreement on codes', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const table = await screen.findByRole('table', { name: 'Confusion matrix of warmth' });
    expect(within(table).getAllByRole('rowheader').map((h) => h.textContent)).toEqual(['People: cold', 'People: neutral', 'People: warm']);
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Judge: cold', 'Judge: neutral', 'Judge: warm']);
    // Rows are the people's choice: 1 cold by people was neutral by the judge, 1 neutral was warm, 1 warm was neutral.
    expect([...table.querySelectorAll('tbody td')].map((td) => td.textContent)).toEqual(['3', '1', '0', '0', '4', '1', '0', '1', '2']);
    expect([...table.querySelectorAll('td.jg-agree')].map((td) => td.textContent)).toEqual(['3', '4', '2']);
    const matrix = table.closest('.card') as HTMLElement;
    expect(within(matrix).getByText('too_formal')).toBeTruthy();
    expect(within(matrix).getByText('83%')).toBeTruthy();
  });

  it('flags the bias checks', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    let bias = await card('Bias checks');
    const check = (label: string) => within(bias).getByText(label).closest('.jg-check') as HTMLElement;
    expect(within(check('Length bias')).getByText('0.27')).toBeTruthy();
    expect(within(check('Length bias')).getByText('flagged').className).toContain('warn');
    expect(within(check('Same model family as the candidate')).getByText('yes').className).toContain('warn');
    expect(within(bias).queryByText('Position flips')).toBeNull();
    window.location.hash = '#/judges/helpful';
    await screen.findAllByText('Does the reply answer what the customer asked?');
    bias = await card('Bias checks');
    expect(within(check('Length bias')).getByText('0.05')).toBeTruthy();
    expect(within(bias).queryByText('flagged')).toBeNull();
    expect(within(check('Same model family as the candidate')).getByText('no').className).toContain('ok');
  });

  it('shows position flips for a pairwise judge, and a check not computed', async () => {
    const pair: CalibrationAnswer = {
      ...calibrations['helpful-pair'],
      status: 'advisory',
      calibration: {
        ...calibrations.helpful.calibration, judge: 'helpful-pair', judge_version: 1,
        metrics: { ...calibrations.helpful.calibration.metrics, bias: { length_corr_diff: null, same_family: false, flip_rate: 0.125 } },
      },
    };
    renderWithApp({ routes: [overviewRoute('helpful-pair', { body: { ...overviews['helpful-pair'], calibration: pair } }), ...fixtures], hash: '#/judges/helpful-pair' });
    const bias = await card('Bias checks');
    const check = (label: string) => within(bias).getByText(label).closest('.jg-check') as HTMLElement;
    expect(within(check('Position flips')).getByText('13%')).toBeTruthy();
    const length = within(check('Length bias')).getByText('not computed');
    expect(length.className).toBe('st');
  });

  it('shows the people\'s agreement or why it is missing', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    let people = await card('People\'s agreement');
    expect(people.textContent).toContain('Krippendorff\'s alpha 0.64 on 8 items two people labelled');
    window.location.hash = '#/judges/helpful';
    await screen.findAllByText('Does the reply answer what the customer asked?');
    people = await card('People\'s agreement');
    expect(people.textContent).toContain('Not computed: no item has two labels yet.');
    expect(people.textContent).toContain('Not computed: no item has two labels yet. Give the rubric a Labelled twice share with Edit rubric, under What it judges, so a second person labels some items.');
    expect(within(people).queryByText('double_label_share')).toBeNull();
  });

  it('shows the dev labels, each count singular or plural', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    expect((await card('Dev labels')).textContent).toContain('15 pairs, 1 disagreement, 1 grader error');
    window.location.hash = '#/judges/tone';
    await screen.findAllByText('How warm is the reply?');
    expect((await card('Dev labels')).textContent).toContain('10 pairs, 3 disagreements, 0 grader errors');
  });

  it('draws an interval of one point as a dot at its value', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const iv = (await criterionRow('helpful')).querySelector('.jg-iv') as HTMLElement;
    // helpful's kappa is 1.00 in [1.00, 1.00]: a dot at the right end, no fill.
    expect(iv.querySelector('.jg-fill')).toBeNull();
    expect((iv.querySelector('.jg-dot') as HTMLElement).style.left).toBe('100%');
    window.location.hash = '#/judges/tone';
    await screen.findAllByText('How warm is the reply?');
    const tone = (await criterionRow('warmth')).querySelector('.jg-iv') as HTMLElement;
    expect(tone.querySelector('.jg-fill')).toBeTruthy();
    expect(tone.querySelector('.jg-dot')).toBeNull();
  });

  it('draws the drift line with the bar', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    let drift = await card('Drift');
    const points = drift.querySelectorAll('svg circle');
    expect(points).toHaveLength(4);
    expect(drift.querySelectorAll('svg line[stroke-dasharray]')).toHaveLength(1);
    expect(points[0].querySelector('title')?.textContent).toContain(dateShort(calibrations.tone.history[2].created_at));
    expect(points[3].querySelector('title')?.textContent).toContain('0.42');
    expect(within(drift).queryByText('One calibration so far')).toBeNull();
    // The first and last dates sit under the axis.
    const dates = [...drift.querySelectorAll('svg text.jg-date')].map((t) => t.textContent);
    expect(dates).toEqual([dateShort(calibrations.tone.history[2].created_at), dateShort(calibrations.tone.calibration.created_at)]);
  });

  describe('on a narrow box', () => {
    afterEach(() => {
      vi.unstubAllGlobals();
    });

    it('draws the drift at the width of its box, so its text keeps its size', async () => {
      // jsdom has no ResizeObserver: this one reports a phone's card, 330px wide, as soon as it observes.
      vi.stubGlobal('ResizeObserver', class {
        cb: ResizeObserverCallback;
        constructor(cb: ResizeObserverCallback) {
          this.cb = cb;
        }
        observe() {
          this.cb([{ contentRect: { width: 330 } } as ResizeObserverEntry], this as unknown as ResizeObserver);
        }
        unobserve() {}
        disconnect() {}
      });
      renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
      const svg = (await card('Drift')).querySelector('svg') as SVGSVGElement;
      await waitFor(() => expect(svg.getAttribute('width')).toBe('330'));
      expect(svg.getAttribute('viewBox')).toBe(`0 0 330 ${svg.getAttribute('height')}`);
      const xs = [...svg.querySelectorAll('circle')].map((c) => Number(c.getAttribute('cx')));
      expect(Math.max(...xs)).toBeLessThanOrEqual(330);
    });
  });

  it('draws one point with one calibration so far', async () => {
    renderWithApp({ routes: [overviewRoute('helpful', { body: { ...overviews.helpful, calibration: { ...calibrations.helpful, history: [] } } }), ...fixtures], hash: '#/judges/helpful' });
    const drift = await card('Drift');
    expect(drift.querySelectorAll('svg circle')).toHaveLength(1);
    expect(within(drift).getByText('One calibration so far')).toBeTruthy();
    expect([...drift.querySelectorAll('svg text.jg-date')].map((t) => t.textContent)).toEqual([dateShort(calibrations.helpful.calibration.created_at)]);
  });

  // before is helpful before its first calibration as the server answers it: the held-out labels people already
  // gave count toward to_go.
  const before = (labels: number, toGo: number): JudgeOverview => ({
    ...overviews.helpful,
    trust: { ...overviews.helpful.trust, status: 'uncalibrated', reason: '', labels, agreed: 0, kappa: null, kappa_estimate: null, to_go: toGo, calibrated_at: undefined, run: undefined },
    calibration: { ...overviews.helpful.calibration, status: 'uncalibrated', calibration: null, history: [] },
  });

  it('before the first calibration, makes labelling the next step while held-out labels are short', async () => {
    renderWithApp({ routes: [overviewRoute('helpful', { body: before(19, 11) }), ...fixtures], hash: '#/judges/helpful' });
    const trust = (await screen.findByRole('heading', { name: 'Not trusted yet: it has not been calibrated' })).closest('section') as HTMLElement;
    for (const text of ['19 of 30 held-out labels', '11 to go', 'Never calibrated']) expect(trust.textContent).toContain(text);
    expect(within(trust).getByRole('link', { name: 'Label answers' }).className).toContain('pri');
    expect(within(trust).getByRole('button', { name: 'Calibrate' }).className).toContain('out');
    expect([...trust.querySelectorAll('.jt-go > .btn')].map((b) => b.textContent)).toEqual(['Calibrate', 'Label answers']);
  });

  it('before the first calibration, makes calibrating the next step once the held-out labels are enough', async () => {
    renderWithApp({ routes: [overviewRoute('helpful', { body: before(31, 0) }), ...fixtures], hash: '#/judges/helpful' });
    const trust = (await screen.findByRole('heading', { name: 'Not trusted yet: it has not been calibrated' })).closest('section') as HTMLElement;
    for (const text of ['It has the held-out labels it needs. Calibrate it against them.', 'Enough labels']) expect(trust.textContent).toContain(text);
    expect(within(trust).getByRole('link', { name: 'Label answers' }).className).toContain('out');
    expect(within(trust).getByRole('button', { name: 'Calibrate' }).className).toContain('pri');
    expect([...trust.querySelectorAll('.jt-go > .btn')].map((b) => b.textContent)).toEqual(['Label answers', 'Calibrate']);
  });

  it('explains a judge that is not calibrated yet', async () => {
    const fresh: JudgeOverview = {
      ...overviews.helpful, judge: 'fresh', version: 1,
      trust: { ...overviews.helpful.trust, status: 'uncalibrated', reason: '', labels: 0, agreed: 0, kappa: null, kappa_estimate: null, to_go: 30, calibrated_at: undefined, run: undefined },
      calibration: { judge: 'fresh', version: 1, status: 'uncalibrated', calibration: null, history: [] },
    };
    renderWithApp({ routes: [overviewRoute('fresh', { body: fresh }), ...fixtures], hash: '#/judges/fresh' });
    expect(await screen.findByRole('heading', { name: 'Not trusted yet: it has not been calibrated' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Label answers' }).getAttribute('href')).toBe('#/labels/helpful');
    const empty = (await screen.findByText('Not calibrated yet')).closest('.empty') as HTMLElement;
    expect(within(empty).getByRole('link', { name: 'Labels' }).getAttribute('href')).toBe('#/labels/helpful');
    expect(empty.textContent).toContain('then calibrate it with Calibrate at the top of the page.');
    expect(screen.queryByRole('table', { name: /Confusion matrix/ })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Drift' })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Bias checks' })).toBeNull();
    expect(within(await card('Versions')).getByText('Never calibrated')).toBeTruthy();
  });

  it('says a pairwise judge is not calibrated yet and has no numbers', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful-pair' });
    expect(await screen.findByRole('heading', { name: 'Not trusted: a judge that compares two answers is not calibrated yet' })).toBeTruthy();
    expect(screen.getByText('No numbers')).toBeTruthy();
    // Exact words: a bare /^Label/ would also match the section's "Labels" tab.
    expect(screen.queryByRole('link', { name: /^Label (answers|[\d,]+ more)$/ })).toBeNull();
    expect(screen.queryByText(/bobr judge calibrate/)).toBeNull();
  });

  it('says when the judge does not exist, at the top of the page', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/missing' });
    expect(await screen.findByText('No judge named missing')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All judges' }).getAttribute('href')).toBe('#/judges');
    // Inside the scroll content, as the other pages' empty states, not centred in the page.
    expect(screen.getByText('No judge named missing').closest('.scroll > .content')).toBeTruthy();
  });

  it('shows a failed read with a retry', async () => {
    let fail = true;
    const { user } = renderWithApp({
      routes: [
        {
          method: 'GET', path: '/admin/v1/eval/judges/tone',
          reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } } : { body: overviews.tone }),
        },
        ...fixtures,
      ],
      hash: '#/judges/tone',
    });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findAllByText('How warm is the reply?')).not.toHaveLength(0);
  });

  it('leads with whether its scores count, then what it judges, and the numbers lower down', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const lead = await screen.findByRole('heading', {
      name: 'Not trusted yet: it agrees with people on 19 of 19 held-out answers, but 30 are needed before its scores count',
    });
    const trust = lead.closest('section') as HTMLElement;
    // The trust card is the page's first card.
    expect((document.querySelector('.scroll > .content') as HTMLElement).firstElementChild).toBe(trust);
    expect(within(trust).getByRole('link', { name: 'Label 11 more' }).getAttribute('href')).toBe('#/labels/helpful');
    expect(within(trust).getByRole('progressbar', { name: 'Held-out labels' }).getAttribute('aria-valuenow')).toBe('19');
    for (const text of ['19 of 30 held-out labels', '11 to go', 'Agreement 1.00, lowest likely 1.00, needs 0.60', `Calibrated ${dateShort(calibrations.helpful.calibration.created_at)} in run run-cal-h3`]) {
      expect(trust.textContent).toContain(text);
    }
    expect(within(trust).getByRole('link', { name: 'run-cal-h3' }).getAttribute('href')).toBe('#/evals/runs/run-cal-h3');
    // Then what it judges, then "The numbers" with today's cards under it.
    const order = [lead, ...['What it judges', 'The numbers', 'Versions', 'Agreement by criterion'].map((name) => screen.getByRole('heading', { name }))];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
    // One read: the overview carries the calibration, the judge's kind and the rubric's questions and bar.
    const paths = calls.map((c) => c.path);
    expect(paths.filter((p) => p === '/admin/v1/eval/judges/helpful')).toHaveLength(1);
    for (const p of ['/admin/v1/eval/judges/helpful/calibration', '/admin/v1/objects/judge/helpful', '/admin/v1/objects/rubric/helpful']) {
      expect(paths).not.toContain(p);
    }
  });

  it('writes the headline in the text colour at weight 600, the icon carrying the state, and its buttons on one row', async () => {
    const css = await cssOf('judge-trust.css');
    expect(css).toMatch(/\.jg \.jt-title\{margin:0;font-size:18px;font-weight:600;letter-spacing:-\.01em;line-height:1\.4;text-wrap:balance;color:var\(--text\)\}/);
    expect(css).not.toMatch(/jt-lead/);
    expect(css).toMatch(/\.jg \.jt-go\{display:flex;flex-wrap:wrap;align-items:center;align-self:start;justify-content:flex-end;gap:8px;max-width:320px\}/);
    expect(css).toMatch(/\.jg \.jt-go > \.jg-run\{flex-basis:100%;order:1;margin:0;text-align:right\}/);
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const lead = await screen.findByRole('heading', { name: /^Not trusted yet: / });
    expect(lead.children).toHaveLength(0);
    expect(lead.closest('section')!.querySelector('.jt-ic')!.className).toBe('jt-ic warn');
  });

  it('says what it judges, what it runs on and who uses it', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const what = await card('What it judges');
    expect(within(what).getByText('Does the reply answer what the customer asked?')).toBeTruthy();
    expect(within(what).getByRole('list', { name: 'Choices for helpful' }).textContent).toBe('yesscores 1noscores 0');
    expect(within(what).getByRole('link', { name: 'small-2' }).getAttribute('href')).toBe('#/models/small-2');
    expect(what.textContent).toContain(', thinking Low');
    expect(what.textContent).toContain('It gives a short reason before each choice.');
    expect(within(what).getByRole('link', { name: 'support-quality' }).getAttribute('href')).toBe('#/evals?suite=support-quality');
    expect(what.textContent).toContain('v2');
    window.location.hash = '#/judges/tone';
    // The question shows in What it judges and in Agreement by criterion.
    await screen.findAllByText('How warm is the reply?');
    const tone = await card('What it judges');
    expect(tone.textContent).toContain('No suite uses it yet');
    expect(tone.textContent).not.toContain('short reason');
    // The next step sits in the trust card above.
    expect(screen.getByRole('link', { name: 'Label 18 more' }).getAttribute('href')).toBe('#/labels/tone');
  });

  it('at gate, offers labelling but not as the next step, and keeps the bar in range', async () => {
    renderWithApp({ routes: [overviewRoute('helpful', { body: gateOverview }), ...fixtures], hash: '#/judges/helpful' });
    const trust = (await screen.findByRole('heading', { name: 'Trusted: its scores count' })).closest('section') as HTMLElement;
    expect(trust.textContent).toContain('It agrees with people on 34 of 34 held-out answers. Agreement 1.00, lowest likely 1.00, needs 0.60.');
    expect(within(trust).getByRole('link', { name: 'Label answers' }).className).toContain('out');
    for (const text of ['34 held-out labels (30 needed)', 'Enough labels']) expect(trust.textContent).toContain(text);
    // 34 labels against a bar of 30: the bar is full, and its value stays within its range.
    const bar = within(trust).getByRole('progressbar', { name: 'Held-out labels' });
    expect(bar.getAttribute('aria-valuenow')).toBe('30');
    expect(bar.getAttribute('aria-valuetext')).toBe('34 held-out labels (30 needed)');
    expect((bar.firstElementChild as HTMLElement).style.width).toBe('100%');
  });

  it("names a panel judge's models with its thinking level", async () => {
    const panel: JudgeOverview = {
      ...overviews.helpful,
      what: { ...overviews.helpful.what, model: undefined, panel: ['small-1', 'large-1'], thinking: 'high', reasoning: false },
    };
    renderWithApp({ routes: [overviewRoute('helpful', { body: panel }), ...fixtures], hash: '#/judges/helpful' });
    const what = await card('What it judges');
    expect(within(what).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect(within(what).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(what.textContent).toContain('small-1, large-1, thinking High');
    expect(what.textContent).toContain('A panel of 2 models');
    expect(what.textContent).not.toContain('short reason');
  });

  it('is a tab of Evals', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Evals' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Evals' })).getByRole('link', { name: 'Judges' }).getAttribute('aria-current')).toBe('page');
    window.location.hash = '#/judges/tone';
    await screen.findAllByText('How warm is the reply?');
    await waitFor(() => expect(within(nav).getByRole('link', { name: 'Evals' }).getAttribute('aria-current')).toBe('page'));
  });

  it('links the rubric a judge reads to its page', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const what = (await screen.findByRole('heading', { name: 'What it judges' })).closest('.jw') as HTMLElement;
    expect(within(what).getByRole('link', { name: 'helpful' }).getAttribute('href')).toBe('#/labels/helpful');
  });
});

describe('the demo', () => {
  // install.ts loads every screen's fixtures in folder order, then the base ones, and the first route
  // that matches answers. evals/ comes before judges/, so a calibration route there hid these.
  const demo = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../*/fixtures.ts', { eager: true })).flatMap((m) => m.fixtures ?? []);
  const get = (path: string) => fixtureTransport([...demo, ...baseFixtures()])({ method: 'GET', path, query: new URLSearchParams(), headers: {} });

  it("answers a judge's calibration from this screen's fixtures", async () => {
    for (const name of ['tone', 'helpful'] as const) {
      const res = await get(`/admin/v1/eval/judges/${name}/calibration`);
      expect(res.status).toBe(200);
      const body = JSON.parse(res.body) as CalibrationAnswer;
      expect(body.calibration?.metrics.criteria[0].kappa).toBe(calibrations[name].calibration.metrics.criteria[0].kappa);
    }
  });

  it("answers a judge's overview from this screen's fixtures, with the numbers of its calibration", async () => {
    for (const name of ['helpful', 'tone', 'helpful-pair'] as const) {
      const res = await get(`/admin/v1/eval/judges/${name}`);
      expect(res.status).toBe(200);
      const o = JSON.parse(res.body) as JudgeOverview;
      const c = calibrations[name].calibration;
      // helpful-pair is never calibrated: its labels are its rubric's held-out labels, which helpful's calibration counted.
      expect(o.trust.labels).toBe(fewestLabels(c ?? calibrations.helpful.calibration));
      expect(o.trust.kappa).toBe(c ? lowestBound(c) : null);
      expect(o.trust.kappa_estimate).toBe(c ? weakestCriterion(c)!.kappa : null);
      expect(o.trust.to_go).toBe(Math.max(0, o.trust.min_labels - o.trust.labels));
      if (c) {
        const m = c.metrics.criteria[0];
        expect(o.trust.agreed).toBe(m.confusion.reduce((n, row, i) => n + (row[i] ?? 0), 0));
        expect(o.trust.run).toBe(c.run_id);
        expect(o.trust.calibrated_at).toBe(c.created_at);
      }
    }
  });
});
