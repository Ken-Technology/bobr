// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import { fixtures as callFixtures } from '../calls/fixtures';
import type { FixtureRoute } from '../../fixtures/transport';
import { AGENT_CALL, AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, fixtures } from './fixtures';
import { graphFixtures } from './fixtures_graph';
import type { TraceDetail } from './traces';

const [S1, S2, S3, , S5] = AGENT_SPANS;
const routes = [...fixtures, ...callFixtures];
const detailRoute = (detail: TraceDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: detail }),
});
const hashQuery = () => new URLSearchParams(location.hash.split('?')[1] ?? '');
// pane is one of a step's four panels, shown or not; its tab is its title.
const pane = (step: HTMLElement, tab: 'input' | 'output' | 'attributes' | 'feedback') => step.querySelector<HTMLElement>(`[role="tabpanel"][data-step="${tab}"]`)!;
const stepTab = (step: HTMLElement, name: string) => within(within(step).getByRole('tablist', { name: 'Step sections' })).getByRole('tab', { name: new RegExp(`^${name}`) });
const table = () => screen.findByRole('table', { name: 'Traces' });
const peek = () => screen.findByRole('complementary', { name: 'invoke_agent support-bot' });
const steps = async () => within(await peek()).findByRole('list', { name: 'Steps' });
const stepRow = (list: HTMLElement, i: number) => within(list).getAllByRole('listitem')[i].querySelector<HTMLButtonElement>('button.tv-main')!;
// The ids of the rows in the list, read from the links of their names.
const rowIds = (t: HTMLElement) => within(t).getAllByRole('row').filter((r) => r.classList.contains('dtbl-row'))
  .map((r) => new URLSearchParams(within(r).getAllByRole('link')[0].getAttribute('href')!.split('?')[1]).get('peek')!);

describe('trace peek', () => {
  it('a row opens its trace beside the list, with its first step picked', async () => {
    const { user } = renderWithApp({ routes, hash: '#/traces?range=7d' });
    const t = await table();
    const name = within(t).getAllByRole('link', { name: 'invoke_agent support-bot' })[0];
    expect(name.getAttribute('href')).toBe(`#/traces?range=7d&peek=${AGENT_TRACE}`);
    await user.click(name);
    expect(location.hash).toBe(`#/traces?range=7d&peek=${AGENT_TRACE}`);
    const p = await peek();
    expect(p.classList.contains('peek')).toBe(true);
    expect(within(p).getByText(/^\d+ of \d+$/)).toBeTruthy();
    const list = await steps();
    expect(within(list).getAllByRole('listitem')).toHaveLength(6);
    expect(stepRow(list, 0).getAttribute('aria-pressed')).toBe('true');
    const step = within(p).getByRole('region', { name: 'Step' });
    expect(within(step).getByRole('heading', { name: 'invoke_agent support-bot', level: 2 })).toBeTruthy();
    expect(within(step).getByRole('tablist', { name: 'Step sections' })).toBeTruthy();
    // The list is still there, its open row marked.
    expect(name.closest('tr')!.getAttribute('aria-current')).toBeTruthy();
    expect(document.querySelector('.peek-layout')!.hasAttribute('data-peek')).toBe(true);
    // The toolbar is the layout's own, above the list, so it folds to the search while the trace is open.
    expect(screen.getByRole('toolbar', { name: 'Traces' }).closest('.peek-layout[data-peek] > .peek-side > .peek-tb')).not.toBeNull();
  });

  it("the header keeps the trace's context: its status, its id to copy, when it started, its user and session", async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const p = await peek();
    await steps();
    const bar = p.querySelector<HTMLElement>('.ph')!;
    const t = AGENT_DETAIL.trace;
    // The trace's one status: the mark and the words of its root step, which went on after a step under it failed.
    const mark = bar.querySelector('.pk-st .si')!;
    expect(mark.getAttribute('aria-label')).toBe('Recovered: 1 step under it failed');
    expect(mark.getAttribute('data-tone')).toBe('warn');
    // The whole id is copied, however short the chip is drawn.
    await user.click(within(bar).getByRole('button', { name: `Copy the trace id ${AGENT_TRACE}` }));
    expect(await navigator.clipboard.readText()).toBe(AGENT_TRACE);
    const meta = bar.querySelector<HTMLElement>('.pk-meta')!;
    expect(within(meta).getByTitle('Started, UTC').textContent).toMatch(/^(\d\d:\d\d:\d\d|[A-Z][a-z]{2} \d+, \d\d:\d\d)$/);
    expect(within(meta).getByRole('link', { name: t.user_id! }).getAttribute('href')).toBe(`#/traces/users/${t.user_id}`);
    expect(within(meta).getByRole('link', { name: t.session_id! }).getAttribute('href')).toBe(`#/traces/sessions/${t.session_id}`);
    await user.click(within(bar).getByRole('button', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(location.href);
    // The peek says it, once, in its own words: the screen writes no toast for it.
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    expect(document.querySelectorAll('.toast')).toHaveLength(1);
  });

  it('says beside the steps\' title when the trace is cut or its summary is not built yet, with the chips its page has', async () => {
    const cut = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, stale: true, truncated: true } };
    renderWithApp({ routes: [detailRoute(cut), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    const p = await peek();
    await steps();
    // On the steps' title line, so no line of the peek goes to them; a phone, whose steps are a menu, has them
    // over the step (traces.css shows one of the two).
    const notes = p.querySelector<HTMLElement>('.trb-head .trb-notes')!;
    expect([...notes.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual(['Summary pending', 'First 6 steps']);
    // A summary on its way is work in progress, so its chip is plain; a trace that was cut is a warning.
    expect([...notes.querySelectorAll('.chip')].map((c) => c.classList.contains('warn'))).toEqual([false, true]);
    expect([...notes.querySelectorAll('[role="tooltip"]')].map((c) => c.textContent))
      .toEqual(['Summary not built yet; numbers may still change', 'Only the first 6 steps are kept']);
    expect(p.querySelector('.trb-notes.top')!.textContent).toBe(notes.textContent);
    expect([...p.querySelector('.trp-col')!.children].map((c) => c.classList.contains('trb'))).toEqual([true]); // no banner over them
    cleanup();

    // A trace that is whole and summarised says nothing.
    const whole = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, stale: false, truncated: false } };
    renderWithApp({ routes: [detailRoute(whole), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    await steps();
    expect(document.querySelector('.trb-notes')).toBeNull();
    cleanup();

    // Cut only: the one note.
    const only = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, stale: false, truncated: true } };
    renderWithApp({ routes: [detailRoute(only), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    await steps();
    expect([...document.querySelectorAll('.trb-head .trb-notes .chip')].map((c) => c.textContent)).toEqual(['First 6 steps']);
  });

  it('why the trace failed is the first line of the body, in a sentence after a red mark, before the chips and the steps', async () => {
    const cut = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, stale: true, truncated: true } };
    renderWithApp({ routes: [detailRoute(cut), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    const p = await peek();
    await steps();
    const body = p.querySelector<HTMLElement>('.trb')!;
    // On a wide screen it is the steps column's first line, over the title with its chips.
    const column = body.querySelector<HTMLElement>('.trb-steps')!;
    expect([...column.children].slice(0, 2).map((c) => c.className)).toEqual(['trb-why', 'trb-head']);
    const why = column.firstElementChild!;
    expect(why.textContent).toBe('execute_tool refund failed: refund not allowed for order 1234.');
    // The mark is the kit's failing one, and is drawn for the eye only: the sentence says that it failed.
    expect([why.querySelector('.si')!.getAttribute('data-tone'), why.querySelector('.si')!.getAttribute('aria-hidden')]).toEqual(['fail', 'true']);
    // On a phone the steps are a menu, so the same line is the body's first, before the chips and the step picker.
    expect([...body.children].slice(0, 3).map((c) => c.className)).toEqual(['trb-why top', 'trb-notes top', 'trb-pick']);
    expect(body.firstElementChild!.textContent).toBe(why.textContent);
    cleanup();
    // A trace with no failed step says nothing there.
    const passed = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, status: 'ok' as const }, spans: AGENT_SPANS.filter((s) => s !== S5), failing: [] };
    renderWithApp({ routes: [detailRoute(passed), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    await steps();
    expect(document.querySelector('.trb-why')).toBeNull();
  });

  it('on a phone a trace with a failed step opens on that step, and one with none on its first', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    try {
      const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
      const list = await steps();
      const body = list.closest<HTMLElement>('.trb')!;
      const picker = body.querySelector<HTMLElement>('.trb-pick')!;
      // The step that failed is the one on screen, in the picker and in the detail; the address names no step.
      expect(within(picker).getByRole('button', { name: /Step 5 of 6/ }).textContent).toContain('execute_tool refund');
      expect(await within(body).findByRole('heading', { name: 'execute_tool refund', level: 2 })).toBeTruthy();
      expect(stepRow(list, 4).getAttribute('aria-pressed')).toBe('true');
      expect(hashQuery().has('span')).toBe(false);
      // The picker moves on from there, and a picked step is in the address as ever.
      await user.click(within(picker).getByRole('button', { name: 'Previous step' }));
      await waitFor(() => expect(hashQuery().get('span')).toBe(AGENT_SPANS[3].span_id));
      expect(within(picker).getByRole('button', { name: /Step 4 of 6/ }).textContent).toContain('retrieval');
      cleanup();
      // A step the address names is the one shown, failed step or not.
      renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}` });
      expect(within((await steps()).closest<HTMLElement>('.trb')!.querySelector<HTMLElement>('.trb-pick')!).getByRole('button', { name: /Step 2 of 6/ })).toBeTruthy();
      cleanup();
      // With no failed step the trace opens on its first.
      const passed = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, status: 'ok' as const }, spans: AGENT_SPANS.filter((s) => s !== S5), failing: [] };
      renderWithApp({ routes: [detailRoute(passed), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
      const first = (await steps()).closest<HTMLElement>('.trb')!.querySelector<HTMLElement>('.trb-pick')!;
      expect(within(first).getByRole('button', { name: /Step 1 of 5/ }).textContent).toContain('invoke_agent support-bot');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('a trace has one status: the bar says what its root step says', async () => {
    renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const bar = (await peek()).querySelector<HTMLElement>('.ph')!;
    const root = stepRow(await steps(), 0).querySelector('.si')!;
    const mark = () => bar.ownerDocument.querySelector('.peek .ph .pk-st .si')!;
    expect(root.getAttribute('aria-label')).toBe('Recovered: 1 step under it failed');
    expect(mark().getAttribute('aria-label')).toBe(root.getAttribute('aria-label'));
    expect(mark().getAttribute('data-tone')).toBe(root.getAttribute('data-tone'));
    cleanup();
    // A root that failed itself is an error, on its row and in the bar.
    const failed = { ...AGENT_DETAIL, spans: [{ ...S1, status: 'error' as const }, ...AGENT_SPANS.slice(1)] };
    renderWithApp({ routes: [detailRoute(failed), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    expect(stepRow(await steps(), 0).querySelector('.si')!.getAttribute('aria-label')).toBe('Error');
    expect(mark().getAttribute('aria-label')).toBe('Error');
    expect(mark().getAttribute('data-tone')).toBe('fail');
    cleanup();
    // With no step that failed the trace's own status stands.
    const passed = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, status: 'ok' as const }, spans: AGENT_SPANS.filter((s) => s !== S5), failing: [] };
    renderWithApp({ routes: [detailRoute(passed), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    expect(stepRow(await steps(), 0).querySelector('.si')!.getAttribute('aria-label')).toBe('Success');
    expect(mark().getAttribute('aria-label')).toBe('Success');
  });

  it("the bar's facts are the user, the session and the time, each said as the trace's page says it, and More holds the two the bar may have no room for", async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const p = await peek();
    await steps();
    const bar = p.querySelector<HTMLElement>('.ph')!;
    const t = AGENT_DETAIL.trace;
    // Each fact is its own part of the bar, in the order they stay: a full bar drops the last first (traces.css).
    // The time goes before the session: the row beside the peek says the time, and nothing else says the session.
    // The user and the session are a word and the record's link, in the order the trace's page has them.
    const facts = [...bar.querySelector('.pk-meta > span')!.children];
    expect(facts.map((f) => f.className)).toEqual(['trp-fact trp-k', 'trp-fact trp-k', 'trp-fact']);
    expect(facts.slice(0, 2).map((f) => f.textContent)).toEqual([`User ${t.user_id}`, `Session ${t.session_id}`]);
    expect(facts.slice(0, 2).map((f) => [...f.querySelectorAll('a')].map((a) => [a.textContent, a.className, a.getAttribute('href')]))).toEqual([
      [[t.user_id, 'ent mono', `#/traces/users/${t.user_id}`]], [[t.session_id, 'ent mono', `#/traces/sessions/${t.session_id}`]],
    ]);
    expect(facts[2].getAttribute('title')).toBe('Started, UTC');
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    const menu = within(bar).getByRole('menu', { name: 'More' });
    expect(within(menu).getAllByRole('menuitem').map((r) => r.textContent)).toEqual([`Open user${t.user_id}`, `Open session${t.session_id}`]);
    await user.click(within(menu).getByRole('menuitem', { name: 'Open session' }));
    await waitFor(() => expect(location.hash).toBe(`#/traces/sessions/${t.session_id}`));
    cleanup();
    // A trace of no user and no session has nothing for More to hold.
    const anon = { ...AGENT_DETAIL, trace: { ...t, user_id: undefined, session_id: undefined } };
    renderWithApp({ routes: [detailRoute(anon), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    await steps();
    expect(within((await peek()).querySelector<HTMLElement>('.ph')!).queryByRole('button', { name: 'More' })).toBeNull();
  });

  it("More does not list a record whose link the bar shows: only the ones the bar dropped, and no menu when it dropped none", async () => {
    // jsdom lays nothing out. The bar's line of facts is 28px tall and cuts off what wraps under it: a fact the
    // bar shows is on that line, one it dropped is on the line below.
    const place = (dropped: string[]) => vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const below = this.classList.contains('trp-fact') && dropped.some((word) => this.textContent!.startsWith(word));
      const top = below ? 28 : 0;
      return { x: 0, y: top, top, bottom: top + 28, left: 0, right: 120, width: 120, height: 28, toJSON: () => ({}) } as DOMRect;
    });
    const t = AGENT_DETAIL.trace;
    const bar = async () => (await peek()).querySelector<HTMLElement>('.ph')!;
    // The bar dropped the session and kept the user: More holds the session alone.
    let placed = place(['Session']);
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    await steps();
    await user.click(within(await bar()).getByRole('button', { name: 'More' }));
    expect(within(within(await bar()).getByRole('menu', { name: 'More' })).getAllByRole('menuitem').map((r) => r.textContent)).toEqual([`Open session${t.session_id}`]);
    // The user's link is still in the bar.
    expect(within(await bar()).getByRole('link', { name: t.user_id! })).toBeTruthy();
    placed.mockRestore();
    cleanup();
    // The bar shows both: nothing is left for More to hold, so there is no menu.
    placed = place([]);
    renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    await steps();
    expect(within(await bar()).getByRole('link', { name: t.session_id! })).toBeTruthy();
    expect(within(await bar()).queryByRole('button', { name: 'More' })).toBeNull();
    placed.mockRestore();
    cleanup();
    // The bar dropped both: More holds both, the user first.
    placed = place(['User', 'Session']);
    const again = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    await steps();
    await again.user.click(within(await bar()).getByRole('button', { name: 'More' }));
    expect(within(within(await bar()).getByRole('menu', { name: 'More' })).getAllByRole('menuitem').map((r) => r.textContent))
      .toEqual([`Open user${t.user_id}`, `Open session${t.session_id}`]);
    placed.mockRestore();
  });

  it('a press anywhere on the row opens it too', async () => {
    const { user } = renderWithApp({ routes, hash: '#/traces' });
    const t = await table();
    const row = within(t).getAllByRole('link', { name: 'invoke_agent support-bot' })[0].closest('tr')!;
    await user.click(within(row).getAllByRole('cell').at(-1)!);
    expect(hashQuery().get('peek')).toBe(AGENT_TRACE);
  });

  it('J and K move through the rows, and Escape closes', async () => {
    const { user } = renderWithApp({ routes, hash: '#/traces' });
    const ids = rowIds(await table());
    const at = ids.indexOf(AGENT_TRACE);
    expect(at).toBeGreaterThanOrEqual(0);
    window.location.hash = `#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}&tab=output`;
    await peek();
    await user.keyboard('j');
    await waitFor(() => expect(hashQuery().get('peek')).toBe(ids[at + 1]));
    // The step belongs to the trace that was left; the picked tab stays, and the next trace opens on it.
    expect(hashQuery().get('span')).toBeNull();
    expect(hashQuery().get('tab')).toBe('output');
    expect(await screen.findByText(`${at + 2} of ${ids.length}`)).toBeTruthy();
    await user.keyboard('k');
    await waitFor(() => expect(hashQuery().get('peek')).toBe(AGENT_TRACE));
    await user.click(within(await peek()).getByRole('button', { name: 'Next' }));
    await waitFor(() => expect(hashQuery().get('peek')).toBe(ids[at + 1]));
    await user.keyboard('{Escape}');
    await waitFor(() => expect(location.hash).toBe('#/traces'));
    // Not by role: the shell's sidebar is a complementary landmark too.
    expect(document.querySelector('.peek')).toBeNull();
    expect(document.querySelector('.peek-layout')!.hasAttribute('data-peek')).toBe(false);
  });

  it('Previous is off at the first row, and a trace that is not in the list has no position', async () => {
    renderWithApp({ routes, hash: '#/traces' });
    const ids = rowIds(await table());
    window.location.hash = `#/traces?peek=${ids[0]}`;
    expect(((await screen.findByRole('button', { name: 'Previous' })) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(false);
    window.location.hash = `#/traces?peek=${ids.at(-1)}`;
    await waitFor(() => expect((screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(true));
    expect((screen.getByRole('button', { name: 'Previous' }) as HTMLButtonElement).disabled).toBe(false);
    window.location.hash = `#/traces?q=name%3Anothing*&peek=${AGENT_TRACE}`;
    await peek();
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Next' })).toBeNull());
    expect(screen.queryByText(/^\d+ of \d+$/)).toBeNull();
  });

  it('a search keeps the open trace and its step; another change of the list closes it', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}` });
    await peek();
    await user.type(screen.getByRole('textbox', { name: 'Search traces' }), 'invoke_agent{Enter}');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:invoke_agent*'));
    expect(hashQuery().get('peek')).toBe(AGENT_TRACE);
    expect(hashQuery().get('span')).toBe(S2.span_id);
    expect(await peek()).toBeTruthy();
    // A new order is a change of the list: the trace's row may be gone, so the trace closes.
    await user.click(within(await table()).getByRole('button', { name: /Started/ }));
    await waitFor(() => expect(hashQuery().get('order')).toBe('started_at'));
    expect(hashQuery().get('q')).toBe('name:invoke_agent*');
    expect(hashQuery().get('peek')).toBeNull();
    expect(hashQuery().get('span')).toBeNull();
    await waitFor(() => expect(document.querySelector('.peek')).toBeNull());
  });

  it('a step that called a model shows its messages, and picking it is in the address', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const list = await steps();
    const entries = history.length;
    await user.click(stepRow(list, 1));
    await waitFor(() => expect(location.hash).toBe(`#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}`));
    const step = within(await peek()).getByRole('region', { name: 'Step' });
    // The header says the step as its row does: the name with the model, the same time, the id to copy whole.
    const head = await within(step).findByRole('heading', { name: 'chat small-1', level: 2 });
    expect(head.textContent).toBe(stepRow(list, 1).querySelector('.tv-name')!.textContent);
    expect(within(step.querySelector<HTMLElement>('.sd-meta')!).getByText('800 ms')).toBeTruthy();
    expect(within(stepRow(list, 1)).getByText('800 ms')).toBeTruthy();
    expect(within(step).getByRole('button', { name: `Copy the span id ${S2.span_id}` })).toBeTruthy();
    // The operation is a tag beside the name's line, with the agent, the model and the vendor the step's span names; a call of bobr's opens from here.
    const tags = step.querySelector<HTMLElement>('.sd-tags')!;
    await waitFor(() => expect([...tags.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['support-bot', 'support-bot.chat', 'small-1', 'fake-a']));
    expect(within(step).getByRole('link', { name: 'Open call' }).getAttribute('href')).toBe(`#/calls/${S2.call_id}`);
    const input = pane(step, 'input');
    expect((await within(input).findByText('Where is order 1234?')).closest('article')!.getAttribute('aria-label')).toBe('User message');
    expect(pane(step, 'output').hidden).toBe(true);   // one panel at a time
    await user.click(within(within(input).getByRole('group', { name: 'Input format' })).getByRole('button', { name: 'JSON' }));
    // The JSON side is the request as it was sent: its own keys, lowercase roles, nothing around it.
    await waitFor(() => expect(input.textContent).toContain('"text": "Where is order 1234?"'));
    expect(input.textContent).toContain('"role": "user"');
    expect(input.textContent).toContain('"system": [');
    // A tab shows its panel in the place of the last one, and is kept in the address.
    expect(pane(step, 'attributes').hidden).toBe(true);
    await user.click(stepTab(step, 'Attributes'));
    await waitFor(() => expect(hashQuery().get('tab')).toBe('attributes'));
    expect([pane(step, 'attributes').hidden, input.hidden]).toEqual([false, true]);
    // Another step of the trace opens on the tab the person picked.
    await user.click(stepRow(list, 2));
    await waitFor(() => expect(hashQuery().get('span')).toBe(S3.span_id));
    expect(hashQuery().get('tab')).toBe('attributes');
    expect(stepTab(within(await peek()).getByRole('region', { name: 'Step' }), 'Attributes').getAttribute('aria-selected')).toBe('true');
    // A step and a tab are places in the trace: none of these presses added a history entry.
    expect(history.length).toBe(entries);
  });

  it('opens at the step and the tab its address names, and links to the full page at that step', async () => {
    renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S5.span_id}&tab=feedback` });
    const p = await peek();
    const step = await within(p).findByRole('region', { name: 'Step' });
    expect(await within(step).findByRole('heading', { name: S5.name, level: 2 })).toBeTruthy();
    expect(stepTab(step, 'Feedback').getAttribute('aria-selected')).toBe('true');
    expect(pane(step, 'feedback').hidden).toBe(false);
    expect(stepRow(await steps(), 4).getAttribute('aria-pressed')).toBe('true');
    expect(within(p).getByRole('link', { name: 'Open full page' }).getAttribute('href')).toBe(`#/traces/t/${AGENT_TRACE}?span=${S5.span_id}`);
  });

  it('a step the trace does not have shows the first step, and the full page link does not carry it', async () => {
    renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=ffffffffffffffff` });
    const p = await peek();
    expect(stepRow(await steps(), 0).getAttribute('aria-pressed')).toBe('true');
    expect(within(p).getByRole('link', { name: 'Open full page' }).getAttribute('href')).toBe(`#/traces/t/${AGENT_TRACE}`);
  });

  it('Back from a picked step is the first step again', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const list = await steps();
    await user.click(stepRow(list, 2));
    await waitFor(() => expect(stepRow(list, 2).getAttribute('aria-pressed')).toBe('true'));
    window.location.hash = `#/traces?peek=${AGENT_TRACE}`;
    await waitFor(() => expect(stepRow(list, 0).getAttribute('aria-pressed')).toBe('true'));
    expect(stepRow(list, 2).getAttribute('aria-pressed')).toBe('false');
  });

  it('a new step starts at its top: the box that scrolls it goes back up', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const list = await steps();
    const box = within(await peek()).getByRole('region', { name: 'Step' });
    box.scrollTop = 320;
    await user.click(stepRow(list, 3));
    await waitFor(() => expect(stepRow(list, 3).getAttribute('aria-pressed')).toBe('true'));
    expect(box.scrollTop).toBe(0);
  });

  it('the step picker names the step, says where it is, moves to the one before and after, and opens the steps', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S3.span_id}` });
    const p = await peek();
    const list = await steps();
    const body = list.closest<HTMLElement>('.trb')!;
    const picker = body.querySelector<HTMLElement>('.trb-pick')!;
    // The picker comes before the steps and the detail, so on a phone the picked step is first on the screen.
    expect(picker.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const menu = within(picker).getByRole('button', { name: /Step 3 of 6/ });
    expect(menu.textContent).toContain('execute_tool lookup_order');
    expect(menu.querySelector('.si')!.getAttribute('aria-label')).toBe('Success');
    expect(menu.getAttribute('aria-expanded')).toBe('false');
    expect(menu.getAttribute('aria-controls')).toBe(list.closest('.trb-steps')!.id);
    await user.click(within(picker).getByRole('button', { name: 'Next step' }));
    await waitFor(() => expect(hashQuery().get('span')).toBe(AGENT_SPANS[3].span_id));
    expect(within(picker).getByRole('button', { name: /Step 4 of 6/ }).textContent).toContain('retrieval');
    await user.click(within(picker).getByRole('button', { name: 'Previous step' }));
    await user.click(within(picker).getByRole('button', { name: 'Previous step' }));
    await waitFor(() => expect(hashQuery().get('span')).toBe(S2.span_id));
    expect(within(picker).getByRole('button', { name: /Step 2 of 6/ }).textContent).toContain('chat small-1');
    // The steps are the picker's menu: it opens them, and a pick closes them again.
    await user.click(within(picker).getByRole('button', { name: /Step 2 of 6/ }));
    expect(body.classList.contains('picking')).toBe(true);
    expect(within(picker).getByRole('button', { name: /Step 2 of 6/ }).getAttribute('aria-expanded')).toBe('true');
    await user.click(stepRow(list, 4));
    await waitFor(() => expect(within(picker).getByRole('button', { name: /Step 5 of 6/ })).toBeTruthy());
    expect(body.classList.contains('picking')).toBe(false);
    // At the ends a move is off.
    await user.click(within(picker).getByRole('button', { name: 'Next step' }));
    await waitFor(() => expect(within(picker).getByRole('button', { name: /Step 6 of 6/ })).toBeTruthy());
    expect((within(picker).getByRole('button', { name: 'Next step' }) as HTMLButtonElement).disabled).toBe(true);
    // Why the trace failed is said over the steps, in a sentence.
    expect(within(p).getAllByText('execute_tool refund failed: refund not allowed for order 1234.').length).toBeGreaterThan(0);
  });

  it('Escape with the step list open closes the list, and only the next one closes the trace', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S3.span_id}` });
    await peek();
    const body = (await steps()).closest<HTMLElement>('.trb')!;
    const menu = within(body.querySelector<HTMLElement>('.trb-pick')!).getByRole('button', { name: /Step 3 of 6/ });
    await user.click(menu);
    expect(body.classList.contains('picking')).toBe(true);
    await user.keyboard('{Escape}');
    expect(body.classList.contains('picking')).toBe(false);
    expect(menu.getAttribute('aria-expanded')).toBe('false');
    // The trace is still open, at its step, and the focus is back on the picker.
    expect(hashQuery().get('peek')).toBe(AGENT_TRACE);
    expect(hashQuery().get('span')).toBe(S3.span_id);
    expect(document.querySelector('.peek')).not.toBeNull();
    expect(document.activeElement).toBe(menu);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(location.hash).toBe('#/traces'));
  });

  it('a step that went through bobr shows the call in the same place', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    await user.click(stepRow(await steps(), 5));
    await waitFor(() => expect(hashQuery().get('span')).toBe(AGENT_CALL.call_id));
    const step = within(await peek()).getByRole('region', { name: 'Step' });
    // The step keeps its row's name; the operation is a tag beside it, with the agent, the model and the vendor.
    expect(await within(step).findByRole('heading', { name: 'chat large-1', level: 2 })).toBeTruthy();
    expect(within(step).queryByRole('heading', { name: 'support.reply', level: 2 })).toBeNull();
    const tags = step.querySelector<HTMLElement>('.sd-tags')!;
    expect(within(tags).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect([...tags.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['support-bot', 'support.reply', 'large-1', 'fake-a', 'fake-b']);
    expect(within(tags).getByRole('group', { name: 'Fell back from fake-a to fake-b' })).toBeTruthy();
    expect(within(step).getByRole('link', { name: 'Open call' }).getAttribute('href')).toBe(`#/calls/${AGENT_CALL.call_id}`);
    // Its time is the row's, not a second measure of the same step.
    const row = stepRow(await steps(), 5);
    expect(within(row).getByText('2.2 s')).toBeTruthy();
    const meta = step.querySelector<HTMLElement>('.sd-meta')!;
    expect(within(meta).getByText('2.2 s')).toBeTruthy();
    expect(within(meta).queryByText('1.9 s')).toBeNull();
    // The attempts left the tree for the step's detail.
    expect(row.textContent).not.toContain('fake-a');
    const ledger = within(step).getByRole('region', { name: 'Attempts' });
    expect(within(ledger).getByText('2 attempts, 1.9 s in bobr')).toBeTruthy();
    await user.click(within(ledger).getByRole('button', { name: 'Attempts' })); // folded while the call answered
    expect(within(ledger).getByText('Attempt 1, tier 0')).toBeTruthy();
    expect(within(ledger).getByRole('link', { name: 'support/reply-system@1' })).toBeTruthy();
    expect(within(step).getByRole('tablist', { name: 'Step sections' })).toBeTruthy();
  });

  it('shows the steps as a timeline, with the same step picked', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}` });
    const p = await peek();
    await steps();
    const view = within(p).getByRole('group', { name: 'View' });
    expect(within(view).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual(['Tree', 'Timeline', 'Graph']);
    await user.click(within(view).getByRole('button', { name: 'Timeline' }));
    const bars = await within(p).findByRole('list', { name: 'Timeline' });
    // Each bar's row starts with the step's status, the mark its tree row carries.
    expect(within(bars).getAllByRole('listitem').map((li) => li.querySelector('.si')!.getAttribute('aria-label')).sort()).toEqual([
      'Error', 'Recovered: 1 step under it failed', 'Success', 'Success', 'Success', 'Success',
    ]);
    expect(within(p).queryByRole('list', { name: 'Steps' })).toBeNull();
    // The bars are in the order the steps started, so the picked one is found by its mark, not its place.
    const on = within(bars).getAllByRole('button', { pressed: true });
    expect(on).toHaveLength(1);
    expect(on[0].textContent).toContain('chat');
    expect(within(within(p).getByRole('region', { name: 'Step' })).getByRole('heading', { name: 'chat small-1', level: 2 })).toBeTruthy();
  });

  it('the graph takes the whole body, and a run of it opens the tree at that step', async () => {
    const { user } = renderWithApp({ routes: [...graphFixtures, ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    const p = await peek();
    await steps();
    await user.click(within(within(p).getByRole('group', { name: 'View' })).getByRole('button', { name: 'Graph' }));
    const svg = await within(p).findByRole('group', { name: 'Agent graph' });
    expect(within(p).queryByRole('region', { name: 'Step' })).toBeNull();
    await user.click(within(svg).getByRole('button', { name: /^execute_tool lookup_order,/ }));
    const node = await screen.findByRole('complementary', { name: 'execute_tool lookup_order' });
    await user.click(within(node).getByRole('button', { name: `Run 1 · ${S3.span_id}` }));
    await waitFor(() => expect(location.hash).toBe(`#/traces?peek=${AGENT_TRACE}&span=${S3.span_id}`));
    expect(stepRow(await steps(), 2).getAttribute('aria-pressed')).toBe('true');
    expect(within(p).queryByRole('group', { name: 'Agent graph' })).toBeNull();
    expect(await within(within(p).getByRole('region', { name: 'Step' })).findByRole('heading', { name: 'execute_tool lookup_order', level: 2 })).toBeTruthy();
  });

  it('a trace of one step has no graph, and one with no step says so', async () => {
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [S1], calls: [] }), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    const view = within(await peek()).getByRole('group', { name: 'View' });
    expect(within(view).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual(['Tree', 'Timeline']);
    cleanup();
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [], calls: [] }), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    // The same state as on the trace's page: a title with no period, why, and a way to ask again.
    const p = await peek();
    expect(await within(p).findByText('No steps yet')).toBeTruthy();
    expect(within(p).getByText('Steps are stored as they arrive, so a trace that just started can be empty for a moment.')).toBeTruthy();
    expect(within(p).getByRole('button', { name: 'Check again' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'View' })).toBeNull();
  });

  it('an unknown trace id is a not-found state: the id in its chip, why, and the way back, with no retry and no server sentence', async () => {
    const id = 'ffffffffffffffffffffffffffffffff';
    const { user } = renderWithApp({ routes, hash: `#/traces?range=7d&peek=${id}` });
    // The bar's title says what happened; the id is the chip that copies it, not the title.
    const p = await screen.findByRole('complementary', { name: 'Trace not found' });
    const bar = p.querySelector<HTMLElement>('.ph')!;
    expect(bar.querySelector('.pk-t')!.textContent).toBe('Trace not found');
    expect(bar.textContent).not.toContain(`${id}${id}`);
    await user.click(within(bar).getByRole('button', { name: `Copy the trace id ${id}` }));
    expect(await navigator.clipboard.readText()).toBe(id);
    // The kit's empty state: an icon, a title with no period, a sentence.
    const state = within(p).getByText('This trace is not stored').closest('.empty')!;
    expect(state.querySelector('svg')).toBeTruthy();
    expect(within(p).getByText('It is older than the kept period, or the id is wrong.')).toBeTruthy();
    // Asking again would answer the same, and the server's own sentence is not for a person.
    expect(within(p).queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(p.textContent).not.toContain(`trace ${id}`);
    // Neither a link to the trace nor its full page leads anywhere: the one action is the way back.
    expect(within(p).queryByRole('link', { name: 'Open full page' })).toBeNull();
    expect(within(p).queryByRole('button', { name: 'Copy link' })).toBeNull();
    expect(within(p).getByRole('button', { name: 'Close' })).toBeTruthy();
    // Outlined: the list's header beside it keeps the page's one filled button.
    const back = within(p).getByRole('button', { name: 'Back to Traces' });
    expect(back.classList.contains('pri')).toBe(false);
    await user.click(back);
    // The list it was opened beside stays as it was.
    await waitFor(() => expect(location.hash).toBe('#/traces?range=7d'));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Trace not found' })).toBeNull());
    expect(await table()).toBeTruthy();
  });

  it('a row whose trace is gone says the same, and the rows around it are still a key away', async () => {
    const gone: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`,
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: `trace ${AGENT_TRACE} is not stored` } } }),
    };
    const { user } = renderWithApp({ routes: [gone, ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    const p = await screen.findByRole('complementary', { name: 'Trace not found' });
    expect(within(p).getByText(/^1 of \d+$/)).toBeTruthy();
    const next = rowIds(await table())[1];
    await user.click(within(p).getByRole('button', { name: 'Next' }));
    await waitFor(() => expect(hashQuery().get('peek')).toBe(next));
    // The next row's trace is stored: its steps, and the state is gone.
    expect(await screen.findByRole('list', { name: 'Steps' })).toBeTruthy();
    expect(screen.queryByText('This trace is not stored')).toBeNull();
    expect(screen.queryByRole('complementary', { name: 'Trace not found' })).toBeNull();
  });

  it('any other error keeps the error state: what the server said, and Try again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`,
      reply: () => (fail ? { status: 503, body: { error: { code: 'unavailable', message: 'The trace store is not reachable.' } } } : { body: AGENT_DETAIL }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    const p = await screen.findByRole('complementary', { name: AGENT_TRACE });
    expect(await within(p).findByText('The trace store is not reachable.')).toBeTruthy();
    expect(within(p).queryByText('This trace is not stored')).toBeNull();
    expect(within(p).queryByRole('button', { name: 'Back to Traces' })).toBeNull();
    // The trace may be there: its full page and its link stay.
    expect(within(p).getByRole('link', { name: 'Open full page' })).toBeTruthy();
    fail = false;
    await user.click(within(p).getByRole('button', { name: 'Try again' }));
    expect(await steps()).toBeTruthy();
    await user.click(within(await peek()).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(location.hash).toBe('#/traces'));
  });
});
