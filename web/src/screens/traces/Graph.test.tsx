// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { AGENT_TRACE, fixtures } from './fixtures';
import {
  AGENT_REFUND, AGENT_ROOT, gnode, graphAgentRun, graphAgentRunExpanded, graphFixtures, graphWide, LOOP_CHAT, LOOP_LOOKUP, LOOP_TRACE,
} from './fixtures_graph';
import { layoutGraph } from './graphLayout';

const routes = [...graphFixtures, ...fixtures];
const hashOf = (trace: string) => `#/traces/t/${trace}?tab=graph`;
const drawing = () => screen.findByRole('group', { name: 'Agent graph' });
const nodesOf = (svg: HTMLElement) => within(svg).getAllByRole('button');
const nodeNamed = (svg: HTMLElement, name: string) => nodesOf(svg).find((g) => g.getAttribute('aria-label')!.startsWith(`${name},`))!;
const edgesOf = (svg: HTMLElement) => [...svg.querySelectorAll<SVGPathElement>('path.graph-edge')];
const graphRoute = (reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/graph`, reply });
const modes = () => screen.getByRole('group', { name: 'Graph mode' });
// box is the drawing's viewBox as numbers: x, y, width, height.
const box = (svg: HTMLElement) => svg.getAttribute('viewBox')!.split(' ').map(Number);
// fit is the viewBox Fit gives a graph: the layout and 24 px round it.
const fit = (g: Parameters<typeof layoutGraph>[0]) => {
  const l = layoutGraph(g);
  return [-24, -24, l.width + 48, l.height + 48];
};

describe('trace view: graph', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("$T draws six nodes, the refund and its edge in the error color", async () => {
    const { calls } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name: 'Graph' }).getAttribute('aria-pressed')).toBe('true');
    expect(nodesOf(svg).map((g) => g.getAttribute('aria-label'))).toEqual([
      'invoke_agent support-bot, 1 run, 0 errors, 3.7 s total, $0.00',
      'chat, 1 run, 0 errors, 800 ms total, $0.0012',
      'execute_tool lookup_order, 1 run, 0 errors, 150 ms total, $0.00',
      'retrieval, 1 run, 0 errors, 200 ms total, $0.00',
      'execute_tool refund, 1 run, 1 error, 100 ms total, $0.00',
      'support.reply, 1 run, 0 errors, 2.2 s total, $0.03',
    ]);
    const graphCalls = calls.filter((c) => c.path === `/admin/v1/traces/${AGENT_TRACE}/graph`);
    expect(graphCalls.map((c) => c.query.get('mode'))).toEqual(['aggregated']);

    const refund = nodeNamed(svg, 'execute_tool refund');
    expect(refund.querySelector('rect')!.classList.contains('graph-fail')).toBe(true);
    expect(within(refund).getByText('1 err', { exact: false })).toBeTruthy();
    const failing = svg.querySelectorAll('path.graph-fail');
    expect(failing).toHaveLength(1);
    expect(failing[0].getAttribute('data-from')).toBe(AGENT_ROOT);
    expect(failing[0].getAttribute('data-to')).toBe(AGENT_REFUND);
    expect(nodesOf(svg).filter((g) => g.querySelector('rect.graph-fail'))).toEqual([refund]);
    expect(edgesOf(svg)).toHaveLength(9);
    expect(svg.querySelectorAll('path.graph-edge-next')).toHaveLength(4);
    expect(svg.querySelectorAll('.graph-loop')).toHaveLength(0);
    expect(svg.querySelectorAll('.graph-count')).toHaveLength(0); // every count is 1
    const chat = nodeNamed(svg, 'chat');
    expect(chat.querySelector('svg.i')).toBeTruthy(); // the type icon
    expect(chat.textContent).toContain('×1');
    expect(chat.textContent).toContain('$0.0012');
  });

  it('the loop trace draws the loop mark and the back arc; Expanded draws the chain', async () => {
    const { user, calls } = renderWithApp({ routes, hash: hashOf(LOOP_TRACE) });
    let svg = await drawing();
    expect(nodesOf(svg)).toHaveLength(3);
    const marked = nodesOf(svg).filter((g) => g.querySelector('.graph-loop'));
    expect(marked.map((g) => g.getAttribute('aria-label'))).toEqual([
      'chat, 12 runs, 0 errors, 9.6 s total, $0.01, loop',
      'execute_tool lookup_order, 12 runs, 0 errors, 1.8 s total, $0.00, loop',
    ]);
    expect(marked[0].querySelector('.graph-loop title')?.textContent).toBe('Loop');
    const arcs = svg.querySelectorAll('path.graph-arc');
    expect(arcs).toHaveLength(1);
    expect([arcs[0].getAttribute('data-from'), arcs[0].getAttribute('data-to')]).toEqual([LOOP_LOOKUP, LOOP_CHAT]);
    expect([...svg.querySelectorAll('.graph-count')].map((t) => t.textContent)).toEqual(['12', '12', '12', '11']);
    const widths = edgesOf(svg).map((p) => p.getAttribute('stroke-width'));
    expect(widths.slice(0, 3)).toEqual(['4', '4', '4']);

    await user.click(within(modes()).getByRole('button', { name: 'Expanded' }));
    await waitFor(() => expect(nodesOf(screen.getByRole('group', { name: 'Agent graph' }))).toHaveLength(25));
    svg = screen.getByRole('group', { name: 'Agent graph' });
    expect(svg.querySelectorAll('.graph-loop')).toHaveLength(0);
    expect(svg.querySelectorAll('path.graph-arc')).toHaveLength(0);
    expect(within(modes()).getByRole('button', { name: 'Expanded' }).getAttribute('aria-pressed')).toBe('true');
    const modesAsked = calls.filter((c) => c.path === `/admin/v1/traces/${LOOP_TRACE}/graph`).map((c) => c.query.get('mode'));
    expect(modesAsked).toEqual(['aggregated', 'expanded']);
  });

  it('a truncated expanded graph says so and offers aggregated', async () => {
    const wide = graphRoute((req) => ({ body: req.query.get('mode') === 'expanded' ? { ...graphWide(250), truncated: true } : graphAgentRun }));
    const { user } = renderWithApp({ routes: [wide, ...routes], hash: hashOf(AGENT_TRACE) });
    await drawing();
    expect(screen.queryByText('Showing the first 200 runs.')).toBeNull();
    await user.click(within(modes()).getByRole('button', { name: 'Expanded' }));
    expect(await screen.findByText('Showing the first 200 runs.')).toBeTruthy();
    expect(nodesOf(await drawing())).toHaveLength(251);
    await user.click(screen.getByRole('button', { name: 'Show aggregated' }));
    await waitFor(() => expect(nodesOf(screen.getByRole('group', { name: 'Agent graph' }))).toHaveLength(6));
    expect(within(modes()).getByRole('button', { name: 'Aggregated' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByText('Showing the first 200 runs.')).toBeNull();
  });

  it('notes hidden edges, folded steps and a summary not built yet', async () => {
    const noted = graphRoute(() => ({ body: { ...graphAgentRun, truncated: true, folded: 3, stale: true } }));
    renderWithApp({ routes: [noted, ...routes], hash: hashOf(AGENT_TRACE) });
    await drawing();
    expect(screen.getByText('Some edges are hidden: the graph has more than 2,000.')).toBeTruthy();
    expect(screen.getByText('3 steps are folded into other nodes.')).toBeTruthy();
    expect(screen.getByText('The trace summary is not built yet.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Show aggregated' })).toBeNull();
  });

  it('shows the server message when the graph cannot be read', async () => {
    const gone = graphRoute(() => ({ status: 404, body: { error: { code: 'not_found', message: `trace ${AGENT_TRACE} is not stored` } } }));
    renderWithApp({ routes: [gone, ...routes], hash: hashOf(AGENT_TRACE) });
    expect(await screen.findByText(`trace ${AGENT_TRACE} is not stored`)).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Graph mode' })).toBeTruthy(); // the switch stays
  });

  it('Tab reaches the first node, Enter opens its panel, and a run opens the Tree at that span', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    screen.getByRole('button', { name: 'Fit' }).focus();
    await user.tab();
    const root = nodesOf(svg)[0];
    expect(document.activeElement).toBe(root);
    await user.tab();
    expect(document.activeElement).toBe(nodesOf(svg)[1]);
    await user.tab({ shift: true });
    await user.keyboard('{Enter}');
    const panel = await screen.findByRole('complementary', { name: 'invoke_agent support-bot' });
    expect(root.querySelector('rect')!.classList.contains('graph-selected')).toBe(true);
    const facts = Object.fromEntries([...panel.querySelectorAll('dt')].map((dt) => [dt.textContent, dt.nextElementSibling!.textContent]));
    expect(facts).toMatchObject({ Type: 'agent', Runs: '1', Errors: '0', 'Total time': '3.7 s', 'p95 time': '3.7 s', 'Subtree cost': '$0.03', Loop: 'no' });
    expect(within(panel).queryByText(/more in the Tree/)).toBeNull();

    await user.click(within(panel).getByRole('button', { name: 'Run 1 · b7ad6b7169203331' }));
    expect(location.hash).toBe(`#/traces/t/${AGENT_TRACE}?span=b7ad6b7169203331`);
  });

  it('a node with more runs than its list points to the Tree; Space selects too', async () => {
    const many = { ...graphAgentRun, nodes: graphAgentRun.nodes.map((n, i) => (i === 1 ? { ...n, count: 25 } : n)) };
    const { user } = renderWithApp({ routes: [graphRoute(() => ({ body: many })), ...routes], hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    nodeNamed(svg, 'chat').focus();
    await user.keyboard(' ');
    const panel = await screen.findByRole('complementary', { name: 'chat' });
    expect(within(panel).getAllByRole('button', { name: /^Run \d+ · / })).toHaveLength(1);
    expect(within(panel).getByText('and 24 more in the Tree')).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('complementary', { name: 'chat' })).toBeNull();
  });

  it('the wheel zooms through the viewBox and Fit restores it', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const fit = svg.getAttribute('viewBox');
    const [, , w, h] = fit!.split(' ').map(Number);
    fireEvent.wheel(svg, { deltaY: 100 });
    const out = svg.getAttribute('viewBox')!.split(' ').map(Number);
    expect(out[2]).toBeCloseTo(w * 1.1);
    expect(out[3]).toBeCloseTo(h * 1.1);
    fireEvent.wheel(svg, { deltaY: -100 });
    fireEvent.wheel(svg, { deltaY: -100 });
    expect(svg.getAttribute('viewBox')!.split(' ').map(Number)[2]).toBeCloseTo(w / 1.1);
    await user.click(screen.getByRole('button', { name: 'Fit' }));
    expect(svg.getAttribute('viewBox')).toBe(fit);
  });

  it('the wheel stops the page scrolling, and zoom stays between a twentieth and four times the fitted width', async () => {
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const [, , w, h] = box(svg);
    expect(fireEvent.wheel(svg, { deltaY: 100 })).toBe(false); // its default, the page's scroll, is prevented
    for (let i = 0; i < 40; i++) fireEvent.wheel(svg, { deltaY: 100 });
    expect(box(svg)[2]).toBeCloseTo(w * 4);
    expect(box(svg)[3]).toBeCloseTo(h * 4);
    for (let i = 0; i < 80; i++) fireEvent.wheel(svg, { deltaY: -100 });
    expect(box(svg)[2]).toBeCloseTo(w / 20);
    expect(box(svg)[3]).toBeCloseTo(h / 20);
  });

  it('a mode change starts the new layout fitted', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(box(svg)).toEqual(fit(graphAgentRun));
    fireEvent.wheel(svg, { deltaY: 100 });
    expect(box(svg)).not.toEqual(fit(graphAgentRun));
    await user.click(within(modes()).getByRole('button', { name: 'Expanded' }));
    await waitFor(() => expect(box(screen.getByRole('group', { name: 'Agent graph' }))).toEqual(fit(graphAgentRunExpanded)));
  });

  it('dragging the background pans; a right button does not', async () => {
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const [x, y, w] = box(svg);
    // jsdom lays nothing out, so a pixel is one viewBox unit.
    fireEvent.pointerDown(svg, { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(svg, { pointerId: 1, pointerType: 'mouse', clientX: 110, clientY: 120 });
    fireEvent.pointerUp(svg, { pointerId: 1, pointerType: 'mouse', button: 0 });
    expect(box(svg).slice(0, 3)).toEqual([x - 10, y - 20, w]);

    fireEvent.pointerDown(svg, { pointerId: 1, pointerType: 'mouse', button: 2, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(svg, { pointerId: 1, pointerType: 'mouse', clientX: 150, clientY: 150 });
    expect(box(svg).slice(0, 3)).toEqual([x - 10, y - 20, w]);
  });

  it('a pinch with one finger on a node zooms; a node pressed alone does not pan and stays a click', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const root = nodesOf(svg)[0];
    const before = box(svg);
    fireEvent.pointerDown(root, { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 0, clientY: 0 });
    fireEvent.pointerMove(svg, { pointerId: 1, pointerType: 'mouse', clientX: 40, clientY: 40 });
    fireEvent.pointerUp(svg, { pointerId: 1, pointerType: 'mouse', button: 0 });
    expect(box(svg)).toEqual(before);
    await user.click(root);
    expect(await screen.findByRole('complementary', { name: 'invoke_agent support-bot' })).toBeTruthy();

    // Fingers 100 px apart, the first on a node, move to 200 px apart: the drawing zooms in twice.
    fireEvent.pointerDown(root, { pointerId: 11, pointerType: 'touch', button: 0, clientX: 0, clientY: 0 });
    fireEvent.pointerDown(svg, { pointerId: 12, pointerType: 'touch', button: 0, clientX: 100, clientY: 0 });
    fireEvent.pointerMove(svg, { pointerId: 12, pointerType: 'touch', clientX: 200, clientY: 0 });
    expect(box(svg)[2]).toBeCloseTo(before[2] / 2);
    expect(box(svg)[3]).toBeCloseTo(before[3] / 2);
  });

  it('a long name is cut by characters, never inside an emoji', async () => {
    const name = `${'x'.repeat(21)}${'\u{1F600}'.repeat(5)}`; // 26 characters, 31 UTF-16 units: one past the 25 that fit
    const one = graphRoute(() => ({ body: { ...graphAgentRun, nodes: [gnode('a', { name })], edges: [] } }));
    renderWithApp({ routes: [one, ...routes], hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(svg.querySelector('.graph-name')!.textContent).toBe(`${'x'.repeat(21)}\u{1F600}...`);
  });

  it('at 390 px the drawing fills the width and the toolbar stays above it', async () => {
    vi.stubGlobal('innerWidth', 390);
    window.dispatchEvent(new Event('resize'));
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(svg.getAttribute('width')).toBe('100%');
    const bar = screen.getByRole('button', { name: 'Fit' }).closest('.graph-bar')!;
    expect(bar.contains(modes())).toBe(true);
    expect(bar.compareDocumentPosition(svg) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(svg.classList.contains('graph-svg')).toBe(true); // touch-action: none, so a drag pans the drawing
  });
});
