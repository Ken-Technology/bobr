// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Graph is the trace view's Graph tab: the trace's agent graph from GET .../graph, laid out by
// graphLayout and drawn in one SVG. Dragging pans and the wheel or a pinch zooms, both through the
// viewBox; Fit shows the whole graph. A click, or Enter or Space on a focused node, opens the node's
// numbers and runs, and a run opens the Tree at that step. The graph holds no text, so nothing here
// draws any.
import { Fragment, type KeyboardEvent, type PointerEvent, useCallback, useId, useMemo, useRef, useState } from 'react';
import type { components } from '../../api/schema';
import { count, duration, money, tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Button, ErrorState, Icon, Kbd, Panel, Segmented } from '../../ui/kit';
import { type Layout, layoutGraph, NODE_H, NODE_W, type PlacedNode, type Point, type TraceGraph } from './graphLayout';
import { type TraceSpan, TYPE_ICON } from './traces';
import './graph.css';

type Mode = components['schemas']['GraphMode'];
type GraphNode = components['schemas']['GraphNode'];
type Box = { x: number; y: number; w: number; h: number };

const MODES = [{ value: 'aggregated' as const, label: 'Aggregated' }, { value: 'expanded' as const, label: 'Expanded' }];
const PAD = 24; // the room Fit leaves round the graph
const ZOOM = 1.1; // one wheel step
const ZOOM_IN = 20, ZOOM_OUT = 4; // the view's width stays between the fitted width / ZOOM_IN and * ZOOM_OUT
const NAME_X = 28, CHAR = 6.6; // where a node's name starts, and the width of a character at its size

const fitOf = (l: Layout): Box => ({ x: -PAD, y: -PAD, w: l.width + 2 * PAD, h: l.height + 2 * PAD });
const plural = (n: number, one: string) => `${count(n)} ${one}${n === 1 ? '' : 's'}`;
// cut counts code points, so it never splits an emoji or another character outside the BMP.
const cut = (s: string, chars: number) => {
  const all = Array.from(s);
  return all.length > chars ? `${all.slice(0, chars - 3).join('')}...` : s;
};
const NAME_CHARS = Math.floor((NODE_W - NAME_X - 6) / CHAR);
const labelOf = (v: GraphNode) =>
  `${v.name}, ${plural(v.count, 'run')}, ${plural(v.errors, 'error')}, ${duration(v.total_ms)} total, ${money(v.cost_usd)}${v.loop ? ', loop' : ''}`;

function Node({ v, at, selected, onSelect }: { v: GraphNode; at: PlacedNode; selected: boolean; onSelect(): void }) {
  const key = (e: KeyboardEvent) => {
    if (e.key !== 'Enter' && e.key !== ' ') return;
    e.preventDefault();
    onSelect();
  };
  const rect = [v.errors > 0 && 'graph-fail', selected && 'graph-selected'].filter(Boolean).join(' ') || undefined;
  return (
    <g className="graph-node" transform={`translate(${at.x} ${at.y})`} role="button" tabIndex={0} aria-label={labelOf(v)}
      aria-pressed={selected} onClick={onSelect} onKeyDown={key}>
      <rect width={NODE_W} height={NODE_H} rx={10} className={rect} />
      <Icon name={TYPE_ICON[v.type as TraceSpan['type']] ?? 'hist'} size={14} x={9} y={10} />
      <text className="graph-name" x={NAME_X} y={22}>{cut(v.name, NAME_CHARS)}</text>
      <text className="graph-sub" x={9} y={41}>
        <tspan>{`×${count(v.count)}`}</tspan>
        {v.errors > 0 && <tspan className="graph-err">{` · ${count(v.errors)} err`}</tspan>}
        <tspan>{` · ${duration(v.total_ms)} · ${money(v.cost_usd)}`}</tspan>
      </text>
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

function NodePanel({ v, onClose, onOpenStep }: { v: GraphNode; onClose(): void; onOpenStep(id: string): void }) {
  const rows: [string, string][] = [
    ['Type', v.type], ['Runs', count(v.count)], ['Errors', count(v.errors)], ['Total time', duration(v.total_ms)],
    ['p95 time', duration(v.p95_ms)], ['Cost', money(v.cost_usd)], ['Input tokens', tokens(v.input_tokens)],
    ['Output tokens', tokens(v.output_tokens)], ['Subtree cost', money(v.subtree_cost_usd)],
    ['Most runs under one parent', count(v.max_in_parent)], ['Most in a row', count(v.max_in_a_row)], ['Loop', v.loop ? 'yes' : 'no'],
  ];
  if (v.folded) rows.push(['Steps it holds', count(v.folded)]);
  const more = v.count - v.span_ids.length;
  return (
    <Panel className="tv-panel" title={v.name} onClose={onClose} actions={<Kbd className="hide-phone">Esc</Kbd>}>
      <dl className="tv-facts">{rows.map(([k, val]) => <Fragment key={k}><dt>{k}</dt><dd>{val}</dd></Fragment>)}</dl>
      <h3>Runs</h3>
      <div className="graph-runs">
        {v.span_ids.map((id, i) => <Button key={id} size="sm" onClick={() => onOpenStep(id)}>{`Run ${i + 1} · ${id}`}</Button>)}
      </div>
      {more > 0 && <p className="tv-note">{`and ${count(more)} more in the Tree`}</p>}
    </Panel>
  );
}

export function Graph({ traceId, onOpenStep }: { traceId: string; onOpenStep: (id: string) => void }) {
  const [mode, setMode] = useState<Mode>('aggregated');
  const { data, error, reload } = useApi<TraceGraph>(`/admin/v1/traces/${encodeURIComponent(traceId)}/graph`, { mode });
  const layout = useMemo(() => data && layoutGraph(data), [data]);
  const [sel, setSel] = useState<string | null>(null);
  // The view belongs to one layout: a new one (a mode change) starts fitted.
  const [view, setView] = useState<{ layout: Layout; box: Box }>();
  const box = layout && (view?.layout === layout ? view.box : fitOf(layout));
  const arrow = 'ga' + useId().replace(/[^A-Za-z0-9_-]/g, '');

  const svg = useRef<SVGSVGElement | null>(null);
  const current = useRef(layout);
  current.current = layout;
  // move changes the view of the layout on screen, f getting it and the fitted box; it reads only refs
  // and setView, so the wheel listener added once keeps working.
  const move = useCallback((f: (b: Box, fit: Box) => Box) => setView((v) => {
    const l = current.current;
    return l && { layout: l, box: f(v?.layout === l ? v.box : fitOf(l), fitOf(l)) };
  }), []);
  // at is a screen point in viewBox units and the units per pixel, as the SVG fits the box (meet,
  // centered); with no size (no layout engine) it is the box's center.
  const at = (b: Box, cx: number, cy: number) => {
    const r = svg.current?.getBoundingClientRect();
    if (!r?.width || !r.height) return { x: b.x + b.w / 2, y: b.y + b.h / 2, s: 1 };
    const s = Math.max(b.w / r.width, b.h / r.height);
    return { x: b.x + (b.w - r.width * s) / 2 + (cx - r.left) * s, y: b.y + (b.h - r.height * s) / 2 + (cy - r.top) * s, s };
  };
  // zoom scales the view by f about a screen point, kept between the zoom limits.
  const zoom = useCallback((cx: number, cy: number, f: number) => move((b, fit) => {
    const k = Math.min(Math.max(b.w * f, fit.w / ZOOM_IN), fit.w * ZOOM_OUT) / b.w;
    const p = at(b, cx, cy);
    return { x: p.x - (p.x - b.x) * k, y: p.y - (p.y - b.y) * k, w: b.w * k, h: b.h * k };
  }), [move]);
  // React's wheel listener is passive, so the one that stops the page scroll is added here. A mouse
  // step is 100 px or 3 lines; a trackpad's smaller steps zoom less.
  const attach = useCallback((el: SVGSVGElement | null) => {
    svg.current = el;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const steps = Math.max(-1, Math.min(1, e.deltaMode ? e.deltaY / 3 : e.deltaY / 100));
      if (steps) zoom(e.clientX, e.clientY, ZOOM ** steps);
    };
    el.addEventListener('wheel', wheel, { passive: false });
    return () => {
      el.removeEventListener('wheel', wheel);
      svg.current = null;
    };
  }, [zoom]);

  // Pointers down on the drawing, each marked when it started on a node: one off the nodes pans, and
  // two pinch about their midpoint wherever they started. A press on a node alone stays a click, so it
  // is never captured. A mouse counts only its main button.
  const pointers = useRef(new Map<number, Point & { node: boolean }>());
  const down = (e: PointerEvent<SVGSVGElement>) => {
    if (e.pointerType === 'mouse' && e.button !== 0) return;
    const node = !!(e.target as Element).closest('.graph-node');
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY, node });
    if (!node) e.currentTarget.setPointerCapture?.(e.pointerId);
  };
  const drag = (e: PointerEvent<SVGSVGElement>) => {
    const p = pointers.current;
    const was = p.get(e.pointerId);
    if (!was) return;
    const now = { x: e.clientX, y: e.clientY, node: was.node };
    const other = [...p].find(([id]) => id !== e.pointerId)?.[1];
    p.set(e.pointerId, now);
    if (p.size === 1) {
      if (was.node) return;
      move((b) => {
        const { s } = at(b, now.x, now.y);
        return { ...b, x: b.x - (now.x - was.x) * s, y: b.y - (now.y - was.y) * s };
      });
    } else if (other) {
      const before = Math.hypot(was.x - other.x, was.y - other.y);
      const after = Math.hypot(now.x - other.x, now.y - other.y);
      if (before && after) zoom((now.x + other.x) / 2, (now.y + other.y) / 2, before / after);
    }
  };
  const up = (e: PointerEvent<SVGSVGElement>) => pointers.current.delete(e.pointerId);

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
      <svg ref={attach} className="graph-svg" width="100%" viewBox={`${box.x} ${box.y} ${box.w} ${box.h}`} role="group"
        aria-label="Agent graph" onPointerDown={down} onPointerMove={drag} onPointerUp={up} onPointerCancel={up}>
        <defs>
          {['', ' graph-arrow-fail'].map((fail) => (
            <marker key={fail} id={arrow + (fail ? 'f' : '')} viewBox="0 0 10 10" refX={9} refY={5} markerWidth={8} markerHeight={8}
              markerUnits="userSpaceOnUse" orient="auto-start-reverse">
              <path className={`graph-arrow${fail}`} d="M0 0L10 5L0 10z" />
            </marker>
          ))}
        </defs>
        {layout.edges.map((e, i) => (
          <path key={i} d={e.path} strokeWidth={e.width} data-from={e.from} data-to={e.to} markerEnd={`url(#${arrow}${e.failing ? 'f' : ''})`}
            className={['graph-edge', e.kind === 'next' && 'graph-edge-next', e.failing && 'graph-fail', e.arc && 'graph-arc'].filter(Boolean).join(' ')} />
        ))}
        {layout.edges.map((e, i) => e.count > 1 && (
          <text key={i} className="graph-count" x={e.label.x} y={e.label.y}>{count(e.count)}</text>
        ))}
        {data.nodes.map((v) => (
          <Node key={v.id} v={v} at={placed.get(v.id)!} selected={v.id === sel} onSelect={() => setSel(v.id)} />
        ))}
      </svg>
    );
  }
  return (
    <div className="graph">
      <div className="graph-bar">
        <Segmented label="Graph mode" value={mode} options={MODES} onChange={pick} />
        <Button size="sm" onClick={() => layout && setView({ layout, box: fitOf(layout) })}>Fit</Button>
      </div>
      {notes && notes.length > 0 && <p className="tv-notes graph-notes">{notes}</p>}
      {body}
      {node && <NodePanel key={node.id} v={node} onClose={() => setSel(null)} onOpenStep={onOpenStep} />}
    </div>
  );
}
