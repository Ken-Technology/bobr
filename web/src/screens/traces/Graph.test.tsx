// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { AGENT_TRACE, fixtures } from './fixtures';
import {
  AGENT_REFUND, AGENT_ROOT, gnode, graphAgentRun, graphAgentRunExpanded, graphFixtures, graphWide, LOOP_CHAT, LOOP_LOOKUP, LOOP_TRACE,
} from './fixtures_graph';
import { layoutGraph, NODE_H, NODE_W } from './graphLayout';

const routes = [...graphFixtures, ...fixtures];
const hashOf = (trace: string) => `#/traces/t/${trace}?tab=graph`;
const drawing = () => screen.findByRole('group', { name: 'Agent graph' });
const nodesOf = (svg: HTMLElement) => within(svg).getAllByRole('button');
const nodeNamed = (svg: HTMLElement, name: string) => nodesOf(svg).find((g) => g.getAttribute('aria-label')!.startsWith(`${name},`))!;
const edgesOf = (svg: HTMLElement) => [...svg.querySelectorAll<SVGPathElement>('path.graph-edge')];
const graphRoute = (reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/graph`, reply });
const modes = () => screen.getByRole('group', { name: 'Graph mode' });
// box is the drawing's viewBox as numbers: x, y, width, height. It is the graph's own size and never changes.
const box = (svg: HTMLElement) => svg.getAttribute('viewBox')!.split(' ').map(Number);
// own is that box for a graph: the layout and 24 px round it.
const own = (g: Parameters<typeof layoutGraph>[0]) => {
  const l = layoutGraph(g);
  return [-24, -24, l.width + 48, l.height + 48];
};
// size is how large the drawing is on the page, in pixels: its own size times the zoom.
const size = (svg: HTMLElement) => [Number(svg.getAttribute('width')), Number(svg.getAttribute('height'))];
// canvas is the box the drawing scrolls in.
const canvas = (svg: HTMLElement) => svg.parentElement as HTMLElement;
// roomFor gives every graph's box a size before it is drawn, as a laid out page has one: jsdom lays nothing out.
function roomFor(width: number, height: number) {
  for (const [prop, value] of [['clientWidth', width], ['clientHeight', height]] as const) {
    vi.spyOn(HTMLElement.prototype, prop, 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('graph-canvas') ? value : 0;
    });
  }
}

describe('trace view: graph', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("$T draws six nodes, the edge to the refund in the error color, and says the refund failed by its mark alone", async () => {
    const { calls } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name: 'Graph' }).getAttribute('aria-pressed')).toBe('true');
    expect(nodesOf(svg).map((g) => g.getAttribute('aria-label'))).toEqual([
      'invoke_agent support-bot, 1 run, 0 errors, 3.7\u00a0s total, $0.0270',
      'chat small-1, 1 run, 0 errors, 800\u00a0ms total, $0.0012',
      'execute_tool lookup_order, 1 run, 0 errors, 150\u00a0ms total',
      'retrieval, 1 run, 0 errors, 200\u00a0ms total',
      'execute_tool refund, 1 run, 1 error, 100\u00a0ms total',
      'chat large-1, 1 run, 0 errors, 2.2\u00a0s total, $0.0258',
    ]);
    const graphCalls = calls.filter((c) => c.path === `/admin/v1/traces/${AGENT_TRACE}/graph`);
    expect(graphCalls.map((c) => c.query.get('mode'))).toEqual(['aggregated']);

    const refund = nodeNamed(svg, 'execute_tool refund');
    // One state, said once: the mark is red, and the box and its numbers are as every node's.
    expect(within(refund).getByRole('img', { name: 'Error' }).getAttribute('data-tone')).toBe('fail');
    expect(refund.querySelector('rect')!.getAttribute('class')).toBeNull();
    // The numbers are the kit's small measure chips, as a step's are in the timeline and the tree.
    expect([...refund.querySelectorAll('.graph-nums .chip')].map((c) => c.className)).toEqual(['chip sm', 'chip sm']);
    expect(within(refund).getByText('1 err')).toBeTruthy();
    const failing = svg.querySelectorAll('path.graph-fail');
    expect(failing).toHaveLength(1);
    expect(failing[0].getAttribute('data-from')).toBe(AGENT_ROOT);
    expect(failing[0].getAttribute('data-to')).toBe(AGENT_REFUND);
    // The root's edges share a rail, and the one to chat large-1 goes on past the refund: the red line is the
    // refund's own branch, from the rail to its box, and the rail under it is a neutral line with no arrow.
    const startOf = (p: Element) => /^M (\S+) (\S+)/.exec(p.getAttribute('d')!)!.slice(1).map(Number);
    const passing = svg.querySelector(`path[data-from="${AGENT_ROOT}"][data-to="tool:execute_tool lookup_order"]`)!;
    const trunk = svg.querySelectorAll('path.graph-trunk');
    expect(trunk).toHaveLength(1);
    expect(startOf(trunk[0])).toEqual(startOf(passing)); // the trunk leaves the root where the passing edges do
    expect(trunk[0].classList.contains('graph-fail')).toBe(false);
    expect(trunk[0].hasAttribute('marker-end')).toBe(false);
    expect(startOf(failing[0])[1]).toBeGreaterThan(startOf(passing)[1]); // it starts lower, at the refund's own level
    expect(failing[0].getAttribute('marker-end')).toMatch(/f\)$/); // the red arrow
    expect(edgesOf(svg)).toHaveLength(9);
    expect(svg.querySelectorAll('path.graph-edge-next')).toHaveLength(4);
    expect(svg.querySelectorAll('.graph-loop')).toHaveLength(0);
    expect(svg.querySelectorAll('.graph-count')).toHaveLength(0); // every count is 1
    const chat = nodeNamed(svg, 'chat small-1');
    expect(chat.querySelector('svg.i')).toBeTruthy(); // the type icon
    expect(chat.textContent).not.toContain('×');                    // one step: only a count of 2 or more is drawn
    expect(chat.textContent).toContain('$0.0012');
    // A step with no cost of its own says none, as its row in the tree does.
    expect(nodeNamed(svg, 'retrieval').textContent).not.toContain('$');
  });

  it("a node says its step's name and cost as the tree's row of that step does", async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces/t/${AGENT_TRACE}` });
    const tree = await screen.findByRole('list', { name: 'Steps' });
    // Each row's name with its model, and the cost on its chip when it shows one.
    const said = [...tree.querySelectorAll('.tv-row')].map((li) => {
      const cost = [...li.querySelectorAll('.tv-chips .chip')].map((c) => c.textContent!).find((t) => t.startsWith('$'));
      return `${li.querySelector('.tv-name')!.textContent}${cost ? `, ${cost}` : ''}`;
    });
    expect(said[0]).toBe('invoke_agent support-bot, $0.0270'); // the root holds the cost of the steps under it
    expect(said[said.length - 1]).toBe('chat large-1, $0.0258'); // a call through the gateway is named by its span and its model
    await user.click(within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name: 'Graph' }));
    const nodes = nodesOf(await drawing()).map((g) => {
      const [name, , , , cost] = g.getAttribute('aria-label')!.split(', ');
      return `${name}${cost ? `, ${cost}` : ''}`;
    });
    expect(nodes).toEqual(said);
  });

  it("a node starts with its step's status mark, then its kind's icon, both as the tree's row of that step has them", async () => {
    const { user } = renderWithApp({ routes, hash: `#/traces/t/${AGENT_TRACE}` });
    const tree = await screen.findByRole('list', { name: 'Steps' });
    const drawn = (svg: Element | null) => svg!.innerHTML;
    const said = [...tree.querySelectorAll('.tv-row')].map((li) => [li.querySelector('.tv-si')!.getAttribute('aria-label'), drawn(li.querySelector('.tv-kind svg'))]);
    // The root went on after the refund failed: it recovered, in the graph as in the tree.
    expect(said.map(([mark]) => mark)).toEqual(['Recovered: 1 step under it failed', 'Success', 'Success', 'Success', 'Error', 'Success']);
    await user.click(within(screen.getByRole('group', { name: 'View' })).getByRole('button', { name: 'Graph' }));
    const nodes = nodesOf(await drawing());
    expect(nodes.map((g) => [within(g).getByRole('img').getAttribute('aria-label'), drawn(g.querySelector(':scope > svg.i'))])).toEqual(said);
    // The mark is the first thing in the node after its box.
    for (const g of nodes) expect([...g.children].slice(0, 3).map((c) => c.tagName.toLowerCase())).toEqual(['rect', 'foreignobject', 'svg']);
  });

  it('opens fitted to its box when it is larger than it, so the whole graph shows; Reset zoom is still its own size', async () => {
    const [, , w, h] = own(graphAgentRun);
    roomFor(w * 2, h * 0.75);
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(size(svg)).toEqual([w * 0.75, h * 0.75]);
    // The wheel goes back out to the size it opened at and no further.
    fireEvent.wheel(canvas(svg), { deltaY: -100, ctrlKey: true });
    for (let i = 0; i < 40; i++) fireEvent.wheel(canvas(svg), { deltaY: 100, ctrlKey: true });
    expect(size(svg)).toEqual([w * 0.75, h * 0.75]);
    await user.click(screen.getByRole('button', { name: 'Reset zoom' }));
    expect(size(svg)).toEqual([w, h]);
    // After Reset zoom the wheel still goes out to the size it opened at, and no further: the whole graph again.
    for (let i = 0; i < 40; i++) fireEvent.wheel(canvas(svg), { deltaY: 100, ctrlKey: true });
    expect(size(svg)).toEqual([w * 0.75, h * 0.75]);
    await user.click(screen.getByRole('button', { name: 'Reset zoom' }));
    expect(size(svg)).toEqual([w, h]);
    // It is fitted once: what a person does with it after that stands.
    await user.click(nodesOf(svg)[0]);
    expect(size(svg)).toEqual([w, h]);
  });

  it('says what its lines mean in a legend at the end of its bar: a sample of each kind of line the graph draws, and its word', async () => {
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const legend = screen.getByRole('list', { name: 'Lines' });
    // It is the bar's last part, at the graph's top right corner: it takes no room from the drawing and lies on no node.
    expect(legend.parentElement!.className).toBe('graph-bar');
    expect(legend.parentElement!.lastElementChild).toBe(legend);
    expect(svg.contains(legend)).toBe(false);
    const items = () => within(screen.getByRole('list', { name: 'Lines' })).getAllByRole('listitem');
    // The agent run has all three: a solid line to a step its step started, a dashed one to the step that started
    // next, and the red branch to the step that failed. A sample is drawn by the rules its edges are drawn by.
    expect(items().map((li) => [li.textContent, li.querySelector('path')!.getAttribute('class')])).toEqual([
      ['Calls', 'graph-edge'], ['Next', 'graph-edge graph-edge-next'], ['Failed', 'graph-edge graph-fail'],
    ]);
    // The word is the legend; the sample is not read out, and each entry says the whole in a sentence on hover.
    expect(items().map((li) => [li.querySelector('svg')!.getAttribute('aria-hidden'), li.getAttribute('title')])).toEqual([
      ['true', 'Solid: a step started this step'], ['true', 'Dashed: the step that started next'], ['true', 'Red: the branch to a step that failed'],
    ]);
    // The samples are not edges of the drawing.
    expect(edgesOf(svg).some((e) => e.closest('.graph-legend'))).toBe(false);
    cleanup();
    // A graph with no failing edge and no next edge has no entry for either: the legend says only what is drawn.
    const plain = { ...graphAgentRun, edges: graphAgentRun.edges.filter((e) => e.kind === 'calls').map((e) => ({ ...e, failing: false })) };
    renderWithApp({ routes: [graphRoute(() => ({ body: plain })), ...routes], hash: hashOf(AGENT_TRACE) });
    await drawing();
    expect(items().map((li) => li.textContent)).toEqual(['Calls']);
    cleanup();
    // One with no line has no legend.
    const alone = { ...graphAgentRun, nodes: graphAgentRun.nodes.slice(0, 1), edges: [] };
    renderWithApp({ routes: [graphRoute(() => ({ body: alone })), ...routes], hash: hashOf(AGENT_TRACE) });
    await drawing();
    expect(screen.queryByRole('list', { name: 'Lines' })).toBeNull();
  });

  it('the last node is as far from the bottom of the drawing as the first is from its top, and a drawing smaller than its box sits in its middle both ways', async () => {
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const [, y, , h] = box(svg);
    const tops = nodesOf(svg).map((g) => Number(/translate\(\S+ (\S+)\)/.exec(g.getAttribute('transform')!)![1]));
    expect(Math.min(...tops) - y).toBe(24);
    expect(y + h - (Math.max(...tops) + NODE_H)).toBe(24);
    // jsdom lays nothing out, so the sheet says the rest: the box is a flex box and the drawing's margins are auto,
    // so room the drawing does not take is shared above and below it as it is at its sides, and a drawing larger
    // than the box starts at its top left and scrolls.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/graph.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toMatch(/\.traces-page \.graph-canvas\{[^}]*display:flex/);
    expect(css).toContain('.traces-page .graph-svg{display:block;flex:none;margin:auto}');
  });

  it('opens at its own size in a box with room for it, never over it', async () => {
    const [, , w, h] = own(graphAgentRun);
    roomFor(w * 3, h * 3);
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    expect(size(await drawing())).toEqual([w, h]);
  });

  it('a graph too large to fit at half its size opens at half, with the step that failed in the middle, or else the first step', async () => {
    const [, , w, h] = own(graphAgentRun);
    const [boxW, boxH] = [w / 8, h / 8];
    roomFor(boxW, boxH);
    // The middle of a node, on the page at half size, from the drawing's corner.
    const middle = (id: string) => {
      const at = layoutGraph(graphAgentRun).nodes.find((n) => n.id === id)!;
      return [(at.x + NODE_W / 2 + 24) / 2 - boxW / 2, (at.y + NODE_H / 2 + 24) / 2 - boxH / 2];
    };
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    let svg = await drawing();
    expect(size(svg)).toEqual([w / 2, h / 2]);
    expect([canvas(svg).scrollLeft, canvas(svg).scrollTop]).toEqual(middle(AGENT_REFUND));
    cleanup();

    const passed = { ...graphAgentRun, nodes: graphAgentRun.nodes.map((n) => ({ ...n, errors: 0 })), edges: graphAgentRun.edges.map((e) => ({ ...e, failing: false })) };
    renderWithApp({ routes: [graphRoute(() => ({ body: passed })), ...routes], hash: hashOf(AGENT_TRACE) });
    svg = await drawing();
    expect(size(svg)).toEqual([w / 2, h / 2]);
    expect([canvas(svg).scrollLeft, canvas(svg).scrollTop]).toEqual(middle(AGENT_ROOT));
  });

  it('a node whose steps the trace does not hold keeps the name and the cost the graph gives', async () => {
    const other = graphRoute(() => ({ body: { ...graphAgentRun, nodes: [gnode('a', { name: 'plan', span_ids: ['not-in-the-trace'], subtree_cost_usd: 0.5 })], edges: [] } }));
    renderWithApp({ routes: [other, ...routes], hash: hashOf(AGENT_TRACE) });
    expect(nodesOf(await drawing()).map((g) => g.getAttribute('aria-label'))).toEqual(['plan, 1 run, 0 errors, 0\u00a0ms total, $0.5000']);
  });

  it('the loop trace draws the loop mark and the back arc; Expanded draws the chain', async () => {
    const { user, calls } = renderWithApp({ routes, hash: hashOf(LOOP_TRACE) });
    let svg = await drawing();
    expect(nodesOf(svg)).toHaveLength(3);
    const marked = nodesOf(svg).filter((g) => g.querySelector('.graph-loop'));
    expect(marked.map((g) => g.getAttribute('aria-label'))).toEqual([
      'chat small-1, 12 runs, 0 errors, 9.6\u00a0s total, $0.0144, loop',
      'execute_tool lookup_order, 12 runs, 0 errors, 1.8\u00a0s total, loop',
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
    screen.getByRole('button', { name: 'Reset zoom' }).focus();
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
    // Cost is what the node's box says, the steps under it included; the node's own is beside it.
    expect(facts).toMatchObject({ Type: 'agent', Runs: '1', Errors: '0', 'Total time': '3.7\u00a0s', 'p95 time': '3.7\u00a0s', Cost: '$0.0270', 'Own cost': '$0.0000', Loop: 'No' });
    expect(panel.querySelector('dl')!.className).toContain('kv'); // the kit's rows of keys and values
    expect(within(panel).getByRole('heading', { name: 'Runs' })).toBeTruthy();
    expect(within(panel).queryByText(/more in the Tree/)).toBeNull();

    await user.click(within(panel).getByRole('button', { name: 'Run 1 · b7ad6b7169203331' }));
    expect(location.hash).toBe(`#/traces/t/${AGENT_TRACE}?span=b7ad6b7169203331`);
  });

  it('a node with more runs than its list points to the Tree; Space selects too', async () => {
    const many = { ...graphAgentRun, nodes: graphAgentRun.nodes.map((n, i) => (i === 1 ? { ...n, count: 25 } : n)) };
    const { user } = renderWithApp({ routes: [graphRoute(() => ({ body: many })), ...routes], hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(nodeNamed(svg, 'chat small-1').textContent).toContain('×25');
    nodeNamed(svg, 'chat small-1').focus();
    await user.keyboard(' ');
    const panel = await screen.findByRole('complementary', { name: 'chat small-1' });
    expect(within(panel).getAllByRole('button', { name: /^Run \d+ · / })).toHaveLength(1);
    expect(within(panel).getByText('and 24 more in the Tree')).toBeTruthy();
    await user.click(within(panel).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('complementary', { name: 'chat small-1' })).toBeNull();
  });

  it("at its own size the drawing is a pixel a unit, so a node's text is the page's size; Ctrl and the wheel zoom in and Reset zoom goes back", async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const [, , w, h] = box(svg);
    expect(box(svg)).toEqual(own(graphAgentRun));
    expect(size(svg)).toEqual([w, h]); // one unit of the layout is one pixel
    fireEvent.wheel(canvas(svg), { deltaY: -100, ctrlKey: true });
    expect(size(svg)[0]).toBeCloseTo(w * 1.1);
    expect(size(svg)[1]).toBeCloseTo(h * 1.1);
    fireEvent.wheel(canvas(svg), { deltaY: -100, metaKey: true });
    expect(size(svg)[0]).toBeCloseTo(w * 1.21);
    expect(box(svg)).toEqual(own(graphAgentRun)); // the zoom is the drawing's size, never its viewBox
    await user.click(screen.getByRole('button', { name: 'Reset zoom' }));
    expect(size(svg)).toEqual([w, h]);
  });

  it('a plain wheel scrolls the box; the zoom stays between the drawing\'s own size and four times it', async () => {
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const [, , w, h] = box(svg);
    expect(fireEvent.wheel(canvas(svg), { deltaY: 100 })).toBe(true); // left to the browser: it scrolls the box
    expect(size(svg)).toEqual([w, h]);
    expect(fireEvent.wheel(canvas(svg), { deltaY: 100, ctrlKey: true })).toBe(false); // the page itself must not zoom
    for (let i = 0; i < 40; i++) fireEvent.wheel(canvas(svg), { deltaY: 100, ctrlKey: true });
    expect(size(svg)).toEqual([w, h]); // never under its own size: the text is never smaller than the page's
    for (let i = 0; i < 80; i++) fireEvent.wheel(canvas(svg), { deltaY: -100, ctrlKey: true });
    expect(size(svg)[0]).toBeCloseTo(w * 4);
    expect(size(svg)[1]).toBeCloseTo(h * 4);
  });

  it('Fit scales the drawing under its own size to show the whole graph, the wheel zooms from there, and Reset zoom returns to its own size', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const [, , w, h] = box(svg);
    expect(size(svg)).toEqual([w, h]); // a box with no size yet fits nothing, so it opened at its own size
    // The box the drawing scrolls in is half as wide as the drawing, and a quarter over its height.
    Object.defineProperty(canvas(svg), 'clientWidth', { value: w / 2, configurable: true });
    Object.defineProperty(canvas(svg), 'clientHeight', { value: h * 1.25, configurable: true });
    const bar = screen.getByRole('button', { name: 'Reset zoom' }).closest('.graph-bar')!;
    expect(within(bar as HTMLElement).getAllByRole('button').slice(-2).map((b) => b.textContent)).toEqual(['Fit', 'Reset zoom']);
    await user.click(screen.getByRole('button', { name: 'Fit' }));
    expect(size(svg)).toEqual([w / 2, h / 2]); // the whole graph, at one scale both ways
    expect(box(svg)).toEqual(own(graphAgentRun)); // the fit is the drawing's size, never its viewBox
    // The wheel zooms in from the fit, and back out no further than it.
    fireEvent.wheel(canvas(svg), { deltaY: -100, ctrlKey: true });
    expect(size(svg)[0]).toBeCloseTo(w * 0.55);
    for (let i = 0; i < 40; i++) fireEvent.wheel(canvas(svg), { deltaY: 100, ctrlKey: true });
    expect(size(svg)).toEqual([w / 2, h / 2]);
    // Reset zoom is the drawing's own size again, and the wheel then stays at or over it.
    await user.click(screen.getByRole('button', { name: 'Reset zoom' }));
    expect(size(svg)).toEqual([w, h]);
    for (let i = 0; i < 40; i++) fireEvent.wheel(canvas(svg), { deltaY: 100, ctrlKey: true });
    expect(size(svg)).toEqual([w, h]);
    // The height can be what holds the graph back.
    Object.defineProperty(canvas(svg), 'clientWidth', { value: w * 3, configurable: true });
    Object.defineProperty(canvas(svg), 'clientHeight', { value: h / 4, configurable: true });
    await user.click(screen.getByRole('button', { name: 'Fit' }));
    expect(size(svg)).toEqual([w / 4, h / 4]);
  });

  it('Fit never draws the graph over its own size: in a box with room for it, it is the drawing as it opens', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const [, , w, h] = box(svg);
    Object.defineProperty(canvas(svg), 'clientWidth', { value: w * 2, configurable: true });
    Object.defineProperty(canvas(svg), 'clientHeight', { value: h * 2, configurable: true });
    fireEvent.wheel(canvas(svg), { deltaY: -100, ctrlKey: true });
    expect(size(svg)[0]).toBeCloseTo(w * 1.1);
    await user.click(screen.getByRole('button', { name: 'Fit' }));
    expect(size(svg)).toEqual([w, h]);
    // A box with no size yet (not laid out) fits nothing: the drawing keeps its own size.
    Object.defineProperty(canvas(svg), 'clientWidth', { value: 0, configurable: true });
    await user.click(screen.getByRole('button', { name: 'Fit' }));
    expect(size(svg)).toEqual([w, h]);
    // A graph far larger than its box is held at a twentieth of its size.
    Object.defineProperty(canvas(svg), 'clientWidth', { value: w / 1000, configurable: true });
    await user.click(screen.getByRole('button', { name: 'Fit' }));
    expect(size(svg)[0]).toBeCloseTo(w / 20);
  });

  it('a mode change opens the new layout as a first one: at its own size where it fits', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(box(svg)).toEqual(own(graphAgentRun));
    fireEvent.wheel(canvas(svg), { deltaY: -100, ctrlKey: true });
    expect(size(svg)).not.toEqual(own(graphAgentRun).slice(2));
    await user.click(within(modes()).getByRole('button', { name: 'Expanded' }));
    await waitFor(() => expect(box(screen.getByRole('group', { name: 'Agent graph' }))).toEqual(own(graphAgentRunExpanded)));
    expect(size(screen.getByRole('group', { name: 'Agent graph' }))).toEqual(own(graphAgentRunExpanded).slice(2));
  });

  it('dragging the background scrolls the box; a right button does not', async () => {
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const at = canvas(svg);
    at.scrollLeft = 50;
    at.scrollTop = 60;
    fireEvent.pointerDown(svg, { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(svg, { pointerId: 1, pointerType: 'mouse', clientX: 110, clientY: 120 });
    fireEvent.pointerUp(svg, { pointerId: 1, pointerType: 'mouse', button: 0 });
    expect([at.scrollLeft, at.scrollTop]).toEqual([40, 40]); // the drawing follows the pointer
    expect(size(svg)).toEqual(box(svg).slice(2));

    fireEvent.pointerDown(svg, { pointerId: 1, pointerType: 'mouse', button: 2, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(svg, { pointerId: 1, pointerType: 'mouse', clientX: 150, clientY: 150 });
    expect([at.scrollLeft, at.scrollTop]).toEqual([40, 40]);
  });

  it('a pinch with one finger on a node zooms; a node pressed alone does not scroll and stays a click', async () => {
    const { user } = renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const at = canvas(svg);
    at.scrollLeft = 50;
    const root = nodesOf(svg)[0];
    const [w, h] = size(svg);
    fireEvent.pointerDown(root, { pointerId: 1, pointerType: 'mouse', button: 0, clientX: 0, clientY: 0 });
    fireEvent.pointerMove(svg, { pointerId: 1, pointerType: 'mouse', clientX: 40, clientY: 40 });
    fireEvent.pointerUp(svg, { pointerId: 1, pointerType: 'mouse', button: 0 });
    expect(at.scrollLeft).toBe(50);
    expect(size(svg)).toEqual([w, h]);
    await user.click(root);
    expect(await screen.findByRole('complementary', { name: 'invoke_agent support-bot' })).toBeTruthy();

    // Fingers 100 px apart, the first on a node, move to 200 px apart: the drawing is twice its size.
    fireEvent.pointerDown(root, { pointerId: 11, pointerType: 'touch', button: 0, clientX: 0, clientY: 0 });
    fireEvent.pointerDown(svg, { pointerId: 12, pointerType: 'touch', button: 0, clientX: 100, clientY: 0 });
    fireEvent.pointerMove(svg, { pointerId: 12, pointerType: 'touch', clientX: 200, clientY: 0 });
    expect(size(svg)[0]).toBeCloseTo(w * 2);
    expect(size(svg)[1]).toBeCloseTo(h * 2);
    // Back together, and closer than they started: it stops at its own size.
    fireEvent.pointerMove(svg, { pointerId: 12, pointerType: 'touch', clientX: 20, clientY: 0 });
    expect(size(svg)).toEqual([w, h]);
  });

  it('a long name is cut by characters, never inside an emoji, and its whole text is the node\'s title', async () => {
    const name = `${'x'.repeat(22)}${'\u{1F600}'.repeat(5)}`; // 27 characters, 32 UTF-16 units: one past the 26 that fit
    const one = graphRoute(() => ({ body: { ...graphAgentRun, nodes: [gnode('a', { name })], edges: [] } }));
    renderWithApp({ routes: [one, ...routes], hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    const text = svg.querySelector('.graph-name')!;
    expect(text.querySelector('title')!.textContent).toBe(name);
    expect([...text.childNodes].filter((n) => n.nodeType === Node.TEXT_NODE).map((n) => n.textContent).join('')).toBe(`${'x'.repeat(22)}\u{1F600}...`);
  });

  it('at 390 px the drawing is fitted to its box too, down to half its size, and the toolbar stays above it', async () => {
    vi.stubGlobal('innerWidth', 390);
    window.dispatchEvent(new Event('resize'));
    const [, , w, h] = own(graphAgentRun);
    roomFor(w * 0.9, h * 0.6);
    renderWithApp({ routes, hash: hashOf(AGENT_TRACE) });
    const svg = await drawing();
    expect(size(svg)).toEqual([w * 0.6, h * 0.6]);
    expect(canvas(svg).classList.contains('graph-canvas')).toBe(true); // overflow: auto and touch-action: none
    const bar = screen.getByRole('button', { name: 'Reset zoom' }).closest('.graph-bar')!;
    expect(bar.contains(modes())).toBe(true);
    expect(bar.compareDocumentPosition(svg) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
