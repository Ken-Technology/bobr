// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import type { DriftAnswerRow } from './drift';
import { fixtures } from './fixtures';

const obj = (kind: string, name: string, spec: unknown) => ({
  project: 'demo', kind, name, version: 1, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const EVAL_OPS = [
  obj('operation', 'support.reply', { group: 'support', type: 'chat' }),
  obj('operation', 'lead.fit', { group: 'support', type: 'evaluation' }),
  obj('operation', 'lead.tone', { group: 'support', type: 'evaluation' }),
];

// registry answers the six object lists, with operations as the operation list.
const registry = (operations = EVAL_OPS): FixtureRoute => ({
  method: 'GET',
  path: /^\/admin\/v1\/objects\/([a-z]+)$/,
  reply: (_req, m) => ({ body: m![1] === 'operation' ? operations : [] }),
});

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

function row(vendor: string, day: string, value: number, flags: DriftAnswerRow['flags'] = []): DriftAnswerRow {
  return {
    operation: 'lead.fit', question: 'b2b', kind: 'boolean', vendor, day, n: 100, abstained: 2, value, baseline_n: 1400, baseline: 0.9,
    abstain_rate: 0.02, baseline_abstain_rate: 0.02, flags,
  };
}

// STEP_11 is acceptance step 11's data: fake-w1 at 0.9 for the days before, today below 0.5 and flagged
// shift; fake-w2 steady at 0.88.
const DAYS = Array.from({ length: 14 }, (_, i) => `2026-11-${String(13 + i).padStart(2, '0')}`);
const TODAY = DAYS[13];
const STEP_11: DriftAnswerRow[] = [
  ...DAYS.map((d) => (d === TODAY ? row('fake-w1', d, 0.42, ['shift']) : row('fake-w1', d, 0.9))),
  ...DAYS.map((d) => row('fake-w2', d, 0.88)),
];

const drift = (rows: DriftAnswerRow[] = STEP_11): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/verdicts/drift', reply: () => ({ body: { rows } }),
});

const asked = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/verdicts/drift');

// cardOf is the chart card whose header reads title.
const cardOf = async (title: string) => (await screen.findByRole('heading', { name: title })).closest('section') as HTMLElement;

// any is a report row of lead.fit with the given fields; flags and kind may hold values the schema does not list.
const any = (over: Record<string, unknown>) => ({ ...row('fake-w1', '2026-11-26', 0.9), ...over }) as unknown as DriftAnswerRow;

// filtered answers the report with rows, only those of the asked question when one is asked.
const filtered = (rows: DriftAnswerRow[]): FixtureRoute => ({
  method: 'GET',
  path: '/admin/v1/verdicts/drift',
  reply: (req) => ({ body: { rows: rows.filter((r) => !req.query.get('question') || r.question === req.query.get('question')) } }),
});

// The chart's labels: the days on the x axis ("Nov 26"), the values on the y axis.
const labels = (card: HTMLElement) => [...card.querySelectorAll('svg text')].map((t) => t.textContent ?? '');
const xTicks = (card: HTMLElement) => labels(card).filter((t) => /^[A-Z][a-z]{2} \d+$/.test(t));
const yTicks = (card: HTMLElement) => labels(card).filter((t) => /^\d/.test(t));
// The chart's legend, a line each, and the color class of a vendor's swatch in it: the kit's series colors.
const legend = (card: HTMLElement) => [...within(card).getByRole('list', { name: 'Legend' }).querySelectorAll('li')];
const colorOf = (card: HTMLElement, vendor: string) => legend(card).find((li) => li.textContent === vendor)?.querySelector('i')?.className;

describe('drift', () => {
  it('shows lead.fit / b2b with fake-w1 flagged shift', async () => {
    const { calls, user } = renderWithApp({ routes: [registry(), drift()], hash: '#/drift' });
    const card = await cardOf('lead.fit / b2b');
    expect(asked(calls)[0].query.get('operation')).toBe('lead.fit'); // the first evaluation operation

    expect(within(card).getByRole('img', { name: 'Daily value of b2b for 2 vendors' })).toBeTruthy();
    // The chart is the kit's line chart: the screen draws no SVG and no legend of its own.
    const plot = within(card).getByRole('img', { name: 'Daily value of b2b for 2 vendors' });
    expect(plot.closest('.ch')).not.toBeNull();
    expect(card.querySelector('.dr-legend, .dr-line, .dr-band, .dr-shift')).toBeNull();
    // The day flagged shift has the kit's ring, on fake-w1's point.
    const rings = [...card.querySelectorAll('.ch-flag')];
    expect(rings.map((r) => [r.getAttribute('data-flag'), r.getAttribute('aria-label')])).toEqual([['2026-11-26', 'Shift: fake-w1']]);
    // The card says what a ring is, as the old legend's last key did.
    expect(card.querySelector('.cc-t p')!.textContent).toBe('A ring marks a day flagged shift.');
    // The daily numbers are the screen's own table, so the chart writes no hidden one.
    expect(card.querySelector('.ch table')).toBeNull();

    const flags = within(card).getByRole('list', { name: 'Flags of b2b' });
    const w1 = within(flags).getByText('fake-w1').closest('li') as HTMLElement;
    expect(within(w1).getByText('shift')).toBeTruthy();
    // Shift is a warning: an amber chip. No pill is drawn, so none is violet.
    expect(within(w1).getByText('shift').closest('.chip')!.className).toContain('warn');
    expect(document.querySelector('.dr .pill')).toBeNull();
    // The kind is a small neutral chip in the card's header.
    expect(within(card).getByText('boolean').closest('.chip')!.className).toBe('chip sm');
    expect(w1.textContent).toMatch(/Nov\s26/);
    const w2 = within(flags).getByText('fake-w2').closest('li') as HTMLElement;
    expect(within(w2).queryByText('shift')).toBeNull();
    expect(w2.textContent).toContain('No flags');

    // The legend names the vendors, then says what the bands are; each vendor's band has its line's color.
    expect(legend(card).map((li) => li.textContent)).toEqual(['fake-w1', 'fake-w2', 'Baseline \u00b1 0.15']);
    expect([...card.querySelectorAll('.ch-rib')].map((b) => [b.getAttribute('data-band'), b.getAttribute('class')])).toEqual([
      ['fake-w1', 'ch-rib ch-s1'], ['fake-w2', 'ch-rib ch-s2'],
    ]);

    // The 28 vendor-days sit in a closed fold under the chart: the kit's Section, not the browser's own triangle.
    expect(card.querySelector('details')).toBeNull();
    const fold = within(card).getByRole('button', { name: 'Daily numbers' });
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    expect(fold.closest('.fsec')!.className).toContain('fold closed');
    // Closed, it says how much it holds.
    expect(card.querySelector('.fsec-note')!.textContent).toBe('28 rows');
    expect(within(card).queryByRole('table', { name: 'Daily numbers' })).toBeNull();
    await user.click(fold);
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    // The numbers are the kit's short table.
    const table = within(card).getByRole('table', { name: 'Daily numbers' });
    expect(table.classList.contains('dtbl')).toBe(true);
    expect(table.classList.contains('brief')).toBe(true);
    expect(fold.closest('.fsec')!.contains(table)).toBe(true);
    expect(within(table).getAllByRole('columnheader').map((c) => c.textContent)).toEqual(['Vendor', 'Day', 'Value', 'Baseline', 'Flags']);
    // A row is its vendor, then its cells: the newest day first, a vendor after the one before it.
    const read = (r: HTMLElement) => [r.querySelector('th')!.textContent, ...[...r.querySelectorAll('.dtbl-v')].map((v) => v.textContent)];
    const rows = within(table).getAllByRole('row').slice(1);
    expect(rows).toHaveLength(28);
    expect(read(rows[0])).toEqual(['fake-w1', 'Nov 26', '0.42', '0.90', 'shift']);
    expect(Number(read(rows[0])[2])).toBeLessThan(0.5);
    // A day with no flag has the table's own dash.
    expect(read(rows[1])).toEqual(['fake-w2', 'Nov 26', '0.88', '0.90', '\u2013']);
    expect(read(rows[2])).toEqual(['fake-w1', 'Nov 25', '0.90', '0.90', '\u2013']);
  });

  it('lights Evals, with a crumb back to it', async () => {
    renderWithApp({ routes: [registry(), drift()], hash: '#/drift' });
    await cardOf('lead.fit / b2b');
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Evals' }).getAttribute('aria-current')).toBe('page');
    expect(within(nav).queryByRole('link', { name: /drift/i })).toBeNull();
    expect(screen.getByRole('heading', { name: 'Verdict drift' })).toBeTruthy();
    const header = screen.getByRole('heading', { name: 'Verdict drift' }).closest('header') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Evals' }).getAttribute('href')).toBe('#/evals');
  });

  it('asks with the filters in the URL', async () => {
    const { calls, user } = renderWithApp({ routes: [registry(), drift()], hash: '#/drift?operation=lead.fit&question=b2b&days=30' });
    await cardOf('lead.fit / b2b');
    const first = asked(calls)[0].query;
    expect([first.get('operation'), first.get('question'), first.get('days'), first.get('min'), first.get('threshold')])
      .toEqual(['lead.fit', 'b2b', '30', '50', '0.15']);

    await user.selectOptions(screen.getByLabelText('Days'), '7');
    await waitFor(() => expect(asked(calls).at(-1)!.query.get('days')).toBe('7'));
    expect(asked(calls).at(-1)!.query.get('question')).toBe('b2b');
    expect(window.location.hash).toContain('days=7');

    const threshold = screen.getByLabelText('Threshold');
    await user.clear(threshold);
    await user.type(threshold, '0.2{Enter}');
    await waitFor(() => expect(asked(calls).at(-1)!.query.get('threshold')).toBe('0.2'));

    await user.selectOptions(screen.getByLabelText('Operation'), 'lead.tone');
    await waitFor(() => expect(asked(calls).at(-1)!.query.get('operation')).toBe('lead.tone'));
    expect(asked(calls).at(-1)!.query.has('question')).toBe(false); // another operation asks every question
  });

  it('shows the empty and error states', async () => {
    const chat = [obj('operation', 'support.reply', { group: 'support', type: 'chat' })];
    const first = renderWithApp({ routes: [registry(chat), drift()], hash: '#/drift' });
    const none = (await screen.findByText('No evaluation operations yet')).closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-i')).toBeTruthy();
    expect(none.textContent).toContain('Verdict drift follows the answers of operations of the type evaluation, day by day.');
    expect(within(none).getByRole('link', { name: 'Open Operations' }).getAttribute('href')).toBe('#/operations');
    expect(asked(first.calls)).toEqual([]);
    cleanup();

    // 14 days by default and no question: the way on is a longer look back.
    const second = renderWithApp({ routes: [registry(), drift([])], hash: '#/drift' });
    const quiet = (await screen.findByText('No verdicts in these days')).closest('.empty') as HTMLElement;
    expect(quiet.querySelector('.empty-i')).toBeTruthy();
    expect(quiet.textContent).toContain('lead.fit recorded no verdict in the last 14 days.');
    await second.user.click(within(quiet).getByRole('button', { name: 'Look at 90 days' }));
    await waitFor(() => expect(window.location.hash).toContain('days=90'));
    cleanup();

    let n = 0;
    const flaky: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/verdicts/drift',
      reply: () => (n++ === 0 ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } } : { body: { rows: STEP_11 } }),
    };
    const { calls, user } = renderWithApp({ routes: [registry(), flaky], hash: '#/drift' });
    expect(await screen.findByText('the store did not answer')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await cardOf('lead.fit / b2b')).toBeTruthy();
    expect(asked(calls).length).toBe(2);
  });

  it('demo fixtures: two questions, two of the demo vendors, fake-a flagged shift on the last days', async () => {
    renderWithApp({ routes: [registry(), ...fixtures], hash: '#/drift' });
    const b2b = await cardOf('lead.fit / b2b');
    expect(await cardOf('lead.fit / seniority')).toBeTruthy();
    const flags = within(b2b).getByRole('list', { name: 'Flags of b2b' });
    expect(within(within(flags).getByText('fake-a').closest('li') as HTMLElement).getByText('shift')).toBeTruthy();
    expect(within(within(flags).getByText('fake-b').closest('li') as HTMLElement).queryByText('shift')).toBeNull();
    expect(b2b.querySelectorAll('.ch-flag').length).toBe(3);
  });

  it('offers one way on from no verdicts: every question, else 90 days, else the operation', async () => {
    const { user } = renderWithApp({ routes: [registry(), drift([])], hash: '#/drift?question=b2b' });
    const picked = (await screen.findByText('No verdicts in these days')).closest('.empty') as HTMLElement;
    expect(picked.textContent).toContain('lead.fit recorded no verdict on this question in the last 14 days.');
    expect(within(picked).queryByRole('button', { name: 'Look at 90 days' })).toBeNull();
    await user.click(within(picked).getByRole('button', { name: 'Show all questions' }));
    await waitFor(() => expect(window.location.hash).toBe('#/drift'));
    cleanup();

    renderWithApp({ routes: [registry(), drift([])], hash: '#/drift?days=90' });
    const long = (await screen.findByText('No verdicts in these days')).closest('.empty') as HTMLElement;
    expect(long.textContent).toContain('lead.fit recorded no verdict in the last 90 days.');
    expect(within(long).queryByRole('button')).toBeNull();
    expect(within(long).getByRole('link', { name: 'Open lead.fit' }).getAttribute('href')).toBe('#/operations/lead.fit');
  });

  it('a read user sees the screen', async () => {
    const { user } = renderWithApp({ routes: [signedInAs('read'), registry(), drift()], hash: '#/drift' });
    const card = await cardOf('lead.fit / b2b');
    expect(within(card).getByRole('img', { name: 'Daily value of b2b for 2 vendors' })).toBeTruthy();
    // The screen writes nothing: its one button opens the daily numbers.
    const page = card.closest('.dr') as HTMLElement;
    expect(within(page).getAllByRole('button').map((b) => b.textContent)).toEqual(['Daily numbers']);
    await user.click(within(card).getByRole('button', { name: 'Daily numbers' }));
    expect(within(card).getByRole('table', { name: 'Daily numbers' })).toBeTruthy();
  });

  describe('the chart', () => {
    afterEach(() => vi.useRealTimers());

    it('spans the days asked for, the same on every card, and keeps each vendor\'s color', async () => {
      vi.useFakeTimers({ toFake: ['Date'] });
      vi.setSystemTime(new Date('2026-11-26T12:00:00Z'));
      const size = ['2026-11-24', '2026-11-25', '2026-11-26'].map((day) => any({ question: 'size', kind: 'choice', vendor: 'fake-w2', day, value: 0.1, baseline: 0 }));
      renderWithApp({ routes: [registry(), drift([...STEP_11, ...size])], hash: '#/drift?days=30' });
      const b2b = await cardOf('lead.fit / b2b');
      const sized = await cardOf('lead.fit / size');
      // 30 days ending today (UTC), though the answer holds only the last 14 and 3.
      expect(xTicks(b2b)[0]).toBe('Oct 28');
      expect(xTicks(b2b).at(-1)).toBe('Nov 26');
      expect(xTicks(sized)).toEqual(xTicks(b2b));
      // fake-w2 is the second vendor of the answer: it has the second series color on both cards, though it is
      // alone on size.
      expect(colorOf(b2b, 'fake-w1')).toBe('ch-s1');
      expect(colorOf(b2b, 'fake-w2')).toBe('ch-s2');
      expect(colorOf(sized, 'fake-w2')).toBe('ch-s2 ch-ln');
      expect(sized.querySelector('svg path.ch-line.ch-s2[data-series="fake-w2"]')).toBeTruthy();
    });

    it('breaks the line and the band on a day with no answers, and the line on a day with no value', async () => {
      const days = ['2026-11-20', '2026-11-21', '2026-11-23', '2026-11-24', '2026-11-25', '2026-11-26']; // no row on Nov 22
      const rows = days.map((day) => any({ day, value: day === '2026-11-24' ? null : 0.9 })); // every answer abstained on Nov 24
      renderWithApp({ routes: [registry(), drift(rows)], hash: '#/drift' });
      const card = await cardOf('lead.fit / b2b');
      // The line: Nov 20 to 21, Nov 23 alone (a dot), Nov 25 to 26.
      expect(card.querySelector('.ch-line')!.getAttribute('d')!.match(/M/g)).toHaveLength(3);
      expect(card.querySelectorAll('.ch-dot')).toHaveLength(1);
      // The band (each day has a baseline): Nov 20 to 21, Nov 23 to 26.
      expect(card.querySelector('.ch-rib')!.getAttribute('d')!.match(/M/g)).toHaveLength(2);
    });

    it('gives a rate the kit\'s round steps, and a score, and a kind it does not know, an axis to the largest value, whole', async () => {
      const rows = [
        row('fake-w1', '2026-11-26', 0.9),
        any({ question: 'seniority', kind: 'score', value: 2.1, baseline: 2 }),
        any({ question: 'rank', kind: 'rank', value: 2.4, baseline: 2.4 }),
      ];
      renderWithApp({ routes: [registry(), drift(rows)], hash: '#/drift' });
      expect(yTicks(await cardOf('lead.fit / b2b'))).toEqual(['0', '0.4', '0.8', '1.2']);
      expect(yTicks(await cardOf('lead.fit / seniority'))).toEqual(['0', '1', '2', '3']);
      expect(yTicks(await cardOf('lead.fit / rank'))).toEqual(['0', '1', '2', '3']);
    });

    it('reads a day by keyboard: each vendor\'s value with two decimals, and what is flagged there', async () => {
      // The chart ends today (UTC): the last day of the answer.
      vi.useFakeTimers({ toFake: ['Date'] });
      vi.setSystemTime(new Date('2026-11-26T12:00:00Z'));
      const { user } = renderWithApp({ routes: [registry(), drift()], hash: '#/drift' });
      const card = await cardOf('lead.fit / b2b');
      const plot = within(card).getByRole('img', { name: 'Daily value of b2b for 2 vendors' });
      plot.focus();
      await user.keyboard('{End}');
      expect(card.querySelector('.ch [aria-live]')!.textContent).toBe('Nov 26: fake-w2 0.88, fake-w1 0.42. Shift: fake-w1');
      await user.keyboard('{ArrowLeft}');
      expect(card.querySelector('.ch [aria-live]')!.textContent).toBe('Nov 25: fake-w1 0.90, fake-w2 0.88');
    });

    it('shows a flag it does not know as a chip', async () => {
      renderWithApp({ routes: [registry(), drift([any({ flags: ['spike'] })])], hash: '#/drift' });
      const card = await cardOf('lead.fit / b2b');
      const flags = within(card).getByRole('list', { name: 'Flags of b2b' });
      // Outlined: the screen does not know what it means, so it gives it no tone.
      expect(within(flags).getByText('spike').closest('.chip')!.className).toBe('chip sm ol');
      expect(within(flags).queryByText('No flags')).toBeNull();
    });
  });

  it('a number field puts back a value the report would refuse, and asks nothing', async () => {
    const { calls, user } = renderWithApp({ routes: [registry(), drift()], hash: '#/drift' });
    await cardOf('lead.fit / b2b');
    const min = screen.getByLabelText('Min answers') as HTMLInputElement;
    expect(min.getAttribute('inputmode')).toBe('numeric');
    expect(screen.getByLabelText('Threshold').getAttribute('inputmode')).toBe('decimal');
    const before = asked(calls).length;
    await user.clear(min);
    await user.type(min, '0{Enter}');
    expect(min.value).toBe('50');
    expect(asked(calls)).toHaveLength(before);
  });

  it('keeps the other questions in the list once one is picked', async () => {
    const size = [any({ question: 'size', kind: 'choice', vendor: 'fake-w2', value: 0.1, baseline: 0 })];
    const { calls, user } = renderWithApp({ routes: [registry(), filtered([...STEP_11, ...size])], hash: '#/drift' });
    await cardOf('lead.fit / size');
    const options = () => within(screen.getByLabelText('Question')).getAllByRole('option').map((o) => o.textContent);
    await waitFor(() => expect(options()).toEqual(['All questions', 'b2b', 'size']));
    await user.selectOptions(screen.getByLabelText('Question'), 'b2b');
    await waitFor(() => expect(asked(calls).at(-1)!.query.get('question')).toBe('b2b'));
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'lead.fit / size' })).toBeNull());
    expect(options()).toEqual(['All questions', 'b2b', 'size']);
  });

  it('says what each flag needs under the field that sets it, and writes one day as a day', async () => {
    renderWithApp({ routes: [registry(), drift()], hash: '#/drift?days=1&min=20' });
    await cardOf('lead.fit / b2b');
    // No paragraph of rules between the fields and the cards: each rule is the hint of its field.
    expect(document.querySelector('.dr-note')).toBeNull();
    const hintOf = (label: string) => document.getElementById(screen.getByLabelText(label).getAttribute('aria-describedby')!)!;
    expect(hintOf('Min answers').className).toBe('field-hint');
    expect(hintOf('Min answers').textContent).toBe(
      'Shift needs this many answered verdicts on the day and in its baseline, the 14 days before; abstain this many answers on both; disagree this many answered verdicts from each vendor that day.',
    );
    expect(hintOf('Threshold').textContent).toBe(
      'Shift: the value moved this far or more from its baseline. Disagree: two vendors differ by this much or more. Abstain: the abstain rate rose by 0.1 or more.',
    );
    expect((screen.getByLabelText('Min answers') as HTMLInputElement).value).toBe('20');
    expect(within(screen.getByLabelText('Days')).getByRole('option', { name: '1 day' })).toBeTruthy();
  });

  it('gives a phone the two-line row: five cells do not fit the short table\'s one line', async () => {
    const wide = window.matchMedia;
    window.matchMedia = ((q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
    try {
      const { user } = renderWithApp({ routes: [registry(), drift()], hash: '#/drift' });
      const card = await cardOf('lead.fit / b2b');
      await user.click(within(card).getByRole('button', { name: 'Daily numbers' }));
      const table = within(card).getByRole('table', { name: 'Daily numbers' });
      expect(table.classList.contains('brief')).toBe(false);
      // The day ends the vendor's line; the numbers and the flags go under it, each after its name.
      const row = within(table).getAllByRole('row').find((r) => r.classList.contains('dtbl-row'))!;
      expect(row.querySelector('.dtbl-aside')!.textContent).toContain('Nov 26');
      expect([...row.querySelectorAll('.dtbl-named')].map((c) => c.textContent)).toEqual(['Value0.42', 'Baseline0.90', 'Flagsshift']);
    } finally {
      window.matchMedia = wide;
    }
  });

  it('draws what stands in for the cards in the middle of the room under the fields', async () => {
    renderWithApp({ routes: [registry(), drift([])], hash: '#/drift' });
    const quiet = (await screen.findByText('No verdicts in these days')).closest('.empty') as HTMLElement;
    // The page column fills the scroll area, and the kit's empty state takes what the fields leave of it.
    expect(quiet.parentElement!.className).toBe('content dr-page');
    const css = await sheet();
    expect(css).toContain('.dr .dr-page{display:flex;flex-direction:column;min-height:100%;box-sizing:border-box}');
    // The fields keep their height: only the state grows.
    expect(css).toContain('.dr .dr-filters{flex:none;');
  });
});

// jsdom lays nothing out, so this reads the stylesheet, without its comments.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/drift.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
