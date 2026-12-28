// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { AGENT_CALL, AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, fixtures } from './fixtures';
import type { TraceDetail } from './traces';

const HASH = `#/traces/t/${AGENT_TRACE}?tab=timeline`;
const [S1, S2, S3] = AGENT_SPANS;

const detailRoute = (detail: TraceDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: detail }),
});
const timeline = () => screen.findByRole('list', { name: 'Timeline' });
const rowsOf = (list: HTMLElement) => within(list).getAllByRole('listitem');
const nameOf = (li: HTMLElement) => li.querySelector('.tv-tm-name')?.textContent;
// place reads a bar's left and width, in percent of the axis.
const place = (li: HTMLElement) => {
  const bar = li.querySelector<HTMLElement>('.tv-tm-bar')!;
  return { left: parseFloat(bar.style.left), width: parseFloat(bar.style.width) };
};

describe('trace view: timeline', () => {
  it('the timeline draws S2 to S6 inside S1', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const rows = rowsOf(await timeline());
    expect(rows).toHaveLength(6); // S6 and its call node are one bar, as in the tree
    const root = place(rows[0]);
    expect(nameOf(rows[0])).toBe('invoke_agent support-bot');
    expect(root).toEqual({ left: 0, width: 100 });
    for (const li of rows.slice(1)) {
      const p = place(li);
      expect(p.left).toBeGreaterThanOrEqual(root.left);
      expect(p.left + p.width).toBeLessThanOrEqual(root.left + root.width + 1e-9);
    }
    expect(place(rows[5])).toEqual({ left: 39.1892, width: 59.4595 }); // S6: 1450 to 3650 ms of 3700
    // The label holds the duration, as the small measure chip the step's tree row has.
    expect(within(rows[5]).getByText('2.2 s').className).toBe('chip sm');
    expect(rows.map((r) => r.querySelector('.tv-tm-label')!.lastElementChild!.className)).toEqual(rows.map(() => 'chip sm'));
    expect(rows.map((r) => r.classList.contains('failed'))).toEqual([false, false, false, false, true, false]);
    const axis = document.querySelector<HTMLElement>('.tv-tm-axis')!;
    expect([...axis.querySelectorAll('.tv-tm-tick')].map((t) => t.textContent)).toEqual(['0\u00a0ms', '925\u00a0ms', '1.9\u00a0s', '2.8\u00a0s', '3.7\u00a0s']);
  });

  it('bars are in start order and a bar selects its step', async () => {
    // S7 is S2's child but starts after S3: the tree shows it under S2, the timeline after S3.
    const s7 = { ...S3, span_id: '00f067aa0ba90209', parent_span_id: S2.span_id, name: 'late child',
      started_at: new Date(Date.parse(S1.started_at) + 1000).toISOString(), ended_at: new Date(Date.parse(S1.started_at) + 1050).toISOString(), latency_ms: 50 };
    const spans = [...AGENT_SPANS.slice(0, 2), s7, ...AGENT_SPANS.slice(2)];
    const { user } = renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans }), ...fixtures], hash: HASH });
    const list = await timeline();
    expect(rowsOf(list).map(nameOf)).toEqual([
      'invoke_agent support-bot', 'chat small-1', 'execute_tool lookup_order', 'late child', 'retrieval', 'execute_tool refund', 'chat large-1',
    ]);
    const s3 = rowsOf(list)[2];
    await user.click(within(s3).getByRole('button'));
    expect(within(s3).getByRole('button').getAttribute('aria-pressed')).toBe('true');
    expect(await within(await screen.findByRole('region', { name: 'Step' })).findByRole('heading', { name: 'execute_tool lookup_order', level: 2 })).toBeTruthy();
  });

  it('indents a step by its depth in the tree, as the tree does, and says its level', async () => {
    const s7 = { ...S3, span_id: '00f067aa0ba90209', parent_span_id: S2.span_id, name: 'late child',
      started_at: new Date(Date.parse(S1.started_at) + 1000).toISOString(), ended_at: new Date(Date.parse(S1.started_at) + 1050).toISOString(), latency_ms: 50 };
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [...AGENT_SPANS, s7] }), ...fixtures], hash: HASH });
    const rows = rowsOf(await timeline());
    const depth = rows.map((li) => [nameOf(li), li.style.getPropertyValue('--depth'), li.getAttribute('aria-level')]);
    expect(depth).toEqual([
      ['invoke_agent support-bot', '0', '1'], ['chat small-1', '1', '2'], ['execute_tool lookup_order', '1', '2'], ['late child', '2', '3'],
      ['retrieval', '1', '2'], ['execute_tool refund', '1', '2'], ['chat large-1', '1', '2'],
    ]);
  });

  it('names a step as its tree row does: a model step with its model in the code font, a call by its operation', async () => {
    const node = { ...AGENT_CALL, parent_span_id: S1.span_id };
    const { user } = renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, calls: [node] }), ...fixtures], hash: HASH });
    const names = rowsOf(await timeline()).map((li) => li.querySelector<HTMLElement>('.tv-tm-name')!);
    expect(names.map((n) => n.textContent)).toEqual([
      'invoke_agent support-bot', 'chat small-1', 'execute_tool lookup_order', 'retrieval', 'execute_tool refund', 'chat large-1', 'support.reply large-1',
    ]);
    expect(names[1].querySelector('.mono')!.textContent).toBe('small-1');
    // The tree says the same, row for row, in its own order.
    await user.click(within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name: 'Tree' }));
    const tree = await screen.findByRole('list', { name: 'Steps' });
    expect([...tree.querySelectorAll('.tv-name')].map((n) => n.textContent).sort()).toEqual(names.map((n) => n.textContent).sort());
  });

  it('a short step is still 0.5% wide', async () => {
    const short = { ...S3, ended_at: new Date(Date.parse(S3.started_at) + 1).toISOString(), latency_ms: 1 }; // 0.03% of 3700 ms
    const spans = AGENT_SPANS.map((s) => (s.span_id === S3.span_id ? short : s));
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans }), ...fixtures], hash: HASH });
    const rows = rowsOf(await timeline());
    expect(place(rows[2])).toEqual({ left: 25.6757, width: 0.5 });
    expect(place(rows[3]).width).toBeCloseTo(5.405, 3); // a longer one keeps its own width
  });
});
