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
const table = () => screen.findByRole('table', { name: 'Traces' });
const peek = () => screen.findByRole('complementary', { name: 'invoke_agent support-bot' });
const steps = async () => within(await peek()).findByRole('list', { name: 'Spans' });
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
    expect(within(step).getByRole('tablist', { name: 'Step' })).toBeTruthy();
    // The list is still there, its open row marked.
    expect(name.closest('tr')!.getAttribute('aria-current')).toBeTruthy();
    expect(document.querySelector('.peek-layout')!.hasAttribute('data-peek')).toBe(true);
    // The toolbar is the layout's own, above the list, so it folds to the search while the trace is open.
    expect(screen.getByRole('toolbar', { name: 'Traces' }).closest('.peek-layout[data-peek] > .peek-side > .peek-tb')).not.toBeNull();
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
    // The step and its tab belong to the trace that was left.
    expect(hashQuery().get('span')).toBeNull();
    expect(hashQuery().get('tab')).toBeNull();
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

  it('a change of the filter closes the open trace', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}` });
    await peek();
    await user.type(screen.getByRole('textbox', { name: 'Search traces' }), 'invoke_agent{Enter}');
    await waitFor(() => expect(hashQuery().get('q')).toBe('name:invoke_agent*'));
    expect(hashQuery().get('peek')).toBeNull();
    expect(hashQuery().get('span')).toBeNull();
    await waitFor(() => expect(document.querySelector('.peek')).toBeNull());
  });

  it('a step that called a model shows its messages, and picking it is in the address', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const list = await steps();
    await user.click(stepRow(list, 1));
    await waitFor(() => expect(location.hash).toBe(`#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}`));
    const step = within(await peek()).getByRole('region', { name: 'Step' });
    expect(await within(step).findByRole('heading', { name: 'chat', level: 2 })).toBeTruthy();
    const input = within(step).getByRole('region', { name: 'Input' });
    expect((await within(input).findByText('Where is order 1234?')).closest('article')!.getAttribute('aria-label')).toBe('User message');
    expect(within(step).getByRole('region', { name: 'Output' })).toBeTruthy();
    await user.click(within(within(input).getByRole('group', { name: 'Input format' })).getByRole('button', { name: 'JSON' }));
    // The whole section, not its first code block: the system turn comes first.
    await waitFor(() => expect(input.textContent).toContain('"content": "Where is order 1234?"'));
    // Attributes and Feedback start folded beside the list; a tab opens one and is kept in the address.
    expect(within(step).getByRole('button', { name: 'Attributes' }).getAttribute('aria-expanded')).toBe('false');
    await user.click(within(step).getByRole('tab', { name: 'Attributes' }));
    await waitFor(() => expect(hashQuery().get('tab')).toBe('attributes'));
    expect(within(step).getByRole('button', { name: 'Attributes' }).getAttribute('aria-expanded')).toBe('true');
    // Picking another step drops the tab.
    await user.click(stepRow(list, 2));
    await waitFor(() => expect(hashQuery().get('tab')).toBeNull());
  });

  it('opens at the step and the tab its address names, and links to the full page at that step', async () => {
    renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S5.span_id}&tab=feedback` });
    const p = await peek();
    const step = await within(p).findByRole('region', { name: 'Step' });
    expect(await within(step).findByRole('heading', { name: S5.name, level: 2 })).toBeTruthy();
    expect(within(step).getByRole('tab', { name: 'Feedback' }).getAttribute('aria-selected')).toBe('true');
    expect(within(step).getByRole('button', { name: 'Feedback' }).getAttribute('aria-expanded')).toBe('true');
    expect(stepRow(await steps(), 4).getAttribute('aria-pressed')).toBe('true');
    expect(within(p).getByRole('link', { name: 'Open full page' }).getAttribute('href')).toBe(`#/traces/t/${AGENT_TRACE}?span=${S5.span_id}`);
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

  it('on a phone, where the step is under the steps, a pressed row brings it into view', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    const list = await steps();
    const body = list.closest<HTMLElement>('.trb')!;
    // jsdom lays nothing out: the step is said to start 480px under the top of what scrolls.
    const rect = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      return { top: this.classList.contains('trb-detail') ? 480 : 0 } as DOMRect;
    });
    try {
      await user.click(stepRow(list, 3));
      await waitFor(() => expect(body.scrollTop).toBe(480));
    } finally {
      rect.mockRestore();
    }
  });

  it('a step that went through bobr shows the call in the same place', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}` });
    await user.click(stepRow(await steps(), 5));
    await waitFor(() => expect(hashQuery().get('span')).toBe(AGENT_CALL.call_id));
    const step = within(await peek()).getByRole('region', { name: 'Step' });
    expect(await within(step).findByRole('heading', { name: 'support.reply', level: 2 })).toBeTruthy();
    expect(within(step).getByRole('tablist', { name: 'Step' })).toBeTruthy();
  });

  it('shows the steps as a timeline, with the same step picked', async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}` });
    const p = await peek();
    await steps();
    const view = within(p).getByRole('group', { name: 'View' });
    expect(within(view).getAllByRole('button').map((b) => b.textContent)).toEqual(['Tree', 'Timeline', 'Graph']);
    await user.click(within(view).getByRole('button', { name: 'Timeline' }));
    const bars = await within(p).findByRole('list', { name: 'Timeline' });
    expect(within(p).queryByRole('list', { name: 'Spans' })).toBeNull();
    // The bars are in the order the steps started, so the picked one is found by its mark, not its place.
    const on = within(bars).getAllByRole('button', { pressed: true });
    expect(on).toHaveLength(1);
    expect(on[0].textContent).toContain('chat');
    expect(within(within(p).getByRole('region', { name: 'Step' })).getByRole('heading', { name: 'chat', level: 2 })).toBeTruthy();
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
    expect(within(view).getAllByRole('button').map((b) => b.textContent)).toEqual(['Tree', 'Timeline']);
    cleanup();
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [], calls: [] }), ...routes], hash: `#/traces?peek=${AGENT_TRACE}` });
    expect(await within(await peek()).findByText('This trace has no spans.')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'View' })).toBeNull();
  });

  it('says so when the trace is not stored, and still closes', async () => {
    const { user } = renderWithApp({ routes, hash: '#/traces?peek=1af7651916cd43dd8448eb211c80319c' });
    const p = await screen.findByRole('complementary', { name: '1af7651916cd43dd8448eb211c80319c' });
    expect(await within(p).findByText('trace 1af7651916cd43dd8448eb211c80319c is not stored')).toBeTruthy();
    expect(within(p).getByRole('button', { name: 'Try again' })).toBeTruthy();
    await user.click(within(p).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(location.hash).toBe('#/traces'));
  });
});
