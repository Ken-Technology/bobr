// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The agent graph's layout, drawn top to bottom with no library: break the cycles, give each node a
// layer, order each layer to cut crossings, place the boxes, then draw each edge's path. Pure: no
// DOM, and linear in nodes and edges plus a sort per layer.
import type { components } from '../../api/schema';

export type TraceGraph = components['schemas']['TraceGraph'];

// A node's box holds its name at the page's text size (13px) and a line of its numbers under it.
export const NODE_W = 232, NODE_H = 56, LAYER_GAP = 72, NODE_GAP = 24;
// ARC is how far the first arc leaving a node bulges past it, and ARC_STEP how much further each next
// one does; LABEL is the room a count label takes beside an arc.
const ARC = 40, ARC_STEP = 16, LABEL = 20;

export type Point = { x: number; y: number };
export type PlacedNode = { id: string; layer: number; x: number; y: number }; // top-left
export type PlacedEdge = {
  from: string; to: string; kind: 'calls' | 'next'; count: number; back: boolean; failing: boolean;
  arc: boolean; // drawn on the right side: a back edge, a repeat, or an edge the cycle break dropped
  path: string; // SVG path data
  label: Point; // where the count label goes
  width: number; // 1 to 4
};
export type Layout = { nodes: PlacedNode[]; edges: PlacedEdge[]; width: number; height: number };

// edgeWidth is 1 px for a count of 1 up to 4 px for the largest count.
export function edgeWidth(count: number, maxCount: number): number {
  return Math.min(4, Math.max(1, 1 + (3 * (count - 1)) / Math.max(1, maxCount - 1)));
}

type Curve = [Point, Point, Point, Point];
const r = (v: number) => Math.round(v * 10) / 10;
const mid = ([a, b, c, d]: Curve): Point => ({ x: (a.x + 3 * b.x + 3 * c.x + d.x) / 8, y: (a.y + 3 * b.y + 3 * c.y + d.y) / 8 });

export function layoutGraph(g: TraceGraph): Layout {
  const n = g.nodes.length;
  const index = new Map(g.nodes.map((v, i) => [v.id, i]));
  const edges = g.edges.filter((e) => index.has(e.from) && index.has(e.to));
  const from = edges.map((e) => index.get(e.from)!);
  const to = edges.map((e) => index.get(e.to)!);

  // 1. Break cycles: set back edges and repeats aside, then walk depth first from each node no calls
  // edge enters, in node order (the answer's: first start, then id), taking out-edges in their
  // target's order. An edge to a node still on the walk's stack closes a cycle and is set aside too.
  // A second pass starts from nodes only a cycle reaches. The walk keeps its own stack.
  const arc = edges.map((e) => e.back || e.from === e.to);
  const out: number[][] = Array.from({ length: n }, () => []);
  const called = new Array<boolean>(n).fill(false);
  edges.forEach((e, k) => {
    if (arc[k]) return;
    out[from[k]].push(k);
    if (e.kind === 'calls') called[to[k]] = true;
  });
  for (const list of out) list.sort((a, b) => to[a] - to[b]);
  const state = new Uint8Array(n); // 0 not seen, 1 on the stack, 2 done
  const walk = (root: number) => {
    const stack: [number, number][] = [[root, 0]];
    state[root] = 1;
    while (stack.length) {
      const top = stack[stack.length - 1];
      const [v, i] = top;
      if (i === out[v].length) {
        state[v] = 2;
        stack.pop();
        continue;
      }
      top[1]++;
      const k = out[v][i];
      if (state[to[k]] === 1) arc[k] = true;
      else if (state[to[k]] === 0) {
        state[to[k]] = 1;
        stack.push([to[k], 0]);
      }
    }
  };
  for (let v = 0; v < n; v++) if (!called[v] && !state[v]) walk(v);
  for (let v = 0; v < n; v++) if (!state[v]) walk(v);

  // 2. Layers: a node's longest path from a root over the edges left, in Kahn's order.
  const down: number[][] = Array.from({ length: n }, () => []);
  const up: number[][] = Array.from({ length: n }, () => []);
  const waiting = new Array<number>(n).fill(0);
  edges.forEach((_, k) => {
    if (arc[k]) return;
    down[from[k]].push(to[k]);
    up[to[k]].push(from[k]);
    waiting[to[k]]++;
  });
  const layer = new Array<number>(n).fill(0);
  const queue: number[] = [];
  for (let v = 0; v < n; v++) if (!waiting[v]) queue.push(v);
  for (let h = 0; h < queue.length; h++) {
    for (const w of down[queue[h]]) {
      layer[w] = Math.max(layer[w], layer[queue[h]] + 1);
      if (--waiting[w] === 0) queue.push(w);
    }
  }

  // 3. Order each layer by node order, then sweep down (each node by the mean place of its sources)
  // and up (by the mean place of its targets). A place is centered on 0, so layers of different
  // widths compare; a node with no neighbour on that side keeps its own.
  const layers: number[][] = [];
  for (let v = 0; v < n; v++) (layers[layer[v]] ??= []).push(v);
  const place = new Array<number>(n).fill(0);
  const settle = (list: number[]) => list.forEach((v, i) => (place[v] = i - (list.length - 1) / 2));
  layers.forEach(settle);
  const sweep = (list: number[], near: number[][]) => {
    const key = new Map(list.map((v) => [v, near[v].length ? near[v].reduce((s, u) => s + place[u], 0) / near[v].length : place[v]]));
    list.sort((a, b) => key.get(a)! - key.get(b)! || a - b);
    settle(list);
  };
  for (let l = 1; l < layers.length; l++) sweep(layers[l], up);
  for (let l = layers.length - 2; l >= 0; l--) sweep(layers[l], down);

  // 4. Place: boxes NODE_GAP apart in a layer, each layer centered on the widest, LAYER_GAP between layers.
  const span = (k: number) => k * NODE_W + Math.max(0, k - 1) * NODE_GAP;
  const full = span(Math.max(0, ...layers.map((l) => l.length)));
  const xs = new Array<number>(n).fill(0);
  layers.forEach((list) => list.forEach((v, i) => (xs[v] = (full - span(list.length)) / 2 + i * (NODE_W + NODE_GAP))));
  const ys = layer.map((l) => l * (NODE_H + LAYER_GAP));

  // 5. Edges. One that goes down one layer is a curve from the bottom center of its source to the
  // top center of its target. One that skips layers curves round the left of both boxes, and an arc
  // round the right, each next one leaving a node ARC_STEP further out so they nest.
  const right = new Array<number>(n).fill(0);
  const left = new Array<number>(n).fill(0);
  let minX = 0, maxX = full;
  const curves = edges.map((_, k): Curve => {
    const [u, w] = [from[k], to[k]];
    if (arc[k]) {
      const bulge = ARC + ARC_STEP * right[u]++;
      const edge = Math.max(xs[u], xs[w]) + NODE_W;
      const c = edge + bulge / 0.75; // a cubic reaches 3/4 of the way to its control points
      maxX = Math.max(maxX, edge + bulge + LABEL);
      const [y1, y2] = u === w ? [ys[u] + NODE_H / 2 - 12, ys[u] + NODE_H / 2 + 12] : [ys[u] + NODE_H / 2, ys[w] + NODE_H / 2];
      const lift = u === w ? 20 : 0;
      return [{ x: xs[u] + NODE_W, y: y1 }, { x: c, y: y1 - lift }, { x: c, y: y2 + lift }, { x: xs[w] + NODE_W, y: y2 }];
    }
    const a = { x: xs[u] + NODE_W / 2, y: ys[u] + NODE_H };
    const d = { x: xs[w] + NODE_W / 2, y: ys[w] };
    if (layer[w] - layer[u] === 1) {
      const m = (a.y + d.y) / 2;
      return [a, { x: a.x, y: m }, { x: d.x, y: m }, d];
    }
    const edge = Math.min(xs[u], xs[w]) - ARC - ARC_STEP * left[u]++;
    minX = Math.min(minX, edge - LABEL);
    const c = (edge - (a.x + d.x) / 8) / 0.75;
    const q = (d.y - a.y) / 4;
    return [a, { x: c, y: a.y + q }, { x: c, y: d.y - q }, d];
  });

  // 6. Shift right so nothing sits left of 0, and measure.
  const dx = minX < 0 ? -minX : 0;
  const maxCount = Math.max(1, ...edges.map((e) => e.count));
  const last = Math.max(0, layers.length - 1);
  return {
    nodes: g.nodes.map((v, i) => ({ id: v.id, layer: layer[i], x: xs[i] + dx, y: ys[i] })),
    edges: edges.map((e, k) => {
      const c = curves[k].map((p) => ({ x: r(p.x + dx), y: r(p.y) })) as Curve;
      return {
        from: e.from, to: e.to, kind: e.kind, count: e.count, back: e.back, failing: e.failing, arc: arc[k],
        path: `M ${c[0].x} ${c[0].y} C ${c[1].x} ${c[1].y}, ${c[2].x} ${c[2].y}, ${c[3].x} ${c[3].y}`,
        label: mid(c), width: edgeWidth(e.count, maxCount),
      };
    }),
    width: maxX - minX,
    height: n ? last * (NODE_H + LAYER_GAP) + NODE_H : 0,
  };
}
