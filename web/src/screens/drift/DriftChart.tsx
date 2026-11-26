// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drift chart of one question: per vendor, its daily value as a line over its baseline band (the
// baseline plus and minus the threshold), with a marker on each day flagged shift. Vendors take the
// colors dr-c0 to dr-c4 in the group's order.
import { useLayoutEffect, useRef, useState } from 'react';
import { dateShort } from '../../lib/format';
import { band, type DriftGroup, type DriftPoint } from './drift';

const L = 36;
const R = 10;
const T = 10;
const B = 26;
const COLORS = 5;
const DAY = 86_400_000;

const dayNumber = (day: string) => Math.round(Date.parse(`${day}T00:00:00Z`) / DAY);
const isoDay = (n: number) => new Date(n * DAY).toISOString().slice(0, 10);
// short is a day as "Nov 26"; dateShort reads local time, so it gets local noon of that day.
export const short = (day: string) => dateShort(`${day}T12:00:00`);

// line is the path through the points that have a value; a day with none breaks it.
function line(points: DriftPoint[], x: (d: string) => number, y: (v: number) => number): string {
  let d = '';
  let pen = false;
  for (const p of points) {
    if (p.value === null) pen = false;
    else {
      d += `${pen ? 'L' : 'M'}${x(p.day).toFixed(1)} ${y(p.value).toFixed(1)}`;
      pen = true;
    }
  }
  return d;
}

// areas are the band's shapes, one per run of days that have a baseline.
function areas(points: DriftPoint[], bands: ([number, number] | null)[], x: (d: string) => number, y: (v: number) => number): string[] {
  const out: string[] = [];
  let run: number[] = [];
  const close = () => {
    if (run.length) {
      const up = run.map((i) => `${x(points[i].day).toFixed(1)} ${y(bands[i]![1]).toFixed(1)}`);
      const down = [...run].reverse().map((i) => `${x(points[i].day).toFixed(1)} ${y(bands[i]![0]).toFixed(1)}`);
      out.push(`M${[...up, ...down].join('L')}Z`);
    }
    run = [];
  };
  bands.forEach((b, i) => (b ? run.push(i) : close()));
  close();
  return out;
}

export function DriftChart({ group, threshold }: { group: DriftGroup; threshold: number }) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(720);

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
  }, []);

  // A score's value is a mean level index: its axis runs to the largest value or band edge, whole.
  const score = group.kind === 'score';
  const series = group.series.map((s, i) => ({ ...s, color: i % COLORS, bands: s.points.map((p) => band(p.baseline, threshold, score ? Infinity : 1)) }));
  const highest = Math.max(0, ...series.flatMap((s) => [...s.points.map((p) => p.value ?? 0), ...s.bands.map((b) => b?.[1] ?? 0)]));
  const top = score ? Math.max(1, Math.ceil(highest)) : 1;
  const yTicks = score ? Array.from({ length: top + 1 }, (_, i) => i) : [0, 0.5, 1];

  const W = width;
  const narrow = W < 520;
  const H = narrow ? 180 : 220;
  const days = series.flatMap((s) => s.points.map((p) => dayNumber(p.day)));
  const first = Math.min(...days);
  const last = Math.max(...days);
  const x = (d: string) => (last === first ? (L + W - R) / 2 : L + ((dayNumber(d) - first) * (W - L - R)) / (last - first));
  const y = (v: number) => T + (1 - v / top) * (H - T - B);
  const xTicks = [...new Set(narrow ? [first, last] : [first, Math.round((first + last) / 2), last])].map(isoDay);
  const n = series.length;

  return (
    <div className="dr-chart-wrap">
      <div className="dr-chart" ref={box}>
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Daily value of ${group.question} for ${n} ${n === 1 ? 'vendor' : 'vendors'}`}>
          {yTicks.map((v) => (
            <g key={v}>
              <line className="dr-grid" x1={L} x2={W - R} y1={y(v)} y2={y(v)} />
              <text x={L - 8} y={y(v) + 4} textAnchor="end">{v}</text>
            </g>
          ))}
          {xTicks.map((d, i) => (
            <text key={d} x={x(d)} y={H - 6} textAnchor={xTicks.length === 1 ? 'middle' : i === 0 ? 'start' : i === xTicks.length - 1 ? 'end' : 'middle'}>
              {short(d)}
            </text>
          ))}
          {series.map((s) => (
            <g key={s.vendor} className={`dr-c${s.color}`}>
              {areas(s.points, s.bands, x, y).map((d, i) => <path key={i} className="dr-band" d={d} />)}
              <path className="dr-line" d={line(s.points, x, y)} />
              {s.points.map((p) => p.value !== null && (
                p.flags.includes('shift')
                  ? <circle key={p.day} className="dr-shift" r={5} cx={x(p.day)} cy={y(p.value)}><title>{`${s.vendor}: shift on ${short(p.day)}`}</title></circle>
                  : <circle key={p.day} className="dr-dot" r={2} cx={x(p.day)} cy={y(p.value)} />
              ))}
            </g>
          ))}
        </svg>
      </div>
      <div className="dr-legend">
        {series.map((s) => <span key={s.vendor} className={`dr-c${s.color}`}><i />{s.vendor}</span>)}
        <span><i className="band" />Baseline ± {threshold}</span>
        <span><i className="shift" />Shift</span>
      </div>
    </div>
  );
}
