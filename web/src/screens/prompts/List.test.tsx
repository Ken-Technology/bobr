// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { promptFixtures } from './fixtures';
import type { PromptSummary } from './shared/types';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const rowOf = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
const names = () => within(screen.getByRole('table', { name: 'Prompts' })).getAllByRole('link').map((l) => l.textContent);
const listCalls = (calls: { path: string }[]) => calls.filter((c) => c.path === '/admin/v1/prompts').length;

// FakeObserver stands in for IntersectionObserver, which jsdom lacks: a test says which rows came
// into view.
class FakeObserver {
  static last: FakeObserver | undefined;
  rows: Element[] = [];
  constructor(private report: IntersectionObserverCallback, readonly options?: IntersectionObserverInit) {
    FakeObserver.last = this;
  }
  observe(row: Element) {
    this.rows.push(row);
  }
  unobserve() {}
  disconnect() {
    this.rows = [];
  }
  takeRecords() {
    return [];
  }
  // show reports the first n rows as in view.
  show(n: number) {
    const entries = this.rows.slice(0, n).map((target) => ({ target, isIntersecting: true }) as unknown as IntersectionObserverEntry);
    act(() => this.report(entries, this as unknown as IntersectionObserver));
  }
}

describe('prompts list', () => {
  it('is the tab of Operations right after Operations', async () => {
    renderWithApp({ routes: [signedInAs('change'), ...promptFixtures()], hash: '#/prompts' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Operations' }).getAttribute('aria-current')).toBe('page');
    const tabs = within(screen.getByRole('navigation', { name: 'Operations' })).getAllByRole('link');
    const labels = tabs.map((l) => l.textContent);
    expect(labels.indexOf('Prompts')).toBe(labels.indexOf('Operations') + 1);
    expect(tabs[labels.indexOf('Prompts')].getAttribute('aria-current')).toBe('page');
  });

  it('lists the prompts by name with their folder, labels, newest version, last change and bindings', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'reply-system' });
    expect(names()).toEqual(['invoice-note', 'welcome', 'reply-system', 'tone', 'triage']);
    expect(within(rowOf('reply-system')).getByText('support')).toBeTruthy();
    expect(within(rowOf('invoice-note')).getByText('billing')).toBeTruthy();

    const reply = rowOf('reply-system');
    expect([...reply.querySelectorAll('.pill')].map((p) => p.textContent)).toEqual(['production v1', 'staging v2']);
    expect(reply.querySelector('.pill')!.className).toContain('gr'); // production is green
    expect(reply.textContent).toContain('v3');
    expect(reply.textContent).toContain('by ana@example.com');
    expect(reply.textContent).toContain('support.reply');
    expect(reply.textContent).not.toContain('low-thinking');
    expect([...rowOf('welcome').querySelectorAll('.pill')].map((p) => p.textContent)).toEqual(['staging v3']);
    expect(rowOf('invoice-note').textContent).toContain('billing.note');
  });

  it('shows the calls of the last 7 days, the sum over every version', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'reply-system' });
    const calls = (name: string) => screen.getByTitle(`Calls of ${name} in the last 7 days`).textContent;
    await waitFor(() => expect(calls('support/reply-system')).toBe('1,500'));
    expect(calls('support/triage')).toBe('860');
    expect(calls('support/tone')).toBe('0');
  });

  it('shows - for a prompt whose stats did not load', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/prompts/support%2Ftone/stats', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'stats are down' } } }),
    };
    renderWithApp({ routes: [failing, ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'tone' });
    await waitFor(() => expect(screen.getByTitle('Calls of support/tone in the last 7 days').textContent).toBe('-'));
    await waitFor(() => expect(screen.getByTitle('Calls of support/reply-system in the last 7 days').textContent).toBe('1,500'));
  });

  it('sends label: to the route, and filters type: on the screen with no new request', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'welcome' });
    const search = screen.getByLabelText('Search prompts');
    await user.type(search, 'label:production{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'welcome' })).toBeNull()); // staging only
    expect(calls.some((c) => c.path === '/admin/v1/prompts' && c.query.get('label') === 'production')).toBe(true);
    expect(window.location.hash).toBe('#/prompts?label=production');

    const before = listCalls(calls);
    await user.clear(search);
    await user.type(search, 'label:production type:chat{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'reply-system' })).toBeNull());
    expect(screen.getByRole('link', { name: 'triage' })).toBeTruthy();
    expect(within(rowOf('triage')).getByText('support')).toBeTruthy();
    expect(listCalls(calls)).toBe(before);
  });

  it('opens a prompt from its row', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await user.click(await screen.findByRole('link', { name: 'reply-system' }));
    expect(window.location.hash).toBe('#/prompts/support%2Freply-system');
  });

  it('shows a nested folder as its whole path', async () => {
    const deep: PromptSummary = {
      name: 'support/billing/refund', type: 'text', newest_version: 1, labels: {}, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com', bindings: [],
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/prompts', reply: () => ({ body: { prompts: [deep, { ...deep, name: 'support/a-first' }] } }) };
    renderWithApp({ routes: [list, ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'refund' });
    expect(within(rowOf('refund')).getByText('support/billing')).toBeTruthy();
    expect(names()).toEqual(['a-first', 'refund']); // by the whole name: support/a-first, then support/billing/refund
  });

  it('asks for at most 6 prompts\' stats at a time', async () => {
    const names = Array.from({ length: 9 }, (_, i) => `team/p${i}`);
    let running = 0;
    let most = 0;
    const asked: string[] = [];
    const routes: FixtureRoute[] = [
      {
        method: 'GET', path: '/admin/v1/prompts',
        reply: () => ({ body: { prompts: names.map((name) => ({ name, type: 'text', newest_version: 1, labels: {}, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com', bindings: [] })) } }),
      },
      {
        method: 'GET', path: /\/stats$/,
        reply: async (req) => {
          asked.push(req.path);
          most = Math.max(most, ++running);
          await new Promise((r) => setTimeout(r, 5));
          running--;
          return { body: { name: '', since: '2026-11-16T00:00:00Z', versions: [] } };
        },
      },
    ];
    renderWithApp({ routes, hash: '#/prompts' });
    await screen.findByRole('link', { name: 'p8' });
    await waitFor(() => expect(asked).toHaveLength(9));
    expect(most).toBe(6);
  });

  it('asks for the stats of the rows in view only, and of more as they scroll in', async () => {
    const names = Array.from({ length: 40 }, (_, i) => `team/p${String(i).padStart(2, '0')}`);
    const asked: string[] = [];
    const routes: FixtureRoute[] = [
      {
        method: 'GET', path: '/admin/v1/prompts',
        reply: () => ({ body: { prompts: names.map((name) => ({ name, type: 'text', newest_version: 1, labels: {}, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com', bindings: [] })) } }),
      },
      {
        method: 'GET', path: /\/stats$/,
        reply: (req) => {
          asked.push(decodeURIComponent(req.path.split('/')[4]));
          return { body: { name: '', since: '2026-11-16T00:00:00Z', versions: [{ version: 1, calls: 7, refused: 0, errors: 0, cost_usd: 0, p50_ms: 0, p95_ms: 0 }] } };
        },
      },
    ];
    vi.stubGlobal('IntersectionObserver', FakeObserver);
    try {
      renderWithApp({ routes, hash: '#/prompts' });
      await screen.findByRole('link', { name: 'p39' });
      await waitFor(() => expect(FakeObserver.last?.rows).toHaveLength(40));
      const io = FakeObserver.last!;
      expect(io.options?.root).toBe(document.querySelector('.pr-list')!.closest('.scroll'));
      expect(asked).toEqual([]);

      io.show(10);
      await waitFor(() => expect(asked).toHaveLength(10));
      expect(asked).toEqual(names.slice(0, 10));
      const calls = (name: string) => screen.getByTitle(`Calls of ${name} in the last 7 days`).textContent;
      await waitFor(() => expect(calls('team/p09')).toBe('7'));
      expect(calls('team/p10')).toBe('');

      io.show(15);
      await waitFor(() => expect(asked).toHaveLength(15));
      expect(asked.slice(10)).toEqual(names.slice(10, 15));
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says when there are no prompts yet, and when none match', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/prompts', reply: () => ({ body: { prompts: [] } }) };
    renderWithApp({ routes: [empty], hash: '#/prompts' });
    const none = await screen.findByText('No prompts yet.');
    const box = none.closest('.empty') as HTMLElement;
    expect(box.textContent).toContain("A prompt is a versioned template an operation's calls start from. Write one with New prompt.");
    expect(box.textContent).not.toContain('bobr prompt');
    expect(within(box).getByRole('link', { name: 'New prompt' }).getAttribute('href')).toBe('#/prompt-edit');
    expect(screen.getAllByRole('link', { name: 'New prompt' })).toHaveLength(2);
    cleanup();
    renderWithApp({ routes: [signedInAs('read'), empty], hash: '#/prompts' });
    const read = (await screen.findByText('No prompts yet.')).closest('.empty') as HTMLElement;
    expect(read.textContent).toContain("A prompt is a versioned template an operation's calls start from. A person with the change role writes one with New prompt.");
    expect(screen.queryByRole('link', { name: 'New prompt' })).toBeNull();
  });

  it('says when no prompt matches the search', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts?tag=nothing-has-this' });
    expect(await screen.findByText('No prompts match this search.')).toBeTruthy();
  });

  it('lights All prompts in the grey switch under the header', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    const sub = await screen.findByRole('navigation', { name: 'Prompts' });
    expect(within(sub).getByRole('link', { name: 'All prompts' }).className).toBe('on');
    expect(within(sub).getByRole('link', { name: 'Variables' }).getAttribute('aria-current')).toBeNull();
  });
});
