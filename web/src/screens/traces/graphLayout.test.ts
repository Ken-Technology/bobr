// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { gedge, gnode, graphLoop, graphLoopExpanded, graphWide, LOOP_CHAT, LOOP_LOOKUP, LOOP_ROOT, type TraceGraph } from './fixtures_graph';
import { edgeWidth, LAYER_GAP, type Layout, layoutGraph, NODE_GAP, NODE_H, NODE_W } from './graphLayout';

const graph = (nodes: TraceGraph['nodes'], edges: TraceGraph['edges']): TraceGraph =>
  ({ trace_id: 'a'.repeat(32), mode: 'aggregated', nodes, edges, folded: 0, truncated: false });
const layersOf = (l: Layout) => Object.fromEntries(l.nodes.map((n) => [n.id, n.layer]));
const placed = (l: Layout, id: string) => l.nodes.find((n) => n.id === id)!;
// start is the first point of an edge's path.
const start = (path: string) => path.match(/^M\s*(-?[\d.]+)[ ,]+(-?[\d.]+)/)!.slice(1).map(Number);

describe('graph layout', () => {
  it('the loop trace: the back edge is an arc on the right, the others go down the layers', () => {
    const l = layoutGraph(graphLoop);
    expect(l.edges.filter((e) => e.arc).map((e) => [e.from, e.to])).toEqual([[LOOP_LOOKUP, LOOP_CHAT]]);
    expect(l.edges.filter((e) => !e.arc)).toHaveLength(3);
    expect(layersOf(l)).toEqual({ [LOOP_ROOT]: 0, [LOOP_CHAT]: 1, [LOOP_LOOKUP]: 2 });
    const back = l.edges.find((e) => e.arc)!;
    const lookup = placed(l, LOOP_LOOKUP);
    expect(start(back.path)).toEqual([lookup.x + NODE_W, lookup.y + NODE_H / 2]); // leaves the right side
    expect(back.label.x).toBeGreaterThan(lookup.x + NODE_W);
    const down = l.edges.find((e) => e.from === LOOP_CHAT)!;
    const chat = placed(l, LOOP_CHAT);
    expect(start(down.path)).toEqual([chat.x + NODE_W / 2, chat.y + NODE_H]); // from the bottom center
  });

  it('a cycle with no back mark loses the edge the walk finds closing it', () => {
    const l = layoutGraph(graph([gnode('a'), gnode('b')], [gedge('a', 'b', 'next'), gedge('b', 'a', 'next')]));
    expect(l.edges.map((e) => e.arc)).toEqual([false, true]);
    expect(layersOf(l)).toEqual({ a: 0, b: 1 });
  });

  it('a cycle of calls edges with no root is broken too', () => {
    const l = layoutGraph(graph([gnode('a'), gnode('b')], [gedge('a', 'b'), gedge('b', 'a')]));
    expect(l.edges.map((e) => e.arc)).toEqual([false, true]);
    expect(layersOf(l)).toEqual({ a: 0, b: 1 });
  });

  it('a repeat is a loop on the right side of its node', () => {
    const l = layoutGraph(graph([gnode('a'), gnode('b')], [gedge('a', 'b'), gedge('b', 'b', 'next', { count: 3, back: true })]));
    const repeat = l.edges[1];
    const b = placed(l, 'b');
    expect(repeat.arc).toBe(true);
    expect(start(repeat.path)[0]).toBe(b.x + NODE_W);
    expect(repeat.label.x).toBeGreaterThan(b.x + NODE_W);
    expect(repeat.label.y).toBeGreaterThan(b.y);
    expect(repeat.label.y).toBeLessThan(b.y + NODE_H);
    expect(l.width).toBeGreaterThan(repeat.label.x); // the bounds hold the loop
  });

  it('arcs leaving one node nest, each next one 16 px further out', () => {
    // b repeats, and b goes back to a: two arcs leave b's right side.
    const l = layoutGraph(graph([gnode('a'), gnode('b')],
      [gedge('a', 'b'), gedge('b', 'b', 'next', { back: true }), gedge('b', 'a', 'next', { back: true })]));
    const [first, second] = l.edges.filter((e) => e.arc);
    // control is the x of an arc's first control point; a cubic reaches 3/4 of the way to it.
    const control = (path: string) => Number(path.match(/C (-?[\d.]+)/)![1]);
    const b = placed(l, 'b');
    expect(control(first.path) * 0.75 + (b.x + NODE_W) * 0.25).toBeCloseTo(b.x + NODE_W + 40, 0);
    expect((control(second.path) - control(first.path)) * 0.75).toBeCloseTo(16, 0);
  });

  it('places boxes 24 px apart in a layer, centered on the widest, and layers 72 px apart', () => {
    const l = layoutGraph(graphWide(3));
    const [root, ...tools] = l.nodes;
    expect(tools.map((n) => n.layer)).toEqual([1, 1, 1]);
    expect(tools[1].x - tools[0].x).toBe(NODE_W + NODE_GAP);
    expect(tools[2].x - tools[1].x).toBe(NODE_W + NODE_GAP);
    expect(NODE_W + NODE_GAP).toBe(256);
    expect(tools[1].y - root.y).toBe(NODE_H + LAYER_GAP);
    expect(NODE_H + LAYER_GAP).toBe(128);
    expect(tools[0].x).toBe(0);
    expect(root.x).toBe(tools[1].x); // centered: the middle of three
    expect(l.width).toBe(3 * NODE_W + 2 * NODE_GAP);
    expect(l.height).toBe(2 * NODE_H + LAYER_GAP);
  });

  it('two barycenter sweeps put each child under its parent', () => {
    const l = layoutGraph(graph(
      [gnode('A'), gnode('B'), gnode('b1'), gnode('a1')],
      [gedge('A', 'a1'), gedge('B', 'b1')],
    ));
    const row = (layer: number) => l.nodes.filter((n) => n.layer === layer).sort((p, q) => p.x - q.x).map((n) => n.id);
    expect(row(0)).toEqual(['A', 'B']);
    expect(row(1)).toEqual(['a1', 'b1']);
  });

  it('edge widths run from 1 to 4 px by count', () => {
    expect(edgeWidth(1, 12)).toBe(1);
    expect(edgeWidth(12, 12)).toBe(4);
    expect(edgeWidth(2, 3)).toBe(2.5);
    expect(edgeWidth(1, 1)).toBe(1);
    expect(layoutGraph(graphWide(3)).edges.map((e) => e.width)).toEqual([1, 1, 1]);
    const loop = layoutGraph(graphLoop).edges.map((e) => e.width);
    expect(loop).toEqual([4, 4, 4, 1 + (3 * 10) / 11]);
  });

  it('a skipped layer curves round the left side', () => {
    const l = layoutGraph(graphLoop);
    const skip = l.edges.find((e) => e.from === LOOP_ROOT && e.to === LOOP_LOOKUP)!;
    const lookup = placed(l, LOOP_LOOKUP);
    expect(skip.arc).toBe(false);
    expect(skip.label.x).toBeLessThan(lookup.x);
    expect(skip.label.x).toBeGreaterThanOrEqual(0); // the bounds hold it
  });

  it('expanded, the loop is a chain of 25 layers with no arc', () => {
    const l = layoutGraph(graphLoopExpanded());
    expect(l.nodes).toHaveLength(25);
    expect(l.edges.filter((e) => e.arc)).toHaveLength(0);
    expect(new Set(l.nodes.map((n) => n.layer)).size).toBe(25);
    expect(l.height).toBe(25 * NODE_H + 24 * LAYER_GAP);
  });

  it('lays a chain of 400 nodes out with no recursion', () => {
    const ids = Array.from({ length: 400 }, (_, i) => `n${i}`);
    const g = graph(ids.map((id) => gnode(id)), [
      ...ids.slice(1).map((id) => gedge('n0', id)),
      ...ids.slice(2).map((id, i) => gedge(ids[i + 1], id, 'next')),
      gedge('n399', 'n1', 'next'),
    ]);
    const l = layoutGraph(g);
    expect(l.nodes).toHaveLength(400);
    expect(Math.max(...l.nodes.map((n) => n.layer))).toBe(399);
    expect(l.edges.filter((e) => e.arc).map((e) => e.from)).toEqual(['n399']);
  });
});
