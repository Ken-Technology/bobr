// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A job's chunks on a time axis, in UTC: one row and one bar per chunk, every bar one neutral colour and
// labelled with its target and its row count ("fake-a@batch, 50 rows"), so the lane is told by its word; a
// chunk still running is drawn lighter; the deadline is a dashed vertical line; a cancel point is a diamond
// and a last moment an amber triangle under their chunk's bar. A legend in the kit's form names only what
// this chart draws. Hovering a bar shows its target, rows, start and end; the same is in a table a screen
// reader reads, so nothing is under a pointer only. It draws at its box's width, so its text keeps its size
// on a phone. The page draws it in the kit's ChartCard.
//
// The kit's charts (LineChart, BarChart, BarList) draw a value per time bucket or per name. None draws a bar
// from a start to an end on a time axis with a line and marks on it, so this plot is the screen's own SVG.
import { useLayoutEffect, useRef, useState } from 'react';
import { count, utcStamp, utcTime } from '../../lib/format';
import { type Column, DataTable } from '../../ui/DataTable';
import { Dialog } from '../../ui/form';
import '../../styles/charts.css';
import { type Bar, type Chunk, type Mark, rowsOf, type Timeline as TimelineData } from './batch';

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

// diamond is a mark whose top corner is at (x, y), its first point: told from a triangle by its shape.
function diamond(x: number, y: number): string {
  return [`${x},${y}`, `${x - 4},${y + 4}`, `${x},${y + 8}`, `${x + 4},${y + 4}`].join(' ');
}

const MARK: Record<Mark['kind'], string> = { cancel_point: 'Cancel point', last_moment: 'Last moment' };

// markText is a mark in words, "Cancel point 10:04:00".
const markText = (m: Mark) => `${MARK[m.kind]} ${utcTime(iso(m.at))}`;
// looseOf are the marks that name no chunk of the chart, for the line under a table of the chunks.
const looseOf = (t: TimelineData) => t.marks.filter((m) => m.bar === undefined || !t.bars.some((b) => b.id === m.bar)).map(markText);

// listed says the chunks stand in a table beside the plot (TimelineLarge), so it draws none of its own for a
// screen reader.
export function Timeline({ t, chunks, listed = false }: { t: TimelineData; chunks: Chunk[]; listed?: boolean }) {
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
  // A tick is the time of day in UTC, to the second on a short axis; an axis of a day or more adds the date.
  const tick = (ms: number) => {
    if (span <= 15 * 60_000) return utcTime(iso(ms));
    return span >= DAY ? utcStamp(iso(ms)) : utcTime(iso(ms), false);
  };
  const ticks = Array.from({ length: TICKS }, (_, i) => t.from + (span * i) / (TICKS - 1));
  const seen: Record<Mark['kind'], number> = { cancel_point: 0, last_moment: 0 };
  // What a bar is: its target as the CLI names it, with the vendor's own name for the model.
  const targetOf = (id: string, lane: string) => {
    const c = byId.get(id);
    return c ? `${c.vendor}@${c.lane}${c.vendor_model ? `, ${c.vendor_model}` : ''}` : lane;
  };
  const loose = looseOf(t);
  // The legend names what is drawn here, and nothing else.
  const has = (kind: Mark['kind']) => t.marks.some((m) => m.kind === kind);
  const keys = [
    t.bars.some((b) => b.open) && { cls: 'bj-k-open', label: 'Still running' },
    has('cancel_point') && { cls: 'bj-k-cancel', label: MARK.cancel_point },
    has('last_moment') && { cls: 'bj-k-last', label: MARK.last_moment },
    t.deadline !== undefined && { cls: 'bj-k-deadline', label: 'Deadline' },
  ].filter((k): k is { cls: string; label: string } => !!k);

  return (
    <div className="bj-tl" ref={box}>
      <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Chunks over time, in UTC">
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
          const title = `${targetOf(b.id, b.lane)}: ${rowsOf(b.rows)}, ${utcTime(iso(b.start))} to ${b.open ? 'now' : utcTime(iso(b.end))} UTC`;
          const late = x1 > W - 200;
          return (
            <g key={b.id}>
              <text className="bj-label" x={r2(late ? x1 + width : x1)} y={top + 12} textAnchor={late ? 'end' : 'start'}>{b.label}</text>
              <rect
                data-testid={`bar-${b.id}`}
                className={b.open ? 'bj-bar-r bj-open' : 'bj-bar-r'}
                data-lane={b.lane}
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
            <title>{`Deadline ${utcTime(iso(t.deadline))} UTC`}</title>
          </line>
        )}
        {t.marks.map((m) => {
          const n = seen[m.kind]++;
          const row = m.bar !== undefined ? rowOf.get(m.bar) : undefined;
          const y = row === undefined ? AXIS - 2 : AXIS + row * ROW + 17 + BAR;
          return (
            <polygon key={`${m.kind}-${n}`} data-testid={`mark-${m.kind}-${n}`} className={`mark-${m.kind}`}
              points={(m.kind === 'cancel_point' ? diamond : triangle)(x(m.at), y)}>
              <title>{`${MARK[m.kind]} ${utcTime(iso(m.at))} UTC`}</title>
            </polygon>
          );
        })}
      </svg>
      {keys.length > 0 && (
        <ul className="ch-legend" aria-label="Legend">
          {keys.map((k) => <li key={k.cls}><i className={k.cls} /><span>{k.label}</span></li>)}
        </ul>
      )}
      {!listed && <div className="sr">
        <table>
          <caption>Chunks over time, in UTC</caption>
          <thead>
            <tr><th scope="col">Target</th><th scope="col">Rows</th><th scope="col">Start</th><th scope="col">End</th><th scope="col">Marks</th></tr>
          </thead>
          <tbody>
            {t.bars.map((b) => (
              <tr key={b.id}>
                <th scope="row">{targetOf(b.id, b.lane)}</th>
                <td>{rowsOf(b.rows)}</td>
                <td>{utcTime(iso(b.start))}</td>
                <td>{b.open ? 'Still running' : utcTime(iso(b.end))}</td>
                <td>{t.marks.filter((m) => m.bar === b.id).map(markText).join(', ')}</td>
              </tr>
            ))}
          </tbody>
          {(t.deadline !== undefined || loose.length > 0) && (
            <tfoot>
              <tr><td colSpan={5}>{[t.deadline !== undefined && `Deadline ${utcTime(iso(t.deadline))}`, ...loose].filter(Boolean).join(', ')}</td></tr>
            </tfoot>
          )}
        </table>
      </div>}
    </div>
  );
}

// TimelineLarge is the timeline opened from its card: the plot at the width of the window, and under it what a bar
// says on hover, a row a chunk.
export function TimelineLarge({ t, chunks, onClose }: { t: TimelineData; chunks: Chunk[]; onClose(): void }) {
  const byId = new Map(chunks.map((c) => [c.id, c]));
  const vendor = (b: Bar) => byId.get(b.id);
  // On a phone a chunk is the kit's card: its target, then a line a fact with its label.
  const columns: Column<Bar>[] = [
    { key: 'target', header: 'Target', mono: true, nowrap: true, phone: 'title', cell: (b) => (vendor(b) ? `${vendor(b)!.vendor}@${b.lane}` : b.lane) },
    { key: 'model', header: 'Vendor model', mono: true, nowrap: true, phone: 'line', cell: (b) => vendor(b)?.vendor_model || null },
    { key: 'rows', header: 'Rows', align: 'right', nowrap: true, phone: 'line', cell: (b) => count(b.rows) },
    { key: 'start', header: 'Start (UTC)', nowrap: true, phone: 'line', cell: (b) => utcTime(iso(b.start)) },
    { key: 'end', header: 'End (UTC)', nowrap: true, phone: 'line', cell: (b) => (b.open ? 'Still running' : utcTime(iso(b.end))) },
    { key: 'marks', header: 'Marks', phone: 'line', cell: (b) => t.marks.filter((m) => m.bar === b.id).map(markText).join(', ') || null },
  ];
  const foot = [t.deadline !== undefined && `Deadline ${utcTime(iso(t.deadline))} UTC`, ...looseOf(t)].filter(Boolean).join(' · ');
  return (
    <Dialog className="bj-big" title="Timeline" onClose={onClose}>
      <div className="bj">
        <Timeline t={t} chunks={chunks} listed />
        <DataTable label="Chunks" rows={t.bars} columns={columns} rowKey={(b) => b.id} footer={foot || undefined} />
      </div>
    </Dialog>
  );
}
