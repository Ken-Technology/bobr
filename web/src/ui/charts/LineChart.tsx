// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// LineChart is the app's line plot: one line per series over the buckets, in the series colors, with a
// legend under it. A missing value is a gap, and a value with a gap on both sides a dot. A threshold is a
// dashed red line across. A last bucket still open (today, this hour) is joined by a dashed segment, so its
// part of a bucket does not read as a drop.
// Hovering shows a hairline at the nearest bucket and a tooltip with every series' value there. A click on
// a point calls onPoint with its series (the selected one, else the line nearest the pointer) and its
// bucket; on a touch screen the first tap shows the bucket and a second tap there clicks it. The caller
// words everything: the values (format), the y labels (axis), the x labels (tick), the tooltip's heading (when).
import { type CSSProperties, type MouseEvent, type ReactElement, useLayoutEffect, useRef, useState } from 'react';
import { axisTicks, niceMax } from './scale';
import '../../styles/charts.css';

// A series: its key, its name in the legend and the tooltip, and one point per bucket, null for none. tone
// takes it out of the numbered colors: other is the folded rest, ok a pass rate, fail errors.
export interface LineSeries { key: string; label: string; points: (number | null)[]; tone?: 'other' | 'ok' | 'fail' }

const R = 6;
const T = 10;
const B = 26;
// The tooltip is TIP_MIN to TIP_MAX wide, as charts.css has it, and sits GAP from the hairline.
const TIP_MIN = 180;
const TIP_MAX = 280;
const GAP = 16;

// seriesClass is a series' color class: ch-s1 to ch-s8 by its place, the ninth starting over, or its tone's.
export function seriesClass(s: { tone?: LineSeries['tone'] }, i: number): string {
  return s.tone ? `ch-${s.tone}` : `ch-s${(i % 8) + 1}`;
}

// path draws values as one line, broken where a value is missing. A value alone draws nothing here: it is
// a dot (lone).
function path(values: (number | null)[], x: (i: number) => number, y: (v: number) => number): string {
  let out = '';
  let pen = false;
  values.forEach((v, i) => {
    if (v === null) {
      pen = false;
      return;
    }
    const p = `${x(i).toFixed(1)},${y(v).toFixed(1)}`;
    out += pen ? `L${p}` : `M${p}`;
    pen = true;
  });
  return out;
}

// lone is the places of the values with no value on either side: a line cannot show them, so each is a dot.
function lone(values: (number | null)[]): number[] {
  return values.flatMap((v, i) => (v !== null && (values[i - 1] ?? null) === null && (values[i + 1] ?? null) === null ? [i] : []));
}

export function LineChart({ series, buckets, format, threshold, height, label, axis = format, tick = (b) => b, when = tick, open, selected, onPoint, legend = true }: {
  series: LineSeries[];
  buckets: string[];
  format(v: number): string;
  threshold?: { value: number; label: string };
  height?: number;
  label: string;
  axis?(v: number): string;
  tick?(bucket: string): string;
  when?(bucket: string): string;
  open?: boolean;
  selected?: string;
  onPoint?(seriesKey: string, bucket: string): void;
  legend?: boolean;
}): ReactElement | null {
  const box = useRef<HTMLDivElement>(null);
  const down = useRef<{ touch: boolean; shown: boolean }>({ touch: false, shown: false });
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
  const H = height ?? (narrow ? 190 : 236);
  const n = buckets.length;
  const top = niceMax(Math.max(0, threshold?.value ?? 0, ...series.flatMap((s) => s.points.map((v) => v ?? 0))));
  const grid = axisTicks(top).map((v) => ({ v, text: axis(v) }));
  // The y labels end 10px left of the plot, at about 6.6px a character.
  const L = Math.max(44, Math.ceil(10 + 6.6 * Math.max(...grid.map((g) => g.text.length))));
  const span = Math.max(1, n - 1);
  const x = (i: number) => L + (i * (W - L - R)) / span;
  const y = (v: number) => T + (1 - v / top) * (H - T - B);
  // The x labels sit an even number of buckets apart, the last bucket labeled too when it has room.
  const every = Math.max(1, Math.ceil((n - 1) / ((narrow ? 3 : 5) - 1)));
  const ticks = Array.from({ length: Math.floor((n - 1) / every) + 1 }, (_, k) => k * every);
  if (n - 1 - ticks[ticks.length - 1] >= every / 2) ticks.push(n - 1);

  const ranked = series.map((s, i) => ({ s, cls: seriesClass(s, i) }));
  const has = selected !== undefined && series.some((s) => s.key === selected);
  // The selected line is drawn last, so it sits on top.
  const drawn = has ? [...ranked.filter((r) => r.s.key !== selected), ...ranked.filter((r) => r.s.key === selected)] : ranked;
  const classOf = (key: string, cls: string, mark = 'ch-line') => `${mark} ${cls}${has ? (key === selected ? ' ch-selected' : ' ch-faded') : ''}`;
  // With the last bucket open, each line is solid up to the bucket before it and dashed from there.
  const tail = open && n > 1 ? n - 1 : n;

  const bucketAt = (e: { currentTarget: Element; clientX: number }) => {
    const r = e.currentTarget.getBoundingClientRect();
    const i = r.width > 0 ? Math.round(((e.clientX - r.left) / r.width) * span) : 0;
    return Math.max(0, Math.min(n - 1, i));
  };

  // point is the clicked line: the selected one, else the one whose value at the bucket is nearest the pointer.
  const point = (e: MouseEvent<SVGRectElement>) => {
    if (!onPoint || (down.current.touch && !down.current.shown)) return;
    const r = e.currentTarget.getBoundingClientRect();
    const i = bucketAt(e);
    const py = r.height > 0 ? ((e.clientY - r.top) / r.height) * H : 0;
    // A line with a gap at the bucket has no point there to click.
    const there = series.flatMap((s) => {
      const v = s.points[i] ?? null;
      return v === null ? [] : [{ key: s.key, far: Math.abs(y(v) - py) }];
    });
    const key = has ? selected : there.length ? there.reduce((a, b) => (b.far < a.far ? b : a)).key : undefined;
    if (key !== undefined) onPoint(key, buckets[i]);
  };

  const h = hover !== null && hover < n ? hover : null;
  // The tooltip lists the series that have a value at the bucket, largest first.
  const tip = h === null ? [] : ranked.flatMap((r) => {
    const v = r.s.points[h] ?? null;
    return v === null ? [] : [{ ...r, v }];
  }).sort((a, b) => b.v - a.v);
  // The tooltip sits right of the hairline, or left of it near the right edge, and is never wider than the
  // room on its side, so a long name is cut and not the tooltip. In a plot with no room for its least width
  // on either side it keeps to the right edge, over the hairline.
  const tipAt = (cx: number): CSSProperties => {
    if (cx + GAP + TIP_MIN + GAP <= W) return { left: cx + GAP, maxWidth: Math.min(TIP_MAX, W - cx - GAP) };
    // It ends where left says: GAP before the hairline, or at the plot's right edge.
    const end = cx >= GAP + TIP_MIN ? cx - GAP : W;
    return { left: end, maxWidth: Math.min(TIP_MAX, end), transform: 'translateX(-100%)' };
  };
  return (
    <div className="ch">
      <div className="ch-plot" ref={box}>
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={label}>
          {grid.map(({ v, text }) => (
            <g key={v}>
              <line className="ch-grid" x1={L} x2={W - R} y1={y(v)} y2={y(v)} />
              <text x={L - 10} y={y(v) + 4} textAnchor="end">{text}</text>
            </g>
          ))}
          {ticks.map((i) => (
            <text key={i} className="ch-x" x={x(i)} y={H - 6} textAnchor={i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle'}>
              {tick(buckets[i])}
            </text>
          ))}
          {threshold && (
            <g className="ch-thr">
              <line x1={L} x2={W - R} y1={y(threshold.value)} y2={y(threshold.value)} aria-label={threshold.label} />
              {/* At the left end: the live lines end on the right, where they would cross the label. */}
              <text x={L} y={y(threshold.value) - 4} textAnchor="start">{threshold.label}</text>
            </g>
          )}
          {drawn.map(({ s, cls }) => (
            <path key={s.key} data-series={s.key} className={classOf(s.key, cls)} d={path(s.points.map((v, j) => (j < tail ? v : null)), x, y)} />
          ))}
          {tail < n && drawn.filter(({ s }) => (s.points[n - 1] ?? null) !== null).map(({ s, cls }) => (
            <path key={s.key} data-open={s.key} className={`${classOf(s.key, cls)} ch-open`} d={path(s.points.map((v, j) => (j >= tail - 1 ? v : null)), x, y)} />
          ))}
          {drawn.flatMap(({ s, cls }) => lone(s.points).map((i) => (
            <circle key={`${s.key} ${i}`} data-dot={s.key} className={classOf(s.key, cls, 'ch-dot')} cx={x(i)} cy={y(s.points[i]!)} r={3} />
          )))}
          {h !== null && <line className="ch-hair" x1={x(h)} x2={x(h)} y1={T} y2={y(0)} />}
          <rect
            className={onPoint ? 'ch-hit ch-click' : 'ch-hit'}
            x={L}
            y={0}
            width={Math.max(0, W - L - R)}
            height={H}
            fill="transparent"
            onPointerMove={(e) => setHover(bucketAt(e))}
            onPointerDown={(e) => {
              const i = bucketAt(e);
              down.current = { touch: e.pointerType === 'touch', shown: hover === i };
              setHover(i);
            }}
            onPointerLeave={(e) => e.pointerType !== 'touch' && setHover(null)}
            onClick={point}
          />
        </svg>
      </div>
      <div className={h === null ? 'ch-tip' : 'ch-tip on'} style={h === null ? undefined : { ...tipAt(x(h)), top: 18 }} aria-hidden="true">
        {h !== null && (
          <>
            <div className="d">{when(buckets[h])}{open && h === n - 1 ? ', so far' : ''}</div>
            {tip.map(({ s, cls, v }) => (
              <div key={s.key} className="r">
                <span><i className={cls} />{s.label}</span>
                <b>{format(v)}</b>
              </div>
            ))}
          </>
        )}
      </div>
      {legend && (
        <ul className="ch-legend" aria-label="Legend">
          {ranked.map(({ s, cls }) => (
            <li key={s.key} className={has && s.key !== selected ? 'ch-faded' : undefined}>
              <i className={cls} />
              <span>{s.label}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
