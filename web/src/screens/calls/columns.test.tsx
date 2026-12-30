// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import type { CallRow } from '../../api/types';
import { DataTable } from '../../ui/DataTable';
import { groupCalls } from './calls';
import { cacheOf, CallAttempts, callColumns, callDay, callId, callTokens, tierOf, triesOf, ttftOf, whyOf } from './columns';

const NOW = new Date('2026-11-23T12:00:00Z');

// sheet is the calls screen's stylesheet, with its comments removed.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/calls.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
const A = '0193a1b2-0000-7000-8000-00000000000a';

function row(over: Partial<CallRow>): CallRow {
  return {
    id: A, call_id: A, attempt: 1, started_at: '2026-11-20T14:03:27Z', operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok', tier: 0,
    usage: { input_tokens: 1200, cache_read_tokens: 800, cache_write_tokens: 10, cache_write_long_tokens: 5, reasoning_tokens: 300, output_tokens: 210 },
    cost_usd: 0.0123, latency_ms: 1530, ...over,
  };
}

describe('the call columns, for any page that lists calls', () => {
  it('reads a call: its id, its tokens, its tier, its cache word, its first token and its day', () => {
    const [g] = groupCalls([row({})]);
    expect(callId(g)).toBe(A);
    expect(callId(groupCalls([row({ call_id: '', id: 'r1' })])[0])).toBe('r1');
    expect(callId(groupCalls([row({ call_id: '', id: '' })])[0])).toBe('');
    expect(callTokens(g.latest)).toBe(2525);                  // the six counts
    expect(callTokens(row({ usage: undefined }))).toBe(0);
    expect([tierOf(row({ tier: 2 })), tierOf(row({ tier: undefined }))]).toEqual([2, 0]);
    expect([cacheOf(row({ cache_status: 'hit' })), cacheOf(row({ cache_status: 'off' })), cacheOf(row({}))]).toEqual(['hit', '-', '-']);
    expect([ttftOf(row({ ttft_ms: 420 })), ttftOf(row({ ttft_ms: 0 })), ttftOf(row({}))]).toEqual(['420\u00a0ms', '-', '-']);
    expect(callDay(g, NOW)).toBe('Nov 20');
    expect(callDay(groupCalls([row({ started_at: '2026-11-23T08:00:00Z' })])[0], NOW)).toBe('Today, Nov 23');
    expect(callDay(groupCalls([row({ started_at: undefined })])[0], NOW)).toBe('');
  });

  it('says why an attempt did not answer: the error kind in words, red for an error and amber for a refusal', () => {
    expect(whyOf(row({}))).toBeUndefined();
    expect(whyOf(row({ status: 'error', error_kind: 'timeout' }))).toEqual({ tone: 'fail', text: 'Timeout' });
    expect(whyOf(row({ status: 'error' }))).toEqual({ tone: 'fail', text: 'Error' });
    expect(whyOf(row({ status: 'refused', error_kind: 'limited' }))).toEqual({ tone: 'warn', text: "Over bobr's limit" });
    expect(whyOf(row({ status: 'refused' }))).toEqual({ tone: 'warn', text: 'Refused' });
    // A kind it has no words for stays as the ledger writes it.
    expect(whyOf(row({ status: 'error', error_kind: 'new_kind' as CallRow['error_kind'] }))?.text).toBe('new_kind');
  });

  it('says a call did not end where it started: Fallback past the first tier, else which attempt it was', () => {
    expect(triesOf(row({}))).toBeUndefined();
    expect(triesOf(row({ attempt: undefined, tier: undefined }))).toBeUndefined();
    expect(triesOf(row({ attempt: 2 }))).toEqual({ text: '2nd attempt', title: 'Tried 2 times in the first tier' });
    expect([3, 4, 11, 21].map((attempt) => triesOf(row({ attempt }))!.text)).toEqual(['3rd attempt', '4th attempt', '11th attempt', '21st attempt']);
    expect(triesOf(row({ attempt: 3, tier: 1 }))).toEqual({ text: 'Fallback', title: 'Fell back to tier 1 on its 3rd attempt' });
    // The first tier left out what it could not serve: a fallback with one attempt.
    expect(triesOf(row({ attempt: 1, tier: 1 }))).toEqual({ text: 'Fallback', title: 'Fell back to tier 1' });
  });

  it('without day rows writes the date with the time, and without onToggle draws no attempts button', () => {
    const rows = groupCalls([row({ attempt: 2, id: 'a2' }), row({})]);
    const columns = callColumns({ now: NOW, href: (id) => `#/calls/${id}` });
    expect(columns.map((c) => c.key)).toEqual(['status', 'operation', 'started', 'duration', 'tokens', 'cost', 'model', 'vendor', 'caller', 'tier', 'attempt', 'cache', 'ttft']);
    expect(columns.find((c) => c.key === 'vendor')!.hideable).toBeUndefined();   // no button in it to lose
    expect(columns.filter((c) => c.hidden).map((c) => c.key)).toEqual(['tier', 'attempt', 'cache', 'ttft']);   // off until a person turns them on
    render(<DataTable label="Calls" rows={rows} columns={columns} rowKey={callId} />);
    const table = screen.getByRole('table', { name: 'Calls' });
    expect(within(table).getByTitle('Nov 20, 14:03:27 UTC').textContent).toBe('Nov 20, 14:03:27');
    expect(within(table).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe(`#/calls/${A}`);
    expect(within(table).queryByRole('button', { name: 'Show attempts' })).toBeNull();
    // With it, the button is there and the column stays.
    const toggled = callColumns({ now: NOW, href: () => '', onToggle: () => undefined });
    expect(toggled.filter((c) => c.hideable === false).map((c) => c.key)).toEqual(['status', 'operation', 'vendor']);
  });

  it("styles a call's cells under the table that holds them, not under the calls page", async () => {
    const css = await sheet();
    for (const cls of ['calls-name', 'calls-lk', 'calls-muted', 'calls-cell', 'calls-who', 'calls-tg', 'calls-atts', 'calls-att']) {
      expect(css).toContain(`\n.dtbl .${cls}`);
      expect(css).not.toContain(`.calls-page .${cls}`);
    }
    // The cells need nothing around the table: drawn alone, they still carry the classes those rules name.
    const rows = groupCalls([row({ sensitive: true, caller: 'ci-bot' })]);
    render(<DataTable label="Calls behind this chart" rows={rows} columns={callColumns({ now: NOW, href: (id) => `#/calls/${id}` })} rowKey={callId} />);
    const table = screen.getByRole('table', { name: 'Calls behind this chart' });
    expect(table.classList.contains('dtbl')).toBe(true);
    for (const cls of ['calls-name', 'calls-lk', 'calls-muted', 'calls-cell', 'calls-who']) expect(table.querySelector(`.${cls}`)).toBeTruthy();
  });

  it('lets the chips of a cell wrap under each other, and keeps the call list on one line', async () => {
    const css = await sheet();
    // A call that failed and was also tried again has two chips after its vendor: in a narrow card the second goes under
    // the first, so the table does not scroll sideways for it.
    expect(css).toContain('\n.dtbl .calls-cell{display:inline-flex;flex-wrap:wrap;align-items:center;gap:4px 6px;min-width:0}');
    // The call list's own table has the room, and scrolls: a row there is one line. The list asks for it with
    // the columns' own nowrap, and a cell's chips follow their column; no rule finds the table by its name.
    expect(css).toContain('  .dtbl .dtbl-nw .calls-cell{flex-wrap:nowrap}');
    // (A phone's card is another matter: its second line is one line by the card's own rules, under the phone's width.)
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    expect(wide).not.toMatch(/\[aria-label="Calls"\][^{]*\{[^}]*(white-space|flex-wrap):nowrap/);
    expect(callColumns({ now: NOW, href: () => '', nowrap: true }).every((c) => c.nowrap === true)).toBe(true);
    expect(callColumns({ now: NOW, href: () => '' }).some((c) => c.nowrap)).toBe(false);
    const failed = row({ status: 'error', error_kind: 'timeout', attempt: 2 });
    render(<DataTable label="Calls" rows={groupCalls([failed])} columns={callColumns({ now: NOW, href: (id) => `#/calls/${id}` })} rowKey={callId} />);
    const cell = within(screen.getByRole('table', { name: 'Calls' })).getByText('Timeout').closest('.calls-cell')!;
    expect([...cell.children].map((c) => c.textContent)).toEqual(['fake-a', 'Timeout', '2nd attempt']);
  });
});

describe("one call's measures, in a column", () => {
  it('stand at the right of their columns, the duration, the tokens and the cost, each the kit\'s chip', () => {
    const columns = callColumns({ now: NOW, href: () => '' });
    expect(columns.filter((c) => c.align === 'right').map((c) => c.key)).toEqual(['duration', 'tokens', 'cost', 'tier', 'attempt', 'ttft']);
    render(<DataTable label="Calls" rows={groupCalls([row({})])} columns={columns} rowKey={callId} />);
    const cells = [...screen.getByRole('table', { name: 'Calls' }).querySelectorAll('tbody td.r')];
    expect(cells.slice(0, 3).map((td) => td.querySelector('.chip')?.textContent)).toEqual(['1.5\u00a0s', '2.5k tokens', '$0.0123']);
  });

  it("writes every cost of the column with the decimals the list hands it, each the kit's cost chip", () => {
    const rows = groupCalls([row({ id: 'r1', call_id: 'c1', cost_usd: 0.0042 }), row({ id: 'r2', call_id: 'c2', cost_usd: 0.68 }), row({ id: 'r3', call_id: 'c3', cost_usd: 0, status: 'error' })]);
    render(<DataTable label="Calls" rows={rows} columns={callColumns({ now: NOW, href: () => '', costDigits: 4 })} rowKey={callId} />);
    const cells = [...screen.getByRole('table', { name: 'Calls' }).querySelectorAll('tbody tr')].map((tr) => tr.querySelectorAll('td.r')[2]);
    expect(cells.map((td) => td.querySelector('.chip')?.textContent)).toEqual(['$0.0042', '$0.6800', undefined]);   // the failed call has none: the table's dash
    // The kit's chip of a column: the cost icon, and digits of one width (chip.css's nums).
    for (const td of cells.slice(0, 2)) {
      expect(td.querySelector('.chip')!.className).toBe('chip nums');
      expect(td.querySelector('.chip svg')).not.toBeNull();
    }
  });

  it('says what a header means with the kit\'s help on the column, not a mark of its own in the header', () => {
    const columns = callColumns({ now: NOW, href: () => '' });
    const helped = columns.filter((c) => c.help);
    expect(helped.map((c) => [c.key, c.header])).toEqual([['tier', 'Tier'], ['attempt', 'Attempt'], ['ttft', 'TTFT']]);
    expect(helped[0].help).toContain('0 is the first choice');
  });

  it('keeps the duration and the cost beside an open call only where the window has the room', () => {
    const kept = (beside?: boolean) => callColumns({ now: NOW, href: () => '', beside }).filter((c) => c.keep).map((c) => c.key);
    expect(kept()).toEqual(['status', 'operation', 'started']);
    expect(kept(true)).toEqual(['status', 'operation', 'started', 'duration', 'cost']);
  });
});

describe('the chip that says a call fell back or tried again', () => {
  const A1 = row({ id: 'a1', status: 'error', error_kind: 'rate_limit', latency_ms: 180, cost_usd: 0 });
  const A2 = row({ id: 'a2', attempt: 2, tier: 1 });

  it('is the button that shows the attempts, with no chevron after it', async () => {
    const onToggle = vi.fn();
    const draw = (open: string[]) => (
      <DataTable label="Calls" rows={groupCalls([A2, A1])} columns={callColumns({ now: NOW, href: () => '', onToggle, open: new Set(open) })} rowKey={callId} />
    );
    const { rerender } = render(draw([]));
    const table = screen.getByRole('table', { name: 'Calls' });
    const button = within(table).getByRole('button', { name: 'Fallback: show attempts' });
    expect(button.getAttribute('aria-expanded')).toBe('false');
    expect(button.querySelector('.chip')?.textContent).toBe('Fallback');
    // The one icon in the cell is the chip's own: nothing follows the chip.
    expect(button.nextElementSibling).toBeNull();
    expect(table.querySelectorAll('.ibtn')).toHaveLength(0);
    button.click();
    expect(onToggle).toHaveBeenCalledWith(A);
    rerender(draw([A]));
    expect(within(table).getByRole('button', { name: 'Fallback: hide attempts' }).getAttribute('aria-expanded')).toBe('true');
  });

  it('is a plain chip for a call with one loaded row, and counts the attempts where the latest row is a first one', () => {
    const { unmount } = render(<DataTable label="Calls" rows={groupCalls([A2])} columns={callColumns({ now: NOW, href: () => '', onToggle: () => undefined })} rowKey={callId} />);
    expect(screen.queryByRole('button', { name: /attempts/ })).toBeNull();
    expect(screen.getByText('Fallback').closest('button')).toBeNull();
    unmount();
    // Two rows whose latest says attempt 1 in the first tier: there is no word for it, so the button counts.
    const odd = groupCalls([row({ id: 'b2' }), row({ id: 'b1', status: 'error' })]);
    render(<DataTable label="Calls" rows={odd} columns={callColumns({ now: NOW, href: () => '', onToggle: () => undefined })} rowKey={callId} />);
    expect(screen.getByRole('button', { name: '2 attempts: show attempts' })).toBeTruthy();
  });
});

describe("a call's card on a phone", () => {
  it('is two lines: the operation with how the call ended and who called, then the model, the duration, the cost and the vendor', () => {
    const columns = callColumns({ now: NOW, href: (id) => `#/calls/${id}`, phone: true, onToggle: () => undefined });
    // The second line in the card's order; the tokens and the columns a person turns on stay off a phone.
    // The vendor is plain text, as in the row, so it stands after the chips and not between two of them.
    expect(columns.filter((c) => c.phone === 'line').map((c) => c.key)).toEqual(['model', 'duration', 'cost', 'vendor']);
    expect(columns.find((c) => c.key === 'started')!.phone).toBe('end');
    // No cell of the line takes a label: no line is spent on "Vendor fake-a".
    expect(columns.filter((c) => c.phone === 'line').every((c) => c.phoneLabel === false)).toBe(true);
    // The same columns as a wide screen has, so the columns menu and the sort hold on both.
    expect(columns.map((c) => c.key).sort()).toEqual(callColumns({ now: NOW, href: () => '' }).map((c) => c.key).sort());
  });

  it('says how the call ended and who called after its name, and leaves the vendor its name alone', () => {
    const failed = row({ status: 'error', error_kind: 'timeout', attempt: 2, sensitive: true, caller: 'ci-bot' });
    render(<DataTable label="Calls" rows={groupCalls([failed, row({ id: 'a1', status: 'error' })])} columns={callColumns({ now: NOW, href: (id) => `#/calls/${id}`, phone: true, onToggle: () => undefined })} rowKey={callId} />);
    const table = screen.getByRole('table', { name: 'Calls' });
    const name = table.querySelector('.dtbl-title .calls-name')!;
    expect([...name.children].map((c) => (c.classList.contains('flag') ? c.querySelector('.flag-w')!.textContent : c.textContent)))
      .toEqual(['support.reply', 'Not stored', 'Timeout', '2nd attempt']);
    expect(within(name as HTMLElement).getByRole('button', { name: '2nd attempt: show attempts' })).toBeTruthy();
    // The caller is the link it is in its own column, whose cell rides on the first line after the name (the
    // kit's phone 'first'): the part of the line that is cut first.
    const by = within(table).getByRole('link', { name: 'ci-bot' });
    expect(by.closest('td')!.className).toBe('dtbl-first');
    expect(by.closest('td')!.previousElementSibling).toBe(name.closest('th'));
    // The lock is its icon alone on the card (the kit's compact flag), so the line has the room.
    expect(name.querySelector('.flag')!.classList.contains('flag-c')).toBe(true);
    const vendor = within(table).getByRole('link', { name: 'fake-a' }).closest('.calls-cell')!;
    expect([...vendor.children].map((c) => c.textContent)).toEqual(['fake-a']);
    // The caller is said once: the column's cell is the one on the card.
    expect(within(table).getAllByRole('link', { name: 'ci-bot' })).toHaveLength(1);
  });

  it('keeps a wide screen as it was: the chips beside the vendor, no caller in the name, the vendor with its label', () => {
    const columns = callColumns({ now: NOW, href: () => '' });
    expect(columns.find((c) => c.key === 'caller')!.phone).toBe('hide');
    expect(columns.find((c) => c.key === 'vendor')!.phoneLabel).toBeUndefined();
    render(<DataTable label="Calls" rows={groupCalls([row({ caller: 'ci-bot' })])} columns={columns} rowKey={callId} />);
    expect(screen.getByRole('table', { name: 'Calls' }).querySelector('.dtbl-first')).toBeNull();
    expect(screen.getByRole('link', { name: 'ci-bot' }).closest('td')!.className).toBe('hide-phone');
  });

  it('draws a record in the shape its row has: the model a chip, the vendor and the caller plain links', () => {
    for (const phone of [false, true]) {
      const { unmount } = render(<DataTable label="Calls" rows={groupCalls([row({ caller: 'ci-bot' })])} columns={callColumns({ now: NOW, href: () => '', phone })} rowKey={callId} />);
      const shape = (name: string) => screen.getByRole('link', { name }).className;
      expect([shape('large-1'), shape('fake-a'), shape('ci-bot')], String(phone)).toEqual(['chip ol', 'ent', 'ent']);
      unmount();
    }
  });

  it('leaves both lines of the card to the kit: the caller on the first, a second line that never wraps', async () => {
    const columns = callColumns({ now: NOW, href: () => '', phone: true });
    expect(columns.find((c) => c.key === 'caller')!.phone).toBe('first');
    // A duration and a cost are right-aligned columns, the cells the kit's one line never cuts.
    expect(columns.filter((c) => c.phone === 'line' && c.align === 'right').map((c) => c.key)).toEqual(['duration', 'cost']);
    const css = await sheet();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // No rule of this sheet lays the card's lines out any more (ui/DataTable.tsx phoneOneLine, styles/datatable.css).
    expect(phone).not.toContain('.dtbl-row > td:not(.dtbl-ic):not(.dtbl-aside)');
    expect(css).not.toContain('calls-by');
    // A long caller is cut at the line's end, not at its column's 200px.
    expect(phone).toContain('.dtbl .dtbl-first .calls-who{max-width:100%}');
    // The kit's chip is named by no rule of this sheet (styles/classClash.test.ts).
    expect(css).not.toMatch(/\.chip[^-\w]/);
  });
});

describe("a call's vendor on one line", () => {
  it('gives way inside the cell: the vendor is whole, and each chip is cut with an ellipsis and whole in its tooltip', async () => {
    const failed = groupCalls([row({ status: 'error', error_kind: 'timeout', attempt: 2 })]);
    render(<DataTable label="Calls" rows={failed} columns={callColumns({ now: NOW, href: () => '', oneLine: true })} rowKey={callId} />);
    const cell = screen.getByRole('link', { name: 'fake-a' }).closest('.calls-cell')!;
    expect(cell.classList.contains('calls-one')).toBe(true);
    expect([...cell.querySelectorAll('.chip')].map((c) => [c.textContent, c.getAttribute('title')]))
      .toEqual([['Timeout', 'Timeout'], ['2nd attempt', '2nd attempt: Tried 2 times in the first tier']]);
    expect([...cell.querySelectorAll('.chip')].every((c) => c.querySelector('.calls-cut'))).toBe(true);
    const wide = (await sheet()).split('@media (min-width:768px){').slice(1).map((s) => s.slice(0, s.indexOf('\n}'))).join('\n');
    // The column takes the width the others leave and asks for none, so a long reason never widens the table.
    expect(wide).toContain('.dtbl .dtbl-row > td:has(.calls-one){width:100%;min-width:120px;max-width:0}');
    expect(wide).toMatch(/\.dtbl \.dtbl-row td \.calls-cell\.calls-one\{[^}]*flex-wrap:nowrap/);
  });

  it('is as it was without it: no chip has a second tooltip and none is cut', () => {
    render(<DataTable label="Calls" rows={groupCalls([row({ status: 'error', error_kind: 'timeout' })])} columns={callColumns({ now: NOW, href: () => '' })} rowKey={callId} />);
    expect(screen.getByText('Timeout').className).toBe('chip fail sm');
    expect(document.querySelector('.calls-one, .calls-cut')).toBeNull();
  });
});

describe("a call's attempts, in the row under it", () => {
  const A1 = row({ id: 'a1', status: 'error', error_kind: 'rate_limit', latency_ms: 180, cost_usd: 0 });
  const A2 = row({ id: 'a2', attempt: 2 });

  it('measures nothing: the list around it says where its row starts', () => {
    const measured = vi.spyOn(Element.prototype, 'getBoundingClientRect');
    try {
      render(<DataTable label="Calls" rows={groupCalls([A2, A1])} columns={callColumns({ now: NOW, href: (id) => `#/calls/${id}` })} rowKey={callId}
        subRows={(g) => <CallAttempts g={g} href="#/calls/a" />} />);
      const list = screen.getByRole('list', { name: 'Attempts' });
      expect(list.getAttribute('style')).toBeNull();
      expect(measured.mock.contexts.some((el) => el === list)).toBe(false);
    } finally {
      measured.mockRestore();
    }
  });

  it('takes both places from the list, and writes no offset of its own', async () => {
    const css = await sheet();
    expect(css).toContain('.dtbl .calls-atts{margin:0;padding:6px 20px 8px var(--row-name,0px);list-style:none;background:var(--well)}');
    // The mark stands under the row's icon, 1px in as it is 2px narrower, and takes the room up to the name.
    expect(css).toContain('.dtbl .calls-att > :first-child{flex:none;margin-left:calc(var(--row-icon,0px) - var(--row-name,0px) + 1px);margin-right:max(0px,calc(var(--row-name,0px) - var(--row-icon,0px) - 25px))}');
    // A phone changes the right side alone.
    expect(css).toContain('  .dtbl .calls-atts{padding-right:16px}');
    expect(css).not.toContain('52px');
  });
});

// jsdom lays nothing out, so this reads the stylesheet.
describe("calls.css: a step's header", () => {
  it('keeps the kind chips on the line of the tags, which wraps: no box of their own', async () => {
    const css = await sheet();
    expect(css).toContain('.sd-tags{display:flex;flex-wrap:wrap;align-items:center;gap:6px;min-width:0;padding:2px 0 6px}');
    expect(css).toContain('.sd-tags > *{flex:0 1 auto;min-width:0;max-width:100%;overflow:hidden}');
    expect(css).not.toContain('sd-kinds');
  });

  it('holds no rule for a class no element has any more', async () => {
    const css = await sheet();
    for (const gone of ['sd-kinds', 'sd-sub']) expect(css, gone).not.toContain(gone);
  });
});
