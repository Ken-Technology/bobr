// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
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

// cardOf is the card whose header reads title.
const cardOf = async (title: string) => (await screen.findByRole('heading', { name: title })).closest('.card') as HTMLElement;

describe('drift', () => {
  it('shows lead.fit / b2b with fake-w1 flagged shift', async () => {
    const { calls } = renderWithApp({ routes: [registry(), drift()], hash: '#/drift' });
    const card = await cardOf('lead.fit / b2b');
    expect(asked(calls)[0].query.get('operation')).toBe('lead.fit'); // the first evaluation operation

    expect(within(card).getByRole('img', { name: 'Daily value of b2b for 2 vendors' })).toBeTruthy();
    expect(card.querySelectorAll('.dr-shift').length).toBe(1);

    const flags = within(card).getByRole('list', { name: 'Flags of b2b' });
    const w1 = within(flags).getByText('fake-w1').closest('li') as HTMLElement;
    expect(within(w1).getByText('shift')).toBeTruthy();
    expect(w1.textContent).toMatch(/Nov\s26/);
    const w2 = within(flags).getByText('fake-w2').closest('li') as HTMLElement;
    expect(within(w2).queryByText('shift')).toBeNull();
    expect(w2.textContent).toContain('No flags');

    const table = within(card).getByRole('table');
    expect(within(table).getAllByRole('columnheader').map((c) => c.textContent)).toEqual(['Vendor', 'Day', 'Value', 'Baseline', 'Flags']);
    const today = within(table).getAllByRole('row').find((r) => r.textContent?.startsWith('fake-w1Nov 26')) as HTMLElement;
    const cells = within(today).getAllByRole('cell').map((c) => c.textContent);
    expect(cells).toEqual(['fake-w1', 'Nov 26', '0.42', '0.90', 'shift']);
    expect(Number(cells[2])).toBeLessThan(0.5);
  });

  it('highlights Vendors', async () => {
    renderWithApp({ routes: [registry(), drift()], hash: '#/drift' });
    await cardOf('lead.fit / b2b');
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Vendors' }).getAttribute('aria-current')).toBe('page');
    expect(within(nav).queryByRole('link', { name: /drift/i })).toBeNull();
    expect(screen.getByRole('heading', { name: 'Verdict drift' })).toBeTruthy();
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
    expect(await screen.findByText('No evaluation operations yet.')).toBeTruthy();
    expect(asked(first.calls)).toEqual([]);
    cleanup();

    renderWithApp({ routes: [registry(), drift([])], hash: '#/drift' });
    expect(await screen.findByText('No verdicts in these days.')).toBeTruthy();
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

  it('demo fixtures: two questions, two vendors, fake-w1 flagged shift on the last days', async () => {
    renderWithApp({ routes: [registry(), ...fixtures], hash: '#/drift' });
    const b2b = await cardOf('lead.fit / b2b');
    expect(await cardOf('lead.fit / seniority')).toBeTruthy();
    const flags = within(b2b).getByRole('list', { name: 'Flags of b2b' });
    expect(within(within(flags).getByText('fake-w1').closest('li') as HTMLElement).getByText('shift')).toBeTruthy();
    expect(within(within(flags).getByText('fake-w2').closest('li') as HTMLElement).queryByText('shift')).toBeNull();
    expect(b2b.querySelectorAll('.dr-shift').length).toBe(3);
  });

  it('a read user sees the screen', async () => {
    renderWithApp({ routes: [signedInAs('read'), registry(), drift()], hash: '#/drift' });
    const card = await cardOf('lead.fit / b2b');
    expect(within(card).getByRole('img', { name: 'Daily value of b2b for 2 vendors' })).toBeTruthy();
    expect(within(card).getByRole('table')).toBeTruthy();
    const page = card.closest('.dr') as HTMLElement;
    expect(within(page).queryAllByRole('button')).toEqual([]);
  });
});
