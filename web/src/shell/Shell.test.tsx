// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { useContext, useEffect, useState } from 'react';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { api, ApiError } from '../api/client';
import type { FixtureRoute } from '../fixtures/transport';
import { renderWithApp } from '../test/render';
import { EmptyState, ErrorState, HeaderRoot, PageHeader } from '../ui/kit';
import { recent } from './recent';
import { guardNavigation, navigate, parseHash, replaceHash } from './route';
import { navOf } from './screens';
import { SectionHeader } from './SectionHeader';
import { initials } from './Shell';
import { phoneBar, SECTIONS } from './sections';

// The shell's own tests use the real sections but render no screen, so they hold however many
// screen folders exist. A test that needs a page sets found.screen.
const found = vi.hoisted(() => ({ screen: undefined as undefined | import('./screens').ScreenDef }));
vi.mock('./screens', async (importOriginal) => ({ ...(await importOriginal<typeof import('./screens')>()), findScreen: () => found.screen }));

const names = (el: HTMLElement, role: 'link' | 'button') => within(el).getAllByRole(role).map((x) => x.textContent);
// tabLabel is a tab's label without the number its list puts after it once it is read.
const tabLabel = (tab: HTMLElement) => (tab.firstChild?.textContent ?? '').trim();
const onBar = phoneBar(SECTIONS);
const barLabels = onBar.map((x) => x.label);
const moreLabels = SECTIONS.filter((x) => !onBar.includes(x)).map((x) => x.label);
const PAGES = 'Search pages, operations, models, agents...';
const ANA = 'ana@example.com';

// Root prints what the shell gives a page's header as its first breadcrumb.
function Root() {
  const h = useContext(HeaderRoot);
  return (
    <>
      <p data-testid="root">{h?.root ? `${h.root.label} ${h.root.href}` : 'none'}</p>
      <p data-testid="project">{h?.project ? `${h.project.label} ${h.project.href}` : 'none'}</p>
    </>
  );
}

// objects answers a kind's list with objects of these names.
const objects = (kind: string, names: string[]): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/objects/${kind}`, reply: () => ({ body: names.map((name) => ({ kind, name, version: 1, spec: {} })) }),
});
// keys answers the key list: one agent, one plain key, one revoked agent.
const keys: FixtureRoute = {
  method: 'GET', path: '/admin/v1/keys',
  reply: () => ({ body: [{ name: 'support-bot', role: 'read' }, { name: 'ci-deploy', role: 'call' }, { name: 'old-bot', role: 'read', revoked_at: '2026-11-01T00:00:00Z' }] }),
};
// views answers the saved views: one dashboard of the project's, and a view of another page.
const views: FixtureRoute = {
  method: 'GET', path: '/admin/v1/views',
  reply: () => ({ body: { views: [{ name: 'support-costs', owner: '', page: 'dashboard', query: {} }, { name: 'slow-calls', owner: '', page: 'calls', query: {} }] } }),
};
const alerts: FixtureRoute = { method: 'GET', path: '/admin/v1/alerts', reply: () => ({ body: { alerts: [{ name: 'support-errors' }] } }) };
const LISTS = [
  objects('operation', ['support.reply', 'support.classify']), objects('model', ['large-1']), objects('vendor', ['fake-a']), objects('prompt', ['support/reply']),
  objects('budget', ['support']), keys, views, alerts,
];
const asReader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};

// row is the palette's row with this name and this word beside it, each read from its own part of the row.
const row = (name: string, hint: string) => screen.getAllByRole('option').find((o) => o.querySelector('span')?.textContent === name && o.querySelector('small')?.textContent === hint);

// groups are the open palette's groups, and labels their names in order.
const groups = () => within(screen.getByRole('listbox', { name: 'Results' })).getAllByRole('group');
const labels = () => groups().map((g) => g.firstElementChild!.textContent);
// listed is the row with this name under this group's heading, and wordOf the word at a row's right end, if any.
const listed = (group: string, name: string) => groups().filter((g) => g.firstElementChild!.textContent === group)
  .flatMap((g) => within(g).getAllByRole('option')).find((o) => o.querySelector('span')?.textContent === name);
const wordOf = (option: HTMLElement | undefined) => option?.querySelector('small')?.textContent;

// onPhone makes the window a phone's width for the test: the shell asks matchMedia, which jsdom has none of.
function onPhone() {
  vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener: () => undefined, removeEventListener: () => undefined })));
}

// Viewed is a page that reports itself as a header with breadcrumbs does.
function Viewed() {
  const h = useContext(HeaderRoot);
  useEffect(() => h?.viewed?.({ href: '#/operations/support.reply', label: 'support.reply' }), [h]);
  return null;
}

describe('shell', () => {
  afterEach(() => {
    found.screen = undefined;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('lists the project, Search, the sections in three groups, and the person', async () => {
    renderWithApp();
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(names(nav, 'link')).toEqual(['Home', 'Inbox', 'Agents', 'Operations', 'Models', 'Calls', 'Monitoring', 'Evals', 'Spend']);
    // A divider sits where the group changes: after Inbox and after Models.
    expect([...nav.children].map((el) => (el.tagName === 'HR' ? '|' : el.textContent))).toEqual([
      'Home', 'Inbox', '|', 'Agents', 'Operations', 'Models', '|', 'Calls', 'Monitoring', 'Evals', 'Spend',
    ]);
    expect(within(nav).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
    expect(within(nav).getByRole('link', { name: 'Agents' }).getAttribute('href')).toBe('#/agents');
    expect(within(nav).getByRole('link', { name: 'Monitoring' }).getAttribute('href')).toBe('#/dashboards');
    const side = screen.getByRole('complementary');
    expect(within(side).getByRole('button', { name: 'Project demo' }).textContent).toBe('bobr/demo');
    expect(within(side).getByRole('button', { name: 'Search' })).toBeTruthy();
    expect(within(side).getByRole('link', { name: 'Settings' }).getAttribute('href')).toBe('#/settings');
    expect(within(side).getByText('ana@example.com')).toBeTruthy();
    expect(within(side).getByText('Admin')).toBeTruthy();
    expect(within(side).getByText('AN')).toBeTruthy();
    // The person's row is the account button alone, so the name has the row's width: the theme is in its menu.
    const account = within(side).getByRole('button', { name: 'Account' });
    expect([...account.parentElement!.children]).toEqual([account]);
    expect(within(side).queryByRole('group', { name: 'Theme' })).toBeNull();
  });

  it('opens the project menu, which names the project and copies its name', async () => {
    const { user } = renderWithApp();
    const side = await screen.findByRole('complementary');
    const button = within(side).getByRole('button', { name: 'Project demo' });
    expect(button.getAttribute('aria-expanded')).toBe('false');
    await user.click(button);
    expect(button.getAttribute('aria-expanded')).toBe('true');
    const menu = screen.getByRole('menu', { name: 'Project' });
    expect(within(menu).getByText('demo')).toBeTruthy();
    expect(within(menu).getByText('This project')).toBeTruthy();
    await user.click(within(menu).getByRole('menuitem', { name: 'Copy project name' }));
    expect(await navigator.clipboard.readText()).toBe('demo');
    expect(await screen.findByText('Copied the project name.')).toBeTruthy();
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
    // Escape closes it too, and the focus goes back to the button.
    await user.click(button);
    screen.getByRole('menuitem', { name: 'Copy project name' }).focus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it('copies the project name by a field nobody sees where the browser gives the page no clipboard, as on plain http', async () => {
    const { user } = renderWithApp();
    const own = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const exec = (document as { execCommand?: unknown }).execCommand;
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    const copied: string[] = [];
    (document as { execCommand?: unknown }).execCommand = vi.fn(() => {
      copied.push((document.activeElement as HTMLTextAreaElement).value);
      return true;
    });
    try {
      const button = within(await screen.findByRole('complementary')).getByRole('button', { name: 'Project demo' });
      await user.click(button);
      await user.click(within(screen.getByRole('menu', { name: 'Project' })).getByRole('menuitem', { name: 'Copy project name' }));
      expect(copied).toEqual(['demo']);
      expect(await screen.findByText('Copied the project name.')).toBeTruthy();
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(button);
    } finally {
      if (own) Object.defineProperty(navigator, 'clipboard', own);
      else delete (navigator as { clipboard?: unknown }).clipboard;
      (document as { execCommand?: unknown }).execCommand = exec;
    }
  });

  it('opens the palette from Search and from Ctrl+K, and a picked page opens', async () => {
    const { user } = renderWithApp();
    const side = await screen.findByRole('complementary');
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    await user.type(await screen.findByPlaceholderText(PAGES), 'Vendors');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/vendors'));
    await waitFor(() => expect(screen.queryByPlaceholderText(PAGES)).toBeNull());
    await user.keyboard('{Control>}k{/Control}');
    expect(await screen.findByPlaceholderText(PAGES)).toBeTruthy();
    await user.keyboard('{Control>}k{/Control}');
    await waitFor(() => expect(screen.queryByPlaceholderText(PAGES)).toBeNull());
  });

  it('reads the lists only once the palette is open, and opens an operation by its name', async () => {
    const { calls, user } = renderWithApp({ routes: LISTS });
    const side = await screen.findByRole('complementary');
    const lists = () => calls.map((c) => c.path).filter((p) => p.startsWith('/admin/v1/objects/') || ['/admin/v1/keys', '/admin/v1/views', '/admin/v1/alerts'].includes(p)).sort();
    expect(lists()).toEqual([]);
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    const box = await screen.findByPlaceholderText(PAGES);
    await waitFor(() => expect(lists()).toEqual([
      '/admin/v1/alerts', '/admin/v1/keys', '/admin/v1/objects/budget', '/admin/v1/objects/model', '/admin/v1/objects/operation', '/admin/v1/objects/prompt',
      '/admin/v1/objects/vendor', '/admin/v1/views',
    ]));
    // An agent is a key that is not a plain call key and is not revoked.
    expect(await screen.findByText('support-bot')).toBeTruthy();
    // A row says what it is, never a label that wants a number.
    expect(screen.queryByText('Calls this month')).toBeNull();
    // An agent's line opens its page.
    expect(listed('Agents', 'support-bot')!.getAttribute('href')).toBe('#/agents/support-bot');
    // Its group's heading says what a row is: the row does not say it again at its right end.
    expect(['Agents', 'Operations', 'Models'].map((g, i) => wordOf(listed(g, ['support-bot', 'support.reply', 'large-1'][i])))).toEqual([undefined, undefined, undefined]);
    expect(listed('Operations', 'support.reply')).toBeTruthy();
    expect(listed('Models', 'large-1')).toBeTruthy();
    // A prompt and a budget are listed by name too.
    expect(await screen.findByText('support/reply')).toBeTruthy();
    expect(await screen.findByText('support')).toBeTruthy(); // the budget; "Budgets" alone would also be the Spend tab's line
    expect(screen.queryByText('ci-deploy')).toBeNull();
    expect(screen.queryByText('old-bot')).toBeNull();
    // The groups stand in their order, and nothing was viewed yet.
    expect(labels()).toEqual(['Pages', 'Operations', 'Models', 'Vendors', 'Agents', 'Prompts', 'Dashboards', 'Alerts', 'Budgets']);
    // A page's row still names the section it is in, which its heading, Pages, does not.
    expect(wordOf(listed('Pages', 'Alerts'))).toBe('Monitoring');
    await user.type(box, 'support.cl');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/operations/support.classify'));
    expect(recent('demo', ANA)[0]).toMatchObject({ href: '#/operations/support.classify', label: 'support.classify', kind: 'Operation' });
    expect(recent('demo')).toEqual([]);
    // The next time it opens, the picked operation is first under Recently viewed.
    await user.keyboard('{Control>}k{/Control}');
    await screen.findByPlaceholderText(PAGES);
    expect(labels()[0]).toBe('Recently viewed');
    expect(within(groups()[0]).getAllByRole('option')[0].getAttribute('href')).toBe('#/operations/support.classify');
  });

  it('finds a dashboard and an alert by name, and keeps the kind of the one picked', async () => {
    const { user } = renderWithApp({ routes: LISTS });
    await user.click(within(await screen.findByRole('complementary')).getByRole('button', { name: 'Search' }));
    const box = await screen.findByPlaceholderText(PAGES);
    await user.type(box, 'support');
    // "support" finds the project's dashboard Support costs, and the alert, beside the operations and the agent.
    await waitFor(() => expect(listed('Dashboards', 'Support costs')!.getAttribute('href')).toBe('#/dashboards/support-costs'));
    await waitFor(() => expect(listed('Alerts', 'support-errors')!.getAttribute('href')).toBe('#/alerts/support-errors'));
    expect(listed('Budgets', 'support')).toBeTruthy();
    expect([wordOf(listed('Dashboards', 'Support costs')), wordOf(listed('Alerts', 'support-errors')), wordOf(listed('Budgets', 'support'))]).toEqual([undefined, undefined, undefined]);
    // bobr's own dashboards are found by their names too.
    await user.clear(box);
    await user.type(box, 'latency');
    expect(listed('Dashboards', 'Latency')!.getAttribute('href')).toBe('#/dashboards/latency');
    await user.clear(box);
    await user.type(box, 'support costs');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/dashboards/support-costs'));
    // Under Recently viewed, where the heading does not say it, the row says what it is.
    expect(recent('demo', ANA)[0]).toMatchObject({ href: '#/dashboards/support-costs', label: 'Support costs', kind: 'Dashboard' });
    await user.keyboard('{Control>}k{/Control}');
    await screen.findByPlaceholderText(PAGES);
    expect(wordOf(listed('Recently viewed', 'Support costs'))).toBe('Dashboard');
  });

  it('reads the lists again the next time the palette opens', async () => {
    const { calls, user } = renderWithApp({ routes: LISTS });
    const side = await screen.findByRole('complementary');
    const reads = () => calls.filter((c) => c.path === '/admin/v1/objects/operation').length;
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText(PAGES);
    await waitFor(() => expect(reads()).toBe(1));
    await user.keyboard('{Control>}k{/Control}');
    await waitFor(() => expect(screen.queryByPlaceholderText(PAGES)).toBeNull());
    await user.keyboard('{Control>}k{/Control}');
    await waitFor(() => expect(reads()).toBe(2));
  });

  it('leaves the agents out for a role that cannot list keys', async () => {
    const { calls, user } = renderWithApp({ routes: [asReader, ...LISTS] });
    const side = await screen.findByRole('complementary');
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText('Search pages, operations, models...');
    expect(await screen.findByText('support.reply')).toBeTruthy();
    expect(calls.some((c) => c.path === '/admin/v1/keys')).toBe(false);
    expect(screen.queryByText('support-bot')).toBeNull();
  });

  it('shows no group for a list that cannot be read', async () => {
    const refused: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'no' } } }) };
    const { user } = renderWithApp({ routes: [refused, ...LISTS] });
    await user.click(within(await screen.findByRole('complementary')).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText(PAGES);
    expect(await screen.findByText('support')).toBeTruthy();
    await waitFor(() => expect(labels()).toEqual(['Pages', 'Operations', 'Models', 'Agents', 'Prompts', 'Dashboards', 'Alerts', 'Budgets']));
  });

  it('keeps what a page reports as viewed, and the palette lists it under Recently viewed', async () => {
    found.screen = { path: 'operations', render: () => <Viewed /> };
    const { user } = renderWithApp({ hash: '#/operations/support.reply' });
    await waitFor(() => expect(recent('demo', ANA)[0]).toMatchObject({ href: '#/operations/support.reply', label: 'support.reply' }));
    await user.click(within(await screen.findByRole('complementary')).getByRole('button', { name: 'Search' }));
    await screen.findByPlaceholderText(PAGES);
    expect(await screen.findByText('Recently viewed')).toBeTruthy();
    // The page told no kind: its address does.
    expect(row('support.reply', 'Operation')).toBeTruthy();
  });

  it('moves a recently viewed page to the new address and name when its object is renamed from its page', async () => {
    // The page reports itself as an object's header does, under the name its address has.
    function Named() {
      const h = useContext(HeaderRoot);
      const name = decodeURIComponent(location.hash.split('/')[2] ?? '');
      useEffect(() => h?.viewed?.({ href: location.hash, label: name }), [h, name]);
      return <p>{name}</p>;
    }
    found.screen = { path: 'operations', render: () => <Named /> };
    renderWithApp({ hash: '#/operations/support.classify' });
    await waitFor(() => expect(recent('demo', ANA).map((r) => r.href)).toEqual(['#/operations/support.classify']));
    act(() => {
      location.hash = '#/operations/support.reply';
    });
    await waitFor(() => expect(recent('demo', ANA).map((r) => r.href)).toEqual(['#/operations/support.reply', '#/operations/support.classify']));
    // The rename's page sends itself to the new name, in place of the old address, and says it is a rename.
    act(() => replaceHash('#/operations/support.answer', { renamed: true }));
    await screen.findByText('support.answer');
    await waitFor(() => expect(recent('demo', ANA).map((r) => [r.href, r.label])).toEqual([
      ['#/operations/support.answer', 'support.answer'], ['#/operations/support.classify', 'support.classify'],
    ]));
  });

  it('leaves a recently viewed page where it is when its address is replaced by another object\'s: a peek stepping to the next alert renames nothing', async () => {
    function Named() {
      const h = useContext(HeaderRoot);
      const name = decodeURIComponent(location.hash.split('/')[2] ?? '');
      useEffect(() => h?.viewed?.({ href: location.hash, label: name }), [h, name]);
      return <p>{name}</p>;
    }
    found.screen = { path: 'alerts', render: () => <Named /> };
    renderWithApp({ hash: '#/alerts/cost-spike' });
    await waitFor(() => expect(recent('demo', ANA).map((r) => r.href)).toEqual(['#/alerts/cost-spike']));
    // Next, in the peek: the address is replaced, one word from the old one, and names another alert.
    act(() => replaceHash('#/alerts/support-errors'));
    await screen.findByText('support-errors');
    await waitFor(() => expect(recent('demo', ANA).map((r) => [r.href, r.label])).toEqual([
      ['#/alerts/support-errors', 'support-errors'], ['#/alerts/cost-spike', 'cost-spike'],
    ]));
  });

  it('drops a page whose empty state is marked gone, whatever words it says it in, and not one whose empty state is not', async () => {
    const page = { state: 'there' as 'there' | 'empty' | 'gone' };
    function Maybe() {
      const h = useContext(HeaderRoot);
      const [, draw] = useState(0);
      const at = location.hash;
      // The header of a page that is not there still reports itself, under the name it has then.
      useEffect(() => h?.viewed?.({ href: at, label: page.state === 'gone' ? 'Trace not found' : 'invoke_agent support-bot' }));
      const to = (state: typeof page.state) => () => {
        page.state = state;
        draw((n) => n + 1);
      };
      return (
        <>
          {/* The buttons are the page's header: its own state stands under it, in place of its body (./gone.ts). */}
          <header className="hdr">
            <button type="button" onClick={to('empty')}>Empty</button>
            <button type="button" onClick={to('gone')}>Gone</button>
          </header>
          {page.state === 'empty' && <EmptyState title="No steps yet" />}
          {page.state === 'gone' && <EmptyState gone title="This trace is not stored." />}
        </>
      );
    }
    found.screen = { path: 'traces', render: () => <Maybe /> };
    const { user } = renderWithApp({ hash: '#/traces/t/4bf92f3577b34da6a3ce000000000017' });
    const kept = () => recent('demo', ANA).map((r) => [r.href, r.label]);
    await waitFor(() => expect(kept()).toEqual([['#/traces/t/4bf92f3577b34da6a3ce000000000017', 'invoke_agent support-bot']]));
    // An object that is there and has nothing yet stays a viewed page.
    await user.click(screen.getByRole('button', { name: 'Empty' }));
    await screen.findByText('No steps yet');
    await act(async () => {});
    expect(kept()).toHaveLength(1);
    // The page says its object is not there: the row goes, under whatever name it was kept, and stays out.
    await user.click(screen.getByRole('button', { name: 'Gone' }));
    await screen.findByText('This trace is not stored.');
    await waitFor(() => expect(kept()).toEqual([]));
    act(() => {
      location.hash = '#/traces/t/4bf92f3577b34da6a3ce000000000017?view=tree';
    });
    await act(async () => {});
    expect(kept()).toEqual([]);
  });

  it('drops a recently viewed page the first time it answers that no such object is there, and does not keep it again', async () => {
    const page = { gone: false };
    function Maybe() {
      const h = useContext(HeaderRoot);
      const [, draw] = useState(0);
      const at = location.hash;
      useEffect(() => h?.viewed?.({ href: at, label: decodeURIComponent(at.split(/[/?]/)[2]) }), [h, at]);
      return page.gone
        ? <EmptyState gone title="No operation named support.reply." />
        : <button type="button" onClick={() => { page.gone = true; draw((n) => n + 1); }}>Read</button>;
    }
    found.screen = { path: 'operations', render: () => <Maybe /> };
    const { user } = renderWithApp({ hash: '#/operations/support.reply' });
    await waitFor(() => expect(recent('demo', ANA).map((r) => r.href)).toEqual(['#/operations/support.reply']));
    // The page reads its lists, and the object is not in them.
    await user.click(await screen.findByRole('button', { name: 'Read' }));
    await screen.findByText('No operation named support.reply.');
    await waitFor(() => expect(recent('demo', ANA)).toEqual([]));
    // Its header reports again (a new draw): the page stays out.
    act(() => {
      location.hash = '#/operations/support.reply?tab=route';
    });
    await screen.findByText('No operation named support.reply.');
    await act(async () => {});
    expect(recent('demo', ANA)).toEqual([]);
    // A list that says "No operations match" is not such a page, and neither is an object's page that is there.
    page.gone = false;
    act(() => {
      location.hash = '#/operations/support.classify';
    });
    await screen.findByRole('button', { name: 'Read' });
    await waitFor(() => expect(recent('demo', ANA).map((r) => r.href)).toEqual(['#/operations/support.classify']));
  });

  it("drops a page whose own read answers the server's 404, and keeps one that shows another error, a card's 404 or only says a name is not there", async () => {
    const page = { error: undefined as unknown, own: false, words: false };
    function Maybe() {
      const h = useContext(HeaderRoot);
      const [, draw] = useState(0);
      const at = location.hash;
      useEffect(() => h?.viewed?.({ href: at, label: decodeURIComponent(at.split(/[/?]/)[2]) }));
      const to = (error: unknown, own = false, words = false) => () => {
        page.error = error;
        page.own = own;
        page.words = words;
        draw((n) => n + 1);
      };
      return (
        <>
          <header className="hdr">
            <button type="button" onClick={to(new ApiError(500, 'internal', 'the store is down'), true)}>Fail</button>
            <button type="button" onClick={to(new ApiError(404, 'not_found', 'no session s-1'), true)}>Miss</button>
            <button type="button" onClick={to(new ApiError(404, 'not_found', 'no such query'))}>Card</button>
            <button type="button" onClick={to(undefined, false, true)}>Words</button>
          </header>
          {/* The page's first card is the first thing under its header: a read of something else that found nothing. */}
          {page.error !== undefined && !page.own && <div className="card"><ErrorState className="sm" error={page.error} onRetry={() => undefined} /></div>}
          {page.error !== undefined && page.own && <ErrorState own error={page.error} onRetry={() => undefined} />}
          {/* The words alone are no mark: the shell reads the mark, never a page's sentence. */}
          {page.words && <EmptyState title="No session named s-1" />}
          {page.error !== undefined && !page.own && <div className="card"><p>Traces of the session</p></div>}
        </>
      );
    }
    found.screen = { path: 'sessions', render: () => <Maybe /> };
    const { user } = renderWithApp({ hash: '#/sessions/s-1' });
    const kept = () => recent('demo', ANA).map((r) => r.href);
    await waitFor(() => expect(kept()).toEqual(['#/sessions/s-1']));
    // A request that failed says nothing about the session: the page stays.
    await user.click(screen.getByRole('button', { name: 'Fail' }));
    await screen.findByText('the store is down');
    await act(async () => {});
    expect(kept()).toEqual(['#/sessions/s-1']);
    await user.click(screen.getByRole('button', { name: 'Words' }));
    await screen.findByText('No session named s-1');
    await act(async () => {});
    expect(kept()).toEqual(['#/sessions/s-1']);
    // A 404 in the page's first card, with nothing of the page before it but the header: the session is there.
    await user.click(screen.getByRole('button', { name: 'Card' }));
    await screen.findByText('no such query');
    await act(async () => {});
    expect(kept()).toEqual(['#/sessions/s-1']);
    // The server's 404 to the read of the session itself: there is no such session, so its page goes and stays out.
    await user.click(screen.getByRole('button', { name: 'Miss' }));
    await screen.findByText('no session s-1');
    await waitFor(() => expect(kept()).toEqual([]));
    act(() => {
      location.hash = '#/sessions/s-1?tab=traces';
    });
    await screen.findByText('no session s-1');
    await act(async () => {});
    expect(kept()).toEqual([]);
  });

  it('keeps a page that answered 404 once it loads, under the name its header reported, with no new report', async () => {
    const page = { error: undefined as unknown };
    const reports: string[] = [];
    function Maybe() {
      const h = useContext(HeaderRoot);
      const [, draw] = useState(0);
      const at = location.hash;
      // As a header does: one report for a label, none when the page draws again under the same one.
      useEffect(() => {
        reports.push(at);
        h?.viewed?.({ href: at, label: 'support.reply' });
      }, [h, at]);
      const to = (error: unknown) => () => {
        page.error = error;
        draw((n) => n + 1);
      };
      return (
        <>
          <header className="hdr"><button type="button" onClick={to(new ApiError(404, 'not_found', 'no operation support.reply'))}>Miss</button></header>
          {page.error !== undefined ? <ErrorState own error={page.error} onRetry={to(undefined)} /> : <p>Route of support.reply</p>}
        </>
      );
    }
    found.screen = { path: 'operations', render: () => <Maybe /> };
    const { user } = renderWithApp({ hash: '#/operations/support.reply' });
    const kept = () => recent('demo', ANA).map((r) => [r.href, r.label]);
    await waitFor(() => expect(kept()).toEqual([['#/operations/support.reply', 'support.reply']]));
    // The object was made elsewhere a moment ago and this read did not find it yet.
    await user.click(screen.getByRole('button', { name: 'Miss' }));
    await screen.findByText('no operation support.reply');
    await waitFor(() => expect(kept()).toEqual([]));
    // Try again finds it: the page is there, so it is a page to come back to.
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await screen.findByText('Route of support.reply');
    await waitFor(() => expect(kept()).toEqual([['#/operations/support.reply', 'support.reply']]));
    expect(reports).toEqual(['#/operations/support.reply']);
  });

  it("gives a page's header its section as the first breadcrumb, and none outside a section", async () => {
    found.screen = { path: 'prompts', render: () => <Root /> };
    renderWithApp({ hash: '#/prompts/support' });
    expect((await screen.findByTestId('root')).textContent).toBe('Operations #/operations');
    // Before it stands the project, which opens the first page of the sidebar.
    expect(screen.getByTestId('project').textContent).toBe('demo #/home');
    found.screen = { path: 'nowhere', render: () => <Root /> };
    act(() => {
      location.hash = '#/nowhere';
    });
    await waitFor(() => expect(screen.getByTestId('root').textContent).toBe('none'));
    expect(screen.getByTestId('project').textContent).toBe('demo #/home');
  });

  it('lists the bar entries on the phone bar, and More opens the others, Settings, the theme and Sign out', async () => {
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    expect([...names(bar, 'link'), ...names(bar, 'button')]).toEqual([...barLabels, 'More']);
    expect(barLabels).toEqual(['Home', 'Inbox', 'Calls', 'Agents']);
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const sheet = screen.getByRole('dialog', { name: 'More' });
    expect(names(sheet, 'link')).toEqual([...moreLabels, 'Settings']);
    expect(within(sheet).getByRole('group', { name: 'Theme' })).toBeTruthy();
    expect(within(sheet).getByRole('button', { name: 'Sign out' })).toBeTruthy();
  });

  it('marks the open section in the More sheet, and none while a section of the bar is open', async () => {
    const { user } = renderWithApp({ hash: '#/alerts' });
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const current = () => within(screen.getByRole('dialog', { name: 'More' })).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page');
    // Alerts is a tab of Monitoring, which is in the sheet: its row says where the person is.
    expect(current().map((a) => a.textContent)).toEqual(['Monitoring']);
    expect(current()[0].className).toBe('on');
    // A section on the bar is marked there, and no row of the sheet is.
    act(() => navigate('#/calls'));
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    expect(current()).toEqual([]);
  });

  it('puts Search first in the More sheet, and it opens the palette', async () => {
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const sheet = screen.getByRole('dialog', { name: 'More' });
    const search = within(sheet).getByRole('button', { name: 'Search' });
    expect(search.parentElement!.firstElementChild).toBe(search);
    await user.click(search);
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeNull();
    expect(await screen.findByPlaceholderText(PAGES)).toBeTruthy();
  });

  it('closes the More sheet on Escape and puts the focus back on More', async () => {
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    const more = within(bar).getByRole('button', { name: 'More' });
    await user.click(more);
    const sheet = screen.getByRole('dialog', { name: 'More' });
    within(sheet).getByRole('link', { name: 'Settings' }).focus(); // the focus is in the sheet, not on More
    expect(document.activeElement).not.toBe(more);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeNull();
    expect(more.getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(more);
    // A key other than Escape leaves an open sheet open.
    await user.click(more);
    await user.keyboard('{ArrowDown}');
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeTruthy();
  });

  it('closes the More sheet when Ctrl+K opens the palette over it, so Escape closes the palette and More has the focus', async () => {
    onPhone();
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    const more = within(bar).getByRole('button', { name: 'More' });
    await user.click(more);
    expect(screen.getByRole('dialog', { name: 'More' })).toBeTruthy();
    await user.keyboard('{Control>}k{/Control}');
    const field = await screen.findByRole('combobox', { name: 'Search' });
    // One thing is open: the palette. The sheet under it would hear Escape first and take the focus out of the field.
    expect(screen.queryByRole('dialog', { name: 'More' })).toBeNull();
    expect(more.getAttribute('aria-expanded')).toBe('false');
    expect(document.activeElement).toBe(field);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('combobox', { name: 'Search' })).toBeNull());
    expect(document.activeElement).toBe(more);
  });

  it('follows the device once signed in, with no theme switch on the page', async () => {
    // The device's setting, and a window wider than a phone.
    const device = { light: false, listeners: new Set<() => void>() };
    vi.stubGlobal('matchMedia', vi.fn((query: string) => {
      const theme = query === '(prefers-color-scheme: light)';
      return {
        get matches() {
          return theme && device.light;
        },
        addEventListener: (_: string, fn: () => void) => theme && device.listeners.add(fn),
        removeEventListener: (_: string, fn: () => void) => theme && device.listeners.delete(fn),
      };
    }));
    renderWithApp();
    await screen.findByRole('complementary');
    // Neither the account menu nor the More sheet is open: nothing on the page shows the theme.
    expect(screen.queryByRole('menu')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Theme' })).toBeNull();
    expect(document.documentElement.classList.contains('light')).toBe(false);
    // The app listens to the device from an effect, which runs a moment after the page is drawn.
    await waitFor(() => expect(device.listeners.size).toBeGreaterThan(0));
    device.light = true;
    act(() => device.listeners.forEach((fn) => fn()));
    expect(document.documentElement.classList.contains('light')).toBe(true);
    device.light = false;
    act(() => device.listeners.forEach((fn) => fn()));
    expect([...document.documentElement.classList]).toEqual(['dark']);
  });

  it('scrolls only the More list, fading its foot while more is below, under a pinned theme and Sign out', async () => {
    // jsdom lays nothing out: every element says it is 600px tall with 400px showing.
    vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(600);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(400);
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const sheet = screen.getByRole('dialog', { name: 'More' });
    const list = within(sheet).getByRole('link', { name: 'Settings' }).parentElement!;
    expect(list).not.toBe(sheet);
    expect(list.contains(within(sheet).getByRole('group', { name: 'Theme' }))).toBe(false);
    expect(list.contains(within(sheet).getByRole('button', { name: 'Sign out' }))).toBe(false);
    expect(list.classList.contains('fade')).toBe(true);
    Object.defineProperty(list, 'scrollTop', { configurable: true, value: 200 });
    fireEvent.scroll(list);
    expect(list.classList.contains('fade')).toBe(false);
  });

  it('shows "Not in this build yet" for a section with no screen', async () => {
    renderWithApp({ hash: '#/models' });
    const empty = (await screen.findByText('Not in this build yet')).closest('.empty') as HTMLElement;
    // The kit's empty state: an icon, a sentence, and one filled button home.
    expect(empty.querySelector('.empty-i svg')).not.toBeNull();
    expect(within(empty).getByText('This build of bobr does not draw this page yet.')).toBeTruthy();
    expect(within(empty).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([['Go to Home', '#/home', 'btn pri']]);
    expect(screen.getByRole('heading', { name: 'Models' })).toBeTruthy();
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
  });

  it('lights the section of a tab, and the tab', async () => {
    renderWithApp({ hash: '#/vendors' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
    // The strip is the page's, drawn after the sidebar: it is waited for. A tab's label is its first text, whether
    // or not its number has come after it ("Vendors 3").
    const strip = await screen.findByRole('navigation', { name: 'Models' });
    const header = strip.closest('header.hdr') as HTMLElement;
    expect(within(header).getByRole('heading', { name: 'Models' })).toBeTruthy();
    const tabs = within(strip).getAllByRole('link');
    expect(tabs.map(tabLabel)).toEqual(['Models', 'Vendors', 'Catalog', 'Families', 'Review']);
    expect(tabs.filter((a) => a.getAttribute('aria-current') === 'page').map(tabLabel)).toEqual(['Vendors']);
  });

  it('lights Monitoring for Alerts', async () => {
    renderWithApp({ hash: '#/alerts' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Monitoring' }).getAttribute('aria-current')).toBe('page');
    const strip = await screen.findByRole('navigation', { name: 'Monitoring' });
    expect(within(strip).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map(tabLabel)).toEqual(['Alerts']);
  });

  it("lights the tab a screen's nav answers for the address, when nav is a function of the route", async () => {
    // A sheet with an address of its own stands over the page it names, and that page's tab stays lit.
    found.screen = { path: 'probe', nav: (route) => route.query.get('over') ?? 'calls', render: () => <p>The sheet</p> };
    renderWithApp({ hash: '#/probe?over=vendors' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    const lit = () => within(nav).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent);
    expect(lit()).toEqual(['Models']);
    act(() => navigate('#/probe'));
    await waitFor(() => expect(lit()).toEqual(['Calls']));
    // The palette's row for the address has the same section.
    expect(navOf(found.screen, parseHash('#/probe?over=budgets'))).toBe('budgets');
    expect(navOf({ path: 'budget', nav: 'budgets', render: () => null }, parseHash('#/budget/support'))).toBe('budgets');
    expect(navOf({ path: 'spend', render: () => null }, parseHash('#/spend'))).toBe('spend');
  });

  it('keeps the page a screen draws itself over as it is: the page is not drawn anew when the address changes over it', async () => {
    const drawn = { times: 0 };
    function Page() {
      useEffect(() => {
        drawn.times++;
      }, []);
      return <p>The page</p>;
    }
    // One screen for both addresses: #/probe is the page, and #/sheet a sheet that draws itself over it.
    found.screen = { path: 'probe', over: (route) => (route.path === 'sheet' ? 'probe' : undefined), render: () => <Page /> };
    renderWithApp({ hash: '#/probe' });
    const page = await screen.findByText('The page');
    // The text is on the page before React has run the page's effect, which is what counts a draw.
    await waitFor(() => expect(drawn.times).toBe(1));
    act(() => navigate('#/sheet'));
    await waitFor(() => expect(location.hash).toBe('#/sheet'));
    await act(async () => {});
    expect([drawn.times, screen.getByText('The page')]).toEqual([1, page]);
    // Any other address is a page of its own, drawn anew.
    act(() => navigate('#/other'));
    await waitFor(() => expect(drawn.times).toBe(2));
    expect(screen.getByText('The page')).not.toBe(page);
  });

  it('opens Settings as a page of its own: its menu takes the place of the sidebar and of the phone bar', async () => {
    renderWithApp();
    await screen.findByRole('navigation', { name: 'Sections' });
    act(() => {
      location.hash = '#/channels';
    });
    const menu = await screen.findByRole('navigation', { name: 'Settings' });
    // The app's sidebar, its Search entry, the person and the phone bar are gone while Settings is open.
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
    expect(screen.queryByRole('navigation', { name: 'Sections on phone' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Search' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Account' })).toBeNull();
    // The menu: seven pages under four headings, the open one lit.
    expect(within(menu).getAllByRole('group').map((g) => [g.getAttribute('aria-label'), within(g).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])])).toEqual([
      ['Project', [['General', '#/settings'], ['Upstream changes', '#/upstream'], ['Export', '#/export'], ['History', '#/history']]],
      ['Access', [['Members and roles', '#/access']]],
      ['Notifications', [['Channels', '#/channels']]],
      ['Integrations', [['Observability', '#/observability']]],
    ]);
    expect(within(menu).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent)).toEqual(['Channels']);
    // The page's header names the page under the project and "Settings", with no row of tabs.
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('heading', { level: 1, name: 'Channels' })).toBeTruthy();
    const crumbs = within(header).getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).getAllByRole('link').map((a) => a.textContent)).toEqual(['demo', 'Settings']);
    expect(within(crumbs).getByRole('link', { name: 'Settings' }).getAttribute('href')).toBe('#/settings');
    expect(header.querySelector('.tabs')).toBeNull();
    // Ctrl+K still opens the palette.
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    expect(await screen.findByPlaceholderText(PAGES)).toBeTruthy();
  });

  it('goes back from Settings to the last page outside it, with its query', async () => {
    const { user } = renderWithApp({ hash: '#/vendors?state=failing' });
    const side = await screen.findByRole('complementary');
    await user.click(within(side).getByRole('link', { name: 'Settings' }));
    const menu = await screen.findByRole('navigation', { name: 'Settings' });
    const back = () => within(screen.getByRole('complementary')).getByRole('link', { name: 'Back to app' });
    expect(back().getAttribute('href')).toBe('#/vendors?state=failing');
    // Moving inside Settings keeps it, and so would a reload: it is in the tab's own storage.
    await user.click(within(menu).getByRole('link', { name: 'History' }));
    await waitFor(() => expect(location.hash).toBe('#/history'));
    expect(back().getAttribute('href')).toBe('#/vendors?state=failing');
    expect(JSON.parse(sessionStorage.getItem('bobr-back')!)).toEqual({ who: 'demo/ana@example.com', to: '#/vendors?state=failing' });
    await user.click(back());
    await waitFor(() => expect(location.hash).toBe('#/vendors?state=failing'));
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page');
    expect(screen.queryByRole('navigation', { name: 'Settings' })).toBeNull();
  });

  it('opens the landing page from Back to app when no page was kept for this person', async () => {
    renderWithApp({ hash: '#/access' });
    // Kept by someone else who used this browser tab.
    sessionStorage.setItem('bobr-back', JSON.stringify({ who: 'demo/bo@example.com', to: '#/models/large-1' }));
    const side = await screen.findByRole('complementary');
    expect(within(side).getByRole('link', { name: 'Back to app' }).getAttribute('href')).toBe('#/');
  });

  it('draws the Settings menu as a picker for the phone, which opens the picked page', async () => {
    const { user } = renderWithApp({ hash: '#/observability/ingest?x=1' });
    const pick = await screen.findByRole('combobox', { name: 'Settings section' }) as HTMLSelectElement;
    expect(pick.value).toBe('observability');
    expect(within(pick.parentElement!).getByRole('link', { name: 'Back to app' }).getAttribute('href')).toBe('#/');
    await user.selectOptions(pick, 'history');
    await waitFor(() => expect(location.hash).toBe('#/history'));
    await waitFor(() => expect((screen.getByRole('combobox', { name: 'Settings section' }) as HTMLSelectElement).value).toBe('history'));
  });

  it('sends an old address to its new place', async () => {
    renderWithApp({ hash: '#/observability/channels?from=mail' });
    const menu = await screen.findByRole('navigation', { name: 'Settings' });
    await waitFor(() => expect(window.location.hash).toBe('#/channels?from=mail'));
    await waitFor(() => expect(within(menu).getByRole('link', { name: 'Channels' }).getAttribute('aria-current')).toBe('page'));
  });

  it('puts the new address in place of the old one, so Back goes to the page before', async () => {
    renderWithApp({ hash: '#/models' });
    await screen.findByRole('navigation', { name: 'Sections' });
    act(() => {
      location.hash = '#/observability/channels';
    });
    await waitFor(() => expect(location.hash).toBe('#/channels'));
    // Settings opens with its own menu in place of the sidebar.
    const menu = await screen.findByRole('navigation', { name: 'Settings' });
    await waitFor(() => expect(within(menu).getByRole('link', { name: 'Channels' }).getAttribute('aria-current')).toBe('page'));
    act(() => history.back());
    await waitFor(() => expect(location.hash).toBe('#/models'));
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    await waitFor(() => expect(within(nav).getByRole('link', { name: 'Models' }).getAttribute('aria-current')).toBe('page'));
    // Forward comes back to the new address, never to the old one.
    act(() => history.forward());
    await waitFor(() => expect(location.hash).toBe('#/channels'));
  });

  it('leaves an address that has not moved where it is', async () => {
    renderWithApp({ hash: '#/observability/ingest?x=1' });
    const menu = await screen.findByRole('navigation', { name: 'Settings' });
    expect(within(menu).getByRole('link', { name: 'Observability' }).getAttribute('aria-current')).toBe('page');
    expect(location.hash).toBe('#/observability/ingest?x=1');
  });

  it('shows "Nothing here" for an unknown path: an icon, a sentence and one filled button home', async () => {
    renderWithApp({ hash: '#/nope' });
    const empty = (await screen.findByText('Nothing here')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).not.toBeNull();
    expect(within(empty).getByText('No page has this address. The link may be old, or mistyped.')).toBeTruthy();
    expect(within(empty).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([['Go to Home', '#/home', 'btn pri']]);
    // The header has its icon, as every page's has, and the page's one filled button is the way home.
    expect(document.querySelector('header.hdr svg')).not.toBeNull();
    expect(screen.getByRole('heading', { level: 1, name: 'Not found' })).toBeTruthy();
    expect(document.querySelectorAll('.view .btn.pri')).toHaveLength(1);
  });

  it('shows Home for an empty hash', async () => {
    renderWithApp({ hash: '#' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Home' }).getAttribute('aria-current')).toBe('page');
  });

  it('switches the theme and remembers it', async () => {
    const { user } = renderWithApp({ search: '?theme=dark' });
    // The switch is in the account menu.
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    const menu = screen.getByRole('menu', { name: 'Account' });
    expect(within(menu).getByRole('group', { name: 'Theme' })).toBeTruthy();
    await user.click(within(menu).getByRole('menuitemradio', { name: 'Light theme' }));
    expect(document.documentElement.className).toBe('light');
    expect(localStorage.getItem('bobr-theme')).toBe('light');
    expect(window.location.search).toBe('?theme=light');
    expect(window.location.hash).toBe('#/spend');
    // The menu stays open, so the person sees the theme they picked and can pick the other.
    expect(within(menu).getByRole('menuitemradio', { name: 'Light theme' }).getAttribute('aria-checked')).toBe('true');
    expect(within(menu).getByRole('menuitemradio', { name: 'Dark theme' }).getAttribute('aria-checked')).toBe('false');
  });

  it('signs out from the person menu', async () => {
    const { calls, user } = renderWithApp();
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    const menu = screen.getByRole('menu');
    // A key another tab kept while this server signed in with keys: signing out removes it too.
    localStorage.setItem('bobr-key', 'bobr_other_tab');
    await user.click(within(menu).getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    const logout = calls.find((c) => c.method === 'POST' && c.path === '/auth/logout');
    expect(logout?.headers['Authorization']).toBeUndefined();
    expect(localStorage.getItem('bobr-key')).toBeNull();
  });

  it('forgets the page Back to app opens when the person signs out', async () => {
    const { user } = renderWithApp({ hash: '#/vendors?state=failing' });
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    // The shell kept the page for Back to app, in the tab's own storage.
    expect(JSON.parse(sessionStorage.getItem('bobr-back')!)).toEqual({ who: 'demo/ana@example.com', to: '#/vendors?state=failing' });
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    // The tab stays open: the next person to sign in on it finds no address of the last one's.
    expect(sessionStorage.getItem('bobr-back')).toBeNull();
  });

  it('signs out with a key by forgetting it', async () => {
    const { calls, user } = renderWithApp({ search: '?fixture=key' });
    await user.type(await screen.findByLabelText('API key'), 'bobr_k');
    await user.click(screen.getByRole('button', { name: 'Sign in' }));
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByLabelText('API key')).toBeTruthy();
    expect(sessionStorage.getItem('bobr-key')).toBeNull();
    expect(calls.some((c) => c.path === '/auth/logout')).toBe(false);
  });

  it('returns to the sign-in screen on a later 401', async () => {
    renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/ended', reply: () => ({ status: 401, body: { error: { code: 'unauthorized', message: 'session ended' } } }) }],
    });
    await screen.findByRole('navigation', { name: 'Sections' });
    await act(() => api.get('/admin/v1/ended').catch(() => undefined));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
  });

  // The menus of the sidebar: the project's and the account's.
  const focused = () => document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent;

  it('moves the focus into an opened menu, and walks it with the arrows, Home, End and a typed letter', async () => {
    const { user } = renderWithApp();
    const account = await screen.findByRole('button', { name: 'Account' });
    await user.click(account);
    expect(focused()).toBe('Light theme');
    await user.keyboard('{ArrowDown}');
    expect(focused()).toBe('Dark theme');
    await user.keyboard('{ArrowDown}');
    expect(focused()).toBe('Sign out');
    // Around the ends.
    await user.keyboard('{ArrowDown}');
    expect(focused()).toBe('Light theme');
    await user.keyboard('{ArrowUp}');
    expect(focused()).toBe('Sign out');
    await user.keyboard('{Home}');
    expect(focused()).toBe('Light theme');
    await user.keyboard('{End}');
    expect(focused()).toBe('Sign out');
    await user.keyboard('d');
    expect(focused()).toBe('Dark theme');
    await user.keyboard('s');
    expect(focused()).toBe('Sign out');
    expect(screen.getByRole('menu', { name: 'Account' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(account);
  });

  it('opens a menu from its button with the arrow keys: down on its first line, up on its last', async () => {
    const { user } = renderWithApp();
    const account = await screen.findByRole('button', { name: 'Account' });
    account.focus();
    await user.keyboard('{ArrowUp}');
    expect(screen.getByRole('menu', { name: 'Account' })).toBeTruthy();
    expect(focused()).toBe('Sign out');
    await user.keyboard('{Escape}');
    const project = screen.getByRole('button', { name: 'Project demo' });
    project.focus();
    await user.keyboard('{ArrowDown}');
    expect(screen.getByRole('menu', { name: 'Project' })).toBeTruthy();
    expect(focused()).toBe('Copy project name');
    await user.keyboard('c');
    expect(focused()).toBe('Copy project name');
  });

  it('keeps one menu open: the focus leaving a menu closes it, and so does the other menu', async () => {
    const { user } = renderWithApp();
    const side = await screen.findByRole('complementary');
    await user.click(within(side).getByRole('button', { name: 'Project demo' }));
    expect(screen.getByRole('menu', { name: 'Project' })).toBeTruthy();
    // Tab goes on to Search, and the menu does not stay open behind the focus.
    await user.tab();
    expect(document.activeElement).toBe(within(side).getByRole('button', { name: 'Search' }));
    expect(screen.queryByRole('menu')).toBeNull();
    await user.click(within(side).getByRole('button', { name: 'Project demo' }));
    await user.click(within(side).getByRole('button', { name: 'Account' }));
    expect(screen.getAllByRole('menu').map((m) => m.getAttribute('aria-label'))).toEqual(['Account']);
  });

  it('closes an open menu when the palette opens over it, so Escape leaves nothing open', async () => {
    const { user } = renderWithApp();
    await user.click(await screen.findByRole('button', { name: 'Project demo' }));
    await user.keyboard('{Control>}k{/Control}');
    expect(await screen.findByPlaceholderText(PAGES)).toBeTruthy();
    expect(screen.queryByRole('menu')).toBeNull();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByPlaceholderText(PAGES)).toBeNull());
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('closes a menu on Escape without closing a panel under it', async () => {
    const onKey = vi.fn();
    document.addEventListener('keydown', onKey);
    try {
      const { user } = renderWithApp();
      await user.click(await screen.findByRole('button', { name: 'Account' }));
      await user.keyboard('{Escape}');
      expect(screen.queryByRole('menu')).toBeNull();
      expect(onKey.mock.calls.filter(([e]) => (e as KeyboardEvent).key === 'Escape')).toEqual([]);
    } finally {
      document.removeEventListener('keydown', onKey);
    }
  });

  // The breadcrumb line of a page: its links, then the page's own name.
  const line = () => {
    const nav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    return [...within(nav).getAllByRole('link').map((a) => `${a.textContent} ${a.getAttribute('href')}`), nav.querySelector('.crumb-here')?.getAttribute('data-label')];
  };

  it("starts every page's breadcrumb line at the project, then the section, then the tab unless it has the section's name", async () => {
    const open = async (tab: string, want: (string | undefined)[]) => {
      found.screen = { path: tab, render: () => <SectionHeader tab={tab} /> };
      act(() => {
        location.hash = `#/${tab}`;
      });
      await waitFor(() => expect(line()).toEqual(want));
    };
    found.screen = { path: 'calls', render: () => <SectionHeader tab="calls" /> };
    renderWithApp({ hash: '#/calls' });
    await screen.findByRole('heading', { name: 'Calls' });
    // A first tab named as its section is the section's page.
    expect(line()).toEqual(['demo #/home', 'Calls']);
    await open('traces', ['demo #/home', 'Calls #/calls', 'Traces']);
    // The title is still the section's, with its tabs.
    expect(screen.getByRole('heading', { level: 1, name: 'Calls' })).toBeTruthy();
    // A first tab with a name of its own is said after the section, as every other tab is.
    await open('dashboards', ['demo #/home', 'Monitoring #/dashboards', 'Dashboards']);
    await open('alerts', ['demo #/home', 'Monitoring #/dashboards', 'Alerts']);
    await open('spend', ['demo #/home', 'Spend #/spend', 'Overview']);
    await open('evals', ['demo #/home', 'Evals #/evals', 'Runs']);
    await open('agents', ['demo #/home', 'Agents']);
    await open('keys', ['demo #/home', 'Agents #/agents', 'API keys']);
    // A section with one tab is that page.
    await open('inbox', ['demo #/home', 'Inbox']);
  });

  it("writes an object's page as project, section, object, and a page outside the sections under the project", async () => {
    found.screen = { path: 'operations', render: () => <PageHeader title="support.reply" crumbs={[{ label: 'Operations', href: '#/operations' }]} /> };
    renderWithApp({ hash: '#/operations/support.reply' });
    await screen.findByRole('heading', { name: 'support.reply' });
    expect(line()).toEqual(['demo #/home', 'Operations #/operations', 'support.reply']);
    found.screen = undefined;
    act(() => {
      location.hash = '#/nope';
    });
    await screen.findByText('Nothing here');
    expect(line()).toEqual(['demo #/home', 'Not found']);
  });

  it('keeps a tab page out of Recently viewed: only an object is a viewed page', async () => {
    found.screen = { path: 'traces', render: () => <SectionHeader tab="traces" /> };
    renderWithApp({ hash: '#/traces' });
    await screen.findByRole('navigation', { name: 'Breadcrumb' });
    expect(recent('demo', ANA)).toEqual([]);
  });

  it("has a Search button at the end of the header's top line on a phone, which opens the palette in one tap and gets the focus back", async () => {
    onPhone();
    found.screen = { path: 'traces', render: () => <SectionHeader tab="traces" /> };
    const { user } = renderWithApp({ hash: '#/traces' });
    const crumbs = await screen.findByRole('navigation', { name: 'Breadcrumb' });
    const search = within(crumbs).getByRole('button', { name: 'Search' });
    expect(crumbs.lastElementChild).toBe(search);
    await user.click(search);
    // A phone's field says "Search": the sentence is cut at that width.
    const field = await screen.findByRole('combobox', { name: 'Search' });
    expect(field.getAttribute('placeholder')).toBe('Search');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('combobox', { name: 'Search' })).toBeNull());
    expect(document.activeElement).toBe(search);
  });

  it("has no Search button in the header on a wider window: the sidebar's is there", async () => {
    found.screen = { path: 'traces', render: () => <SectionHeader tab="traces" /> };
    renderWithApp({ hash: '#/traces' });
    const crumbs = await screen.findByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).queryByRole('button')).toBeNull();
    expect(screen.getAllByRole('button', { name: 'Search' })).toHaveLength(1);
  });

  it('puts the focus on More when the palette opened from the More sheet closes', async () => {
    onPhone();
    const { user } = renderWithApp();
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    const more = within(bar).getByRole('button', { name: 'More' });
    await user.click(more);
    await user.click(within(screen.getByRole('dialog', { name: 'More' })).getByRole('button', { name: 'Search' }));
    expect(await screen.findByRole('combobox', { name: 'Search' })).toBeTruthy();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('combobox', { name: 'Search' })).toBeNull());
    expect(document.activeElement).toBe(more);
  });

  it('does not keep a picked page as viewed when the page with unsaved changes holds the person back', async () => {
    const { user } = renderWithApp();
    const side = await screen.findByRole('complementary');
    const guard = vi.fn(() => true);
    const lift = guardNavigation(guard);
    try {
      await user.click(within(side).getByRole('button', { name: 'Search' }));
      await user.type(await screen.findByPlaceholderText(PAGES), 'Vendors');
      await user.keyboard('{Enter}');
      await waitFor(() => expect(guard).toHaveBeenCalled());
      await waitFor(() => expect(location.hash).toBe('#/spend'));
      expect(within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
      expect(recent('demo', ANA)).toEqual([]);
    } finally {
      lift();
    }
    // Let through, the pick is kept once the page is there.
    await user.click(within(side).getByRole('button', { name: 'Search' }));
    await user.type(await screen.findByPlaceholderText(PAGES), 'Vendors');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/vendors'));
    await waitFor(() => expect(recent('demo', ANA).map((r) => r.href)).toEqual(['#/vendors']));
  });

  it('keeps Recently viewed for the person who viewed: the next person on the browser sees none of it', async () => {
    found.screen = { path: 'operations', render: () => <Viewed /> };
    renderWithApp({ hash: '#/operations/support.reply', routes: [asReader] });
    await waitFor(() => expect(recent('demo', 'bo@example.com')).toHaveLength(1));
    expect(recent('demo', ANA)).toEqual([]);
    expect(Object.keys(localStorage).filter((k) => k.startsWith('bobr-recent:'))).toEqual(['bobr-recent:demo:bo%40example.com']);
  });

  it("forgets the signer's own Recently viewed on sign-out, and leaves every other person's and project's on the browser", async () => {
    found.screen = { path: 'operations', render: () => <Viewed /> };
    const { user } = renderWithApp({ hash: '#/operations/support.reply' });
    // Lists other people left on this browser, and Ana's own in another project (the render starts from an empty
    // store): signing out of this project as Ana is no reason to lose them.
    const others = {
      'bobr-recent:demo:bo%40example.com': JSON.stringify([{ href: '#/models/large-1', label: 'large-1', at: Date.now() }]),
      'bobr-recent:other:ana%40example.com': JSON.stringify([{ href: '#/vendors/fake-a', label: 'fake-a', at: Date.now() }]),
    };
    for (const [key, list] of Object.entries(others)) localStorage.setItem(key, list);
    await waitFor(() => expect(recent('demo', ANA)).toHaveLength(1));
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(recent('demo', ANA)).toEqual([]);
    expect(Object.fromEntries(Object.keys(localStorage).filter((k) => k.startsWith('bobr-recent:')).map((k) => [k, localStorage.getItem(k)]))).toEqual(others);
    expect(recent('demo', 'bo@example.com').map((r) => r.href)).toEqual(['#/models/large-1']);
  });

  it('keeps Recently viewed when the session ends: the person who signs back in finds their own list, and so does anyone else', async () => {
    found.screen = { path: 'operations', render: () => <Viewed /> };
    renderWithApp({
      hash: '#/operations/support.reply',
      routes: [{ method: 'GET', path: '/admin/v1/ended', reply: () => ({ status: 401, body: { error: { code: 'unauthorized', message: 'session ended' } } }) }],
    });
    // Another person's list on this browser (the render starts from an empty store): an ended session of Ana's is
    // no reason to lose it.
    localStorage.setItem('bobr-recent:demo:bo%40example.com', JSON.stringify([{ href: '#/models/large-1', label: 'large-1', at: Date.now() }]));
    await waitFor(() => expect(recent('demo', ANA)).toHaveLength(1));
    await act(() => api.get('/admin/v1/ended').catch(() => undefined));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(recent('demo', ANA).map((r) => r.href)).toEqual(['#/operations/support.reply']);
    expect(Object.keys(localStorage).filter((k) => k.startsWith('bobr-recent:')).sort())
      .toEqual(['bobr-recent:demo:ana%40example.com', 'bobr-recent:demo:bo%40example.com']);
    // Each list is read under its person's name alone.
    expect(recent('demo', 'bo@example.com').map((r) => r.href)).toEqual(['#/models/large-1']);
  });

  it('never squeezes the rows of the sidebar: in a short window its list scrolls', async () => {
    // jsdom lays nothing out, so this reads the sheet: a row keeps its height, and the list is what gives way.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/shell.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.side .nv,.side .nav-div{flex:none}');
    expect(fs.readFileSync(`${dir}/../styles/kit.css`, 'utf8')).toContain('.nav{display:flex;flex-direction:column;gap:2px;flex:1;min-height:0;overflow:auto');
  });

  it('draws the phone header\'s Search button 32px, the size of a phone\'s small button, in a crumb line that keeps its height', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/shell.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // It was 26px. The crumb line has 26px for it, so the button's own margins take the 6px back.
    expect(css).toContain('.hdr-crumbs .hdr-search{width:32px;height:32px;margin:-3px 0 -3px auto;border-radius:7px}');
    expect(css).not.toContain('26px');
  });

  it('writes initials', () => {
    expect([initials('Ana Moss'), initials('ana@example.com'), initials('API key'), initials('admin')]).toEqual(['AM', 'AN', 'AK', 'AD']);
  });

  // inboxOpen answers the Inbox count's read with n open items.
  const inboxOpen = (n: number): FixtureRoute => ({
    method: 'GET', path: '/admin/v1/inbox', reply: () => ({ body: { items: [], counts: { open: n, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '', unavailable: [] } }),
  });

  it('shows the Inbox count on a phone as a dot on the Inbox bar link, and none on More', async () => {
    renderWithApp({ routes: [inboxOpen(13)] });
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    const inbox = within(bar).getByRole('link', { name: 'Inbox' });
    await waitFor(() => expect(inbox.querySelector('.tb-dot')).not.toBeNull());
    expect(inbox.querySelector('.tb-dot')!.getAttribute('aria-hidden')).toBe('true');
    expect(within(bar).getByRole('button', { name: 'More' }).querySelector('.tb-dot')).toBeNull();
  });

  it('reads the Inbox count once a minute, however many places draw it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { calls } = renderWithApp({ routes: [inboxOpen(13)] });
      const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
      // The sidebar link and the dot on the Inbox bar link both draw it now.
      await waitFor(() => expect(within(bar).getByRole('link', { name: 'Inbox' }).querySelector('.tb-dot')).not.toBeNull());
      const reads = () => calls.filter((c) => c.path === '/admin/v1/inbox').length;
      expect(reads()).toBe(1);
      await act(() => vi.advanceTimersByTimeAsync(60_000));
      await waitFor(() => expect(reads()).toBe(2));
      await act(() => vi.advanceTimersByTimeAsync(1_000));
      expect(reads()).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('draws no dot on the Inbox bar link while nothing is open', async () => {
    const { calls } = renderWithApp({ routes: [inboxOpen(0)] });
    const bar = await screen.findByRole('navigation', { name: 'Sections on phone' });
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/inbox')).toBe(true));
    expect(within(bar).getByRole('link', { name: 'Inbox' }).querySelector('.tb-dot')).toBeNull();
    expect(within(bar).getByRole('button', { name: 'More' }).querySelector('.tb-dot')).toBeNull();
  });
});
