// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { inboxItems, inboxRoutes } from '../inbox/fixtures';
import { RULE_WORDS, ruleSentence } from '../upstream/rules';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const obj = (kind: string, name: string, spec: unknown, version: number) =>
  ({ project: 'demo', kind, name, version, spec, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com' });

// routes answers the registry lists the vendor page reads, with fake-a following the project and fake-b applying
// prices itself, both bound to the catalog, and fake-c storing a rule with no catalog block, and records each PUT.
function routes(writes: ApiRequest[]): FixtureRoute[] {
  const lists: Record<string, unknown[]> = {
    vendor: [
      obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a' }, upstream: { new_model: 'ignore' } }, 3),
      obj('vendor', 'fake-b', { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b' }, upstream: { price_change: 'auto' } }, 5),
      obj('vendor', 'fake-c', { adapter: 'anthropic', base_url: 'https://fake-c.example.com', upstream: { price_change: 'auto' } }, 1),
    ],
    settings: [obj('settings', 'project', { catalog: { upstream: { price_change: 'ask' } } }, 2)],
  };
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: lists[m![1]] ?? [] }) },
    {
      method: 'PUT', path: /^\/admin\/v1\/objects\/vendor\/([^/]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
        return { body: { object: obj('vendor', m![1], body.spec, body.expected_version + 1), change: { id: 9 } } };
      },
    },
    ...inboxRoutes(),
  ];
}
// block is the vendor's price setting; its first line names the vendor, in the text face.
const block = () => screen.getByText(/changes a price:/).closest('.rg-rule') as HTMLElement;

describe('a vendor price setting', () => {
  it("shows the project's rule, and the price changes waiting", async () => {
    const { calls } = await renderSettled({ hash: '#/vendors/fake-a', routes: routes([]) });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    const read = calls.find((c) => c.path === '/admin/v1/inbox' && c.query.get('kind') === 'price_change');
    expect(read?.query.get('limit')).toBe('200');
    expect(block().textContent).toContain("Ask me in the inbox (the project's rule)");
    expect(within(block()).getByRole('link', { name: '1 price change waits in the inbox' }).getAttribute('href')).toBe('#/inbox?group=models&kind=price_change');
    expect(within(block()).getByRole('link', { name: 'All rules' }).getAttribute('href')).toBe('#/upstream');
  });

  it("shows a vendor's own rule", async () => {
    await renderSettled({ hash: '#/vendors/fake-b', routes: routes([]) });
    expect(block().textContent).toMatch(/^When fake-b changes a price:/);
    expect(block().textContent).toContain('Apply automatically');
    expect(block().textContent).not.toContain("the project's rule");
    // fake-b's one price change was applied automatically, so none waits.
    expect(within(block()).queryByRole('link', { name: /in the inbox/ })).toBeNull();
  });

  it('sets the vendor rule and keeps its other rules', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await renderSettled({ hash: '#/vendors/fake-a', routes: routes(writes) });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-a' });
    // The vendor's name in the title is a name: the text face.
    expect(within(dialog).getByText('Price changes at fake-a').querySelector('.mono, code')).toBeNull();
    await user.selectOptions(within(dialog).getByLabelText('When fake-a changes a price'), 'ignore');
    expect(within(dialog).getByText(ruleSentence('price_change', 'ignore'))).toBeTruthy();
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'fake-a reprices daily');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!)).toEqual({
      expected_version: 3,
      spec: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a' }, upstream: { new_model: 'ignore', price_change: 'ignore' } },
    });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('fake-a reprices daily');
    // The write ends with a toast: a sentence, verb first, with the article and a period.
    await waitFor(() => expect([...document.querySelectorAll('.toasts [role="status"]')].map((t) => t.textContent)).toEqual(['Saved the price rule of fake-a.']));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it("goes back to the project's rule", async () => {
    const writes: ApiRequest[] = [];
    const { user } = await renderSettled({ hash: '#/vendors/fake-b', routes: routes(writes) });
    expect(block().textContent).toMatch(/^When fake-b changes a price:/);
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-b' });
    await user.selectOptions(within(dialog).getByLabelText('When fake-b changes a price'), '');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!).spec).toEqual({ adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b' } });
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('says so when someone else changed the vendor first', async () => {
    const conflict: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/vendor/fake-a',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'version 3 is stale' } } }),
    };
    const { user } = await renderSettled({ hash: '#/vendors/fake-a', routes: [conflict, ...routes([])] });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-a' });
    await user.selectOptions(within(dialog).getByLabelText('When fake-a changes a price'), 'auto');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/^Someone else changed this vendor/);
    // Nothing was saved, so no toast says so.
    expect(document.querySelectorAll('.toasts [role="status"]')).toHaveLength(0);
  });

  it('after a conflict, a second Save writes on the latest version and keeps the other change', async () => {
    const writes: ApiRequest[] = [];
    let version = 3;
    let spec: Record<string, unknown> = { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a' }, upstream: { new_model: 'ignore' } };
    const { user } = await renderSettled({
      hash: '#/vendors/fake-a',
      routes: [
        { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: [obj('vendor', 'fake-a', spec, version)] }) },
        {
          method: 'PUT', path: '/admin/v1/objects/vendor/fake-a',
          reply: (req) => {
            writes.push(req);
            const body = JSON.parse(req.body!) as { spec: Record<string, unknown>; expected_version: number };
            if (writes.length === 1) {
              // Someone else saved fake-a meanwhile: a new header, version 4.
              spec = { ...spec, headers: { 'X-Region': 'two' } };
              version = 4;
            }
            if (body.expected_version !== version) {
              return { status: 409, body: { error: { code: 'conflict', message: `vendor fake-a is at version ${version}` } } };
            }
            spec = body.spec;
            version++;
            return { body: { object: obj('vendor', 'fake-a', spec, version), change: { id: 9 } } };
          },
        },
        ...routes([]),
      ],
    });
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-a' });
    await user.selectOptions(within(dialog).getByLabelText('When fake-a changes a price'), 'auto');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await within(dialog).findByRole('alert');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(JSON.parse(writes[1].body!)).toEqual({
      expected_version: 4,
      spec: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a' }, headers: { 'X-Region': 'two' }, upstream: { new_model: 'ignore', price_change: 'auto' } },
    });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(block().textContent).toContain('Apply automatically'));
    expect(block().textContent).not.toContain("the project's rule");
  });

  it("counts only this vendor's open price changes", async () => {
    const now = new Date();
    const base = inboxItems(now).find((i) => i.kind === 'price_change' && i.vendor === 'fake-a')!;
    const seed = [
      ...inboxItems(now),
      { ...base, id: 'price_change:mid-1:fake-a:1', model: 'mid-1' },
      { ...base, id: 'price_change:mid-1:fake-c:1', vendor: 'fake-c', model: 'mid-1' },
      { ...base, id: 'price_change:small-1:fake-a:1', model: 'small-1', state: 'dismissed' as const },
    ];
    await renderSettled({ hash: '#/vendors/fake-a', routes: [...inboxRoutes(seed), ...routes([])] });
    expect(within(block()).getByRole('link', { name: '2 price changes wait in the inbox' }).getAttribute('href')).toBe('#/inbox?group=models&kind=price_change');
  });

  it('keeps every other field of the vendor and writes nothing but the vendor', async () => {
    const writes: ApiRequest[] = [];
    const rich = {
      adapter: 'openai', base_url: 'https://fake-a.example.com/v1', headers: { 'X-Region': 'one' },
      catalog: { provider: 'fake-a', prices: 'catalog' }, upstream: { new_model: 'ignore', limits_change: 'auto' },
    };
    const { user, calls } = await renderSettled({
      hash: '#/vendors/fake-a',
      routes: [
        { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: [obj('vendor', 'fake-a', rich, 3)] }) },
        ...routes(writes),
      ],
    });
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-a' });
    // It opens on the project's rule, named with what that rule is.
    expect((within(dialog).getByLabelText('When fake-a changes a price') as HTMLSelectElement).value).toBe('');
    expect(within(dialog).getByRole('option', { name: "Project's rule (Ask me in the inbox)" })).toBeTruthy();
    await user.selectOptions(within(dialog).getByLabelText('When fake-a changes a price'), 'ignore');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    // The header's question about the last 24 hours is a POST that reads (the analytics query): it writes nothing.
    expect(calls.filter((c) => c.method !== 'GET' && c.path !== '/admin/v1/query').map((c) => `${c.method} ${c.path}`)).toEqual(['PUT /admin/v1/objects/vendor/fake-a']);
    expect(JSON.parse(writes[0].body!).spec).toEqual({ ...rich, upstream: { new_model: 'ignore', limits_change: 'auto', price_change: 'ignore' } });
  });

  it('shows the rule without a count when the inbox cannot be read', async () => {
    const refused: FixtureRoute = {
      method: 'GET', path: '/admin/v1/inbox', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'no' } } }),
    };
    await renderSettled({ hash: '#/vendors/fake-a', routes: [refused, ...routes([])] });
    expect(block().textContent).toContain("Ask me in the inbox (the project's rule)");
    expect(within(block()).queryByRole('link', { name: /in the inbox/ })).toBeNull();
  });

  it('says nothing happens at a vendor with no catalog settings, whatever rule it stores, and has no Change', async () => {
    await renderSettled({ hash: '#/vendors/fake-c', routes: routes([]) });
    expect(block().textContent).toMatch(/^When fake-c changes a price: Nothing happens/);
    expect(block().textContent).not.toContain(RULE_WORDS.auto);
    expect(block().textContent).toContain(
      'bobr never writes a price for this vendor: it has no catalog settings. To follow catalog prices, press Edit and set Provider under Catalog.');
    expect(within(block()).queryByRole('button', { name: 'Change' })).toBeNull();
  });

  it('opens on By hand for a vendor whose prices are set by hand, and a rule takes it back to catalog prices', async () => {
    const writes: ApiRequest[] = [];
    const manual = { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a', prices: 'manual' } };
    const { user } = await renderSettled({
      hash: '#/vendors/fake-a',
      routes: [{ method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: [obj('vendor', 'fake-a', manual, 3)] }) }, ...routes(writes)],
    });
    expect(block().textContent).toMatch(/^When fake-a changes a price: Nothing happens/);
    expect(block().textContent).toContain(
      'Prices are set by hand: bobr never writes a catalog price for this vendor. Pick a rule under Change to follow catalog prices again.');
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-a' });
    const select = within(dialog).getByLabelText('When fake-a changes a price') as HTMLSelectElement;
    expect(select.value).toBe('manual');
    expect([...select.options].map((o) => o.value)).toEqual(['', 'auto', 'ask', 'ignore', 'manual']);
    expect(within(dialog).getByText('bobr never writes a catalog price for this vendor and asks nothing when its prices change: they stay as people set them.')).toBeTruthy();
    await user.selectOptions(select, '');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!).spec).toEqual({ ...manual, catalog: { provider: 'fake-a', prices: 'catalog' } });
  });

  it('sets prices by hand and keeps the stored rule', async () => {
    const writes: ApiRequest[] = [];
    const { user } = await renderSettled({ hash: '#/vendors/fake-b', routes: routes(writes) });
    await user.click(within(block()).getByRole('button', { name: 'Change' }));
    const dialog = screen.getByRole('dialog', { name: 'Price changes at fake-b' });
    await user.selectOptions(within(dialog).getByLabelText('When fake-b changes a price'), 'manual');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(JSON.parse(writes[0].body!).spec).toEqual({
      adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b', prices: 'manual' }, upstream: { price_change: 'auto' },
    });
  });

  it('has no Change for someone who may not edit vendors', async () => {
    await renderSettled({ hash: '#/vendors/fake-a', routes: [signedInAs('change'), ...routes([])] });
    expect(block().textContent).toMatch(/^When fake-a changes a price:/);
    expect(within(block()).queryByRole('button', { name: 'Change' })).toBeNull();
  });
});
