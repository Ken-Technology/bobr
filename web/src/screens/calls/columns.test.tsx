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
    expect([ttftOf(row({ ttft_ms: 420 })), ttftOf(row({ ttft_ms: 0 })), ttftOf(row({}))]).toEqual(['420 ms', '-', '-']);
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
    expect(css).not.toMatch(/\[aria-label="Calls"\][^{]*\{[^}]*(white-space|flex-wrap):nowrap/);
    expect(callColumns({ now: NOW, href: () => '', nowrap: true }).every((c) => c.nowrap === true)).toBe(true);
    expect(callColumns({ now: NOW, href: () => '' }).some((c) => c.nowrap)).toBe(false);
    const failed = row({ status: 'error', error_kind: 'timeout', attempt: 2 });
    render(<DataTable label="Calls" rows={groupCalls([failed])} columns={callColumns({ now: NOW, href: (id) => `#/calls/${id}` })} rowKey={callId} />);
    const cell = within(screen.getByRole('table', { name: 'Calls' })).getByText('Timeout').closest('.calls-cell')!;
    expect([...cell.children].map((c) => c.textContent)).toEqual(['fake-a', 'Timeout', '2nd attempt']);
  });
});

// jsdom lays nothing out: the kit's cells are said to stand where a list on the page puts them.
describe("a call's attempts, in the row under it", () => {
  const A1 = row({ id: 'a1', status: 'error', error_kind: 'rate_limit', latency_ms: 180, cost_usd: 0 });
  const A2 = row({ id: 'a2', attempt: 2 });
  const lefts = (at: { table: number; icon: number; name: number }) => vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function left(this: Element) {
    const x = this.matches('.calls-atts') ? at.table : this.matches('.dtbl-ic > *') ? at.icon : this.matches('.dtbl-title > *') ? at.name : 0;
    return { left: x } as DOMRect;
  });
  const draw = () => {
    const groups = groupCalls([A2, A1]);
    return render(<DataTable label="Calls" rows={groups} columns={callColumns({ now: NOW, href: (id) => `#/calls/${id}` })} rowKey={callId}
      subRows={(g) => <CallAttempts g={g} href="#/calls/a" />} />);
  };

  it("starts each line where the call's row starts: its mark under the row's icon, its words under the row's name", () => {
    // A list on the page: the table 228px in, the icon 44px from its edge and the name 76px.
    const rect = lefts({ table: 228, icon: 272, name: 304 });
    try {
      draw();
      const list = screen.getByRole('list', { name: 'Attempts' });
      expect([list.style.getPropertyValue('--row-icon'), list.style.getPropertyValue('--row-name')]).toEqual(['44px', '76px']);
    } finally {
      rect.mockRestore();
    }
  });

  it('follows the row where the kit puts it elsewhere: beside an open call, on a phone', () => {
    const rect = lefts({ table: 228, icon: 248, name: 274 });
    try {
      draw();
      const list = screen.getByRole('list', { name: 'Attempts' });
      expect([list.style.getPropertyValue('--row-icon'), list.style.getPropertyValue('--row-name')]).toEqual(['20px', '46px']);
    } finally {
      rect.mockRestore();
    }
  });

  it('takes both places from the row, and writes no offset of its own', async () => {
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
