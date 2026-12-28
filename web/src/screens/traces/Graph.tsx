// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Graph is the trace view's Graph tab: the trace's agent graph from GET .../graph, laid out by
// graphLayout and drawn in one SVG. A unit of the layout is a pixel, so at its own size a node's text is the
// page's size. A graph that fits its box opens at that size. One that does not opens fitted to the box, so the
// whole of it shows, down to half its size; a graph too large for that opens at half its size with the step that
// failed, or else the first step, in the middle of the box, and scrolls. It never opens over its own size.
// Dragging pans by scrolling the box; a pinch, or the wheel with Ctrl or Cmd held, zooms, up to four times the
// drawing's size and never under the size it opened at. "Fit" is the overview: it scales a graph larger than its
// box down until the whole of it shows, to a twentieth of its size at most, and the wheel then zooms between that
// and four times. "Reset zoom" goes back to the drawing's own size, and the wheel then goes out again to the size it
// opened at. A plain wheel scrolls, as it does over any box.
// A node starts with its status mark, as a row of the tree does, then the icon of its kind, from the tree's own
// map (kindIcon), so a step has one icon in both views. Its numbers are the kit's small measure chips, as the tree's
// and the timeline's rows have them. The mark alone says that a step failed: the box and its numbers take no red.
// A failing edge is red where its path is its own: on a rail it shares with a passing edge of the same step only
// the branch to the step that failed is red, and the trunk stays neutral, so no passing branch reads as failing.
// A node says what the tree's row of its step says: with the trace's detail at hand (detail), its name and its
// cost are read by the tree's own rowOf, so a step that went through bobr is named by its span and its model,
// and a step's cost holds the steps under it, in both views. A click, or Enter or Space on a focused node, opens
// the node's numbers and runs, and a run opens the Tree at that step. The graph holds no text, so nothing here
// draws any.
// A legend at the end of the bar, the graph's top right corner, says what the lines mean: a sample of each kind
// the graph draws (solid, dashed, red), drawn by the edges' own rules, and its word. It is in the bar and not on
// the drawing, so it lies on no node at any zoom.
import { type KeyboardEvent, type PointerEvent, type ReactNode, useCallback, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { components } from '../../api/schema';
import { count, duration, NONE, tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Chip, DurationChip } from '../../ui/Chip';
import { Section } from '../../ui/form';
import { Button, ErrorState, Icon, Kbd, Panel, Segmented } from '../../ui/kit';
import { countText } from '../../ui/listTools';
import { StatusMark } from '../../ui/StatusIcon';
import { KeyValues } from '../../ui/ValueRows';
import { CostCell, costFact, CostValue } from '../calls/CallCost';
import { type Layout, layoutGraph, NODE_H, NODE_W, type PlacedNode, type Point, type TraceGraph } from './graphLayout';
import { buildTree, type TraceDetail } from './traces';
import { kindIcon, rowOf, type StepRow, stepStatus } from './TreeRow';
import './graph.css';

type Mode = components['schemas']['GraphMode'];
type GraphNode = components['schemas']['GraphNode'];
type Box = { x: number; y: number; w: number; h: number };

const MODES = [{ value: 'aggregated' as const, label: 'Aggregated' }, { value: 'expanded' as const, label: 'Expanded' }];
const PAD = 24; // the room left round the graph
const ZOOM = 1.1; // one wheel step
const ZOOM_IN = 4; // the wheel takes the drawing from its own size up to this many times it
const FIT_MIN = 0.05; // the smallest Fit draws a graph: a twentieth of its own size
const OPEN_MIN = 0.5; // the smallest a graph opens: half its own size, where a node's name is still read
const MARK_X = 10, KIND_X = 32; // where a node's status mark and its kind's icon start
const NAME_X = 52, CHAR = 7.2; // where a node's name starts, and the width of a character at its size

// LINES are the kinds of line a graph draws, in the legend's order: the word, the sentence its entry says on hover,
// the classes its edges are drawn with, and which edges are of the kind.
type GraphEdge = components['schemas']['GraphEdge'];
const LINES: { word: string; says: string; cls: string; has(e: GraphEdge): boolean }[] = [
  { word: 'Calls', says: 'Solid: a step started this step', cls: 'graph-edge', has: (e) => e.kind === 'calls' },
  { word: 'Next', says: 'Dashed: the step that started next', cls: 'graph-edge graph-edge-next', has: (e) => e.kind === 'next' },
  { word: 'Failed', says: 'Red: the branch to a step that failed', cls: 'graph-edge graph-fail', has: (e) => e.failing },
];

// Legend names the lines of a graph; nothing for a graph with no line.
function Legend({ edges }: { edges: GraphEdge[] }) {
  const lines = LINES.filter((l) => edges.some(l.has));
  if (!lines.length) return null;
  return (
    <ul className="graph-legend" aria-label="Lines">
      {lines.map((l) => (
        <li key={l.word} title={l.says}>
          <svg width={24} height={8} viewBox="0 0 24 8" aria-hidden="true"><path className={l.cls} d="M0 4H24" strokeWidth={1.5} /></svg>
          {l.word}
        </li>
      ))}
    </ul>
  );
}

const fitOf = (l: Layout): Box => ({ x: -PAD, y: -PAD, w: l.width + 2 * PAD, h: l.height + 2 * PAD });
const runs = (n: number) => countText(n, n, 'runs');
const errors = (n: number) => countText(n, n, 'errors');
// cut counts code points, so it never splits an emoji or another character outside the BMP.
const cut = (s: string, chars: number) => {
  const all = Array.from(s);
  return all.length > chars ? `${all.slice(0, chars - 3).join('')}...` : s;
};
const NAME_CHARS = Math.floor((NODE_W - NAME_X - 8) / CHAR);

// rowsOf is every step's tree row, by the ids the graph names its runs by: a span's id, and a call node's.
export function rowsOf(detail: Pick<TraceDetail, 'spans' | 'calls'>): Map<string, StepRow> {
  const out = new Map<string, StepRow>();
  for (const item of buildTree(detail, new Set(['', ...detail.spans.map((s) => s.span_id)]))) {
    if (item.kind === 'more') continue;
    const row = rowOf(item);
    if (item.kind === 'span') out.set(item.span.span_id, row);
    const node = item.kind === 'call' ? item.node : item.call;
    if (node) out.set(node.node_id, row);
  }
  return out;
}

// underOf is, for every step, how many steps under it failed, by the same ids: what makes a step that did not
// fail itself "Recovered" in the tree. Rows are depth first, so a row's ancestors are the rows last seen at each
// smaller depth.
export function underOf(detail: Pick<TraceDetail, 'spans' | 'calls'>): Map<string, number> {
  const out = new Map<string, number>();
  const path: string[][] = [];
  for (const item of buildTree(detail, new Set(['', ...detail.spans.map((s) => s.span_id)]))) {
    if (item.kind === 'more') continue;
    const node = item.kind === 'call' ? item.node : item.call;
    const ids = [...(item.kind === 'span' ? [item.span.span_id] : []), ...(node ? [node.node_id] : [])];
    path.length = item.depth;
    for (const id of ids) out.set(id, 0);
    if (rowOf(item).failed) for (const above of path) for (const id of above ?? []) out.set(id, (out.get(id) ?? 0) + 1);
    path[item.depth] = ids;
  }
  return out;
}

// statusOfNode is a node's one status, as the tree marks its step. A node with a failed run is an error. One
// whose runs went on after steps under them failed recovered, in the tree row's own words. One with a run that
// has not ended is running. A node whose runs the trace's detail does not hold is read from the graph's count
// of its errors alone.
export function statusOfNode(v: GraphNode, rows?: Map<string, StepRow>, under?: Map<string, number>): { value: string; ended: boolean; label?: string } {
  if (v.errors > 0) return { value: 'error', ended: true, label: v.count > 1 ? `${errors(v.errors)} in ${runs(v.count)}` : undefined };
  const marks = v.span_ids.flatMap((id) => {
    const row = rows?.get(id);
    return row ? [stepStatus(row, under?.get(id))] : [];
  });
  return marks.find((m) => m.value === 'recovered') ?? marks.find((m) => !m.ended) ?? { value: 'ok', ended: true };
}

// firstSeen is the node a graph too large for its box opens at: the first step that failed, or else the root.
function firstSeen(g: TraceGraph, l: Layout): string {
  return g.nodes.find((v) => v.errors > 0)?.id ?? l.nodes.find((n) => n.layer === 0)?.id ?? '';
}

// Said is what a node says of its step: its name, and its cost when the step has one to show. none says the step is
// a call with no cost recorded, which the node's panel writes as a dash.
export interface Said { name: string; cost?: number; none?: boolean }

// saidOf reads that as the tree does. The name is the row's of its first run, with the model it called when
// every run called the same. The cost of a step that ran once is its row's (a call's own, else the span's with
// the steps under it), shown as the row shows it: a call's always, a span's only above zero. A step that ran
// more than once has the graph's own sum over its runs (subtree_cost_usd), which counts a step nested in itself
// once. A node whose runs the trace's detail does not hold (rows has none of them) keeps the graph's name.
export function saidOf(v: GraphNode, rows?: Map<string, StepRow>): Said {
  const found = v.span_ids.map((id) => rows?.get(id)).filter((r): r is StepRow => !!r);
  const first = found[0];
  if (!first) return { name: v.name, cost: v.subtree_cost_usd > 0 ? v.subtree_cost_usd : undefined };
  const model = found.every((r) => r.model === first.model) ? first.model : undefined;
  const name = model ? `${first.name} ${model}` : first.name;
  const none = v.subtree_cost_usd === 0 && found.every((r) => r.node && !r.priced);
  if (v.count === 1) return { name, none, cost: first.priced ? first.costUsd : undefined };
  return { name, none, cost: v.subtree_cost_usd > 0 || found.some((r) => r.priced) ? v.subtree_cost_usd : undefined };
}

// labelOf is a node's name for a screen reader. No tooltip reaches one, so the cost is said whole (costFact).
const labelOf = (v: GraphNode, said: Said) =>
  `${said.name}, ${runs(v.count)}, ${errors(v.errors)}, ${duration(v.total_ms)} total${said.cost === undefined ? '' : `, ${costFact(said.cost)}`}${v.loop ? ', loop' : ''}`;

type Mark = ReturnType<typeof statusOfNode>;

function Node({ v, said, mark, at, selected, onSelect }: { v: GraphNode; said: Said; mark: Mark; at: PlacedNode; selected: boolean; onSelect(): void }) {
  const key = (e: KeyboardEvent) => {
    if (e.key !== 'Enter' && e.key !== ' ') return;
    e.preventDefault();
    onSelect();
  };
  return (
    <g className="graph-node" transform={`translate(${at.x} ${at.y})`} role="button" tabIndex={0} aria-label={labelOf(v, said)}
      aria-pressed={selected} onClick={onSelect} onKeyDown={key}>
      <rect width={NODE_W} height={NODE_H} rx={10} className={selected ? 'graph-selected' : undefined} />
      {/* The kit's status mark is HTML, so it is drawn in the SVG's own box for it, at its own size. */}
      <foreignObject className="graph-mark" x={MARK_X} y={10} width={16} height={16}><StatusMark {...mark} /></foreignObject>
      <Icon name={kindIcon(v.type)} size={14} x={KIND_X} y={11} />
      <text className="graph-name" x={NAME_X} y={23}>
        <title>{said.name}</title>
        {cut(said.name, NAME_CHARS)}
      </text>
      <foreignObject x={8} y={30} width={NODE_W - 16} height={20}>
        <span className="graph-nums">
          {/* How often it ran is said from two runs on: a step that ran once is every other step. */}
          {v.count > 1 && <Chip size="sm">{`×${count(v.count)}`}</Chip>}
          {v.errors > 0 && <Chip size="sm">{`${count(v.errors)} err`}</Chip>}
          <DurationChip size="sm" ms={v.total_ms} />
          {said.cost !== undefined && <CostCell size="sm" usd={said.cost} />}
        </span>
      </foreignObject>
      {v.loop && (
        <g className="graph-loop" transform={`translate(${NODE_W - 10} -10)`}>
          <title>Loop</title>
          <circle cx={10} cy={10} r={10} />
          <Icon name="undo" size={12} x={4} y={4} />
        </g>
      )}
    </g>
  );
}

// NodePanel is a node's numbers and its runs, in the kit's side panel: the numbers as the kit's rows of keys and
// values, the runs under a section's title. Cost is what the node's box says; "Own cost" leaves out the steps
// under it.
function NodePanel({ v, said, onClose, onOpenStep }: { v: GraphNode; said: Said; onClose(): void; onOpenStep(id: string): void }) {
  const rows: [string, ReactNode][] = [
    ['Type', v.type], ['Runs', count(v.count)], ['Errors', count(v.errors)], ['Total time', duration(v.total_ms)],
    ['p95 time', duration(v.p95_ms)], ['Cost', said.none ? NONE : <CostValue usd={said.cost ?? v.subtree_cost_usd} />], ['Own cost', said.none ? NONE : <CostValue usd={v.cost_usd} />],
    ['Input tokens', tokens(v.input_tokens)], ['Output tokens', tokens(v.output_tokens)],
    ['Most runs under one parent', count(v.max_in_parent)], ['Most in a row', count(v.max_in_a_row)], ['Loop', v.loop ? 'Yes' : 'No'],
  ];
  if (v.folded) rows.push(['Steps it holds', count(v.folded)]);
  const more = v.count - v.span_ids.length;
  return (
    <Panel className="tv-panel" title={said.name} onClose={onClose} actions={<Kbd className="hide-phone">Esc</Kbd>}>
      <KeyValues plain className="tv-facts" rows={rows} />
      <Section title="Runs">
        <div className="graph-runs">
          {v.span_ids.map((id, i) => <Button key={id} size="sm" onClick={() => onOpenStep(id)}>{`Run ${count(i + 1)} · ${id}`}</Button>)}
        </div>
        {more > 0 && <p className="note"><Icon name="info" size={14} />{`and ${count(more)} more in the Tree`}</p>}
      </Section>
    </Panel>
  );
}

export function Graph({ traceId, onOpenStep, detail }: { traceId: string; onOpenStep: (id: string) => void; detail?: Pick<TraceDetail, 'spans' | 'calls'> }) {
  const [mode, setMode] = useState<Mode>('aggregated');
  const { data, error, reload } = useApi<TraceGraph>(`/admin/v1/traces/${encodeURIComponent(traceId)}/graph`, { mode });
  const layout = useMemo(() => data && layoutGraph(data), [data]);
  const rows = useMemo(() => detail && rowsOf(detail), [detail]);
  const under = useMemo(() => detail && underOf(detail), [detail]);
  const [sel, setSel] = useState<string | null>(null);
  // The zoom belongs to one layout: a new one (a mode change) opens as the first did. min is how small the wheel
  // may make the drawing: its own size, or the scale it opened at or Fit gave it.
  const [zoomed, setZoomed] = useState<{ layout: Layout; k: number; min: number }>();
  const { k, min } = layout && zoomed?.layout === layout ? zoomed : { k: 1, min: 1 };
  const box = layout && fitOf(layout);
  const arrow = 'ga' + useId().replace(/[^A-Za-z0-9_-]/g, '');

  const canvas = useRef<HTMLDivElement | null>(null);
  const current = useRef({ layout, k, min });
  current.current = { layout, k, min };
  // A zoom keeps the point under the pointer where it is: anchor is that point in the box and how much the
  // drawing grew, for the scroll to follow once the drawing has its new size.
  const anchor = useRef<{ x: number; y: number; by: number } | null>(null);
  // zoom scales the drawing by f about a screen point, kept between its own size (or the fit, after Fit) and
  // ZOOM_IN times its own size. It reads only refs and setZoomed, so the wheel listener added once keeps working.
  const zoom = useCallback((cx: number, cy: number, f: number) => {
    const { layout: l, k: was, min: floor } = current.current;
    const el = canvas.current;
    if (!l || !el) return;
    const next = Math.min(Math.max(was * f, floor), ZOOM_IN);
    if (next === was) return;
    const r = el.getBoundingClientRect();
    anchor.current = { x: cx - r.left, y: cy - r.top, by: next / was };
    setZoomed({ layout: l, k: next, min: floor });
  }, []);
  // fit scales the drawing so the whole of it shows in its box, at one scale both ways: under its own size for a
  // graph larger than the box, and never over it. A box with no size (not laid out yet) fits nothing.
  const fit = () => {
    const el = canvas.current;
    if (!layout || !box || !el) return;
    const room = el.clientWidth > 0 && el.clientHeight > 0 ? Math.min(el.clientWidth / box.w, el.clientHeight / box.h) : 1;
    const to = Math.max(FIT_MIN, Math.min(1, room));
    setZoomed({ layout, k: to, min: to });
  };
  useLayoutEffect(() => {
    const a = anchor.current;
    const el = canvas.current;
    anchor.current = null;
    if (!a || !el) return;
    el.scrollLeft = (el.scrollLeft + a.x) * a.by - a.x;
    el.scrollTop = (el.scrollTop + a.y) * a.by - a.y;
  }, [k]);
  // A graph opens fitted to its box, once for each layout (the first, and a mode's new one): at its own size
  // when the whole of it shows at that size, else scaled down until it does, to OPEN_MIN at most. One too large
  // for that opens at OPEN_MIN and scrolls, with the node to look at first (firstSeen) in the middle of the box.
  // show is that node and the scale it is shown at: the scroll waits for the draw that has it, when the drawing
  // has its new size. A box with no size fits nothing.
  const show = useRef<{ id: string; k: number } | null>(null);
  useLayoutEffect(() => {
    const el = canvas.current;
    if (!el || show.current?.k !== k) return;
    const at = layout?.nodes.find((n) => n.id === show.current?.id);
    show.current = null;
    if (!at) return;
    el.scrollLeft = (at.x + NODE_W / 2 + PAD) * k - el.clientWidth / 2;
    el.scrollTop = (at.y + NODE_H / 2 + PAD) * k - el.clientHeight / 2;
  }, [k, layout]);
  const opened = useRef<Layout | undefined>(undefined);
  // openedAt is the scale the layout opened at, which stays the wheel's floor after Reset zoom.
  const openedAt = useRef(1);
  useLayoutEffect(() => {
    const el = canvas.current;
    if (!layout || !data || !el || opened.current === layout) return;
    opened.current = layout;
    openedAt.current = 1;
    const whole = fitOf(layout);
    const room = el.clientWidth > 0 && el.clientHeight > 0 ? Math.min(el.clientWidth / whole.w, el.clientHeight / whole.h) : 1;
    if (room >= 1) return;
    const to = Math.max(OPEN_MIN, room);
    if (to > room) show.current = { id: firstSeen(data, layout), k: to };
    openedAt.current = to;
    setZoomed({ layout, k: to, min: to });
  }, [layout, data]);
  // React's wheel listener is passive, so the one that keeps the browser from zooming the whole page is added
  // here. Only a wheel with Ctrl or Cmd held zooms (a trackpad's pinch comes as one); any other scrolls the box.
  // A mouse step is 100 px or 3 lines; a trackpad's smaller steps zoom less.
  const attach = useCallback((el: HTMLDivElement | null) => {
    canvas.current = el;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey) return;
      e.preventDefault();
      const steps = Math.max(-1, Math.min(1, e.deltaMode ? e.deltaY / 3 : e.deltaY / 100));
      if (steps) zoom(e.clientX, e.clientY, ZOOM ** -steps);
    };
    el.addEventListener('wheel', wheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', wheel);
      canvas.current = null;
    };
  }, [zoom]);

  // Pointers down on the drawing, each marked when it started on a node: one off the nodes pans, and
  // two pinch about their midpoint wherever they started. A press on a node alone stays a click, so it
  // is never captured. A mouse counts only its main button.
  const pointers = useRef(new Map<number, Point & { node: boolean }>());
  const down = (e: PointerEvent<HTMLDivElement>) => {
    if (e.pointerType === 'mouse' && e.button !== 0) return;
    const node = !!(e.target as Element).closest('.graph-node');
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY, node });
    if (!node) e.currentTarget.setPointerCapture?.(e.pointerId);
  };
  const drag = (e: PointerEvent<HTMLDivElement>) => {
    const p = pointers.current;
    const was = p.get(e.pointerId);
    if (!was) return;
    const now = { x: e.clientX, y: e.clientY, node: was.node };
    const other = [...p].find(([id]) => id !== e.pointerId)?.[1];
    p.set(e.pointerId, now);
    if (p.size === 1) {
      if (was.node) return;
      e.currentTarget.scrollLeft -= now.x - was.x;
      e.currentTarget.scrollTop -= now.y - was.y;
    } else if (other) {
      const before = Math.hypot(was.x - other.x, was.y - other.y);
      const after = Math.hypot(now.x - other.x, now.y - other.y);
      if (before && after) zoom((now.x + other.x) / 2, (now.y + other.y) / 2, after / before);
    }
  };
  const up = (e: PointerEvent<HTMLDivElement>) => pointers.current.delete(e.pointerId);

  const node = data?.nodes.find((v) => v.id === sel);
  const placed = new Map(layout?.nodes.map((p) => [p.id, p]));
  const pick = (m: Mode) => {
    setMode(m);
    setSel(null);
  };
  const notes = data && [
    data.truncated && data.mode === 'expanded' && (
      <span key="te">Showing the first 200 runs. <Button size="xs" onClick={() => pick('aggregated')}>Show aggregated</Button></span>
    ),
    data.truncated && data.mode === 'aggregated' && <span key="ta">Some edges are hidden: the graph has more than 2,000.</span>,
    data.folded > 0 && <span key="f">{`${count(data.folded)} ${data.folded === 1 ? 'step is' : 'steps are'} folded into other nodes.`}</span>,
    data.stale && <span key="s">The trace summary is not built yet.</span>,
  ].filter(Boolean);

  let body;
  if (error) body = <ErrorState error={error} onRetry={reload} />;
  else if (!layout || !box || !data) body = <div className="tv-wait" aria-busy="true" aria-label="Loading" />;
  else {
    body = (
      <div ref={attach} className="graph-canvas" onPointerDown={down} onPointerMove={drag} onPointerUp={up} onPointerCancel={up}>
        <svg className="graph-svg" width={box.w * k} height={box.h * k} viewBox={`${box.x} ${box.y} ${box.w} ${box.h}`} role="group" aria-label="Agent graph">
          <defs>
            {['', ' graph-arrow-fail'].map((fail) => (
              <marker key={fail} id={arrow + (fail ? 'f' : '')} viewBox="0 0 10 10" refX={9} refY={5} markerWidth={8} markerHeight={8}
                markerUnits="userSpaceOnUse" orient="auto-start-reverse">
                <path className={`graph-arrow${fail}`} d="M0 0L10 5L0 10z" />
              </marker>
            ))}
          </defs>
          {/* A failing edge that shares its rail with a passing one is two lines: the whole of it in the neutral
              ink (its trunk), and over it the part that is its own, in red with the red arrow. Failing lines are
              drawn last, so the red is the line seen where two lie on each other. */}
          {layout.edges.map((e, i) => e.own && (
            <path key={`t${i}`} d={e.path} strokeWidth={e.width} className="graph-trunk graph-elbow" />
          ))}
          {[false, true].map((failing) => layout.edges.map((e, i) => e.failing === failing && (
            <path key={i} d={e.own ?? e.path} strokeWidth={e.width} data-from={e.from} data-to={e.to} markerEnd={`url(#${arrow}${e.failing ? 'f' : ''})`}
              className={['graph-edge', e.kind === 'next' && 'graph-edge-next', e.failing && 'graph-fail', e.arc && 'graph-arc', e.points && 'graph-elbow'].filter(Boolean).join(' ')} />
          )))}
          {layout.edges.map((e, i) => e.count > 1 && (
            <text key={i} className="graph-count" x={e.label.x} y={e.label.y}>{count(e.count)}</text>
          ))}
          {data.nodes.map((v) => (
            <Node key={v.id} v={v} said={saidOf(v, rows)} mark={statusOfNode(v, rows, under)} at={placed.get(v.id)!} selected={v.id === sel} onSelect={() => setSel(v.id)} />
          ))}
        </svg>
      </div>
    );
  }
  return (
    <div className="graph">
      <div className="graph-bar">
        <Segmented label="Graph mode" value={mode} options={MODES} onChange={pick} />
        <Button size="sm" onClick={fit}>Fit</Button>
        <Button size="sm" onClick={() => layout && setZoomed({ layout, k: 1, min: openedAt.current })}>Reset zoom</Button>
        {data && !error && <Legend edges={data.edges} />}
      </div>
      {notes && notes.length > 0 && <div className="graph-notes"><p className="note"><Icon name="info" size={14} /><span className="tv-notes-t">{notes}</span></p></div>}
      {body}
      {node && <NodePanel key={node.id} v={node} said={saidOf(node, rows)} onClose={() => setSel(null)} onOpenStep={onOpenStep} />}
    </div>
  );
}
