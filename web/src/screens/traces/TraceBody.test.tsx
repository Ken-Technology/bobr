// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The step tree by keyboard and for a screen reader: what a "more" row does with the focus, and how a row says
// where it is in the tree. The rest of the tree's keys are in TraceView.test.tsx.
import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { AGENT_CALL, AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, fixtures } from './fixtures';
import { traceStatus } from './TraceBody';
import type { TraceDetail } from './traces';

const HASH = `#/traces/t/${AGENT_TRACE}`;
const [S1, S2, S3, , S5] = AGENT_SPANS;
const detailRoute = (detail: TraceDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: detail }),
});
const tree = () => screen.findByRole('list', { name: 'Steps' });
const rowsOf = (list: HTMLElement) => within(list).getAllByRole('listitem');
const buttonsOf = (list: HTMLElement) => rowsOf(list).map((li) => li.querySelector<HTMLButtonElement>('button.tv-main')!);
const placeOf = (li: HTMLElement) => ['aria-level', 'aria-posinset', 'aria-setsize'].map((a) => li.getAttribute(a)).join(' ');
// A trace whose root has 205 steps under it: the tree shows the first 200 and a "show 5 more" row.
const many = (): TraceDetail => ({
  ...AGENT_DETAIL, calls: [],
  spans: [S1, ...Array.from({ length: 205 }, (_, i) => ({
    ...S3, span_id: `00f067aa0b${i.toString(16).padStart(6, '0')}`, name: `step ${i}`, started_at: new Date(Date.parse(S3.started_at) + i).toISOString(),
  }))],
});

describe('trace body: the step tree', () => {
  it('a row says how deep it is and where it is among the steps under its parent', async () => {
    // S7 is a step under S2, so the tree is three levels deep.
    const s7 = { ...S3, span_id: '00f067aa0ba90209', parent_span_id: S2.span_id, name: 'nested child' };
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [...AGENT_SPANS, s7] }), ...fixtures], hash: HASH });
    const list = await tree();
    expect(rowsOf(list).map((li) => `${li.querySelector('.tv-name')!.textContent}: ${placeOf(li)}`)).toEqual([
      'invoke_agent support-bot: 1 1 1',
      'chat small-1: 2 1 5',
      'nested child: 3 1 1',
      'execute_tool lookup_order: 2 2 5',
      'retrieval: 2 3 5',
      'execute_tool refund: 2 4 5',
      'chat large-1: 2 5 5',
    ]);
    // A row with steps under it says whether they show; one with none says nothing of it.
    expect(buttonsOf(list).map((b) => b.getAttribute('aria-expanded'))).toEqual(['true', 'true', null, null, null, null, null]);
  });

  it('a "more" row is a row of its level, and the steps it holds back count among their siblings', async () => {
    renderWithApp({ routes: [detailRoute(many()), ...fixtures], hash: HASH });
    const rows = rowsOf(await tree());
    expect(placeOf(rows[1])).toBe('2 1 205');
    expect(placeOf(rows[200])).toBe('2 200 205');
    expect(rows[201].classList.contains('tv-more')).toBe(true);
    expect(placeOf(rows[201])).toBe('2  ');
  });

  it.each(['{Enter}', ' ', '{ArrowRight}'])('"Show 5 steps" unfolds with %s and the focus is on the first step it showed', async (key) => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    buttonsOf(list)[0].focus();
    await user.keyboard('{ArrowLeft}{ArrowDown}');
    const more = within(list).getByRole('button', { name: 'Show 5 steps' });
    expect(document.activeElement).toBe(more);
    await user.keyboard(key);
    expect(rowsOf(list)).toHaveLength(6);
    expect(within(list).queryByRole('button', { name: 'Show 5 steps' })).toBeNull();
    expect(document.activeElement).toBe(buttonsOf(list)[1]);
    expect(document.activeElement!.textContent).toContain('chat small-1');
    // The tree goes on from there by keyboard.
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(buttonsOf(list)[2]);
  });

  it.each(['{Enter}', '{ArrowRight}'])('"show 5 more" unfolds with %s and the focus is on the first of the five', async (key) => {
    const { user } = renderWithApp({ routes: [detailRoute(many()), ...fixtures], hash: HASH });
    const list = await tree();
    within(list).getByRole('button', { name: 'show 5 more' }).focus();
    await user.keyboard(key);
    expect(rowsOf(list)).toHaveLength(206);
    expect(document.activeElement).toBe(buttonsOf(list)[201]);
    expect(document.activeElement!.textContent).toContain('step 200');
  });

  it('a press of the mouse on a "more" row unfolds it too', async () => {
    const { user } = renderWithApp({ routes: [detailRoute(many()), ...fixtures], hash: HASH });
    const list = await tree();
    await user.click(within(list).getByRole('button', { name: 'show 5 more' }));
    expect(rowsOf(list)).toHaveLength(206);
    expect(within(list).getByText('step 204')).toBeTruthy();
  });
});

describe('trace body: the one status of a trace', () => {
  const recovered = (n: number) => ({ value: 'recovered', ended: true, label: `Recovered: ${n} ${n === 1 ? 'step' : 'steps'} under it failed` });

  it('is the root step\'s: a trace that went on after a failed step recovered, whatever its summary says', () => {
    expect(traceStatus(AGENT_DETAIL)).toEqual(recovered(1));
    // A summary that is not rebuilt yet still says ok: the steps on screen decide.
    expect(traceStatus({ ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, status: 'ok' } })).toEqual(recovered(1));
    const two = { ...S5, span_id: '00f067aa0ba9020a' };
    expect(traceStatus({ ...AGENT_DETAIL, spans: [...AGENT_SPANS, two] })).toEqual(recovered(2));
  });

  it('is the trace\'s own when its root failed itself, or when no step under it did', () => {
    const failedRoot = { ...AGENT_DETAIL, spans: [{ ...S1, status: 'error' as const }, ...AGENT_SPANS.slice(1)] };
    expect(traceStatus(failedRoot)).toEqual({ value: 'error', ended: true });
    const passed = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, status: 'ok' as const }, spans: AGENT_SPANS.filter((s) => s !== S5) };
    expect(traceStatus(passed)).toEqual({ value: 'ok', ended: true });
    // A failed step the trace no longer holds leaves the summary's word: nothing on screen says otherwise.
    expect(traceStatus({ ...passed, trace: AGENT_DETAIL.trace })).toEqual({ value: 'error', ended: true });
    expect(traceStatus({ ...AGENT_DETAIL, spans: [], calls: [] })).toEqual({ value: 'error', ended: true });
  });

  it('with several top steps, one that failed itself is an error and a failure under any of them is recovered', () => {
    // Calls no span wraps are top steps: a failed one is the trace's failure.
    const ok = { ...AGENT_CALL, parent_span_id: '' };
    const bad = { ...AGENT_CALL, node_id: '9e1d4c2b7a6f0007', call_id: '0194a3c0-5e1d-7a00-8000-000000000181', parent_span_id: '', status: 'error' };
    expect(traceStatus({ ...AGENT_DETAIL, spans: [], calls: [ok, bad] })).toEqual({ value: 'error', ended: true });
    // Two roots, the failed step under the second.
    const r2 = { ...S1, span_id: 'b7ad6b7169203332', started_at: S3.started_at };
    const spans = [S1, r2, { ...S5, parent_span_id: r2.span_id }];
    expect(traceStatus({ ...AGENT_DETAIL, spans, calls: [] })).toEqual(recovered(1));
  });
});
