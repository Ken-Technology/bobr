// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { windowOf } from '../../test/window';
import type { FixtureRoute } from '../../fixtures/transport';
import { RANGE } from '../registry/opsUse';
import { promptFixtures } from './fixtures';
import type { PromptSummary } from './shared/types';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// cssOf is a stylesheet beside this test, without its comments: jsdom lays nothing out, so a layout rule is read
// from the file.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const rowOf = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
const names = () => within(screen.getByRole('table', { name: 'Prompts' })).getAllByRole('rowheader').map((h) => h.textContent);
// callsOf is a prompt's number of calls as the wide list writes it: the words beside it are a phone's (.only-phone).
const callsOf = (name: string) => screen.getByTitle(`Calls of ${name} in the last 24 hours`).firstChild?.textContent ?? '';
// statusOf is the mark a row starts with: its tone and what it says.
const statusOf = (name: string) => {
  const mark = rowOf(name).querySelector('.dtbl-ic [role="img"]')!;
  return [mark.getAttribute('data-tone'), mark.getAttribute('aria-label')];
};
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
    // The strip is the page's, drawn after the sidebar, and a tab's number comes after its label once its list is
    // read ("Prompts 5"): the strip is waited for, and a tab's label is its first text, with or without the number.
    const strip = await screen.findByRole('navigation', { name: 'Operations' });
    const labelOf = (tab: HTMLElement) => (tab.firstChild?.textContent ?? '').trim();
    await waitFor(() => {
      const tabs = within(strip).getAllByRole('link');
      const labels = tabs.map(labelOf);
      expect(labels).toContain('Operations');
      expect(labels.indexOf('Prompts')).toBe(labels.indexOf('Operations') + 1);
      expect(tabs[labels.indexOf('Prompts')].getAttribute('aria-current')).toBe('page');
    });
    // The same once the list's number is on its tab.
    const counted = await within(strip).findByRole('link', { name: 'Prompts 5' });
    const tabs = within(strip).getAllByRole('link');
    expect(tabs.indexOf(counted)).toBe(tabs.map(labelOf).indexOf('Operations') + 1);
    expect(counted.getAttribute('aria-current')).toBe('page');
  });

  it('lists the prompts by their whole name, with their labels, newest version, last change and bindings', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    // A prompt has one name, the one its page and every tag of it say: its folder stands back before its last part,
    // and no column says the folder a second time.
    expect(names()).toEqual(['billing/invoice-note', 'onboarding/welcome', 'support/reply-system', 'support/tone', 'support/triage']);
    expect([...rowOf('support/reply-system').querySelector('.pr-cell-name')!.childNodes].map((n) => [(n as HTMLElement).className ?? '', n.textContent]))
      .toEqual([['pr-dir', 'support/'], ['', 'reply-system']]);
    expect(within(screen.getByRole('table', { name: 'Prompts' })).getAllByRole('columnheader').map((h) => h.textContent))
      .toEqual(['Select', 'Status', 'Name', 'Labels', 'Newest', 'Last change', 'Used by', `Calls, ${RANGE}`]);
    expect(await cssOf('prompts.css')).toContain('.pr .pr-dir{color:var(--muted)}');

    const reply = rowOf('support/reply-system');
    expect([...reply.querySelectorAll('.pill')].map((p) => p.textContent)).toEqual(['production v1', 'staging v2']);
    // A label is a name, not a state: production is the filled grey chip, the others are outlined, none is green.
    expect([...reply.querySelectorAll('.pill')].map((p) => p.className)).toEqual(['pill nt mono', 'pill ol mono']);
    expect(reply.textContent).toContain('v3');
    expect(reply.textContent).toContain('by ana@example.com');
    expect(reply.textContent).toContain('support.reply');
    expect(reply.textContent).not.toContain('low-thinking');
    expect([...rowOf('onboarding/welcome').querySelectorAll('.pill')].map((p) => p.textContent)).toEqual(['staging v3']);
    expect(rowOf('billing/invoice-note').textContent).toContain('billing.note');
  });

  it('shows the calls of the last 24 hours, the sum over every version, under the header Operations words the same way', async () => {
    const { calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    await waitFor(() => expect(callsOf('support/reply-system')).toBe('214'));
    expect(callsOf('support/triage')).toBe('123');
    expect(callsOf('support/tone')).toBe('0');
    // A list of stored things has one range, the last 24 hours: every stats request asks for it, and the header
    // names it in Operations' words. No header says 7 days.
    const stats = calls.filter((c) => c.path.endsWith('/stats'));
    expect(stats.length).toBe(5);
    expect(stats.map((c) => c.query.get('since'))).toEqual(Array(5).fill('24h'));
    const table = screen.getByRole('table', { name: 'Prompts' });
    expect(within(table).getByRole('columnheader', { name: `Calls, ${RANGE}` })).toBeTruthy();
    expect(RANGE).toBe('24 hours');
    expect(table.textContent).not.toContain('7 days');
  });

  it('starts a row with its box, then the status of its calls of the last 24 hours, then its name', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/prompts/support%2Ftriage/stats',
      reply: () => ({ body: { name: 'support/triage', since: '24h', versions: [{ version: 2, calls: 100, refused: 0, errors: 10, cost_usd: 0.1, p50_ms: 400, p95_ms: 900, mean_input_tokens: 1, mean_output_tokens: 1 }] } }),
    };
    const unread: FixtureRoute = {
      method: 'GET', path: '/admin/v1/prompts/billing%2Finvoice-note/stats', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'stats are down' } } }),
    };
    renderWithApp({ routes: [signedInAs('change'), failing, unread, ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    // The leading columns are the ones Operations has, in its order: no gap where a status would be.
    await waitFor(() => expect([...rowOf('support/reply-system').children].slice(0, 3).map((c) => c.className.split(' ')[0])).toEqual(['dtbl-ck', 'dtbl-ic', 'dtbl-title']));
    // The mark is the worst of the row, read as an operation's is: serving, failing from 5% of failed calls, the
    // empty ring with no call, and it says when the calls could not be read.
    await waitFor(() => expect(statusOf('support/reply-system')).toEqual(['ok', 'Serving: 214 calls in the last 24 hours']));
    expect(statusOf('support/triage')).toEqual(['fail', 'Failing: 10% of 100 calls failed in the last 24 hours']);
    expect(statusOf('support/tone')).toEqual(['none', 'No calls in the last 24 hours']);
    await waitFor(() => expect(statusOf('billing/invoice-note')).toEqual(['none', 'The calls of the last 24 hours could not be read']));
    // The name is said once, and the status has no column of words: the icon alone carries it.
    expect(within(screen.getByRole('table', { name: 'Prompts' })).getByRole('columnheader', { name: 'Status' }).querySelector('.sr')).toBeTruthy();
  });

  it('gives a person who may not change prompts no box: the row starts with its status', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    await waitFor(() => expect([...rowOf('support/reply-system').children].slice(0, 2).map((c) => c.className.split(' ')[0])).toEqual(['dtbl-ic', 'dtbl-title']));
  });

  it('shows a dash for a prompt whose stats did not load', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/prompts/support%2Ftone/stats', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'stats are down' } } }),
    };
    renderWithApp({ routes: [failing, ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/tone' });
    await waitFor(() => expect(rowOf('support/tone').querySelector('td.r .dtbl-v')!.textContent).toBe(NONE));
    await waitFor(() => expect(callsOf('support/reply-system')).toBe('214'));
  });

  it('filters label:, type: and the words in the browser, with no new request', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'onboarding/welcome' });
    const before = listCalls(calls);
    const search = screen.getByLabelText('Search prompts') as HTMLInputElement;
    await user.type(search, 'label:production{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'onboarding/welcome' })).toBeNull()); // staging only
    expect(window.location.hash).toBe('#/prompts?label=production');
    // The word became a chip and left the field.
    expect(search.value).toBe('');
    expect(screen.getByRole('button', { name: 'Remove filter: Label is production' })).toBeTruthy();

    await user.type(search, 'type:chat{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'support/reply-system' })).toBeNull());
    expect(window.location.hash).toBe('#/prompts?label=production&type=chat');
    expect(screen.getByRole('link', { name: 'support/triage' })).toBeTruthy();
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toMatch(/^\d of 5 prompts$/);

    // Plain words narrow the rows as they are typed, in the name and the description.
    await user.type(search, 'tria');
    expect(names()).toEqual(['support/triage']);
    // One answer holds every prompt: no filter goes to the route.
    expect(listCalls(calls)).toBe(before);
    expect(calls.filter((c) => c.path === '/admin/v1/prompts').every((c) => [...c.query.keys()].length === 0)).toBe(true);
  });

  it('opens a prompt from its row', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await user.click(await screen.findByRole('link', { name: 'support/reply-system' }));
    expect(window.location.hash).toBe('#/prompts/support%2Freply-system');
  });

  it('shows a nested folder as its whole path, before the name', async () => {
    const deep: PromptSummary = {
      name: 'support/billing/refund', type: 'text', newest_version: 1, labels: {}, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com', bindings: [],
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/prompts', reply: () => ({ body: { prompts: [deep, { ...deep, name: 'support/a-first' }] } }) };
    renderWithApp({ routes: [list, ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/billing/refund' });
    expect(within(rowOf('support/billing/refund')).getByText('support/billing/').className).toBe('pr-dir');
    expect(names()).toEqual(['support/a-first', 'support/billing/refund']); // sorted by the whole name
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
    await screen.findByRole('link', { name: 'team/p8' });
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
      await screen.findByRole('link', { name: 'team/p39' });
      await waitFor(() => expect(FakeObserver.last?.rows).toHaveLength(40));
      const io = FakeObserver.last!;
      expect(io.options?.root).toBe(screen.getByRole('table', { name: 'Prompts' }).closest('.lbody'));
      expect(asked).toEqual([]);

      io.show(10);
      await waitFor(() => expect(asked).toHaveLength(10));
      expect(asked).toEqual(names.slice(0, 10));
      await waitFor(() => expect(callsOf('team/p09')).toBe('7'));
      expect(callsOf('team/p10')).toBe('');

      io.show(15);
      await waitFor(() => expect(asked).toHaveLength(15));
      expect(asked.slice(10)).toEqual(names.slice(10, 15));
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('asks for the calls of the rows Show more adds, once they come into view', async () => {
    // 201 prompts: the table draws 200, and "Show 1 more" draws the last without changing the rows it was given.
    const names = Array.from({ length: 201 }, (_, i) => `team/p${String(i).padStart(3, '0')}`);
    const asked: string[] = [];
    const routes: FixtureRoute[] = [
      {
        method: 'GET', path: '/admin/v1/prompts',
        reply: () => ({ body: { prompts: names.map((name) => ({ name, type: 'text', newest_version: 1, labels: {}, updated_at: '2026-11-22T10:00:00Z', updated_by: 'ana@example.com', bindings: [] })) } }),
      },
      {
        method: 'GET', path: /^\/admin\/v1\/prompts\/.+\/stats$/,
        reply: (req) => {
          asked.push(decodeURIComponent(req.path.split('/')[4]));
          return { body: { name: '', since: '2026-11-16T00:00:00Z', versions: [{ version: 1, calls: 7, refused: 0, errors: 0, cost_usd: 0, p50_ms: 0, p95_ms: 0 }] } };
        },
      },
    ];
    vi.stubGlobal('IntersectionObserver', FakeObserver);
    try {
      const { user } = renderWithApp({ routes, hash: '#/prompts' });
      await screen.findByRole('link', { name: 'team/p199' });
      await waitFor(() => expect(FakeObserver.last?.rows).toHaveLength(200));
      expect(screen.queryByRole('link', { name: 'team/p200' })).toBeNull();
      await user.click(screen.getByRole('button', { name: 'Show 1 more' }));
      await screen.findByRole('link', { name: 'team/p200' });
      // The new row is watched too, by the observer that watches the others, each row once.
      await waitFor(() => expect(FakeObserver.last?.rows).toHaveLength(201));
      const io = FakeObserver.last!;
      expect(io.rows.map((r) => (r as HTMLElement).dataset.prompt)).toEqual(names);
      io.show(201);
      await waitFor(() => expect(asked).toHaveLength(201));
      await waitFor(() => expect(callsOf('team/p200')).toBe('7'));
    } finally {
      vi.unstubAllGlobals();
    }
  }, 30000);

  it('says when there are no prompts yet, with the one filled button in the empty state', async () => {
    const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/prompts', reply: () => ({ body: { prompts: [] } }) };
    renderWithApp({ routes: [empty], hash: '#/prompts' });
    const box = (await screen.findByText('No prompts yet')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain("A prompt is a versioned template an operation's calls start from.");
    expect(box.textContent).not.toContain('A person with the change role');
    expect(box.textContent).not.toContain('bobr prompt');
    const own = within(box).getByRole('link', { name: 'New prompt' });
    // The empty state's button is the page's one filled button, with the plus; the header draws none.
    expect([own.getAttribute('href'), own.classList.contains('pri'), own.querySelector('svg') !== null]).toEqual(['#/prompt-edit', true, true]);
    expect(screen.getAllByRole('link', { name: 'New prompt' })).toHaveLength(1);
    // The switch is still there over an empty list.
    expect(within(screen.getByRole('toolbar', { name: 'Prompts' })).getByRole('button', { name: 'Variables' })).toBeTruthy();
    cleanup();
    renderWithApp({ routes: [signedInAs('read'), empty], hash: '#/prompts' });
    const read = (await screen.findByText('No prompts yet')).closest('.empty') as HTMLElement;
    expect(read.textContent).toMatch(/A prompt is a versioned template an operation's calls start from\. A person with the change role writes one\.$/);
    expect(screen.queryByRole('link', { name: 'New prompt' })).toBeNull();
  });

  it('draws New prompt in the header, filled and with the plus, once the project has a prompt', async () => {
    renderWithApp({ routes: [signedInAs('change'), ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    const links = screen.getAllByRole('link', { name: 'New prompt' });
    expect(links).toHaveLength(1);
    expect([links[0].getAttribute('href'), links[0].className, links[0].querySelector('svg') !== null, links[0].closest('.hdr') !== null])
      .toEqual(['#/prompt-edit', 'btn pri sm', true, true]);
    expect(document.querySelectorAll('.pr .btn.pri')).toHaveLength(1);
  });

  it('says when no prompt matches the filter, with a way back', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts?tag=nothing-has-this' });
    const box = (await screen.findByText('No prompts match')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Nothing matches these filters.');
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/prompts'));
    expect(await screen.findByRole('link', { name: 'support/reply-system' })).toBeTruthy();
  });

  it('lights All prompts in the scope switch, the first control of the toolbar', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    const bar = await screen.findByRole('toolbar', { name: 'Prompts' });
    const sw = within(bar).getByRole('group', { name: 'Prompts' });
    expect(bar.firstElementChild?.firstElementChild).toBe(sw);
    expect(within(sw).getByRole('button', { name: 'All prompts' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(sw).getByRole('button', { name: 'Variables' }));
    await waitFor(() => expect(window.location.hash).toBe('#/prompt-variables'));
  });

  it('has one toolbar: the switch, the search, the filters, the columns menu and the row height', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts?label=production&q=support' });
    const bar = await screen.findByRole('toolbar', { name: 'Prompts' });
    expect((within(bar).getByLabelText('Search prompts') as HTMLInputElement).value).toBe('support');
    expect(within(bar).getByRole('button', { name: 'Search help' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    await user.click(within(bar).getByRole('button', { name: 'Remove filter: Label is production' }));
    await waitFor(() => expect(window.location.hash).toBe('#/prompts?q=support'));
  });

  it('hides a column from the columns menu', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    const table = await screen.findByRole('table', { name: 'Prompts' });
    expect(within(table).getByRole('columnheader', { name: 'Newest' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Newest' }));
    expect(within(screen.getByRole('table', { name: 'Prompts' })).queryByRole('columnheader', { name: 'Newest' })).toBeNull();
    expect(localStorage.getItem('bobr-cols:prompts')).toContain('newest');
  });

  it('draws a name as plain text with the row its link, what binds it as a tag, and counts the list', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    const table = await screen.findByRole('table', { name: 'Prompts' });
    expect(table.closest('.card')).toBeNull();
    const first = within(table).getAllByRole('rowheader')[0];
    expect(first.querySelector('.mono')).toBeNull();
    expect(first.querySelector('svg')).toBeNull();
    expect(first.querySelector('a')!.getAttribute('href')).toMatch(/^#\/prompts\//);
    const tag = within(rowOf('support/reply-system')).getByRole('link', { name: 'support.reply' });
    expect([tag.getAttribute('href'), tag.classList.contains('chip')]).toEqual(['#/operations/support.reply', true]);
    // The newest version keeps the code font, and a prompt nothing binds has the table's dash.
    const cell = (row: HTMLElement, header: string) => [...row.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === header)!;
    expect(cell(rowOf('support/reply-system'), 'Newest').classList.contains('mono')).toBe(true);
    expect(cell(rowOf('onboarding/welcome'), 'Used by').querySelector('.dtbl-v')!.textContent).toBe(NONE);
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('5 prompts');
  });

  it('names what binds a prompt as two tags at most, then how many more', async () => {
    const bound: PromptSummary = {
      name: 'team/shared', type: 'text', newest_version: 1, labels: {}, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
      bindings: [
        { kind: 'operation', name: 'support.reply', label: 'production' }, { kind: 'operation', name: 'support.reply', label: 'staging' },
        { kind: 'operation', name: 'support.classify', variant: 'b' }, { kind: 'group', name: 'support' }, { kind: 'operation', name: 'billing.note' },
      ],
    };
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/prompts', reply: () => ({ body: { prompts: [bound] } }) };
    renderWithApp({ routes: [list, ...promptFixtures()], hash: '#/prompts' });
    const used = (await screen.findByRole('link', { name: 'team/shared' })).closest('tr')!.querySelector('.pr-used')!;
    expect([...used.children].map((c) => c.textContent)).toEqual(['support.reply', 'support.classify (b)', '+2']);
    // The count opens the prompt's Used by tab, which lists them all: a hover is not the only way to their names.
    const more = used.lastElementChild!;
    expect(more.getAttribute('title')).toBe('group support, billing.note');
    expect(more.getAttribute('href')).toBe('#/prompts/team%2Fshared?tab=bindings');
    expect(more.getAttribute('aria-label')).toBe('2 more: group support, billing.note. Open Used by');
    // It is a link, so it is outlined, as every chip that leads somewhere is.
    expect([more.tagName, more.className]).toEqual(['A', 'chip ol']);
  });

  it('shows the count once in the demo: three operations bind support/reply-system, two named and one more', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    const used = (await screen.findByRole('link', { name: 'support/reply-system' })).closest('tr')!.querySelector('.pr-used')!;
    expect([...used.children].map((c) => c.textContent)).toEqual(['support.reply', 'support.draft', '+1']);
    const more = used.lastElementChild!;
    expect([more.getAttribute('title'), more.getAttribute('href')]).toEqual(['agents.plan', '#/prompts/support%2Freply-system?tab=bindings']);
    expect(more.getAttribute('aria-label')).toBe('1 more: agents.plan. Open Used by');
    // No other prompt of the demo has more than two.
    expect(document.querySelectorAll('.pr-used > a[href$="?tab=bindings"]')).toHaveLength(1);
  });

  it('finds a prompt by either part of its name', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts?q=support' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    expect(names()).toEqual(['support/reply-system', 'support/tone', 'support/triage']);
    cleanup();
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts?q=welcome' });
    await screen.findByRole('link', { name: 'onboarding/welcome' });
    expect(names()).toEqual(['onboarding/welcome']);
  });

  // A row with two labels was two lines of them, and 11px higher than every other row.
  const labelled = (labels: Record<string, number>): FixtureRoute => ({
    method: 'GET', path: '/admin/v1/prompts', reply: () => ({
      body: { prompts: [{ name: 'support/many', type: 'text', newest_version: 5, labels, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com', bindings: [] }] },
    }),
  });
  const labelsOf = (name: string) => [...rowOf(name).querySelector('.pr-badges')!.children].map((c) => c.textContent);

  it('keeps a row\'s labels on one line: two of them, production first, then how many more as a link to the Labels tab', async () => {
    renderWithApp({ routes: [labelled({ staging: 4, canary: 5, production: 2 }), ...promptFixtures()], hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/many' });
    expect(labelsOf('support/many')).toEqual(['production v2', 'canary v5', '+1']);
    const more = within(rowOf('support/many')).getByRole('link', { name: '1 more: staging v4. Open Labels' });
    expect([more.className, more.getAttribute('title'), more.getAttribute('href')]).toEqual(['chip ol', 'staging v4', '#/prompts/support%2Fmany?tab=labels']);
    // The line never wraps on a wide screen, so the row is as high as the others.
    expect(await cssOf('prompts.css')).toContain('.pr .dtbl[aria-label="Prompts"] .pr-badges{flex-wrap:nowrap}');
    cleanup();
    // Two labels need no count.
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    expect(labelsOf('support/reply-system')).toEqual(['production v1', 'staging v2']);
  });

  it('leaves Used by to the prompt\'s page under 1152px, and draws it on a phone card', async () => {
    const named = () => within(screen.getByRole('table', { name: 'Prompts' })).getAllByRole('columnheader').map((h) => h.textContent);
    const w = windowOf(1152);
    try {
      renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
      await screen.findByRole('link', { name: 'support/reply-system' });
      const whole = named();
      expect(whole).toContain('Used by');
      w.resize(1151);
      expect(named()).toEqual(whole.filter((h) => h !== 'Used by'));
      w.resize(1024);
      expect(named()).toEqual(whole.filter((h) => h !== 'Used by'));
      // A phone's card has a layout of its own: the line is there.
      w.resize(390);
      expect(named()).toContain('Used by');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('draws one label and the count where the window has no room for two, and every label on a phone card', async () => {
    const at = (width: number) => (q: string) => {
      const max = Number(/max-width: (\d+)px/.exec(q)?.[1] ?? 0);
      return { matches: width <= max, media: q, addEventListener() {}, removeEventListener() {} };
    };
    vi.stubGlobal('matchMedia', at(1024));
    try {
      renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
      await screen.findByRole('link', { name: 'support/reply-system' });
      expect(labelsOf('support/reply-system')).toEqual(['production v1', '+1']);
      expect(within(rowOf('support/reply-system')).getByRole('link', { name: '1 more: staging v2. Open Labels' })).toBeTruthy();
      expect(labelsOf('onboarding/welcome')).toEqual(['staging v3']);
      cleanup();
      vi.stubGlobal('matchMedia', at(390));
      renderWithApp({ routes: [labelled({ staging: 4, canary: 5, production: 2 }), ...promptFixtures()], hash: '#/prompts' });
      await screen.findByRole('link', { name: 'support/many' });
      expect(labelsOf('support/many')).toEqual(['production v2', 'canary v5', 'staging v4']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('draws a phone card in one shape: the name with its calls, then Newest, Labels and Used by, each under its label', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    const table = await screen.findByRole('table', { name: 'Prompts' });
    const hidden = (name: string) => within(table).getByRole('columnheader', { name }).classList.contains('hide-phone');
    expect(['Labels', 'Newest', 'Last change', 'Used by', `Calls, ${RANGE}`].map(hidden)).toEqual([false, false, true, false, false]);
    const aside = rowOf('support/reply-system').querySelector('td.r')!;
    expect(aside.classList.contains('dtbl-aside')).toBe(true);
    // A phone row has no column headers: the number says what it counts and of when, in the header's words.
    await waitFor(() => expect(aside.querySelector('.only-phone')?.textContent).toBe(' calls, 24 hours'));
    // Every line under the name carries its label, the labels too, on every card.
    const labels = (name: string) => [...rowOf(name).querySelectorAll('td.dtbl-named')].map((td) => td.querySelector('.dtbl-lbl')!.textContent);
    expect(labels('support/reply-system')).toEqual(['Labels', 'Newest', 'Used by']);
    expect(labels('onboarding/welcome')).toEqual(labels('support/reply-system'));
    // The sheet draws a label right before its value, as the Operations card does, and keeps one order of lines:
    // Newest has the first, then Labels, then Used by, each of those on a line of its own.
    const css = await cssOf('prompts.css');
    expect(css).toContain('.pr .dtbl[aria-label="Prompts"] .dtbl-row > .dtbl-named:not(.dtbl-nil){display:inline-flex;');
    expect(css).toContain('.pr .dtbl[aria-label="Prompts"] .dtbl-row > td:has(.pr-badges):not(.dtbl-nil){order:5;flex:0 0 100%}');
    expect(css).toContain('.pr .dtbl[aria-label="Prompts"] .dtbl-row > td:has(.pr-used):not(.dtbl-nil){order:6;flex:0 0 100%}');
  });

  it('docks the bulk bar under the list, as the last thing of the page', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await user.click(await screen.findByRole('checkbox', { name: 'Select support/tone' }));
    const bar = screen.getByRole('group', { name: 'Selected prompts' });
    expect(bar.classList.contains('foot')).toBe(true);
    // It follows the box the list scrolls in, and nothing of the page follows it.
    expect(bar.previousElementSibling!.querySelector('.lbody')).toBeTruthy();
    expect(bar.nextElementSibling).toBeNull();
    // A new filter starts the ticks over.
    await user.type(screen.getByLabelText('Search prompts'), 'to');
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Selected prompts' })).toBeNull());
  });

  it('says so, with a way to try again, when the prompts did not load', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/prompts', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }) };
    renderWithApp({ routes: [down], hash: '#/prompts' });
    expect(await screen.findByText('Prompts did not load')).toBeTruthy();
    expect(screen.getByText('the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    // The toolbar, and its switch, stay over the error.
    expect(within(screen.getByRole('toolbar', { name: 'Prompts' })).getByRole('button', { name: 'Variables' })).toBeTruthy();
  });
});
