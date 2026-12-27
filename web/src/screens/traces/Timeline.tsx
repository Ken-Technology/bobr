// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Timeline draws every row of the trace tree as a bar on one time axis, from the trace's first
// start to its last end, in start order. A span merged with its call node ("through bobr") is one
// bar, as in the tree; nothing folds. Pressing a bar selects its step, as a tree row does. A row starts
// with the step's status, the mark its tree row carries.
import { type CSSProperties, useMemo } from 'react';
import { duration } from '../../lib/format';
import { StatusMark } from '../../ui/StatusIcon';
import { buildTree, type TraceDetail, type TreeItem } from './traces';
import { rowOf, stepStatus } from './TreeRow';

// MIN_WIDTH is the narrowest bar, in percent of the axis, so a short step stays visible.
export const MIN_WIDTH = 0.5;
const TICKS = [0, 0.25, 0.5, 0.75, 1];

type Row = Exclude<TreeItem, { kind: 'more' }>;
interface Bar { item: Row; key: string; name: string; start: number; end: number; ms: number; failed: boolean }

const at = (iso: unknown) => (typeof iso === 'string' && Date.parse(iso)) || 0;

// barOf is a row's name, start and end in ms, and latency: a span's own (merged or not), a call
// node's start plus its latency.
function barOf(item: Row): Bar {
  if (item.kind === 'call') {
    const n = item.node;
    const start = at(n.started_at);
    return { item, key: `c:${n.node_id}`, name: n.operation, start, end: start + n.latency_ms, ms: n.latency_ms, failed: n.status === 'error' };
  }
  const s = item.span;
  const start = at(s.started_at);
  return {
    item, key: `s:${s.span_id}`, name: s.name, start, end: at(s.ended_at) || start + s.latency_ms, ms: s.latency_ms,
    failed: s.status === 'error' || item.call?.status === 'error',
  };
}

// below says how many steps under a row failed, for the mark of a step that went on after them.
export function Timeline({ detail, selected, onSelect, below }: {
  detail: TraceDetail;
  selected(item: TreeItem): boolean;
  onSelect(item: TreeItem): void;
  below?(item: Row): number;
}) {
  const bars = useMemo(() => {
    const open = new Set(['', ...detail.spans.map((s) => s.span_id)]); // every node open: no "more" row
    const rows = buildTree(detail, open).filter((i): i is Row => i.kind !== 'more');
    return rows.map(barOf).sort((a, b) => a.start - b.start); // stable: ties keep the tree's order
  }, [detail]);
  const first = bars.reduce((m, b) => Math.min(m, b.start), Infinity);
  const last = bars.reduce((m, b) => Math.max(m, b.end), -Infinity);
  const total = Math.max(last - first, 1);
  // A bar starts at its offset from the first start and is its latency wide, both in percent of
  // the axis; a bar widened to MIN_WIDTH at the very end moves left to stay on the axis.
  const place = (b: Bar): CSSProperties => {
    const width = Math.max((b.ms / total) * 100, MIN_WIDTH);
    return { left: `${Math.min(((b.start - first) / total) * 100, 100 - width)}%`, width: `${width}%` };
  };
  return (
    <div className="tv-tm">
      <div className="tv-tm-axis" aria-hidden="true">
        <span className="tv-tm-pad" />
        <span className="tv-tm-ticks">
          {TICKS.map((t) => <span key={t} className="tv-tm-tick" style={{ left: `${t * 100}%` }}>{duration((last - first) * t)}</span>)}
        </span>
      </div>
      <ul className="tv-tm-rows" aria-label="Timeline">
        {bars.map((b) => {
          const on = selected(b.item);
          return (
            <li key={b.key} className={`tv-tm-row${b.failed ? ' failed' : ''}${on ? ' sel' : ''}`}>
              <button type="button" aria-pressed={on} onClick={() => onSelect(b.item)}>
                <span className="tv-tm-label">
                  <StatusMark {...stepStatus(rowOf(b.item), below?.(b.item))} size={14} className="tv-tm-si" />
                  <span className="tv-tm-name">{b.name}</span>
                  <span className="tv-tm-ms">{duration(b.ms)}</span>
                </span>
                <span className="tv-tm-track"><span className="tv-tm-bar" style={place(b)} /></span>
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
