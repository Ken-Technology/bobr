// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The analytics chart: one line per series over the buckets, the top series in their colors and
// Others dashed and muted. Hovering shows a hairline at the nearest bucket and a tooltip with every
// series' value there; a legend under the chart names each line.
import { type PointerEvent, useLayoutEffect, useRef, useState } from 'react';
import { count, dateShort, money, timeOfDay, tokens } from '../../lib/format';
import { formatValue, type Interval, labelFor, niceMax, OTHER, type Series, type Unit } from './analytics';

export interface ChartProps {
  buckets: string[]; // bucket starts, RFC 3339
  series: Series[]; // at most 8 plus Others, in rank order
  unit: Unit;
  interval: Interval;
  selected?: string; // a key the table selected: its line is drawn on top, the others faded
  ariaLabel: string;
}

const R = 6;
const T = 10;
const B = 26;

// axis is a y label: "$0", "$400", "$1.2k" for money, "0", "400", "1.2k" for counts.
function axis(v: number, unit: Unit): string {
  if (v >= 1000) return (unit === 'usd' ? '$' : '') + tokens(v);
  if (unit === 'count') return count(v);
  return Number.isInteger(v) ? '$' + count(v) : money(v);
}

// day is a UTC day bucket as "Nov 23": dateShort reads local time, so it gets the local midnight of that UTC date.
function day(iso: string): string {
  const d = new Date(iso);
  return dateShort(new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()).toISOString());
}

// tick is an x label: "14:00" for an hour, in local time, and "Nov 23" for a day, its UTC date.
function tick(iso: string, interval: Interval): string {
  return interval === 'hour' ? timeOfDay(iso).slice(0, 5) : day(iso);
}

// when is the tooltip's time: "Nov 23, 14:00" for an hour, in local time, and "Nov 23" for a day.
function when(iso: string, interval: Interval): string {
  return interval === 'hour' ? `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}` : day(iso);
}

// lineClass is a series' color class: an-s1 to an-s8 by rank, an-other for Others.
function lineClass(s: Series, i: number): string {
  return s.key === OTHER ? 'an-other' : `an-s${i + 1}`;
}

export function Chart({ buckets, series, unit, interval, selected, ariaLabel }: ChartProps) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(720);
  const [hover, setHover] = useState<number | null>(null);
  const empty = !series.length || !buckets.length;

  // The plot's box exists only while there is something to draw, so the observer follows it.
  useLayoutEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    if (el.clientWidth) setWidth(el.clientWidth);
    const ro = new ResizeObserver(([e]) => {
      const w = Math.round(e.contentRect.width);
      if (w > 0) setWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [empty]);

  if (empty) return null;

  const W = width;
  const narrow = W < 520;
  const H = narrow ? 190 : 236;
  const n = buckets.length;
  const { top, step } = niceMax(Math.max(0, ...series.flatMap((s) => s.values)));
  const grid = [0, step, 2 * step, top].map((v) => ({ v, text: axis(v, unit) }));
  // The y labels end 10px left of the plot, at about 6.6px a character.
  const L = Math.max(44, Math.ceil(10 + 6.6 * Math.max(...grid.map((g) => g.text.length))));
  const span = Math.max(1, n - 1);
  const x = (i: number) => L + (i * (W - L - R)) / span;
  const y = (v: number) => T + (1 - v / top) * (H - T - B);
  const points = (a: number[]) => a.map((v, i) => `${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(' ');
  // The x labels sit an even number of buckets apart, the last bucket labeled too when it has room.
  const every = Math.max(1, Math.ceil((n - 1) / ((narrow ? 3 : 5) - 1)));
  const ticks = Array.from({ length: Math.floor((n - 1) / every) + 1 }, (_, k) => k * every);
  if (n - 1 - ticks[ticks.length - 1] >= every / 2) ticks.push(n - 1);

  const ranked = series.map((s, i) => ({ s, cls: lineClass(s, i) }));
  const has = selected !== undefined && series.some((s) => s.key === selected);
  // The selected line is drawn last, so it sits on top.
  const drawn = has ? [...ranked.filter((r) => r.s.key !== selected), ...ranked.filter((r) => r.s.key === selected)] : ranked;

  const bucketAt = (e: PointerEvent<SVGRectElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const i = r.width > 0 ? Math.round(((e.clientX - r.left) / r.width) * span) : 0;
    return Math.max(0, Math.min(n - 1, i));
  };

  const h = hover !== null && hover < n ? hover : null;
  const tip = h === null ? [] : ranked.map((r) => ({ ...r, v: r.s.values[h] ?? 0 })).sort((a, b) => b.v - a.v);
  // The tooltip sits 16px right of the hairline, or 196px left of it near the right edge.
  const tipLeft = (cx: number) => (cx + 212 <= W || cx < 196 ? cx + 16 : cx - 196);
  return (
    <div className="an-chart">
      <div className="an-plot" ref={box}>
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={ariaLabel}>
          {grid.map(({ v, text }) => (
            <g key={v}>
              <line className="an-grid" x1={L} x2={W - R} y1={y(v)} y2={y(v)} />
              <text x={L - 10} y={y(v) + 4} textAnchor="end">{text}</text>
            </g>
          ))}
          {ticks.map((i) => (
            <text key={i} className="an-x" x={x(i)} y={H - 6} textAnchor={i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle'}>
              {tick(buckets[i], interval)}
            </text>
          ))}
          {drawn.map(({ s, cls }) => (
            <polyline
              key={s.key}
              data-series={s.key}
              className={`an-line ${cls}${has ? (s.key === selected ? ' an-selected' : ' an-faded') : ''}`}
              points={points(s.values)}
            />
          ))}
          {h !== null && <line className="an-hair" x1={x(h)} x2={x(h)} y1={T} y2={y(0)} />}
          <rect
            className="an-hit"
            x={L}
            y={0}
            width={Math.max(0, W - L - R)}
            height={H}
            fill="transparent"
            onPointerMove={(e) => setHover(bucketAt(e))}
            onPointerDown={(e) => setHover(bucketAt(e))}
            onPointerLeave={(e) => e.pointerType !== 'touch' && setHover(null)}
          />
        </svg>
      </div>
      <div className={h === null ? 'an-tip' : 'an-tip on'} style={h === null ? undefined : { left: tipLeft(x(h)), top: 18 }} aria-hidden="true">
        {h !== null && (
          <>
            <div className="d">{when(buckets[h], interval)}</div>
            {tip.map(({ s, cls, v }) => (
              <div key={s.key} className="r">
                <span><i className={cls} />{labelFor(s.key)}</span>
                <b>{formatValue(v, unit)}</b>
              </div>
            ))}
          </>
        )}
      </div>
      <ul className="an-legend" aria-label="Legend">
        {ranked.map(({ s, cls }) => (
          <li key={s.key} className={has && s.key !== selected ? 'an-faded' : undefined}>
            <i className={cls} />
            <span>{labelFor(s.key)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
