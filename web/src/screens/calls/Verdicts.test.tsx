// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';

const E = '0193a1b2-0000-7000-8000-0000000000f1';
const NONE = 'No verdicts are kept for this call. bobr writes them a few seconds after the call and keeps them for the project\'s verdict_days.';
const STATED = 'Probabilities marked * were stated by the model in its answer, not read from the vendor\'s scores.';

function row(over: Record<string, unknown>) {
  return {
    id: E, call_id: E, attempt: 1, project: 'demo', started_at: '2026-11-23T11:58:00Z', operation: 'lead.fit',
    group: 'leads', variant: 'default', type: 'evaluation', model: 'judge', model_version: 1, vendor: 'fake-w',
    vendor_model: 'judge-1', status: 'ok', tier: 0, usage: { units: 600, unit_kind: 'vendor_unit' },
    cost_usd: 0.0021, cost_source: 'price_table', latency_ms: 840, cache_status: 'off', trusted: true, source: 'gateway',
    ...over,
  };
}

function verdict(item_id: string, question_id: string, over: Record<string, unknown>) {
  return {
    call_id: E, project: 'demo', operation: 'lead.fit', vendor: 'fake-w', vendor_model: 'judge-1', item_id, question_id,
    kind: 'boolean', abstained: false, probability_source: 'vendor', created_at: '2026-11-23T11:58:02Z', expires_at: '2026-12-23T11:58:02Z',
    ...over,
  };
}

// routes answers the call's detail with attempts and its verdicts with reply.
function routes(attempts: unknown[], reply: FixtureRoute['reply'] = () => ({ body: { call_id: E, verdicts: [] } })): FixtureRoute[] {
  return [
    { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: attempts, next_cursor: '' } }) },
    { method: 'GET', path: `/admin/v1/calls/${E}`, reply: () => ({ body: { call_id: E, attempts } }) },
    { method: 'GET', path: `/admin/v1/calls/${E}/verdicts`, reply },
  ];
}

const asked = (calls: { path: string }[]) => calls.filter((c) => c.path.endsWith('/verdicts')).length;
// The verdicts' own table: the call list behind the panel is a table too.
const VERDICTS = { name: 'Verdicts by item and question' };
// attributes shows the open call's attributes, where its verdicts and its tokens are.
const attributes = async () => fireEvent.click(await screen.findByRole('tab', { name: /^Attributes/ }));
const cells = (table: HTMLElement) => [...table.querySelectorAll('tbody tr')].map((tr) => [...tr.querySelectorAll('td')].map((td) => td.textContent));

describe('call panel verdicts', () => {
  it('shows an evaluation call\'s verdicts as items by questions', async () => {
    const rows = [
      verdict('c1', 'size', { kind: 'choice', value_text: 'small', confidence: 0.7 }),
      verdict('c1', 'b2b', { kind: 'boolean', value_num: 1, probability: 0.9 }),
      verdict('c1', 'intent', { kind: 'score', value_text: 'medium', value_num: 1 }),
      verdict('c2', 'b2b', { abstained: true }),
      verdict('c2', 'size', { kind: 'choice', value_text: 'mid' }),
    ];
    const { calls } = renderWithApp({ routes: routes([row({})], () => ({ body: { call_id: E, verdicts: rows } })), hash: `#/calls/${E}` });
    await attributes();

    const table = await screen.findByRole('table', { name: 'Verdicts by item and question' });
    expect(screen.getByRole('heading', { name: 'Verdicts' })).toBeTruthy();
    expect(within(table).getAllByRole('columnheader').map((th) => th.textContent)).toEqual(['', 'size', 'b2b', 'intent']);
    expect(within(table).getAllByRole('rowheader').map((th) => th.textContent)).toEqual(['c1', 'c2']);
    expect(cells(table)).toEqual([
      ['small, 70%', 'yes, 90%', 'medium (1)'],
      ['mid', 'abstained', '-'],
    ]);
    expect(within(table).getByText('abstained').classList.contains('vd-abs')).toBe(true);
    expect(screen.queryByText(STATED)).toBeNull();
    expect(asked(calls)).toBe(1);

    // The evaluation's units show too.
    expect(screen.getByText('600 vendor units')).toBeTruthy();
  });

  it('writes a boolean without a probability, a "no", a score without a level, and a level without a score', async () => {
    const rows = [
      verdict('a', 'fit', { value_num: 0 }),
      verdict('a', 'odds', { value_num: 0, probability: 0.075 }),
      verdict('a', 'rank', { kind: 'score', value_num: 1.4 }),
      verdict('a', 'tone', { kind: 'score', value_num: 2.3456 }),
      verdict('a', 'tier', { kind: 'score', value_text: 'high' }),
    ];
    renderWithApp({ routes: routes([row({})], () => ({ body: { call_id: E, verdicts: rows } })), hash: `#/calls/${E}` });
    await attributes();
    const table = await screen.findByRole('table', VERDICTS);
    expect(cells(table)).toEqual([['no', 'no, 7.5%', '1.4', '2.35', 'high']]);
  });

  it('marks stated probabilities', async () => {
    const stated = [
      verdict('c1', 'b2b', { value_num: 1, probability: 0.9, probability_source: 'stated' }),
      verdict('c1', 'size', { kind: 'choice', value_text: 'small', confidence: 0.6, probability_source: 'stated' }),
    ];
    renderWithApp({ routes: routes([row({})], () => ({ body: { call_id: E, verdicts: stated } })), hash: `#/calls/${E}` });
    await attributes();
    let table = await screen.findByRole('table', VERDICTS);
    expect(cells(table)).toEqual([['yes, 90% *', 'small, 60% *']]);
    expect(screen.getByText(STATED)).toBeTruthy();
    cleanup();

    // A call that asks only choice questions marks the confidence the model stated, and says what * means.
    const choices = [verdict('c1', 'size', { kind: 'choice', value_text: 'small', confidence: 0.7, probability_source: 'stated' })];
    renderWithApp({ routes: routes([row({})], () => ({ body: { call_id: E, verdicts: choices } })), hash: `#/calls/${E}` });
    await attributes();
    table = await screen.findByRole('table', VERDICTS);
    expect(cells(table)).toEqual([['small, 70% *']]);
    expect(screen.getByText(STATED)).toBeTruthy();
    cleanup();

    const vendor = [verdict('c1', 'b2b', { value_num: 1, probability: 0.9 })];
    renderWithApp({ routes: routes([row({})], () => ({ body: { call_id: E, verdicts: vendor } })), hash: `#/calls/${E}` });
    await attributes();
    table = await screen.findByRole('table', VERDICTS);
    expect(cells(table)).toEqual([['yes, 90%']]);
    expect(table.textContent).not.toContain('*');
    expect(screen.queryByText(STATED)).toBeNull();
  });

  it('never asks for a sensitive call\'s verdicts', async () => {
    const { calls } = renderWithApp({ routes: routes([row({ sensitive: true })]), hash: `#/calls/${E}` });
    await attributes();
    // Verdicts is a section of the call's attributes (the kit's Section), and what it says is the kit's note.
    const section = await screen.findByRole('region', { name: 'Verdicts' });
    expect(within(section).getByRole('heading', { name: 'Verdicts' })).toBeTruthy();
    const note = section.querySelector<HTMLElement>('.fsec-body > .note')!;
    expect(within(note).getByText('Not stored')).toBeTruthy();
    expect(within(note).getByText('lead.fit is marked sensitive. bobr keeps no verdicts for it.')).toBeTruthy();
    expect(screen.queryByRole('table', VERDICTS)).toBeNull();
    expect(asked(calls)).toBe(0);
  });

  it('asks for the verdicts by the call id, not the attempt id', async () => {
    const A2 = '0193a1b2-0000-7000-8000-0000000000f2';
    const first = row({ status: 'error', error_kind: 'timeout', cost_usd: 0 });
    const second = row({ id: A2, attempt: 2, fell_back: true, tier: 1 });
    const own: FixtureRoute[] = [
      ...routes([first, second], () => ({ body: { call_id: E, verdicts: [verdict('c1', 'b2b', { value_num: 1 })] } })),
      { method: 'GET', path: `/admin/v1/calls/${A2}`, reply: () => ({ body: { call_id: E, attempts: [first, second] } }) },
    ];
    const { calls } = renderWithApp({ routes: own, hash: `#/calls/${A2}` });
    await attributes();
    expect(await screen.findByRole('table', VERDICTS)).toBeTruthy();
    expect(calls.filter((c) => c.path.endsWith('/verdicts')).map((c) => c.path)).toEqual([`/admin/v1/calls/${E}/verdicts`]);
  });

  it('says when no verdicts are kept, and offers a retry on an error', async () => {
    renderWithApp({ routes: routes([row({})]), hash: `#/calls/${E}` });
    await attributes();
    expect(await screen.findByText(NONE)).toBeTruthy();
    cleanup();

    const gone = () => ({ status: 404, body: { error: { code: 'not_found', message: 'No call with this id.' } } });
    renderWithApp({ routes: routes([row({})], gone), hash: `#/calls/${E}` });
    await attributes();
    expect(await screen.findByText(NONE)).toBeTruthy();
    cleanup();

    let n = 0;
    const flaky = () => (++n === 1
      ? { status: 500, body: { error: { code: 'internal', message: 'The ledger did not answer.' } } }
      : { body: { call_id: E, verdicts: [verdict('c1', 'b2b', { value_num: 1 })] } });
    const { calls, user } = renderWithApp({ routes: routes([row({})], flaky), hash: `#/calls/${E}` });
    await attributes();
    expect(await screen.findByText('The ledger did not answer.')).toBeTruthy();
    expect(screen.queryByText(NONE)).toBeNull();
    expect(asked(calls)).toBe(1);
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', VERDICTS)).toBeTruthy();
    expect(asked(calls)).toBe(2);
  });

  it('leaves other calls alone', async () => {
    const chat = row({ type: 'chat', operation: 'support.reply', usage: { input_tokens: 1200, output_tokens: 210 } });
    const { calls } = renderWithApp({ routes: routes([chat]), hash: `#/calls/${E}` });
    await attributes();
    expect(await screen.findByRole('heading', { name: 'Tokens' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Verdicts' })).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Units' })).toBeNull();
    cleanup();

    const failed = row({ status: 'error', error_kind: 'timeout', cost_usd: 0 });
    const second = renderWithApp({ routes: routes([failed]), hash: `#/calls/${E}` });
    await attributes();
    expect(await screen.findByRole('heading', { name: 'Tokens' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Verdicts' })).toBeNull();

    // A rerank call records one unit by default: it still shows as it did, with no Units section.
    cleanup();
    const rerank = row({ type: 'rerank', operation: 'search.rank', usage: { input_tokens: 300, units: 1, unit_kind: 'request' } });
    const third = renderWithApp({ routes: routes([rerank]), hash: `#/calls/${E}` });
    await attributes();
    expect(await screen.findByRole('heading', { name: 'Tokens' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Units' })).toBeNull();

    await waitFor(() => expect(document.querySelector('.cpanel')).toBeTruthy());
    expect(asked(calls) + asked(second.calls) + asked(third.calls)).toBe(0);
  });

  it('shows ids as text, never markup', async () => {
    const HTML = '<img src=x onerror=alert(1)>';
    const rows = [verdict(HTML, 'size', { kind: 'choice', value_text: '<b>big</b>' })];
    renderWithApp({ routes: routes([row({})], () => ({ body: { call_id: E, verdicts: rows } })), hash: `#/calls/${E}` });
    await attributes();
    const table = await screen.findByRole('table', VERDICTS);
    expect(within(table).getByRole('rowheader').textContent).toBe(HTML);
    expect(within(table).getByText('<b>big</b>')).toBeTruthy();
    expect(document.querySelector('.vd img, .vd b')).toBeNull();
  });
});
