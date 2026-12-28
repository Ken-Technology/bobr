// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as registryFixtures } from '../registry/fixtures';
import { fixtures } from './fixtures';
import { listFixtures } from './fixtures.list';

type S = components['schemas'];

const PATH = '/admin/v1/experiments';

// answer is a route that answers the list with body, whatever the filters.
const answer = (body: unknown, status = 200): FixtureRoute => ({ method: 'GET', path: PATH, reply: () => ({ status, body }) });

// summary is a running experiment on support.reply with a fresh report; over and cmp replace its fields.
function summary(over: Partial<S['ExperimentSummary']> = {}, cmp: Partial<S['Comparison']> = {}): S['ExperimentSummary'] {
  return {
    name: 'reply-short',
    version: 1,
    spec: { operation: 'support.reply', primary: { metric: 'latency_ms' }, state: 'running', started_at: '2026-11-24T08:00:00Z' },
    phase: {
      number: 1, start: '2026-11-24T08:00:00Z', change_id: 7, weights: { default: 50, short: 50 }, arms: ['default', 'short'],
      variants: [{ name: 'default', weight: 50 }, { name: 'short', weight: 50 }],
    },
    report_phase: 1,
    computed_at: '2026-11-24T10:00:00Z',
    split: 'ok',
    verdict: { status: 'undecided', decided: false },
    primary: {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 2500, n: 400 }, { variant: 'short', value: 2400, n: 400 }],
      comparisons: [{ variant: 'short', change: -100, relative: -0.04, verdict: 'undecided', alpha: 0.05, ...cmp }],
    },
    ...over,
  };
}

const table = () => screen.getByRole('table', { name: 'Experiments' });

// rowOf is the list row of the experiment named name.
const rowOf = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;

// cellOf is the cell of an experiment's row under the column headed header.
const cellOf = (name: string, header: string) => {
  const at = within(table()).getAllByRole('columnheader').findIndex((h) => h.textContent === header);
  return rowOf(name).children[at] as HTMLElement;
};

// leadOf is the row's one mark, the first thing in it: [its name, its tone].
const leadOf = (name: string) => {
  const marks = within(rowOf(name)).getAllByRole('img');
  expect(marks, `${name} has one mark`).toHaveLength(1);
  return [marks[0].getAttribute('aria-label'), marks[0].getAttribute('data-tone')];
};
// plain says a word of a row is plain text: no status mark beside it, and whether it stands back (quiet).
const plain = (word: HTMLElement) => {
  expect(word.closest('.si-w'), word.textContent ?? '').toBeNull();
  return word.closest('.resw')!.classList.contains('quiet') ? 'quiet' : 'text';
};
// tipOf is what a word of a row says on hover.
const tipOf = (word: HTMLElement) => word.closest('.resw')!.getAttribute('title');

// weightsOf is the current phase's weights in an experiment's row: [what the row draws, what its tooltip and a
// screen reader say].
const weightsOf = (name: string) => {
  const w = rowOf(name).querySelector('.exl-w')!;
  return [w.querySelector('[aria-hidden="true"]')?.textContent, w.getAttribute('title'), w.querySelector('.sr')?.textContent];
};

// names are the experiments' names in the order the list shows them.
const names = () => within(table()).getAllByRole('rowheader').map((h) => (h.querySelector('a.dtbl-link') ?? h).textContent);

// counted is the footer's count of the rows.
const counted = () => document.querySelector('.lbody-foot [role="status"]')?.textContent;

const listCalls = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === PATH);

describe('experiment list', () => {
  it('lists each experiment with its phase, weights, days and chips', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });

    const concluded = within(rowOf('draft-concise'));
    // The shares stand after the phase, on its line; the arms they belong to are on the tooltip.
    expect(weightsOf('draft-concise')).toEqual(['50 / 50', 'default 50 / concise 50', 'default 50 / concise 50']);
    // The same newest report as the experiment's page shows: phase 3, cost_per_call -90.3%.
    for (const text of ['support.draft', 'Phase 3', '10 days', 'Split as planned', 'cost_per_call', '\u221290.3%', '\u221294.2% to \u221286.4%', 'Guardrail broken']) {
      expect(concluded.getByText(text), text).toBeTruthy();
    }
    // The row's first mark carries the worst it says, once: the guardrail an arm broke is the red cross there, and
    // the row never opens with a green check and ends with a red cross. The state it would have shown is in plain
    // words after the name.
    expect(leadOf('draft-concise')).toEqual(['Guardrail broken', 'fail']);
    const state = rowOf('draft-concise').querySelector('th .exl-state')!;
    expect(state.textContent).toBe('Concluded');
    expect(within(rowOf('draft-concise')).getByRole('link', { name: 'draft-concise' }).contains(state)).toBe(false);
    expect(concluded.queryByText('concluded')).toBeNull();
    // The split check and a verdict say the words the experiment's page says, from ui/status.ts, as plain words:
    // no second mark, no tinted chip. A split as planned stands back.
    expect(plain(concluded.getByText('Split as planned'))).toBe('quiet');
    // The experiment's verdict replaces the metric's.
    expect(plain(concluded.getByText('Guardrail broken'))).toBe('text');
    expect(tipOf(concluded.getByText('Guardrail broken'))).toBe('An arm broke a guardrail');
    expect(concluded.queryByText('Better')).toBeNull();
    expect(rowOf('draft-concise').querySelector('.chip:not(a)')).toBeNull();

    const running = within(rowOf('reply-thinking'));
    // Nothing is wrong with this one: its mark is its state's own, and no word repeats it.
    expect(leadOf('reply-thinking')).toEqual(['Running', 'run']);
    expect(rowOf('reply-thinking').querySelector('.exl-state')).toBeNull();
    expect(running.queryByText('running')).toBeNull();
    expect(weightsOf('reply-thinking')).toEqual(['80 / 20', 'default 80 / low-thinking 20', 'default 80 / low-thinking 20']);
    // latency_ms -60 ms on the page, -2.7% of the control's 2.2 s. The interval is its two ends in words, as the
    // page says it, with the bracket form a report prints on hover.
    expect(running.getByText('\u22122.7%')).toBeTruthy();
    expect(running.getByText('\u22128.1% to +2.7%').getAttribute('title')).toBe('Interval [\u22128.1%, +2.7%]');
    expect(running.getByText('\u22122.7%').getAttribute('title')).toBe('Interval [\u22128.1%, +2.7%]');
    // A comparison that is not decided yet stands back, in the secondary tone.
    expect(plain(running.getByText('Undecided'))).toBe('quiet');

    const draft = within(rowOf('classify-small'));
    expect(leadOf('classify-small')).toEqual(['Draft', 'none']);
    expect(draft.getByText('Not started')).toBeTruthy();
    // A draft's Split cell is empty; its Primary metric cell says why.
    expect(draft.getAllByText('No report yet')).toHaveLength(1);
    expect(draft.queryByText(/day/)).toBeNull();
    // It names the metric the report will read all the same.
    expect(cellOf('classify-small', 'Primary metric').textContent).toContain('error_rateNo report yet');
  });

  // "35 days" broke over two lines and the verdict sat in a different place in every row.
  it('has the verdict in a column of its own and one line per fact', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });
    expect(within(table()).getAllByRole('columnheader').map((h) => h.textContent))
      .toEqual(['State', 'Experiment', 'Operation', 'Phase', 'Running', 'Split', 'Primary metric', 'Result']);
    expect(within(cellOf('reply-thinking', 'Result')).getByText('Undecided')).toBeTruthy();
    expect(within(cellOf('draft-concise', 'Result')).getByText('Guardrail broken')).toBeTruthy();
    expect(within(cellOf('draft-concise', 'Primary metric')).queryByText('Guardrail broken')).toBeNull();
    // The days are a number: at the right of their column, on one line as every cell is.
    expect(cellOf('reply-thinking', 'Running').className.split(' ')).toEqual(expect.arrayContaining(['r', 'dtbl-nw']));
    for (const h of ['Phase', 'Split', 'Primary metric', 'Result']) expect(cellOf('reply-thinking', h).classList.contains('dtbl-nw'), h).toBe(true);
  });

  it('draws a cell on one line, so a row is as high as every list\'s: nothing stacks in a cell, and no row is padded', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/list.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.exl .exl-phase,.exl .exl-metric,.exl .exl-res{display:flex;align-items:baseline;gap:8px;min-width:0}');
    expect(css).not.toContain('flex-direction:column;gap:3px');
    expect(css).not.toContain('.exl .exl-fold .dtbl-name{flex-direction:column');
    expect(css).not.toContain('padding-top:23px');
    // An interval the line has no room for (beside several arms, in a folded row) is kept for a screen reader.
    expect(css).toContain('.exl :is(.exl-metric.many,.exl-fold) .exl-ci{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
  });

  it('orders running before drafts, newest first', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });
    expect(names()).toEqual(['reply-thinking', 'draft-concise', 'classify-small']);
  });

  it('links each row to its page', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    expect((await screen.findByRole('link', { name: 'draft-concise' })).getAttribute('href')).toBe('#/experiments/draft-concise');
  });

  it('asks for every experiment once and filters them in the browser', async () => {
    const { calls, user } = renderWithApp({ routes: listFixtures, hash: '#/experiments?state=running&operation=support.reply' });
    await screen.findByRole('link', { name: 'reply-thinking' });
    expect(names()).toEqual(['reply-thinking']);
    expect(counted()).toBe('1 of 3 experiments');
    const asked = listCalls(calls).length;
    for (const c of listCalls(calls)) {
      expect(c.query.has('state')).toBe(false);
      expect(c.query.has('operation')).toBe(false);
    }
    const bar = screen.getByRole('toolbar', { name: 'Experiments' });
    await user.click(within(bar).getByRole('button', { name: 'Remove filter: State is Running' }));
    await waitFor(() => expect(window.location.hash).toBe('#/experiments?operation=support.reply'));
    expect(listCalls(calls)).toHaveLength(asked);
  });

  it('keeps the filters in the address, offering the listed operations', async () => {
    const { calls, user } = renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });
    const asked = listCalls(calls).length;
    const field = screen.getByLabelText('Search experiments');
    await user.type(field, 'operation:support.nope{Enter}');
    expect(await screen.findByText('Operation takes support.classify, support.draft or support.reply.')).toBeTruthy();
    await user.clear(field);
    await user.type(field, 'state:draft operation:support.classify{Enter}');
    await waitFor(() => expect(names()).toEqual(['classify-small']));
    expect(window.location.hash).toBe('#/experiments?state=draft&operation=support.classify');
    const bar = screen.getByRole('toolbar', { name: 'Experiments' });
    expect(within(bar).getByRole('button', { name: 'Remove filter: State is Draft' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Remove filter: Operation is support.classify' })).toBeTruthy();
    // Free text searches the names and the operations; it is no longer an operation filter.
    await user.click(within(bar).getByRole('button', { name: 'Clear all' }));
    await user.type(screen.getByLabelText('Search experiments'), 'support.draft');
    await waitFor(() => expect(names()).toEqual(['draft-concise']));
    expect(window.location.hash).toBe('#/experiments?q=support.draft');
    // None of it asked the server again.
    expect(listCalls(calls)).toHaveLength(asked);
  });

  it('says when filters match nothing', async () => {
    const { user } = renderWithApp({ routes: listFixtures, hash: '#/experiments?state=stopped' });
    expect(await screen.findByText('No experiments match')).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(await screen.findByRole('link', { name: 'draft-concise' })).toBeTruthy();
    expect(window.location.hash).toBe('#/experiments');
  });

  it('shows no experiment for a state the address names that is none, and says why when it is typed in the search', async () => {
    // An old link, or one written by hand: the list is the filtered one with no row, never every experiment.
    const { calls, user } = renderWithApp({ routes: listFixtures, hash: '#/experiments?state=bogus' });
    expect(await screen.findByText('No experiments match')).toBeTruthy();
    const search = () => screen.getByLabelText('Search experiments') as HTMLInputElement;
    expect(search().value).toBe('');
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await screen.findByRole('link', { name: 'draft-concise' });
    await user.type(search(), 'state:bogus{Enter}');
    expect(await screen.findByText('State takes Draft, Running, Stopped or Concluded.')).toBeTruthy();
    expect(search().value).toBe('state:bogus');
    expect(names()).toEqual(['reply-thinking', 'draft-concise', 'classify-small']);
    for (const c of listCalls(calls)) expect(c.query.has('state')).toBe(false);
  });

  it('has one toolbar: the search, the filters, the columns and the row height', async () => {
    const { user } = renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    const bar = await screen.findByRole('toolbar', { name: 'Experiments' });
    const list = await screen.findByRole('table', { name: 'Experiments' });
    expect(counted()).toBe('3 experiments');
    expect(within(bar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    expect(within(list).getByRole('columnheader', { name: 'Operation' })).toBeTruthy();
    await user.click(within(bar).getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Operation' }));
    expect(within(table()).queryByRole('columnheader', { name: 'Operation' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:experiments')).toContain('operation');
  });

  it('draws a name as plain text, the operation as a tag and no pill', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    const first = within(await screen.findByRole('table', { name: 'Experiments' })).getAllByRole('rowheader')[0];
    expect(first.querySelector('.mono')).toBeNull();
    expect(first.querySelector('a')!.getAttribute('href')).toBe('#/experiments/reply-thinking');
    const tag = within(rowOf('reply-thinking')).getByRole('link', { name: 'support.reply' });
    expect(tag.getAttribute('href')).toBe('#/operations/support.reply');
    expect(tag.className.split(' ')).toContain('chip');
    expect(document.querySelector('.exl .pill')).toBeNull();
  });

  it('shows the empty state, with New experiment for the change role and no CLI line', async () => {
    renderWithApp({ routes: [answer({ experiments: [] })], hash: '#/experiments' });
    expect(await screen.findByText('An experiment compares the variants of one operation on live calls.')).toBeTruthy();
    const box = screen.getByText('No experiments yet').closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(within(box).getByRole('button', { name: 'New experiment' })).toBeTruthy();
    // The empty state holds the page's one filled button, and no toolbar is drawn over it.
    expect(screen.getAllByRole('button', { name: 'New experiment' })).toHaveLength(1);
    expect(screen.queryByRole('toolbar', { name: 'Experiments' })).toBeNull();
    expect(screen.queryByText(/bobr |json/i)).toBeNull();
  });

  // The table's box is the window less the sidebar: 1,044px in a 1280px window, 788px at 1024px and 532px at 768px,
  // and the eight columns need 1,125px with the demo's rows: they scrolled sideways inside the box. So the table gives
  // up columns in steps. Under 1380px the split is said with the result when it is not as planned; under 1280px the
  // operation's tag goes after the name and the days into the phase's line; under 1024px the phase goes too.
  const at = (width: number) => (q: string) => {
    const max = Number(/max-width: (\d+)px/.exec(q)?.[1] ?? 0);
    return { matches: width <= max, media: q, addEventListener() {}, removeEventListener() {} };
  };
  const headers = () => within(table()).getAllByRole('columnheader').map((h) => h.textContent);

  it('folds to five columns from 1024px to 1279px: the operation after the name, the days in the phase, the split with the result', async () => {
    vi.stubGlobal('matchMedia', at(1024));
    try {
      renderWithApp({ routes: listFixtures, hash: '#/experiments' });
      await screen.findByRole('link', { name: 'draft-concise' });
      expect(headers()).toEqual(['State', 'Experiment', 'Phase', 'Primary metric', 'Result']);
      // The operation is still the kit's tag and a link, after the name in its cell, outside the row's own link.
      const title = rowOf('reply-thinking').querySelector('th.dtbl-title')!;
      const tag = within(title as HTMLElement).getByRole('link', { name: /support\.reply/ });
      expect(tag.getAttribute('href')).toBe('#/operations/support.reply');
      expect(tag.closest('.dtbl-after')).not.toBeNull();
      expect(within(title as HTMLElement).getByRole('link', { name: 'reply-thinking' }).contains(tag)).toBe(false);
      // The row says it folds, so the stylesheet leaves a change's interval to its tooltip.
      expect(rowOf('reply-thinking').classList.contains('exl-fold')).toBe(true);
      // How long it runs is on the phase's line. The line has no room for the weights: they are on its tooltip, and
      // a screen reader hears them after the phase.
      const phase = cellOf('reply-thinking', 'Phase').querySelector('.exl-phase')!;
      // The demo's experiment started on a fixed day, so how many days it has run is whatever today makes it.
      expect(phase.querySelector(':scope > :first-child')!.textContent).toMatch(/^Phase 1, \d+ days$/);
      expect(phase.getAttribute('title')).toBe('default 80 / low-thinking 20');
      expect([...phase.querySelector('.exl-w')!.classList]).toContain('sr');
      expect(phase.textContent).toMatch(/^Phase 1, \d+ days, default 80 \/ low-thinking 20$/);
      expect(cellOf('classify-small', 'Phase').textContent).toContain('Not started');
      // A split as planned needs no line of its own.
      expect(within(rowOf('reply-thinking')).queryByText('Split as planned')).toBeNull();
      // The change, its interval and the verdict are all still there.
      for (const text of ['latency_ms', '\u22122.7%', '\u22128.1% to +2.7%', 'Undecided']) expect(within(rowOf('reply-thinking')).getByText(text), text).toBeTruthy();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says a split that is not as planned under the verdict of a folded row, with what it means', async () => {
    vi.stubGlobal('matchMedia', at(900));
    try {
      const leak = summary({ name: 'reply-leak', split: 'leak', verdict: { status: 'untrustworthy', decided: false } });
      renderWithApp({ routes: [answer({ experiments: [summary({ split: 'too_few' }), leak, summary({ name: 'reply-fine' })] })], hash: '#/experiments' });
      await screen.findByRole('link', { name: 'reply-short' });
      const few = within(cellOf('reply-short', 'Result')).getByText('Too few units yet');
      expect([plain(few), tipOf(few)]).toEqual(['quiet', 'Too few units to check the split yet']);
      expect(within(cellOf('reply-short', 'Result')).getByText('Undecided')).toBeTruthy();
      expect(leadOf('reply-short')).toEqual(['Running', 'run']);
      const leaked = within(cellOf('reply-leak', 'Result')).getByText('Units leaked');
      expect([plain(leaked), tipOf(leaked)]).toEqual(['text', 'Some units reached more than one arm']);
      expect(within(cellOf('reply-leak', 'Result')).getByText('Untrustworthy')).toBeTruthy();
      // The red is the row's first mark alone, and the folded name's cell says the state it replaced.
      expect(leadOf('reply-leak')).toEqual(['Untrustworthy', 'fail']);
      expect(rowOf('reply-leak').querySelector('th .dtbl-after .exl-state')!.textContent).toBe('Running');
      expect(cellOf('reply-fine', 'Result').textContent).toBe('ResultUndecided');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('folds to four columns from 768px to 1023px, which wrap before the table would scroll sideways', async () => {
    vi.stubGlobal('matchMedia', at(768));
    try {
      renderWithApp({ routes: listFixtures, hash: '#/experiments' });
      await screen.findByRole('link', { name: 'draft-concise' });
      expect(headers()).toEqual(['State', 'Experiment', 'Primary metric', 'Result']);
      const row = within(rowOf('draft-concise'));
      for (const text of ['support.draft', 'cost_per_call', '\u221290.3%', '\u221294.2% to \u221286.4%', 'Guardrail broken']) expect(row.getByText(text), text).toBeTruthy();
      // No cell holds its line by force here: a long metric name or verdict wraps inside its cell.
      for (const h of ['Primary metric', 'Result']) expect(cellOf('draft-concise', h).classList.contains('dtbl-nw'), h).toBe(false);
      // It is the wide table still, not a phone's rows: no state in words.
      expect(document.querySelector('.exl-word')).toBeNull();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('leaves out the Split column alone from 1280px to 1379px, and says a split that is not as planned with the result', async () => {
    vi.stubGlobal('matchMedia', at(1379));
    try {
      renderWithApp({ routes: [answer({ experiments: [summary({ split: 'too_few' }), summary({ name: 'reply-fine' })] })], hash: '#/experiments' });
      await screen.findByRole('link', { name: 'reply-short' });
      expect(headers()).toEqual(['State', 'Experiment', 'Operation', 'Phase', 'Running', 'Primary metric', 'Result']);
      expect(rowOf('reply-short').classList.contains('exl-fold')).toBe(false);
      expect(within(cellOf('reply-short', 'Result')).getByText('Too few units yet')).toBeTruthy();
      expect(within(cellOf('reply-short', 'Result')).getByText('Undecided')).toBeTruthy();
      expect(cellOf('reply-fine', 'Result').textContent).toBe('ResultUndecided');
      // Every cell still holds its line, as in the widest table.
      for (const h of ['Phase', 'Running', 'Primary metric', 'Result']) expect(cellOf('reply-fine', h).classList.contains('dtbl-nw'), h).toBe(true);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('keeps all eight columns from 1380px', async () => {
    vi.stubGlobal('matchMedia', at(1380));
    try {
      renderWithApp({ routes: listFixtures, hash: '#/experiments' });
      await screen.findByRole('link', { name: 'draft-concise' });
      expect(headers()).toEqual(['State', 'Experiment', 'Operation', 'Phase', 'Running', 'Split', 'Primary metric', 'Result']);
      expect(rowOf('reply-thinking').classList.contains('exl-fold')).toBe(false);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says the state in words on a phone row, which has no tooltip to read the mark with, and leaves the weights to the page', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      renderWithApp({ routes: fixtures, hash: '#/experiments' });
      await screen.findByRole('link', { name: 'reply-thinking' });
      const word = (name: string) => rowOf(name).querySelector('.exl-word')!.closest('td') as HTMLElement;
      expect(word('reply-thinking').querySelector('.dtbl-v')!.textContent).toBe('Running');
      expect(word('draft-concise').querySelector('.dtbl-v')!.textContent).toBe('Concluded');
      expect(word('classify-small').querySelector('.dtbl-v')!.textContent).toBe('Draft');
      // It is the first cell after the name, a phone keeps it, and it is not one of the columns to hide.
      expect(rowOf('reply-thinking').querySelector('th.dtbl-title')!.nextElementSibling).toBe(word('reply-thinking'));
      expect(word('reply-thinking').className).not.toContain('hide-phone');
      // Its label is before it, as before every value of the card, and the name does not say the state a second time.
      expect(word('draft-concise').querySelector('.dtbl-lbl')!.textContent).toBe('State');
      expect(word('draft-concise').className).toContain('dtbl-named');
      expect(rowOf('draft-concise').querySelector('.exl-state')).toBeNull();
      // The arms' weights are the wide table's: a phone row keeps the phase alone on its line.
      expect(rowOf('reply-thinking').querySelector('.exl-w')!.classList.contains('hide-phone')).toBe(true);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('has no column of words on a wide screen, where the mark has its tooltip', async () => {
    renderWithApp({ routes: fixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-thinking' });
    expect(screen.getAllByRole('columnheader', { name: 'State' })).toHaveLength(1);
    expect(document.querySelector('.exl-word')).toBeNull();
  });

  it('tells a reader who may create an experiment', async () => {
    renderWithApp({
      routes: [
        answer({ experiments: [] }),
        { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) },
      ],
      hash: '#/experiments',
    });
    expect(await screen.findByText('An experiment compares the variants of one operation on live calls. A person with the change role creates one here.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New experiment' })).toBeNull();
  });

  it('says a project with no experiment has none, whatever filter the address holds', async () => {
    renderWithApp({ routes: [answer({ experiments: [] })], hash: '#/experiments?state=running' });
    expect(await screen.findByText('No experiments yet')).toBeTruthy();
    expect(screen.queryByText('No experiments match')).toBeNull();
    expect(screen.queryByRole('toolbar', { name: 'Experiments' })).toBeNull();
  });

  it('starts a new experiment on the operation the list is filtered by', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...registryFixtures], hash: '#/experiments?operation=support.reply' });
    await user.click(await screen.findByRole('button', { name: 'New experiment' }));
    const drawer = await screen.findByRole('dialog', { name: 'New experiment' });
    expect((within(drawer).getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).value).toBe('support.reply');
    expect(await within(drawer).findByRole('radiogroup', { name: 'Control' })).toBeTruthy();
  });

  it('shows a failed request with a retry', async () => {
    let fail = true;
    const route: FixtureRoute = {
      method: 'GET', path: PATH,
      reply: () => (fail ? { status: 503, body: { error: { code: 'unavailable', message: 'The database is down.' } } } : { body: { experiments: [summary()] } }),
    };
    const { user } = renderWithApp({ routes: [route], hash: '#/experiments' });
    expect(await screen.findByText('The database is down.')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: 'reply-short' })).toBeTruthy();
  });

  it('leads a row whose split went wrong with the red cross, and says the split and the verdict in plain words', async () => {
    renderWithApp({ routes: [answer({ experiments: [summary({ split: 'mismatch', verdict: { status: 'untrustworthy', decided: false } })] })], hash: '#/experiments' });
    expect(plain(await screen.findByText('Shares off plan'))).toBe('text');
    const row = within(rowOf('reply-short'));
    expect(plain(row.getByText('Untrustworthy'))).toBe('text');
    expect(row.queryByText('Undecided')).toBeNull();
    // What overrules the report is the row's one mark, and the state it replaced follows the name.
    expect(leadOf('reply-short')).toEqual(['Untrustworthy', 'fail']);
    expect(rowOf('reply-short').querySelector('th .exl-state')!.textContent).toBe('Running');
  });

  it('leads with the split itself when it is off and nothing overrules the report yet', async () => {
    renderWithApp({ routes: [answer({ experiments: [summary({ split: 'leak' })] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    expect(leadOf('reply-short')).toEqual(['Units leaked', 'fail']);
  });

  it('says too few units in words that stand back, and a split leak in plain words under a red mark', async () => {
    const leak = summary({ name: 'reply-leak', split: 'leak', verdict: { status: 'untrustworthy', decided: false } });
    renderWithApp({ routes: [answer({ experiments: [summary({ split: 'too_few' }), leak] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const few = within(rowOf('reply-short')).getByText('Too few units yet');
    expect(plain(few)).toBe('quiet');
    expect(tipOf(few)).toBe('Too few units to check the split yet');
    // Too few units is early, not wrong: the row keeps its state's mark.
    expect(leadOf('reply-short')).toEqual(['Running', 'run']);
    const leaked = within(rowOf('reply-leak')).getByText('Units leaked');
    expect(plain(leaked)).toBe('text');
    expect(tipOf(leaked)).toBe('Some units reached more than one arm');
    expect(leadOf('reply-leak')).toEqual(['Untrustworthy', 'fail']);
  });

  it('shows an equivalent arm in plain words, as every result of the list is', async () => {
    renderWithApp({ routes: [answer({ experiments: [summary({}, { verdict: 'equivalent' })] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    expect(plain(within(rowOf('reply-short')).getByText('Equivalent'))).toBe('text');
  });

  it('shows no interval when the report gives none', async () => {
    renderWithApp({ routes: [answer({ experiments: [summary()] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const row = within(rowOf('reply-short'));
    expect(row.getByText('\u22124.0%')).toBeTruthy();
    expect(row.getByText('no interval')).toBeTruthy();
  });

  it('names the phase of a report older than the current phase', async () => {
    const older = summary({ report_phase: 1 });
    older.phase = { ...older.phase!, number: 2 };
    renderWithApp({ routes: [answer({ experiments: [older, summary({ name: 'reply-fresh' })] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    expect(within(rowOf('reply-short')).getByText('Report of phase 1')).toBeTruthy();
    expect(within(rowOf('reply-fresh')).queryByText(/Report of phase/)).toBeNull();
  });

  it('shows the absolute change and interval when the report gives no relative interval', async () => {
    const cmp = { change: -0.00123456, low: -0.002, high: -0.0004567891, relative: undefined };
    renderWithApp({ routes: [answer({ experiments: [summary({}, cmp)] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const row = within(rowOf('reply-short'));
    // A negative change has the minus sign, as the percent of another row does, never a hyphen.
    expect(row.getByText('\u22120.001235')).toBeTruthy();
    expect(row.getByText('\u22120.002 to \u22120.0004568').getAttribute('title')).toBe('Interval [\u22120.002, \u22120.0004568]');
  });

  it('names each treatment arm with its change and its verdict on the cell\'s one line, the intervals on the changes\' tooltips', async () => {
    const two = summary();
    two.primary!.comparisons = [
      { variant: 'short', change: -100, relative: -0.04, relative_low: -0.06, relative_high: -0.02, verdict: 'better', alpha: 0.025 },
      { variant: 'long', change: 300, relative: 0.12, relative_low: 0.08, relative_high: 0.16, verdict: 'worse', alpha: 0.025 },
    ];
    renderWithApp({ routes: [answer({ experiments: [two] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const lines = (header: string) => [...cellOf('reply-short', header).querySelectorAll('.exl-line')].map((l) => l.textContent);
    expect(lines('Primary metric')).toEqual(['short\u22124.0%\u22126.0% to \u22122.0%', 'long+12.0%+8.0% to +16.0%']);
    // The verdicts name their arms too: on a phone they are not beside the changes.
    expect(lines('Result')).toEqual(['shortBetter', 'longWorse']);
    // Two intervals do not fit the line: the stylesheet leaves them to the tooltips of a metric marked many.
    const metric = cellOf('reply-short', 'Primary metric').querySelector('.exl-metric')!;
    expect(metric.classList.contains('many')).toBe(true);
    expect(within(metric as HTMLElement).getByText('+12.0%').getAttribute('title')).toBe('Interval [+8.0%, +16.0%]');
    // An arm's verdict is a finding, in plain words: the row's mark stays the experiment's state.
    const result = within(cellOf('reply-short', 'Result'));
    expect([plain(result.getByText('Better')), plain(result.getByText('Worse'))]).toEqual(['text', 'text']);
    expect(leadOf('reply-short')).toEqual(['Running', 'run']);
  });

  it('counts whole days running', async () => {
    const at = (name: string, started_at: string, ended_at: string) =>
      summary({ name, spec: { operation: 'support.reply', primary: { metric: 'latency_ms' }, state: 'stopped', started_at, ended_at } });
    renderWithApp({
      routes: [answer({ experiments: [
        at('short-run', '2026-11-24T08:00:00Z', '2026-11-24T20:00:00Z'),
        at('day-run', '2026-11-20T08:00:00Z', '2026-11-21T20:00:00Z'),
      ] })],
      hash: '#/experiments',
    });
    await screen.findByRole('link', { name: 'short-run' });
    expect(within(rowOf('short-run')).getByText('under a day')).toBeTruthy();
    expect(within(rowOf('day-run')).getByText('1 day')).toBeTruthy();
    expect(within(rowOf('day-run')).getByRole('img', { name: 'Stopped' }).getAttribute('data-tone')).toBe('warn');
  });

  it('counts the days of a running experiment to now', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-04T09:00:00Z'));
    try {
      // Started 2026-11-24T08:00:00Z, with no end.
      renderWithApp({ routes: [answer({ experiments: [summary()] })], hash: '#/experiments' });
      await screen.findByRole('link', { name: 'reply-short' });
      expect(within(rowOf('reply-short')).getByText('10 days')).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('is a tab of Operations', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Operations' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Operations' })).getByRole('link', { name: /^Experiments( \d+)?$/ }).getAttribute('aria-current')).toBe('page');
    cleanup();

    renderWithApp({ routes: listFixtures, hash: '#/experiments/draft-concise' });
    const again = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(again).getByRole('link', { name: 'Operations' }).getAttribute('aria-current')).toBe('page');
  });
});

describe('operation page: running experiments', () => {
  // settled waits until the page asked for its running experiments and had time to show the answer.
  async function settled(calls: ApiRequest[]) {
    await screen.findByText('A/B test');
    await waitFor(() => expect(listCalls(calls).length).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 50));
  }

  const running = summary({ name: 'reply-thinking' });

  it('links running experiments from the operation page', async () => {
    const { calls } = renderWithApp({ routes: [answer({ experiments: [running] }), ...registryFixtures], hash: '#/operations/support.reply' });
    const link = await screen.findByRole('link', { name: 'Experiment reply-thinking' });
    expect(link.getAttribute('href')).toBe('#/experiments/reply-thinking');
    // support.reply has two variants, so the link sits in the A/B test card.
    expect(link.closest('.card')?.querySelector('h2')?.textContent).toBe('A/B test');
    const sent = listCalls(calls);
    expect(sent.map((c) => [c.query.get('operation'), c.query.get('state')])).toEqual([['support.reply', 'running']]);
  });

  it('puts the link on a line of its own when the operation runs no A/B test', async () => {
    // agents.plan has no variants (support.classify has small, waiting at weight 0 for a start).
    renderWithApp({ routes: [answer({ experiments: [summary({ name: 'plan-tiny' })] }), ...registryFixtures], hash: '#/operations/agents.plan' });
    const link = await screen.findByRole('link', { name: 'Experiment plan-tiny' });
    expect(link.closest('.card')).toBeNull();
    expect(screen.queryByText('A/B test')).toBeNull();
  });

  it('shows nothing with no running experiment', async () => {
    const { calls } = renderWithApp({ routes: [answer({ experiments: [] }), ...registryFixtures], hash: '#/operations/support.reply' });
    await settled(calls);
    expect(screen.queryByRole('link', { name: /^Experiment / })).toBeNull();
  });

  it('shows no error when the request fails', async () => {
    const failed = answer({ error: { code: 'internal', message: 'The experiments are down.' } }, 500);
    const { calls } = renderWithApp({ routes: [failed, ...registryFixtures], hash: '#/operations/support.reply' });
    await settled(calls);
    expect(screen.queryByRole('link', { name: /^Experiment / })).toBeNull();
    expect(screen.queryByText('The experiments are down.')).toBeNull();
  });
});
