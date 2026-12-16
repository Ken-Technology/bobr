// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../../api/client';
import { fixtureTransport } from '../../fixtures/transport';
import { type BudgetPreview, type BudgetPreviewBucket, type BudgetSpec, dateTime } from './budgets';
import { PreviewView, ReviewPreview } from './Preview';

const bucket = (b: Partial<BudgetPreviewBucket>): BudgetPreviewBucket => ({ bucket: '', spent: 4, limit: 5, crossed: [], days: [], calls_after_limit: 0, ...b });
const oneWindow = (buckets: BudgetPreviewBucket[]): BudgetPreview => ({ windows: [{ start: '2026-11-01T00:00:00Z', end: '2026-12-01T00:00:00Z', buckets }] });
const LEDGER_DOWN = { status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } };

// serve answers every budget preview with reply(the posted spec) and records each request.
function serve(reply: (spec: BudgetSpec) => { status?: number; body?: unknown }): ApiRequest[] {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([{ method: 'POST', path: '/admin/v1/budget-preview', reply: (req) => reply(JSON.parse(req.body!) as BudgetSpec) }]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  return calls;
}

afterEach(() => cleanup());

describe('budget preview', () => {
  it('asks for the draft, then the budget as it is, and sets a bucket the change moves beside it', async () => {
    const reached = '2026-11-20T12:00:00Z';
    const calls = serve((s) => ({ body: oneWindow([bucket({ spent: 6, limit: s.limit, ...(s.limit < 6 ? { exhausted_at: reached } : {}) })]) }));
    render(<ReviewPreview spec={{ limit: 10 }} before={{ limit: 5 }} />);
    expect(screen.getByText('Loading what it would have done')).toBeTruthy();
    const table = await screen.findByRole('table', { name: 'As it is and after the change' });
    expect(calls.map((c) => JSON.parse(c.body!))).toEqual([{ limit: 10 }, { limit: 5 }]);
    expect(within(table).getByRole('columnheader', { name: 'As it is, $5.00' })).toBeTruthy();
    expect(within(table).getByRole('columnheader', { name: 'After, $10.00' })).toBeTruthy();
    const row = within(table).getByRole('row', { name: /^Limit reached/ });
    expect(within(row).getAllByRole('cell').map((c) => c.textContent)).toEqual([dateTime(reached), 'Not reached']);
  });

  it('asks once when the draft is the budget as it is', async () => {
    const calls = serve((s) => ({ body: oneWindow([bucket({ limit: s.limit })]) }));
    render(<ReviewPreview spec={{ limit: 5 }} before={{ limit: 5 }} />);
    expect(await screen.findByLabelText('Preview')).toBeTruthy();
    expect(calls).toHaveLength(1);
    expect(screen.queryByRole('table')).toBeNull();
  });

  it("shows the draft's preview when only the replay of the budget as it is fails", async () => {
    serve((s) => (s.limit === 5 ? LEDGER_DOWN : { body: oneWindow([bucket({ limit: s.limit })]) }));
    render(<ReviewPreview spec={{ limit: 10 }} before={{ limit: 5 }} />);
    expect(await screen.findByLabelText('Preview')).toBeTruthy();
    expect(screen.getByText('$4.00 of $10.00')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('says a preview that is not built, and one that failed', async () => {
    serve(() => ({ status: 404, body: { error: { code: 'not_found', message: 'POST /admin/v1/budget-preview is not built yet' } } }));
    render(<ReviewPreview spec={{ limit: 10 }} />);
    expect(await screen.findByText('Preview not built yet')).toBeTruthy();
    cleanup();
    serve(() => LEDGER_DOWN);
    render(<ReviewPreview spec={{ limit: 10 }} />);
    expect(await screen.findByText('Preview: the ledger did not answer')).toBeTruthy();
  });

  it('lists the ten most spent buckets, then how many more, and what came after the limit', () => {
    const spent = [5, 12, 1, 9, 3, 11, 7, 2, 10, 4, 8, 6];
    const preview = oneWindow(spent.map((s) => bucket({ bucket: `tenant=t-${s}`, spent: s, limit: 20 })));
    preview.windows[0].buckets[1] = bucket({ bucket: 'tenant=t-12', spent: 24, limit: 20, calls_after_limit: 3, exhausted_at: '2026-11-22T12:00:00Z' });
    render(<PreviewView answer={{ preview, spec: { limit: 20, split_by: ['tenant'], switch_to: 'small-1' } }} stale={false} />);
    const shown = screen.getByLabelText('Preview');
    expect(within(shown).getAllByText(/^tenant=t-/).map((e) => e.textContent)).toEqual([
      'tenant=t-12', 'tenant=t-11', 'tenant=t-10', 'tenant=t-9', 'tenant=t-8', 'tenant=t-7', 'tenant=t-6', 'tenant=t-5', 'tenant=t-4', 'tenant=t-3',
    ]);
    expect(within(shown).getByText('and 2 more')).toBeTruthy();
    expect(within(shown).getByText('3 calls would have run on small-1')).toBeTruthy();
  });
});
