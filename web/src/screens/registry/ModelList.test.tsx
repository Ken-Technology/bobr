// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Models list says who uses a model and what it did: the operations that run it, and its calls and their cost of
// the last 24 hours, the range every list of stored things says.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';

const obj = (kind: string, name: string, spec: unknown, former?: string[]) => ({
  project: 'demo', kind, name, version: 1, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
  ...(former ? { former_names: former } : {}),
});
const route = (vendor: string) => [{ vendors: [{ vendor, vendor_model: `${vendor}-m` }] }];

// large-1 runs three operations (one in an A/B variant alone), small-1 two (from the group), embed-1 none.
const store: Record<string, ReturnType<typeof obj>[]> = {
  operation: [
    obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1' } }),
    obj('operation', 'agents.plan', { group: 'agents', type: 'chat', settings: { model: 'large-1' } }),
    obj('operation', 'support.classify', { group: 'support', type: 'chat' }),
    obj('operation', 'support.draft', {
      group: 'support', type: 'chat', variants: [{ name: 'a', weight: 1 }, { name: 'b', weight: 1, settings: { model: 'large-1' } }],
    }),
  ],
  group: [obj('group', 'support', { settings: { model: 'small-1' } })],
  model: [
    obj('model', 'large-1', { types: ['chat'], price: { input: 3, output: 15 }, route: route('fake-a') }, ['large-old']),
    obj('model', 'small-1', { types: ['chat'], price: { input: 0.2, output: 0.8 }, route: route('fake-b') }),
    obj('model', 'embed-1', { types: ['embedding'], price: { input: 0.02 }, route: route('fake-a') }),
  ],
  vendor: [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' }), obj('vendor', 'fake-b', { adapter: 'openai', base_url: 'https://fake-b.example.com/v1' })],
};

// serve answers the registry's lists and the one query of the last 24 hours, by model: some of large-1's calls are
// under the name it had.
function serve(asked: ApiRequest[], day?: FixtureRoute): FixtureRoute[] {
  return [
    day ?? {
      method: 'POST', path: '/admin/v1/query',
      reply: (req) => {
        asked.push(req);
        return {
          body: {
            columns: [], filters: [], source: 'rollup', approximate: false,
            rows: [
              { keys: ['large-1'], values: [400, 4100, 100.18] }, { keys: ['small-1'], values: [212, 900, 0.0612] }, { keys: ['large-old'], values: [68, 2000, 5] },
            ],
            totals: { keys: [], values: [680, 4100, 105.2412] },
          },
        };
      },
    },
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: store[m![1]] ?? [] }) },
  ];
}

const table = () => screen.getByRole('table', { name: 'Models' });
const heads = () => within(table()).getAllByRole('columnheader').map((h) => h.textContent);
const row = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
const cell = (name: string, header: string) => row(name).children[[...table().querySelectorAll('thead th')].findIndex((h) => h.textContent === header)] as HTMLElement;
// value is what a cell says: its value alone, without the label a phone row draws before it.
const value = (name: string, header: string) => cell(name, header).querySelector('.dtbl-v')?.textContent;
const names = () => [...table().querySelectorAll('tbody th.dtbl-title')].map((t) => t.textContent);

describe('the models list: who uses a model, and its last 24 hours', () => {
  it('names the first operation that runs a model as its tag, and counts the rest in the kit\'s count, a link to them all', async () => {
    renderWithApp({ routes: serve([]), hash: '#/models' });
    await screen.findByRole('link', { name: 'large-1' });
    expect(heads()).toContain('Used by');
    // In name order, an A/B variant's model too.
    const used = cell('large-1', 'Used by');
    const first = within(used).getByRole('link', { name: 'agents.plan' });
    expect([first.className, first.getAttribute('href'), first.querySelector('svg') !== null]).toEqual(['chip ol', '#/operations/agents.plan', true]);
    const more = within(used).getByRole('link', { name: '2 more operations: support.draft, support.reply. Open the operations' });
    expect([more.textContent, more.className, more.getAttribute('title'), more.getAttribute('href')])
      .toEqual(['+2', 'chip ol', 'support.draft, support.reply', '#/operations?model=large-1']);
    // A model the group gives: each operation that inherits it.
    expect(within(cell('small-1', 'Used by')).getAllByRole('link').map((a) => a.textContent)).toEqual(['support.classify', '+1']);
    // No operation runs embed-1: the table's dash, and no tag.
    expect(cell('embed-1', 'Used by').querySelector('a')).toBeNull();
  });

  it('says each model\'s calls and their cost of the last 24 hours as plain numbers at the right, from one query for the whole list', async () => {
    const asked: ApiRequest[] = [];
    renderWithApp({ routes: serve(asked), hash: '#/models' });
    await screen.findByRole('link', { name: 'large-1' });
    expect(heads().slice(-3, -1)).toEqual(['Calls, 24 hours', 'Cost, 24 hours']);
    // The calls under the name large-1 had are its calls too.
    await waitFor(() => expect(value('large-1', 'Calls, 24 hours')).toBe('468'));
    expect(value('large-1', 'Cost, 24 hours')).toBe('$105.18');
    expect([value('small-1', 'Calls, 24 hours'), value('small-1', 'Cost, 24 hours')]).toEqual(['212', '$0.06']);
    // No row is no call.
    expect([value('embed-1', 'Calls, 24 hours'), value('embed-1', 'Cost, 24 hours')]).toEqual(['0', '$0.00']);
    for (const h of ['Calls, 24 hours', 'Cost, 24 hours']) {
      expect(cell('large-1', h).classList.contains('r')).toBe(true);
      expect(cell('large-1', h).querySelector('.chip')).toBeNull();
    }
    // One question for every row, by model: never one a row.
    expect(asked).toHaveLength(1);
    expect(JSON.parse(asked[0].body!)).toMatchObject({ grain: 'calls', by: ['model'], measures: ['calls', 'call_latency_p95_ms', 'cost_usd'] });
  });

  it('sorts by the calls and by the cost, the highest first on the first press, the order in the address', async () => {
    const { user } = renderWithApp({ routes: serve([]), hash: '#/models' });
    await screen.findByRole('link', { name: 'large-1' });
    await waitFor(() => expect(value('large-1', 'Calls, 24 hours')).toBe('468'));
    expect(names()).toEqual(['embed-1', 'large-1', 'small-1']);
    await user.click(within(table()).getByRole('button', { name: /^Cost, 24 hours/ }));
    await waitFor(() => expect(window.location.hash).toBe('#/models?order=-cost'));
    expect(names()).toEqual(['large-1', 'small-1', 'embed-1']);
  });

  it('leaves the numbers out when the last 24 hours cannot be read, and keeps the rest of the list', async () => {
    const broken: FixtureRoute = { method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'no' } } }) };
    renderWithApp({ routes: serve([], broken), hash: '#/models' });
    await screen.findByRole('link', { name: 'large-1' });
    await waitFor(() => expect(within(cell('large-1', 'Used by')).getByRole('link', { name: 'agents.plan' })).toBeTruthy());
    expect(value('large-1', 'Calls, 24 hours')).not.toMatch(/\d/);
    expect(value('large-1', 'Cost, 24 hours')).not.toContain('$');
  });

  // A window narrower than the columns leaves the route out, as a phone row does: the model's page says it. Who
  // uses the model, its calls, their cost and what waits upstream stay.
  describe('on a window too narrow for every column', () => {
    afterEach(() => vi.unstubAllGlobals());
    const heads = () => within(table()).getAllByRole('columnheader').map((h) => h.textContent?.trim()).filter(Boolean);

    it('leaves the route to the model\'s page under 1500px and shows it from there up', async () => {
      const state = { width: 1280, listeners: new Set<() => void>() };
      vi.stubGlobal('matchMedia', (query: string) => ({
        get matches() {
          const max = /^\(max-width: (\d+)px\)$/.exec(query);
          return max ? state.width <= Number(max[1]) : false;
        },
        addEventListener: (_: string, fn: () => void) => state.listeners.add(fn),
        removeEventListener: (_: string, fn: () => void) => state.listeners.delete(fn),
      }));
      renderWithApp({ routes: serve([]), hash: '#/models' });
      await screen.findByRole('link', { name: 'large-1' });
      expect(heads()).toEqual(['Select', 'Status', 'Model', 'Types', 'In, per 1M', 'Out, per 1M', 'Used by', 'Calls, 24 hours', 'Cost, 24 hours', 'Upstream']);
      for (const width of [1499, 1500]) {
        state.width = width;
        act(() => state.listeners.forEach((fn) => fn()));
        expect(heads().includes('Route')).toBe(width === 1500);
      }
    });

    it('leaves the types under 1280px and the output price under 1152px, and keeps who uses the model, its calls, their cost and its state', async () => {
      const w = windowOf(1279);
      renderWithApp({ routes: serve([]), hash: '#/models' });
      await screen.findByRole('link', { name: 'large-1' });
      expect(heads()).toEqual(['Select', 'Status', 'Model', 'In, per 1M', 'Out, per 1M', 'Used by', 'Calls, 24 hours', 'Cost, 24 hours', 'Upstream']);
      w.resize(1152);
      expect(heads()).toEqual(['Select', 'Status', 'Model', 'In, per 1M', 'Out, per 1M', 'Used by', 'Calls, 24 hours', 'Cost, 24 hours', 'Upstream']);
      w.resize(1024);
      expect(heads()).toEqual(['Select', 'Status', 'Model', 'In, per 1M', 'Used by', 'Calls, 24 hours', 'Cost, 24 hours', 'Upstream']);
    });

    it('lists a column the window leaves out in the columns menu, with why its box is off', async () => {
      windowOf(1280);
      const { user } = renderWithApp({ routes: serve([]), hash: '#/models' });
      await screen.findByRole('link', { name: 'large-1' });
      await user.click(screen.getByRole('button', { name: 'Columns' }));
      const route = within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: /^Route ?Hidden at this width$/ }) as HTMLInputElement;
      expect([route.checked, route.disabled]).toEqual([false, true]);
    });
  });
});
