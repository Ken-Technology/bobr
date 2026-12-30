// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The agent graph's layout, drawn top to bottom with no library: break the cycles, give each node a
// layer, order each layer to cut crossings, place the boxes, then draw each edge's path. Pure: no
// DOM, and linear in nodes and edges plus a sort per layer.
// An edge that goes down one layer is a short curve between the two boxes. One that skips layers (a parent's
// edge to a step that is not the first under it) is an elbow: straight runs with rounded corners, down one
// rail at the left of the drawing, every edge of a node on that node's one rail. A run never crosses a box:
// a rail is left of every box, and a run across the drawing stays in the gap between two layers.
// A rail is a trunk its node's edges share. A failing edge on it says which part of its path is its own (own),
// so the drawing reddens the branch to the step that failed and not the trunk the passing branches leave by.
import type { components } from '../../api/schema';

export type TraceGraph = components['schemas']['TraceGraph'];

// A node's box holds its status mark, its kind's icon and its name at the page's text size (13px), and a line
// of its numbers under them.
export const NODE_W = 248, NODE_H = 56, LAYER_GAP = 48, NODE_GAP = 24;
// ARC is how far the first arc leaving a node bulges past it, and ARC_STEP how much further each next
// one does; LABEL is the room a count label takes beside an arc.
const ARC = 40, ARC_STEP = 16, LABEL = 20;
// RAIL is how far left of the boxes the first rail runs, and RAIL_STEP how much further each next node's does.
// PORT is where an elbow meets the top or the bottom of a box, from the box's left; TURN is how far from a box
// an elbow's run across the drawing is, inside the gap between two layers; ROUND is a corner's radius; LEAVE is
// how far under the middle of a box's side an elbow leaves it.
const RAIL = 28, RAIL_STEP = 14, PORT = 20, TURN = 14, ROUND = 8, LEAVE = 12;

export type Point = { x: number; y: number };
export type PlacedNode = { id: string; layer: number; x: number; y: number }; // top-left
export type PlacedEdge = {
  from: string; to: string; kind: 'calls' | 'next'; count: number; back: boolean; failing: boolean;
  arc: boolean; // drawn on the right side: a back edge, a repeat, or an edge the cycle break dropped
  // The corners of an elbow, from the source's box to the target's, each run between two of them level or
  // upright; none for a curve.
  points?: Point[];
  path: string; // SVG path data
  // A failing elbow whose rail a passing edge of the same node shares: the end of its path that is its own, from
  // where the last passing edge leaves the rail (or from the rail's turn to its target, when one goes on past
  // it). That part is drawn red; the rail the passing branches share stays neutral. None for any other edge.
  own?: string;
  label: Point; // where the count label goes
  width: number; // 1 to 4
};
export type Layout = { nodes: PlacedNode[]; edges: PlacedEdge[]; width: number; height: number };

// edgeWidth is 1 px for a count of 1 up to 4 px for the largest count.
export function edgeWidth(count: number, maxCount: number): number {
  return Math.min(4, Math.max(1, 1 + (3 * (count - 1)) / Math.max(1, maxCount - 1)));
}

type Curve = [Point, Point, Point, Point];
// Shape is an edge as it is drawn: the four points of a curve, or the corners of an elbow.
type Shape = { curve: Curve } | { points: Point[] };
const r = (v: number) => Math.round(v * 10) / 10;
const mid = ([a, b, c, d]: Curve): Point => ({ x: (a.x + 3 * b.x + 3 * c.x + d.x) / 8, y: (a.y + 3 * b.y + 3 * c.y + d.y) / 8 });

// elbowPath is the path through an elbow's corners, each corner rounded by ROUND, or by half the shorter run
// beside it.
function elbowPath(p: Point[]): string {
  let d = `M ${p[0].x} ${p[0].y}`;
  for (let i = 1; i < p.length - 1; i++) {
    const [a, b, c] = [p[i - 1], p[i], p[i + 1]];
    const [inLen, outLen] = [Math.hypot(b.x - a.x, b.y - a.y), Math.hypot(c.x - b.x, c.y - b.y)];
    const k = Math.min(ROUND, inLen / 2, outLen / 2);
    if (!k) continue;
    const before = { x: r(b.x - ((b.x - a.x) / inLen) * k), y: r(b.y - ((b.y - a.y) / inLen) * k) };
    const after = { x: r(b.x + ((c.x - b.x) / outLen) * k), y: r(b.y + ((c.y - b.y) / outLen) * k) };
    d += ` L ${before.x} ${before.y} Q ${b.x} ${b.y}, ${after.x} ${after.y}`;
  }
  const end = p[p.length - 1];
  return `${d} L ${end.x} ${end.y}`;
}

// ownOf is the end of a failing elbow that no passing elbow of its node shares, as path data; undefined when
// none shares its rail, so the whole edge is its own. rail is the index of the elbow's first corner on the rail
// (the next corner is where it leaves the rail), and shared is how far down the rail the passing elbows go.
// When one goes as far as this edge or further, its own part starts after the corner that leaves the rail,
// past that corner's round; else it starts on the rail, where the last passing edge left it.
function ownOf(p: Point[], rail: number, shared: number | undefined): string | undefined {
  if (shared === undefined) return undefined;
  const [turn, next] = [p[rail + 1], p[rail + 2]];
  if (shared < turn.y) return elbowPath([{ x: turn.x, y: shared }, ...p.slice(rail + 1)]);
  const len = Math.hypot(next.x - turn.x, next.y - turn.y);
  const k = Math.min(ROUND, (turn.y - p[rail].y) / 2, len / 2);
  const start = { x: r(turn.x + ((next.x - turn.x) / len) * k), y: r(turn.y + ((next.y - turn.y) / len) * k) };
  return elbowPath([start, ...p.slice(rail + 2)]);
}

// elbowLabel is where an elbow's count goes: the middle of its last level run, the one that reaches its target.
function elbowLabel(p: Point[]): Point {
  for (let i = p.length - 1; i > 0; i--) {
    if (p[i].y === p[i - 1].y && p[i].x !== p[i - 1].x) return { x: (p[i].x + p[i - 1].x) / 2, y: p[i].y };
  }
  return p[p.length - 1];
}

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
  // top center of its target. An arc curves round the right, each next one leaving a node ARC_STEP further
  // out so they nest. One that skips layers is an elbow on its source's rail: a rail is one upright line left
  // of every box, a node's edges share it, and each next node with such edges has its rail RAIL_STEP further
  // out. The elbow leaves its source's left side and enters its target's left side where no box of that
  // layer is in the way (the box is the first of its layer); else it leaves by the bottom, or enters by the
  // top, and crosses to the rail inside the gap between two layers, where there is no box.
  const right = new Array<number>(n).fill(0);
  const rail = new Map<number, number>();
  const firstOf = layers.map((list) => list[0]);
  let minX = 0, maxX = full;
  // railAt is, for an elbow, the index of its first corner on the rail and how far down the rail it goes.
  const railAt = new Map<number, { at: number; end: number }>();
  const shapes = edges.map((_, k): Shape => {
    const [u, w] = [from[k], to[k]];
    if (!arc[k] && layer[w] - layer[u] > 1) {
      if (!rail.has(u)) rail.set(u, -RAIL - RAIL_STEP * rail.size);
      const x = rail.get(u)!;
      minX = Math.min(minX, x - LABEL);
      // It leaves the side under the box's middle, where an elbow from the node's own parent comes in.
      const out = firstOf[layer[u]] === u
        ? [{ x: xs[u], y: ys[u] + NODE_H / 2 + LEAVE }, { x, y: ys[u] + NODE_H / 2 + LEAVE }]
        : [{ x: xs[u] + PORT, y: ys[u] + NODE_H }, { x: xs[u] + PORT, y: ys[u] + NODE_H + TURN }, { x, y: ys[u] + NODE_H + TURN }];
      const into = firstOf[layer[w]] === w
        ? [{ x, y: ys[w] + NODE_H / 2 }, { x: xs[w], y: ys[w] + NODE_H / 2 }]
        : [{ x, y: ys[w] - TURN }, { x: xs[w] + PORT, y: ys[w] - TURN }, { x: xs[w] + PORT, y: ys[w] }];
      railAt.set(k, { at: out.length - 1, end: into[0].y });
      return { points: [...out, ...into] };
    }
    return { curve: curveOf(k, u, w) };
  });
  function curveOf(k: number, u: number, w: number): Curve {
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
    const m = (a.y + d.y) / 2;
    return [a, { x: a.x, y: m }, { x: d.x, y: m }, d];
  }

  // 6. Shift right so nothing sits left of 0, and measure.
  const dx = minX < 0 ? -minX : 0;
  const maxCount = Math.max(1, ...edges.map((e) => e.count));
  const last = Math.max(0, layers.length - 1);
  return {
    nodes: g.nodes.map((v, i) => ({ id: v.id, layer: layer[i], x: xs[i] + dx, y: ys[i] })),
    edges: edges.map((e, k) => {
      const shape = shapes[k];
      const move = (p: Point) => ({ x: r(p.x + dx), y: r(p.y) });
      const base = { from: e.from, to: e.to, kind: e.kind, count: e.count, back: e.back, failing: e.failing, arc: arc[k], width: edgeWidth(e.count, maxCount) };
      if ('points' in shape) {
        const points = shape.points.map(move);
        // How far down the rail the passing elbows of the same node go, at most as far as this one.
        const here = railAt.get(k)!;
        const passing = e.failing ? edges.flatMap((o, j) => (j !== k && !o.failing && from[j] === from[k] && railAt.has(j) ? [Math.min(railAt.get(j)!.end, here.end)] : [])) : [];
        const own = ownOf(points, here.at, passing.length ? Math.max(...passing) : undefined);
        return { ...base, points, path: elbowPath(points), ...(own && { own }), label: elbowLabel(points) };
      }
      const c = shape.curve.map(move) as Curve;
      return { ...base, path: `M ${c[0].x} ${c[0].y} C ${c[1].x} ${c[1].y}, ${c[2].x} ${c[2].y}, ${c[3].x} ${c[3].y}`, label: mid(c) };
    }),
    width: maxX - minX,
    height: n ? last * (NODE_H + LAYER_GAP) + NODE_H : 0,
  };
}
