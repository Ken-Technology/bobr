// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import { setTransport } from '../../api/client';
import type { CallRow } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { CallRoute } from './CallRoute';

const LARGE = {
  project: 'demo', kind: 'model', name: 'large-1', version: 4,
  spec: {
    types: ['chat'], price: { input: 3, output: 15 },
    route: [
      { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3 }, { vendor: 'fake-b', vendor_model: 'b-large' }] },
      { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large' }] },
    ],
  },
};
const row = (r: Partial<CallRow>): CallRow => ({ model: 'large-1', status: 'ok', ...r }) as CallRow;

// hint is the sentence under the Route section's title: the kit's Section draws it as the section's hint.
const hint = () => {
  const route = screen.getByRole('region', { name: 'Route' });
  expect(route.querySelectorAll('.fsec-d')).toHaveLength(1);
  return route.querySelector('.fsec-h + .fsec-d')?.textContent;
};

describe('CallRoute', () => {
  it("draws the model's route as it is now, with what the call's tries there came to", async () => {
    setTransport(fixtureTransport([{ method: 'GET', path: '/admin/v1/objects/model/large-1', reply: () => ({ body: LARGE }) }]));
    render(
      <CallRoute
        attempts={[
          row({ vendor: 'fake-a', vendor_model: 'a-large', tier: 0, status: 'error', error_kind: 'timeout' }),
          row({ vendor: 'fake-c', vendor_model: 'c-large', tier: 1, status: 'ok' }),
        ]}
      />,
    );
    expect(await screen.findByRole('heading', { name: 'Route' })).toBeTruthy();
    expect(hint()).toBe('The route of large-1 as it is now: it may have changed since this call ran.');
    const rows = [...document.querySelectorAll('.vrow')];
    expect(rows.map((r) => r.querySelector('.n')?.textContent)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    expect(rows[0].querySelector('.st')?.textContent).toBe('Failed: Timeout');
    expect(rows[1].querySelector('.rv-untried')?.textContent).toBe('Not tried');
    expect(rows[2].querySelector('.st')?.textContent).toBe('Answered');
  });

  it('draws the vendors a call went to, in its order, when a vendor order sent it off the model\'s route', async () => {
    setTransport(fixtureTransport([{ method: 'GET', path: '/admin/v1/objects/model/large-1', reply: () => ({ body: LARGE }) }]));
    render(
      <CallRoute
        attempts={[
          row({ vendor: 'fake-c', vendor_model: 'c-large', tier: 0, status: 'error', error_kind: 'empty_output' }),
          row({ vendor: 'fake-a', vendor_model: 'a-large', tier: 1, status: 'ok' }),
        ]}
      />,
    );
    await screen.findByRole('heading', { name: 'Route' });
    expect(hint()).toBe(
      'This call went to fake-c, then fake-a. That is not the route of large-1 as it is now: a vendor order sent it there, '
      + 'or the route has changed since. Those vendors are drawn as large-1 has them now.',
    );
    const tiers = [...document.querySelectorAll('.tier')];
    expect(tiers.map((t) => [...t.querySelectorAll('.vrow .n')].map((n) => n.textContent))).toEqual([['fake-c'], ['fake-a']]);
    expect(tiers[0].querySelector('.st')?.textContent).toBe('Failed: Empty answer');
    expect(tiers[1].querySelector('.st')?.textContent).toBe('Answered');
    expect(document.querySelector('.rv-untried')).toBeNull();
  });

  it("draws the model's route when a call tried two vendors of one tier, and names a vendor the route has lost", async () => {
    setTransport(fixtureTransport([{ method: 'GET', path: '/admin/v1/objects/model/large-1', reply: () => ({ body: LARGE }) }]));
    render(
      <CallRoute
        attempts={[
          row({ vendor: 'fake-a', vendor_model: 'a-large', tier: 0, status: 'error', error_kind: 'timeout' }),
          row({ vendor: 'fake-b', vendor_model: 'b-large', tier: 0, status: 'error', error_kind: 'timeout' }),
          row({ vendor: 'fake-d', vendor_model: 'd-large', tier: 1, status: 'ok' }),
        ]}
      />,
    );
    await screen.findByRole('heading', { name: 'Route' });
    expect(hint()).toBe('The route of large-1 as it is now: it may have changed since this call ran.');
    const tiers = [...document.querySelectorAll('.tier')];
    expect(tiers.map((t) => [...t.querySelectorAll('.vrow .n')].map((n) => n.textContent))).toEqual([['fake-a', 'fake-b'], ['fake-c']]);
    expect(document.querySelector('.rv-gone')?.textContent).toBe('This call also tried fake-d, which is not in this route now.');
  });

  it('marks a vendor bobr refused to send to as refused, as the attempts below say, not as failed', async () => {
    setTransport(fixtureTransport([{ method: 'GET', path: '/admin/v1/objects/model/large-1', reply: () => ({ body: LARGE }) }]));
    render(
      <CallRoute
        attempts={[
          row({ vendor: 'fake-a', vendor_model: 'a-large', tier: 0, status: 'refused', error_kind: 'limited' }),
          row({ vendor: 'fake-b', vendor_model: 'b-large', tier: 0, status: 'error', error_kind: 'timeout' }),
          row({ vendor: 'fake-c', vendor_model: 'c-large', tier: 1, status: 'ok' }),
        ]}
      />,
    );
    await screen.findByRole('heading', { name: 'Route' });
    const [a, b] = [...document.querySelectorAll('.vrow .st')] as HTMLElement[];
    expect(a.textContent).toBe("Refused: Over bobr's limit");
    expect(a.classList.contains('warn')).toBe(true);
    expect(b.textContent).toBe('Failed: Timeout');
    expect(b.classList.contains('fail')).toBe(true);
  });

  it('draws nothing when the model is gone', async () => {
    const asked: string[] = [];
    setTransport(fixtureTransport([{
      method: 'GET',
      path: /^\/admin\/v1\/objects\/model\//,
      reply: (req) => {
        asked.push(req.path);
        return { status: 404, body: { error: { code: 'not_found', message: 'no model named gone-1' } } };
      },
    }]));
    const { container } = render(<CallRoute attempts={[row({ model: 'gone-1', vendor: 'fake-a' })]} />);
    await waitFor(() => expect(asked).toEqual(['/admin/v1/objects/model/gone-1']));
    expect(container.textContent).toBe('');
  });
});
