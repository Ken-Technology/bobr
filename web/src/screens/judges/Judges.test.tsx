// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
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
// judgeLinks are the links of the judges list that are a judge's own name: its row's link. A rubric is often named as
// its judge, and its tag in the row, the kit's link to the rubric, then has that name too.
const judgeLinks = (name: string) => screen.queryAllByRole('link', { name }).filter((a) => a.classList.contains('dtbl-link'));
const judgeLink = (name: string) => waitFor(() => {
  const [a] = judgeLinks(name);
  expect(a, name).toBeTruthy();
  return a;
});

async function row(name: string): Promise<HTMLElement> {
  return (await judgeLink(name)).closest('tr') as HTMLElement;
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

// cells is a table's values as drawn, a list per row: what each cell shows after its column's name.
const cells = (table: HTMLElement) => [...table.querySelectorAll('tbody tr.dtbl-row')].map((tr) => [...tr.querySelectorAll('td .dtbl-v')].map((v) => v.textContent));
const rowNames = () => [...document.querySelectorAll('tbody th.dtbl-title a.dtbl-link')].map((a) => a.textContent);
// toneOf is the tone of the status mark a word is drawn with.
const toneOf = (word: HTMLElement) => word.closest('[data-tone]')!.getAttribute('data-tone');
// mark is a row's status mark, by the start of its name.
const mark = (r: HTMLElement, name: RegExp) => within(r).findByRole('img', { name });

describe('judges list', () => {
  it('lists each judge with its status and distance from the bar', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const helpful = await row('helpful');
    expect(rowNames()).toEqual(['helpful', 'helpful-pair', 'tone']);
    expect(within(helpful).getByText('v2')).toBeTruthy();
    expect(within(helpful).getByText('Classify')).toBeTruthy();
    expect(within(helpful).getByRole('link', { name: 'small-2' })).toBeTruthy();
    expect(await mark(helpful, /^Not trusted yet/)).toBeTruthy();
    // Against the bar is the bar of the judge's own page, its held-out labels of the labels the bar asks, with the
    // number beside it; the agreement the bar checks is on hover and on the judge's page.
    const against = (r: HTMLElement) => [...r.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Against the bar')!;
    const bar = (r: HTMLElement) => within(against(r)).getByRole('progressbar', { name: 'Held-out labels' });
    expect(['aria-valuenow', 'aria-valuemax', 'aria-valuetext'].map((a) => bar(helpful).getAttribute(a))).toEqual(['19', '30', '19 of 30 held-out labels']);
    expect(parseFloat((bar(helpful).firstElementChild as HTMLElement).style.width)).toBeCloseTo((19 / 30) * 100, 3);
    expect(within(helpful).getByText('19 of 30 labels').getAttribute('title')).toBe('19 of 30 held-out labels. Agreement 1.00, lowest likely 1.00, needs 0.60');
    // The server's reason is said once in the row, after the number, in the secondary tone.
    expect(within(helpful).getAllByText('too few held-out labels')).toHaveLength(1);
    expect(within(against(helpful)).getByText('too few held-out labels').className).toContain('muted');
    expect(against(helpful).querySelector('.dtbl-v')!.textContent).toBe('19 of 30 labelstoo few held-out labels');
    const tone = await row('tone');
    expect(await mark(tone, /^Not trusted yet/)).toBeTruthy();
    expect(bar(tone).getAttribute('aria-valuenow')).toBe('12');
    expect(within(tone).getByText('12 of 30 labels').getAttribute('title')).toBe('12 of 30 held-out labels. Agreement 0.71, lowest likely 0.42, needs 0.60');
    expect(against(tone).querySelector('.dtbl-v')!.textContent).toBe('12 of 30 labelskappa lower bound under 0.6');
    const pair = await row('helpful-pair');
    expect(within(pair).getByText('Pairwise')).toBeTruthy();
    expect((await mark(pair, /^Not calibrated/)).getAttribute('data-tone')).toBe('none');
    expect(within(pair).queryByRole('progressbar')).toBeNull();
    expect(within(pair).queryByText(/labels/)).toBeNull();
  });

  it('says the reason of a judge with no calibration where the bar would be', async () => {
    const changed = { judge: 'helpful-pair', version: 1, status: 'uncalibrated', reason: 'model small-2 changed', calibration: null, history: [] };
    renderWithApp({ routes: [calRoute('helpful-pair', { body: changed }), ...fixtures], hash: '#/judges' });
    const pair = await row('helpful-pair');
    const dist = [...pair.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Against the bar')!;
    await waitFor(() => expect(dist.querySelector('.dtbl-v')!.textContent).toBe('model small-2 changed'));
    expect(within(pair).queryByRole('progressbar')).toBeNull();
  });

  it('draws the shared dash, not a blank, where a judge has no calibration to hold against the bar', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const pair = await row('helpful-pair');
    expect((await mark(pair, /^Not calibrated/)).getAttribute('data-tone')).toBe('none');
    const dist = [...pair.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Against the bar')!;
    expect(dist.querySelector('.dtbl-v')!.textContent).toBe('–');
  });

  it('links each judge to its page', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    expect((await judgeLink('tone')).getAttribute('href')).toBe('#/judges/tone');
  });

  it('keeps the list when one calibration read fails', async () => {
    renderWithApp({ routes: [calRoute('tone', { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }), ...fixtures], hash: '#/judges' });
    await mark(await row('helpful'), /^Not trusted yet/);
    expect(rowNames()).toEqual(['helpful', 'helpful-pair', 'tone']);
    const tone = await row('tone');
    expect(within(tone).getByRole('img', { name: 'Status not read' })).toBeTruthy();
    expect(within(tone).queryByRole('img', { name: /^Not trusted yet/ })).toBeNull();
    expect(screen.queryByText('the store is down')).toBeNull();
  });

  it('reads at most 50 calibrations, and a row past 50 says its status was not read', async () => {
    const many = Array.from({ length: 52 }, (_, i) => ({ ...judgeObjects[1], name: `j-${String(i).padStart(2, '0')}` }));
    const { calls } = renderWithApp({
      routes: [
        { method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: many }) },
        { method: 'GET', path: /^\/admin\/v1\/eval\/judges\/([^/]+)\/calibration$/, reply: () => ({ body: calibrations.tone }) },
        ...fixtures,
      ],
      hash: '#/judges',
    });
    await mark(await row('j-49'), /^Not trusted yet/);
    expect(within(await row('j-50')).getByRole('img', { name: 'Status not read' })).toBeTruthy();
    expect(within(await row('j-51')).queryByRole('img', { name: /^Not trusted yet/ })).toBeNull();
    expect(calls.filter((c) => c.path.endsWith('/calibration'))).toHaveLength(50);
    expect(calls.filter((c) => c.path === '/admin/v1/objects/rubric/tone')).toHaveLength(1);
  });

  it('shows the empty state', async () => {
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: [] }) }, ...fixtures], hash: '#/judges' });
    expect(await screen.findByText('No judges yet')).toBeTruthy();
    expect(screen.getByText('A judge grades answers with a rubric, so an eval can score what code cannot check.')).toBeTruthy();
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
    expect(await screen.findByText('A judge grades answers with a rubric. A person with the change role creates one here.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New judge' })).toBeNull();
  });

  it('names what a judge runs: a tag per model, or its runner with the whole name on hover', async () => {
    const panel: JudgeObject = { ...runner, name: 'helpful-panel', spec: { rubric: 'helpful', kind: 'classify', panel: ['m1', 'm2'] } };
    renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: [...judgeObjects, runner, panel] }) }, ...runnerRoutes, ...fixtures],
      hash: '#/judges',
    });
    // A panel is one tag per model; the row's first link is the judge's own name.
    expect(within(await row('helpful-panel')).getAllByRole('link').map((a) => a.textContent)).toEqual(['helpful-panel', 'm1', 'm2', 'helpful']);
    const runnerRow = await row('helpful-runner');
    expect(within(runnerRow).getByText('runner claude/sonnet').getAttribute('title')).toBe('runner claude/sonnet');
    expect(within(runnerRow).getByText('not run').getAttribute('title')).toBe('This version runs no runner judge');
    expect(within(await row('helpful')).getByRole('link', { name: 'small-2' }).getAttribute('href')).toBe('#/models/small-2');
  });

  it("reads each judge's calibration as before, never its overview", async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    expect(await mark(await row('tone'), /^Not trusted yet/)).toBeTruthy();
    const paths = calls.map((c) => c.path);
    for (const name of ['helpful', 'tone', 'helpful-pair']) {
      expect(paths).toContain(`/admin/v1/eval/judges/${name}/calibration`);
      expect(paths).not.toContain(`/admin/v1/eval/judges/${name}`);
    }
  });

  it('filters by kind, status, rubric and text, in the address', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    await user.type(screen.getByLabelText('Search judges'), 'kind:pairwise{Enter}');
    await waitFor(() => expect(rowNames()).toEqual(['helpful-pair']));
    expect(window.location.hash).toBe('#/judges?kind=pairwise');

    window.location.hash = '#/judges?rubric=helpful';
    await waitFor(() => expect(rowNames()).toEqual(['helpful', 'helpful-pair']));
    window.location.hash = '#/judges?q=mid-1';
    await waitFor(() => expect(rowNames()).toEqual(['tone']));
    window.location.hash = '#/judges?status=uncalibrated';
    await waitFor(() => expect(rowNames()).toEqual(['helpful-pair']));
    window.location.hash = '#/judges?status=gate';
    expect(await screen.findByText('No judges match')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeTruthy();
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
    await user.type(screen.getByLabelText('Search judges'), 'status:great{Enter}');
    expect(await screen.findByText('Status takes Not calibrated, Not trusted yet or Trusted.')).toBeTruthy();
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
    await screen.findByLabelText('Search judges');
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText('No judges match')).toBeNull();
    expect(screen.getByRole('status', { name: 'Loading judges' })).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Judges' })).toBeNull();
    answer();
    expect(await screen.findByText('No judges match')).toBeTruthy();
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
    expect(toneOf(within(await card('Versions')).getByText('Not calibrated'))).toBe('none');
  });
});

describe('judges list on the toolbar', () => {
  it('draws the status mark first, a plain name, the reason as a chip and the model as a tag', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const helpful = await row('helpful');
    const m = await mark(helpful, /^Not trusted yet/);
    expect(m.getAttribute('aria-label')).toBe('Not trusted yet: too few held-out labels');
    expect(m.getAttribute('data-tone')).toBe('warn');
    expect(m.closest('td')!.className).toContain('dtbl-ic');
    // The name is the row's own link (rowHref), so a click anywhere on the row opens the judge's page.
    const name = helpful.querySelector<HTMLAnchorElement>('th.dtbl-title a.dtbl-link')!;
    expect(name.textContent).toBe('helpful');
    expect(name.className).toContain('dtbl-link');
    expect(name.closest('th')!.className).toContain('dtbl-title');
    expect(helpful.className).toContain('click');
    // The version alone follows the name on its line, outside the link: the reason is with the bar it explains.
    expect(name.closest('.dtbl-name')!.querySelector('.dtbl-after')!.textContent).toBe('v2');
    expect(within(helpful).getByText('too few held-out labels').className).toContain('jg-why');
    expect(within(helpful).getByText('too few held-out labels').closest('.jg-dist')).not.toBeNull();
    expect(within(helpful).getByRole('link', { name: 'small-2' }).getAttribute('href')).toBe('#/models/small-2');
    expect(name.getAttribute('href')).toBe('#/judges/helpful');
    // The status mark's cell comes before the name's.
    expect(m.closest('td')!.compareDocumentPosition(name.closest('th')!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The rubric is the kit's tag, as every other reference is: a link to the rubric's page, in its own column. It
    // may have the judge's name, and its page is another: the tag's icon and its column tell the two apart. (This
    // line pinned the rubric as plain text before; the tag replaced it on purpose.)
    expect(within(helpful).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['helpful', '#/judges/helpful'], ['small-2', '#/models/small-2'], ['helpful', '#/labels/helpful'],
    ]);
    const rubric = within(helpful).getAllByRole('link')[2];
    expect(rubric.className.split(' ')).toEqual(['chip', 'ol']);
    expect([...helpful.querySelectorAll('td')].find((td) => td.contains(rubric))!.querySelector('.dtbl-lbl')!.textContent).toBe('Rubric');
    expect((await mark(await row('helpful-pair'), /^Not calibrated/)).getAttribute('data-tone')).toBe('none');
    // No card around the table, no status word as text, and the header of the mark's column is the kit's hidden text.
    const table = screen.getByRole('table', { name: 'Judges' });
    expect(table.closest('.card')).toBeNull();
    expect(within(helpful).queryByText('advisory')).toBeNull();
    expect(within(table).getByText('Status').className).toBe('sr');
  });

  it('has one toolbar: search, Add filter, then columns and row height', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    const bar = screen.getByRole('toolbar', { name: 'Judges' });
    expect(within(bar).getByLabelText('Search judges')).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Search help' })).toBeTruthy();
  });

  it('hides a column from the columns menu and keeps it hidden', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    expect(screen.getByRole('columnheader', { name: 'Kind' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Kind' }));
    expect(screen.queryByRole('columnheader', { name: 'Kind' })).toBeNull();
    expect(JSON.parse(localStorage.getItem('bobr-cols:judges') ?? '[]')).toEqual(['kind']);
    // The status mark and the name cannot be hidden.
    const menu = screen.getByRole('dialog', { name: 'Columns' });
    expect((within(menu).getByRole('checkbox', { name: 'Status' }) as HTMLInputElement).disabled).toBe(true);
    expect((within(menu).getByRole('checkbox', { name: 'Judge' }) as HTMLInputElement).disabled).toBe(true);
  });

  it('changes the rows from the row-height menu', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    const table = screen.getByRole('table', { name: 'Judges' });
    expect(table.className).not.toContain('compact');
    await user.click(screen.getByRole('button', { name: 'Row height: Comfortable' }));
    await user.click(await screen.findByRole('menuitemradio', { name: 'Compact' }));
    expect(table.className).toContain('compact');
    expect(JSON.parse(localStorage.getItem('bobr-density:judges') ?? 'null')).toBe('compact');
  });

  it('leaves Kind and Rubric off a phone row', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const helpful = await row('helpful');
    const cellOf = (label: string) => [...helpful.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === label)!;
    expect(cellOf('Kind').className).toContain('hide-phone');
    expect(cellOf('Rubric').className).toContain('hide-phone');
    expect(cellOf('Runs on').className).not.toContain('hide-phone');
    expect(cellOf('Against the bar').className).not.toContain('hide-phone');
    // A wide screen has no column for the status in words: the mark and the reason chip say it.
    expect(document.querySelector('.jg-word')).toBeNull();
  });

  describe('on a phone', () => {
    afterEach(() => {
      vi.unstubAllGlobals();
    });

    it("says the status in words on the row's second line, with the server's reason, since a phone has no tooltip", async () => {
      vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
      renderWithApp({ routes: fixtures, hash: '#/judges' });
      const word = (r: HTMLElement) => r.querySelector('.jg-word')!.closest('td') as HTMLElement;
      const helpful = await row('helpful');
      await waitFor(() => expect(word(helpful).querySelector('.dtbl-v')!.textContent).toBe('Not trusted yet: too few held-out labels'));
      // It is the first cell after the name, and a phone keeps it.
      expect(helpful.querySelector('th.dtbl-title')!.nextElementSibling).toBe(word(helpful));
      expect(word(helpful).className).not.toContain('hide-phone');
      expect(word(await row('helpful-pair')).querySelector('.dtbl-v')!.textContent).toBe('Not calibrated');
      // The reason is said once there: its chip beside the name is a wide screen's.
      expect(within(helpful).getByText('too few held-out labels').className).toContain('hide-phone');
      // A phone draws no columns menu (the kit leaves it out under 768px): a person cannot hide the status.
      expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();
    });
  });

  it('counts the judges in the footer, and the ones a filter leaves', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('3 judges');
    window.location.hash = '#/judges?rubric=helpful';
    await waitFor(() => expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('2 of 3 judges'));
  });

  it('shows a filter as a chip, and clears it from the empty list', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges?status=gate' });
    expect(await screen.findByText('No judges match')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Remove filter: Status is Trusted' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(rowNames()).toEqual(['helpful', 'helpful-pair', 'tone']));
    expect(window.location.hash).toBe('#/judges');
  });

  it('puts New judge in the empty list and not in the header, with no toolbar, whatever the address filters', async () => {
    renderWithApp({ routes: [{ method: 'GET', path: '/admin/v1/objects/judge', reply: () => ({ body: [] }) }, ...fixtures], hash: '#/judges?kind=pairwise' });
    const empty = (await screen.findByText('No judges yet')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(empty.textContent).toContain('A judge grades answers with a rubric, so an eval can score what code cannot check.');
    expect(within(empty).getByRole('button', { name: 'New judge' }).className).toContain('pri');
    expect(within(empty).getByRole('button', { name: 'New judge' }).classList.contains('sm')).toBe(false);
    expect(screen.getAllByRole('button', { name: 'New judge' })).toHaveLength(1);
    expect(screen.queryByRole('toolbar', { name: 'Judges' })).toBeNull();
    expect(screen.queryByText('No judges match')).toBeNull();
  });

  it('draws one filled button on the list', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['New judge']);
    // In the header it is the small button every list's header has.
    expect(screen.getByRole('button', { name: 'New judge' }).classList.contains('sm')).toBe(true);
  });

  it('docks the bar of the ticked judges under the list', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    await row('helpful');
    expect(screen.queryByRole('group', { name: 'Selected judges' })).toBeNull();
    await user.click(screen.getByRole('checkbox', { name: 'Select helpful' }));
    const bar = screen.getByRole('group', { name: 'Selected judges' });
    const list = document.querySelector('.lbody') as HTMLElement;
    // The kit's docked bar, a child of the page's column after the box the list scrolls in: it stays in view
    // while the rows scroll.
    expect(bar.className).toBe('bulk-bar foot');
    expect(bar.parentElement!.className).toBe('jg');
    expect(list.parentElement).toBe(bar.parentElement);
    expect(list.compareDocumentPosition(bar) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe('judge page header', () => {
  // Every record page's header reads the same: the name, its version as the outlined chip, its state, then the
  // actions with the outline buttons first and the page's one filled button last. The judge's filled
  // button was down in the body, and its state before its version.
  it("heads the page as the kit's header does: the version chip, then the state, then the actions with the filled one last", async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    await screen.findByRole('heading', { name: 'The numbers' });
    const header = document.querySelector('header.hdr') as HTMLElement;
    const word = within(header).getByText('Not trusted yet');
    expect(toneOf(word)).toBe('warn');
    const version = within(header).getByText('v2');
    expect(version.closest('.acts')).toBeNull();
    expect(version.getAttribute('title')).toBe('Version 2');
    expect(version.className.split(' ')).toEqual(expect.arrayContaining(['chip', 'ol']));
    expect(version.compareDocumentPosition(word) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const acts = header.querySelector('.acts') as HTMLElement;
    const buttons = [...acts.querySelectorAll<HTMLElement>('.btn')];
    expect(buttons.map((b) => b.textContent)).toEqual(['Edit', 'Calibrate', 'Label 11 more']);
    expect(buttons.map((b) => b.classList.contains('pri'))).toEqual([false, false, true]);
    expect(buttons.every((b) => b.classList.contains('sm'))).toBe(true);
    // The page has one filled button, and the lead card under the header has none.
    expect(document.querySelectorAll('.jg .btn.pri')).toHaveLength(1);
    const trust = screen.getByRole('region', { name: 'Whether its scores count' });
    expect(trust.querySelector('.btn')).toBeNull();
    expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByRole('link', { name: 'Judges' }).getAttribute('href')).toBe('#/judges');
  });

  it('uses no violet, and leaves the drift chart to the kit', async () => {
    const css = await cssOf('judges.css');
    expect(css).not.toContain('--violet');
    // The chart, its colours and its axis are the kit's: the screen's sheet draws none of it.
    expect(css).not.toMatch(/jg-drift|stroke:/);
  });
});

describe('judge page header on a phone', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("keeps the page's buttons in the header's More, and out of the editor's, when a calibration ends while Edit is open", async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    // jsdom lays nothing out: here the actions share the title's line only once the bar folded its plain buttons.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.matches('.hdr-bar > .title')) return new DOMRect(44, 10, 90, 24);
      if (this.matches('.hdr-bar > .acts')) return new DOMRect(150, this.parentElement!.hasAttribute('data-acts') ? 6 : 42, 200, 32);
      return new DOMRect(0, 0, 0, 0);
    });
    // Only the poll of the calibration run is faked.
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const lead = await screen.findByRole('region', { name: 'Whether its scores count' });
    const bar = document.querySelector<HTMLElement>('header.hdr .hdr-bar')!;
    await waitFor(() => expect(bar.getAttribute('data-acts')).toBe('more'));
    const own = () => bar.querySelector<HTMLElement>(':scope > .acts > .hdr-more');
    const labels = (menu: HTMLElement) => within(menu).getAllByRole('menuitem').map((r) => r.querySelector('.more-t > span')!.textContent);
    const pick = async (row: string) => {
      await user.click(within(own()!).getByRole('button', { name: 'More' }));
      expect(labels(own()!)).toEqual(['Edit', 'Calibrate']);
      await user.click(within(own()!).getByRole('menuitem', { name: row }));
    };

    // A calibration that takes a while starts, then the editor opens over the page.
    await pick('Calibrate');
    await user.click(within(await screen.findByRole('dialog', { name: 'Calibrate tone v1?' })).getByRole('button', { name: 'Calibrate' }));
    await within(lead).findByText(/^Calibrating in run/);
    await pick('Edit');
    const sheet = await screen.findByRole('dialog', { name: 'judge tone' });
    await within(sheet).findByRole('button', { name: 'More' });

    // The run ends: the page reads itself again and its header is drawn again, under the open sheet.
    const overview = () => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/eval/judges/tone').length;
    const before = overview();
    for (let i = 0; i < 2; i++) {
      await act(async () => {
        vi.advanceTimersByTime(3000);
      });
    }
    await waitFor(() => expect(overview()).toBe(before + 1));
    await waitFor(() => expect(within(lead).queryByText(/^Calibrating in run/)).toBeNull());
    await waitFor(() => expect(within(bar).getByRole('button', { name: 'Calibrate', hidden: true }).hasAttribute('aria-disabled')).toBe(false));

    // The editor's More holds the editor's rows alone, and the header still has its own.
    expect(screen.getByRole('dialog', { name: 'judge tone' })).toBe(sheet);
    await user.click(within(sheet).getByRole('button', { name: 'More' }));
    expect(labels(sheet)).toEqual(['Copy as JSON', 'Delete judge']);
    expect(screen.queryByRole('dialog', { name: 'Calibrate tone v1?' })).toBeNull();
    expect(bar.getAttribute('data-acts')).toBe('more');
    expect(own()).toBeTruthy();
  });
});

describe('judge page', () => {
  it('shows the status of every version', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    // The versions are the kit's table: a row per version, newest first.
    const versions = await screen.findByRole('table', { name: 'Versions' });
    expect(versions.className).toContain('dtbl');
    expect(within(versions).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Version', 'Status', 'Why', 'Calibrated']);
    const v2 = within(versions).getByText('v2').closest('tr') as HTMLElement;
    expect(toneOf(within(v2).getByText('Not trusted yet'))).toBe('warn');
    expect(within(v2).getByText('too few held-out labels')).toBeTruthy();
    expect(within(v2).getByText(dateShort(calibrations.helpful.calibration.created_at))).toBeTruthy();
    const v1 = within(versions).getByText('v1').closest('tr') as HTMLElement;
    expect(toneOf(within(v1).getByText('Not calibrated'))).toBe('none');
    expect(within(v1).getByText('Never')).toBeTruthy();
    // A version with no reason has the table's dash, not a blank.
    expect(v1.querySelector('.none')!.textContent).toBe('–');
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
    expect(warmth.querySelector('.jg-line .jg-iv')!.getAttribute('aria-label')).toBe('Interval 0.42 to 0.88 on \u22121 to 1, the bar at 0.60');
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

  it("draws the matrix as the kit's table, an agreeing count green with a dot", async () => {
    const css = await cssOf('judges.css');
    expect(css).toMatch(/\.jg \.jg-agree\{color:var\(--green\);font-weight:600\}/);
    expect(css).toMatch(/\.jg \.jg-adot\{[^}]*width:6px;height:6px;[^}]*background:var\(--green-dot\)/);
    // No table of the screen's own is left.
    expect(css).not.toMatch(/jg-cm|jg-kv|jg-ver|jg-check|border-collapse/);
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const table = await screen.findByRole('table', { name: 'Confusion matrix of helpful' });
    expect(table.className).toContain('dtbl');
    const agree = [...table.querySelectorAll('.jg-agree')];
    expect(agree.map((el) => el.querySelector('i.jg-adot')?.getAttribute('aria-hidden'))).toEqual(['true', 'true']);
  });

  it('shows a judge at gate', async () => {
    renderWithApp({ routes: [calRoute('helpful', { body: gateHelpful }), overviewRoute('helpful', { body: gateOverview }), ...fixtures], hash: '#/judges' });
    const helpful = await row('helpful');
    expect((await mark(helpful, /^Trusted/)).getAttribute('data-tone')).toBe('ok');
    // Past the bar the list's bar is full, and the number says how many.
    const full = within(helpful).getByRole('progressbar', { name: 'Held-out labels' });
    expect(['aria-valuenow', 'aria-valuemax', 'aria-valuetext'].map((a) => full.getAttribute(a))).toEqual(['30', '30', '34 held-out labels (30 needed)']);
    expect((full.firstElementChild as HTMLElement).style.width).toBe('100%');
    expect(within(helpful).getByText('34 of 30 labels')).toBeTruthy();
    window.location.hash = '#/judges/helpful';
    expect(await screen.findByRole('heading', { name: 'Trusted: its scores count' })).toBeTruthy();
    await screen.findAllByText('Does the reply answer what the customer asked?');
    const c = await criterionRow('helpful');
    expect(within(c).getByText('Held-out labels 34 (30 needed)')).toBeTruthy();
  });

  it('shows the confusion matrix with people as rows', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const table = await screen.findByRole('table', { name: 'Confusion matrix of helpful' });
    expect(within(table).getAllByRole('rowheader').map((h) => h.textContent)).toEqual(['yes', 'no']);
    // The judge's choices share one header, Judge said; each choice's precision and recall end its row.
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent).filter(Boolean)).toEqual(['Judge said', 'People said', 'yes', 'no', 'Precision', 'Recall']);
    expect(cells(table)).toEqual([['17', '0', '100%', '100%'], ['0', '2', '100%', '100%']]);
    expect([...table.querySelectorAll('.jg-agree')].map((el) => el.textContent)).toEqual(['17', '2']);
  });

  it('orders the matrix by the rubric and shows agreement on codes', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const table = await screen.findByRole('table', { name: 'Confusion matrix of warmth' });
    expect(within(table).getAllByRole('rowheader').map((h) => h.textContent)).toEqual(['cold', 'neutral', 'warm']);
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent).filter(Boolean)).toEqual(['Judge said', 'People said', 'cold', 'neutral', 'warm', 'Precision', 'Recall']);
    // Rows are the people's choice: 1 cold by people was neutral by the judge, 1 neutral was warm, 1 warm was neutral.
    expect(cells(table).map((r) => r.slice(0, 3))).toEqual([['3', '1', '0'], ['0', '4', '1'], ['0', '1', '2']]);
    expect([...table.querySelectorAll('.jg-agree')].map((el) => el.textContent)).toEqual(['3', '4', '2']);
    const matrix = table.closest('.card') as HTMLElement;
    expect(within(matrix).getByText('too_formal')).toBeTruthy();
    expect(within(matrix).getByText('83%')).toBeTruthy();
  });

  it('flags the bias checks', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    let bias = await card('Bias checks');
    const check = (label: string) => within(bias).getByText(label).closest('tr') as HTMLElement;
    expect(within(check('Length bias')).getByText('0.27')).toBeTruthy();
    expect(toneOf(within(check('Length bias')).getByText('flagged'))).toBe('warn');
    expect(toneOf(within(check('Same model family as the candidate')).getByText('yes'))).toBe('warn');
    expect(within(bias).queryByText('Position flips')).toBeNull();
    window.location.hash = '#/judges/helpful';
    await screen.findAllByText('Does the reply answer what the customer asked?');
    bias = await card('Bias checks');
    expect(within(check('Length bias')).getByText('0.05')).toBeTruthy();
    expect(within(bias).queryByText('flagged')).toBeNull();
    expect(toneOf(within(check('Same model family as the candidate')).getByText('no'))).toBe('ok');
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
    const check = (label: string) => within(bias).getByText(label).closest('tr') as HTMLElement;
    expect(within(check('Position flips')).getByText('13%')).toBeTruthy();
    expect(toneOf(within(check('Length bias')).getByText('not computed'))).toBe('none');
  });

  it('shows the people\'s agreement or why it is missing', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    let people = await card('People\'s agreement');
    expect(people.textContent).toContain('Krippendorff\'s alpha 0.64 on 8 items two people labelled');
    // A number, not an id: the text face, in tabular figures (tokens.css sets them on a class that ends in -num).
    const alpha = within(people).getByText('0.64');
    expect(alpha.className).toBe('jg-num');
    expect(people.querySelector('.mono')).toBeNull();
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

  // drift is the Drift chart's card and the rows of its table of values, which the kit's chart keeps for a screen reader.
  async function drift(): Promise<{ box: HTMLElement; rows: string[][]; caption: string }> {
    const box = (await screen.findByRole('heading', { name: 'Drift' })).closest('section') as HTMLElement;
    const table = box.querySelector('.ch-sr table') as HTMLElement;
    return {
      box,
      rows: [...table.querySelectorAll('tbody tr')].map((tr) => [...tr.children].map((c) => c.textContent ?? '')),
      caption: table.querySelector('caption')!.textContent ?? '',
    };
  }

  it("draws the drift as the kit's line chart in its card, with the bar as its threshold", async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const { box, rows, caption } = await drift();
    expect(box.className).toContain('cc');
    expect(within(box).getByText('Lowest likely agreement per calibration')).toBeTruthy();
    // One point per calibration of the newest version, oldest first, each with its date and its lowest likely agreement.
    expect(rows).toHaveLength(4);
    expect(rows[0][0]).toContain(dateShort(calibrations.tone.history[2].created_at));
    expect(rows[3][0]).toContain(dateShort(calibrations.tone.calibration.created_at));
    expect(rows[3][1]).toBe('0.42');
    expect(caption).toBe('Lowest likely agreement of 4 calibrations, the bar at 0.60, bar 0.60');
    // The bar is the chart's threshold line, and the plot is one line.
    expect(box.querySelector('.ch-thr line')!.getAttribute('aria-label')).toBe('bar 0.60');
    expect(box.querySelectorAll('path.ch-line')).toHaveLength(1);
    expect(within(box).queryByText('One calibration so far')).toBeNull();
    // No chart of the screen's own is left.
    expect(box.querySelector('svg.jg-drift')).toBeNull();
  });

  it('draws one point with one calibration so far', async () => {
    renderWithApp({ routes: [overviewRoute('helpful', { body: { ...overviews.helpful, calibration: { ...calibrations.helpful, history: [] } } }), ...fixtures], hash: '#/judges/helpful' });
    const { box, rows } = await drift();
    expect(rows).toHaveLength(1);
    expect(rows[0][0]).toContain(dateShort(calibrations.helpful.calibration.created_at));
    expect(box.querySelectorAll('circle.ch-dot')).toHaveLength(1);
    expect(within(box).getByText('One calibration so far')).toBeTruthy();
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
    const acts = document.querySelector('header.hdr .acts') as HTMLElement;
    expect(within(acts).getByRole('link', { name: 'Label answers' }).className).toContain('pri');
    expect(within(acts).getByRole('button', { name: 'Calibrate' }).className).toContain('out');
    expect([...acts.querySelectorAll('.btn')].map((b) => b.textContent)).toEqual(['Edit', 'Calibrate', 'Label answers']);
  });

  it('before the first calibration, makes calibrating the next step once the held-out labels are enough', async () => {
    renderWithApp({ routes: [overviewRoute('helpful', { body: before(31, 0) }), ...fixtures], hash: '#/judges/helpful' });
    const trust = (await screen.findByRole('heading', { name: 'Not trusted yet: it has not been calibrated' })).closest('section') as HTMLElement;
    for (const text of ['It has the held-out labels it needs. Calibrate it against them.', 'Enough labels']) expect(trust.textContent).toContain(text);
    const acts = document.querySelector('header.hdr .acts') as HTMLElement;
    expect(within(acts).getByRole('link', { name: 'Label answers' }).className).toContain('out');
    expect(within(acts).getByRole('button', { name: 'Calibrate' }).className).toContain('pri');
    expect([...acts.querySelectorAll('.btn')].map((b) => b.textContent)).toEqual(['Edit', 'Label answers', 'Calibrate']);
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
    // The link says the tab it opens by the tab's own name.
    expect(within(empty).getByRole('link', { name: 'Label queues' }).getAttribute('href')).toBe('#/labels/helpful');
    expect(empty.textContent).toContain('then calibrate it against them.');
    expect(screen.queryByRole('table', { name: /Confusion matrix/ })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Drift' })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Bias checks' })).toBeNull();
    expect(within(await screen.findByRole('table', { name: 'Versions' })).getByText('Never')).toBeTruthy();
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
    // The way back is a button of the empty state, as a missing run's is.
    const back = screen.getByRole('link', { name: 'All judges' });
    expect(back.getAttribute('href')).toBe('#/judges');
    expect(back.className).toContain('btn');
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
    // The next step is the header's filled button.
    expect(within(document.querySelector('header.hdr .acts') as HTMLElement).getByRole('link', { name: 'Label 11 more' }).getAttribute('href')).toBe('#/labels/helpful');
    expect(within(trust).getByRole('progressbar', { name: 'Held-out labels' }).getAttribute('aria-valuenow')).toBe('19');
    for (const text of ['19 of 30 held-out labels', '11 to go', 'Agreement 1.00, lowest likely 1.00, needs 0.60', `Calibrated ${dateShort(calibrations.helpful.calibration.created_at)} in run run-cal-h3`]) {
      expect(trust.textContent).toContain(text);
    }
    // The calibration run is the kit's tag of a linked record.
    expect(within(trust).getByRole('link', { name: 'run-cal-h3' }).getAttribute('href')).toBe('#/evals/runs/run-cal-h3');
    expect(within(trust).getByRole('link', { name: 'run-cal-h3' }).className).toBe('chip ol');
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
    // The headline uses the card's width before it wraps, and is not balanced into two half lines.
    expect(css).toMatch(/\.jg \.jt-title\{margin:0;font-size:18px;font-weight:600;letter-spacing:-\.01em;line-height:1\.4;text-wrap:pretty;color:var\(--text\)\}/);
    expect(css).toMatch(/\.jg \.jt-nw\{white-space:nowrap\}/);
    expect(css).not.toMatch(/jt-lead/);
    expect(css).toMatch(/\.jg \.jt-go\{display:flex;flex-wrap:wrap;align-items:center;align-self:start;justify-content:flex-end;gap:8px;max-width:320px\}/);
    expect(css).toMatch(/\.jg \.jt-go > \.jg-run\{flex-basis:100%;order:1;margin:0;text-align:right\}/);
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const lead = await screen.findByRole('heading', { name: /^Not trusted yet: / });
    // Its only children keep a word joined by a hyphen on one line: it broke inside "held-out".
    expect([...lead.children].map((c) => [c.className, c.textContent])).toEqual([['jt-nw', 'held-out']]);
    expect(lead.closest('section')!.querySelector('.jt-ic')!.className).toBe('jt-ic warn');
    // The card leads with the judge's status mark, the kit's, as a run's result and an experiment's do.
    const mark = lead.closest('section')!.querySelector('.jt-ic [role="img"]')!;
    expect([mark.className, mark.getAttribute('data-tone'), mark.getAttribute('aria-label')]).toEqual(['si s20', 'warn', 'Not trusted yet']);
    expect(lead.closest('section')!.querySelector('.jt-ic > svg')).toBeNull();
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
    // A model and a suite are their tags, as a list's cell draws them, and neither is a line of mono text.
    for (const name of ['small-2', 'support-quality']) {
      expect(within(what).getByRole('link', { name }).className.split(' ')).toEqual(['chip', 'ol']);
    }
    expect(what.textContent).toContain('v2');
    window.location.hash = '#/judges/tone';
    // The question shows in What it judges and in Agreement by criterion.
    await screen.findAllByText('How warm is the reply?');
    const tone = await card('What it judges');
    expect(tone.textContent).toContain('No suite uses it yet');
    expect(tone.textContent).not.toContain('short reason');
    // The next step is the header's filled button.
    expect(screen.getByRole('link', { name: 'Label 18 more' }).getAttribute('href')).toBe('#/labels/tone');
  });

  it('at gate, offers labelling but not as the next step, and keeps the bar in range', async () => {
    renderWithApp({ routes: [overviewRoute('helpful', { body: gateOverview }), ...fixtures], hash: '#/judges/helpful' });
    const trust = (await screen.findByRole('heading', { name: 'Trusted: its scores count' })).closest('section') as HTMLElement;
    expect(trust.textContent).toContain('It agrees with people on 34 of 34 held-out answers. Agreement 1.00, lowest likely 1.00, needs 0.60.');
    expect(within(document.querySelector('header.hdr .acts') as HTMLElement).getByRole('link', { name: 'Label answers' }).className).toContain('out');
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
    // The panel's models are tags side by side, then the thinking level.
    expect(what.textContent).toContain('small-1large-1, thinking High');
    expect(what.textContent).toContain('A panel of 2 models');
    expect(what.textContent).not.toContain('short reason');
  });

  it('is a tab of Evals', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Evals' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Evals' })).getByRole('link', { name: /^Judges( \d+)?$/ }).getAttribute('aria-current')).toBe('page');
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
