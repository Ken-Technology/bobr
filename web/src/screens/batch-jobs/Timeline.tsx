// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A job's chunks on a time axis: one row and one bar per chunk, coloured by lane and labelled with the
// vendor and the row count; the deadline as a vertical line; cancel points and last moments as small
// triangles under their chunk's bar. Hovering a bar shows its target, rows, start and end. It draws at
// its box's width, so its text keeps its size on a phone.
import { useLayoutEffect, useRef, useState } from 'react';
import { dateShort, timeOfDay } from '../../lib/format';
import type { Chunk, Mark, Timeline as TimelineData } from './batch';

const WIDE = 1000; // the width before the box is measured, and where there is no ResizeObserver
const PAD = 10; // room left and right for a mark at either end
const AXIS = 22; // the tick labels' band
const ROW = 36; // one chunk's row: its label, then its bar, then its marks
const BAR = 10;
const NARROW = 560; // below this width the axis has 3 ticks, not 5, so their labels do not overlap
const DAY = 24 * 3_600_000;

const iso = (t: number) => new Date(t).toISOString();

// r2 rounds a tick's place to two decimals; bars, marks and the deadline keep exact places, so a bar
// that ends at a cancel point ends exactly under its mark.
const r2 = (n: number) => Math.round(n * 100) / 100;

// triangle is a mark pointing up at (x, y); its first point is the tip.
function triangle(x: number, y: number): string {
  return [`${x},${y}`, `${x - 4},${y + 7}`, `${x + 4},${y + 7}`].join(' ');
}

const LEGEND = [
  { cls: 'lane-sync', label: 'Sync' },
  { cls: 'lane-flex', label: 'Flex' },
  { cls: 'lane-batch', label: 'Batch' },
];

export function Timeline({ t, chunks }: { t: TimelineData; chunks: Chunk[] }) {
  const box = useRef<HTMLDivElement>(null);
  const [W, setW] = useState(WIDE);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    if (el.clientWidth) setW(el.clientWidth);
    const ro = new ResizeObserver(([e]) => {
      const w = Math.round(e.contentRect.width);
      if (w > 0) setW(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const TICKS = W < NARROW ? 3 : 5;
  const span = t.to - t.from;
  const x = (ms: number) => PAD + ((ms - t.from) / span) * (W - 2 * PAD);
  const rows = Math.max(1, t.bars.length);
  const H = AXIS + rows * ROW + 4;
  const byId = new Map(chunks.map((c) => [c.id, c]));
  const rowOf = new Map(t.bars.map((b, i) => [b.id, i]));
  // A tick is the time of day, to the second on a short axis; an axis of a day or more adds the date.
  const tick = (ms: number) => {
    if (span <= 15 * 60_000) return timeOfDay(iso(ms));
    const hm = timeOfDay(iso(ms)).slice(0, 5);
    return span >= DAY ? `${dateShort(iso(ms))} ${hm}` : hm;
  };
  const ticks = Array.from({ length: TICKS }, (_, i) => t.from + (span * i) / (TICKS - 1));
  const seen: Record<Mark['kind'], number> = { cancel_point: 0, last_moment: 0 };

  return (
    <div className="bj-tl" ref={box}>
      <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Chunks over time">
        {ticks.map((ms, i) => (
          <g key={i}>
            <line className="bj-grid" x1={r2(x(ms))} x2={r2(x(ms))} y1={AXIS - 4} y2={H} />
            <text x={r2(x(ms))} y={12} textAnchor={i === 0 ? 'start' : i === TICKS - 1 ? 'end' : 'middle'}>{tick(ms)}</text>
          </g>
        ))}
        {t.bars.map((b, i) => {
          const top = AXIS + i * ROW;
          const x1 = x(b.start);
          const width = Math.max(x(b.end) - x1, 1.5);
          const c = byId.get(b.id);
          const target = c ? `${c.vendor}@${c.lane}${c.vendor_model ? `, ${c.vendor_model}` : ''}` : b.lane;
          const title = `${target}: ${b.rows} ${b.rows === 1 ? 'row' : 'rows'}, ${timeOfDay(iso(b.start))} to ${b.open ? 'now' : timeOfDay(iso(b.end))}`;
          const late = x1 > W - 200;
          return (
            <g key={b.id}>
              <text className="bj-label" x={r2(late ? x1 + width : x1)} y={top + 12} textAnchor={late ? 'end' : 'start'}>{b.label}</text>
              <rect
                data-testid={`bar-${b.id}`}
                className={`bj-bar-r lane-${b.lane}${b.open ? ' bj-open' : ''}`}
                x={x1}
                y={top + 17}
                width={width}
                height={BAR}
                rx={2}
              >
                <title>{title}</title>
              </rect>
            </g>
          );
        })}
        {t.deadline !== undefined && (
          <line data-testid="deadline" className="deadline" x1={x(t.deadline)} x2={x(t.deadline)} y1={AXIS - 6} y2={H}>
            <title>{`Deadline ${timeOfDay(iso(t.deadline))}`}</title>
          </line>
        )}
        {t.marks.map((m) => {
          const n = seen[m.kind]++;
          const row = m.bar !== undefined ? rowOf.get(m.bar) : undefined;
          const y = row === undefined ? AXIS - 2 : AXIS + row * ROW + 17 + BAR;
          const word = m.kind === 'cancel_point' ? 'Cancel point' : 'Last moment';
          return (
            <polygon key={`${m.kind}-${n}`} data-testid={`mark-${m.kind}-${n}`} className={`mark-${m.kind}`} points={triangle(x(m.at), y)}>
              <title>{`${word} ${timeOfDay(iso(m.at))}`}</title>
            </polygon>
          );
        })}
      </svg>
      <div className="bj-legend">
        {LEGEND.map((l) => (
          <span key={l.cls}><i className={l.cls} />{l.label}</span>
        ))}
        <span><i className="bj-k-cancel" />Cancel point</span>
        <span><i className="bj-k-last" />Last moment</span>
        <span><i className="bj-k-deadline" />Deadline</span>
      </div>
    </div>
  );
}
