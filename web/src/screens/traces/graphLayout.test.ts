// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { gedge, gnode, graphLoop, graphLoopExpanded, graphWide, LOOP_CHAT, LOOP_LOOKUP, LOOP_ROOT, type TraceGraph } from './fixtures_graph';
import { edgeWidth, LAYER_GAP, type Layout, layoutGraph, NODE_GAP, NODE_H, NODE_W, type Point } from './graphLayout';

const graph = (nodes: TraceGraph['nodes'], edges: TraceGraph['edges']): TraceGraph =>
  ({ trace_id: 'a'.repeat(32), mode: 'aggregated', nodes, edges, folded: 0, truncated: false });
const layersOf = (l: Layout) => Object.fromEntries(l.nodes.map((n) => [n.id, n.layer]));
const placed = (l: Layout, id: string) => l.nodes.find((n) => n.id === id)!;
// upright says every run of an elbow is level or upright.
const upright = (p: Point[]) => p.slice(1).every((q, i) => q.x === p[i].x || q.y === p[i].y);
// crossed are the boxes a run of an elbow passes through, its own two ends aside: a run along a box's edge, or
// one that ends on it, does not count.
function crossed(l: Layout, p: Point[], ends: string[]): string[] {
  const hit = new Set<string>();
  for (let i = 1; i < p.length; i++) {
    const [x1, x2, y1, y2] = [Math.min(p[i - 1].x, p[i].x), Math.max(p[i - 1].x, p[i].x), Math.min(p[i - 1].y, p[i].y), Math.max(p[i - 1].y, p[i].y)];
    for (const n of l.nodes) {
      if (ends.includes(n.id)) continue;
      if (x1 < n.x + NODE_W && x2 > n.x && y1 < n.y + NODE_H && y2 > n.y) hit.add(n.id);
    }
  }
  return [...hit];
}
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

  it('places boxes 24 px apart in a layer, centered on the widest, and layers 48 px apart', () => {
    const l = layoutGraph(graphWide(3));
    const [root, ...tools] = l.nodes;
    expect(tools.map((n) => n.layer)).toEqual([1, 1, 1]);
    expect(tools[1].x - tools[0].x).toBe(NODE_W + NODE_GAP);
    expect(tools[2].x - tools[1].x).toBe(NODE_W + NODE_GAP);
    expect(NODE_W + NODE_GAP).toBe(272); // a box holds the status mark, the kind's icon and the name
    expect(tools[1].y - root.y).toBe(NODE_H + LAYER_GAP);
    expect(NODE_H + LAYER_GAP).toBe(104);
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

  it('a skipped layer is an elbow down a rail at the left: straight runs, never a curve over the boxes', () => {
    const l = layoutGraph(graphLoop);
    const skip = l.edges.find((e) => e.from === LOOP_ROOT && e.to === LOOP_LOOKUP)!;
    const [root, lookup] = [placed(l, LOOP_ROOT), placed(l, LOOP_LOOKUP)];
    expect(skip.arc).toBe(false);
    const p = skip.points!;
    expect(upright(p)).toBe(true);
    // It leaves the root's left side and comes into the step's left side, down one line left of every box.
    expect(p[0]).toEqual({ x: root.x, y: root.y + NODE_H / 2 + 12 });
    expect(p.at(-1)).toEqual({ x: lookup.x, y: lookup.y + NODE_H / 2 });
    const rail = Math.min(...p.map((q) => q.x));
    expect(rail).toBeLessThan(Math.min(...l.nodes.map((n) => n.x)));
    expect(rail).toBeGreaterThanOrEqual(0); // the bounds hold it
    expect(skip.path).not.toContain('C'); // no cubic curve: lines, with a rounded corner (Q) at each turn
    expect(skip.path.match(/Q/g)).toHaveLength(p.length - 2);
    expect(skip.label.x).toBeLessThan(lookup.x);
    // An edge that goes down one layer is still the short curve, with no corners.
    const down = l.edges.find((e) => e.from === LOOP_ROOT && e.to === LOOP_CHAT)!;
    expect(down.points).toBeUndefined();
    expect(down.path).toContain('C');
  });

  it('a parent\'s elbows share one rail, each parent has its own, and no elbow crosses a box', () => {
    // A tree as the expanded graph draws one: root calls a, b, c and d, a calls a1 and a2, and next edges chain
    // the steps, so each step is a layer and a parent's edge to a later child skips the layers between.
    const ids = ['root', 'a', 'a1', 'a2', 'b', 'c', 'd'];
    const l = layoutGraph(graph(ids.map((id) => gnode(id)), [
      gedge('root', 'a'), gedge('root', 'b'), gedge('root', 'c'), gedge('root', 'd'), gedge('a', 'a1'), gedge('a', 'a2'),
      ...ids.slice(1).map((id, i) => gedge(ids[i], id, 'next')),
    ]));
    const elbows = l.edges.filter((e) => e.points);
    expect(elbows.map((e) => `${e.from}>${e.to}`).sort()).toEqual(['a>a2', 'root>b', 'root>c', 'root>d']);
    const railOf = (from: string) => new Set(elbows.filter((e) => e.from === from).map((e) => Math.min(...e.points!.map((q) => q.x))));
    expect(railOf('root').size).toBe(1);
    expect(railOf('a').size).toBe(1);
    expect([...railOf('root')][0]).not.toBe([...railOf('a')][0]);
    for (const e of elbows) {
      expect(upright(e.points!), `${e.from}>${e.to}`).toBe(true);
      expect(crossed(l, e.points!, [e.from, e.to]), `${e.from}>${e.to}`).toEqual([]);
    }
    expect(Math.min(...elbows.flatMap((e) => e.points!.map((q) => q.x)))).toBeGreaterThanOrEqual(0);
  });

  it('a failing elbow says which end of it is its own: the rail it shares with passing edges is not', () => {
    // root calls a, b, c and d in turn, so each is a layer and root's edges to b, c and d go down one rail.
    const ids = ['root', 'a', 'b', 'c', 'd'];
    const tree = (failing: string[]) => layoutGraph(graph(ids.map((id) => gnode(id)), [
      ...ids.slice(1).map((id) => gedge('root', id, 'calls', { failing: failing.includes(id) })),
      ...ids.slice(2).map((id, i) => gedge(ids[i + 1], id, 'next')),
    ]));
    const edge = (l: Layout, to: string) => l.edges.find((e) => e.from === 'root' && e.to === to)!;
    const rail = (l: Layout) => Math.min(...edge(l, 'd').points!.map((q) => q.x));
    const midOf = (l: Layout, id: string) => placed(l, id).y + NODE_H / 2;

    // c failed, and the edge to d goes on down the rail past it: c's own part is the run from the rail to its box.
    let l = tree(['c']);
    expect(edge(l, 'b').own).toBeUndefined(); // a passing edge has no part to say
    expect(edge(l, 'd').own).toBeUndefined();
    const [x, y] = start(edge(l, 'c').own!);
    expect(y).toBe(midOf(l, 'c'));
    expect(x).toBeGreaterThan(rail(l)); // off the rail, after the round of its corner
    expect(x).toBeLessThan(placed(l, 'c').x);
    expect(edge(l, 'c').own).not.toBe(edge(l, 'c').path); // the path is still the whole edge

    // d failed, the last on the rail: its own part starts on the rail, where the edge to c left it.
    l = tree(['d']);
    expect(start(edge(l, 'd').own!)).toEqual([rail(l), midOf(l, 'c')]);

    // Every edge of the rail failed: none is shared with a passing one, so each is red whole.
    l = tree(['b', 'c', 'd']);
    expect(['b', 'c', 'd'].map((id) => edge(l, id).own)).toEqual([undefined, undefined, undefined]);

    // A failing edge that goes down one layer is a curve: all of it is its own.
    l = tree(['a']);
    expect(edge(l, 'a').points).toBeUndefined();
    expect(edge(l, 'a').own).toBeUndefined();
  });

  it('an elbow to or from a box that is not the first of its layer turns in the gap between layers', () => {
    // top calls left and right, which share a layer; right calls deep, two layers under it, and top calls far,
    // which shares deep's layer. Neither elbow may run through left, mid or the other's target.
    const l = layoutGraph(graph(
      [gnode('top'), gnode('left'), gnode('right'), gnode('mid'), gnode('deep'), gnode('far')],
      [gedge('top', 'left'), gedge('top', 'right'), gedge('left', 'mid'), gedge('mid', 'deep'), gedge('mid', 'far'), gedge('right', 'deep'), gedge('top', 'far')],
    ));
    const elbows = l.edges.filter((e) => e.points);
    expect(elbows.map((e) => `${e.from}>${e.to}`).sort()).toEqual(['right>deep', 'top>far']);
    for (const e of elbows) {
      expect(upright(e.points!), `${e.from}>${e.to}`).toBe(true);
      expect(crossed(l, e.points!, [e.from, e.to]), `${e.from}>${e.to}`).toEqual([]);
    }
    // right is the second box of its layer, so its elbow leaves by the bottom; deep is the second of its own, so
    // that elbow comes in by its top. far is the first of its layer: top's elbow comes into its left side.
    const [right, deep, far] = [placed(l, 'right'), placed(l, 'deep'), placed(l, 'far')];
    expect(far.x).toBeLessThan(deep.x);
    const [toDeep, toFar] = [elbows.find((e) => e.to === 'deep')!.points!, elbows.find((e) => e.to === 'far')!.points!];
    expect(toDeep[0]).toEqual({ x: right.x + 20, y: right.y + NODE_H });
    expect(toDeep.at(-1)).toEqual({ x: deep.x + 20, y: deep.y });
    expect(toFar.at(-1)).toEqual({ x: far.x, y: far.y + NODE_H / 2 });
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
