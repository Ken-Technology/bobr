// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The burn chart: a bucket's cumulative spend in the current window against its limit, drawn in SVG
// by hand like the spend chart. The spend is a solid line with a light area under it, the forecast
// a dashed line from now, the limit a line labelled "limit" and each alert_at a faint line. Hovering
// shows the time and amount of the nearest point; a click does nothing.
import { type PointerEvent, useLayoutEffect, useRef, useState } from 'react';
import { count, dateShort, money, timeOfDay, tokens } from '../../lib/format';
import { amountOf, DAY, type Point } from './budget';
import { type BudgetMetric, dateTime } from '../budgets/budgets';
import { niceMax } from '../spend/data';

export interface BurnChartProps {
  points: Point[]; // the spend so far, in time order, ending at now
  forecast: Point[] | null; // from now on, dashed
  start: number; // the window's start, ms
  end: number; // where the time axis ends, ms
  limit: number;
  alertAt: number[]; // the shares of the limit that alert
  metric?: BudgetMetric;
  ariaLabel: string;
}

const R = 34; // room for "limit" right of the plot
const T = 12;
const B = 26;

// axis is a y label in the metric: "$0", "$2.50", "$1.2k", "1.5M", "40".
function axis(metric: BudgetMetric | undefined, v: number): string {
  if (metric === 'tokens') return tokens(v);
  if (metric === 'calls') return v >= 1000 ? tokens(v) : count(v);
  if (v >= 1000) return '$' + tokens(v);
  return Number.isInteger(v) ? '$' + count(v) : money(v);
}

// timeTick is an x label: the date, or the time of day when the axis spans two days or less.
function timeTick(t: number, short: boolean): string {
  const iso = new Date(t).toISOString();
  return short ? timeOfDay(iso).slice(0, 5) : dateShort(iso);
}

export function BurnChart({ points, forecast, start, end, limit, alertAt, metric, ariaLabel }: BurnChartProps) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(720);
  const [hover, setHover] = useState<number | null>(null); // the index of the nearest point in all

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

  const W = width;
  const narrow = W < 520;
  const H = narrow ? 190 : 236;
  const now = points[points.length - 1];
  const fcEnd = forecast?.[forecast.length - 1];
  const top = Math.max(limit, now?.v ?? 0, fcEnd?.v ?? 0) * 1.1 || 1;
  // About four grid lines: niceMax aims at three steps up to its argument.
  const { step: rawStep } = niceMax(top * 0.75);
  const step = metric === 'calls' || metric === 'tokens' ? Math.max(1, rawStep) : rawStep;
  const grid: { v: number; text: string }[] = [];
  for (let v = 0; v <= top * (1 + 1e-9) && grid.length < 12; v = Number((v + step).toPrecision(12))) grid.push({ v, text: axis(metric, v) });
  // The y labels end 10px left of the plot, at about 6.6px a character.
  const L = Math.max(44, Math.ceil(10 + 6.6 * Math.max(...grid.map((g) => g.text.length))));
  const span = Math.max(1, end - start);
  const x = (t: number) => L + ((Math.min(Math.max(t, start), end) - start) * (W - L - R)) / span;
  const y = (v: number) => T + (1 - v / top) * (H - T - B);
  const path = (a: Point[]) => a.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)} ${y(p.v).toFixed(1)}`).join('');
  const n = narrow ? 3 : 5;
  const short = span <= 2 * DAY;
  const xticks = Array.from({ length: n }, (_, i) => start + (i * span) / (n - 1));

  // all is every point the hover can land on: the spend, then the forecast's end.
  const all: { p: Point; fc: boolean }[] = [...points.map((p) => ({ p, fc: false })), ...(fcEnd ? [{ p: fcEnd, fc: true }] : [])];
  const nearest = (e: PointerEvent<SVGRectElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const t = start + (r.width > 0 ? (e.clientX - r.left) / r.width : 0) * span;
    let best = 0;
    all.forEach((a, i) => {
      if (Math.abs(a.p.t - t) < Math.abs(all[best].p.t - t)) best = i;
    });
    return best;
  };
  const onMove = (e: PointerEvent<SVGRectElement>) => setHover(nearest(e));

  const h = hover !== null && hover < all.length ? all[hover] : null;
  const hx = h ? x(h.p.t) : 0;
  const tipLeft = hx + 182 <= W || hx < 166 ? hx + 16 : hx - 166;
  return (
    <div className="bdt-chart-wrap">
      <div className="bdt-chart" ref={box}>
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={ariaLabel}>
          {grid.map(({ v, text }) => (
            <g key={v}>
              <line className="g-line" x1={L} x2={W - R} y1={y(v)} y2={y(v)} />
              <text x={L - 10} y={y(v) + 4} textAnchor="end">{text}</text>
            </g>
          ))}
          {xticks.map((t, i) => (
            <text key={i} x={x(t)} y={H - 6} textAnchor={i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle'}>{timeTick(t, short)}</text>
          ))}
          {alertAt.filter((f) => f < 1).map((f) => (
            <line key={f} className="g-alert" x1={L} x2={W - R} y1={y(f * limit)} y2={y(f * limit)} />
          ))}
          <line className="g-limit" x1={L} x2={W - R} y1={y(limit)} y2={y(limit)} />
          <text className="g-limit-t" x={W - R + 6} y={y(limit) + 4}>limit</text>
          {points.length > 1 && (
            <>
              <path
                className="g-area"
                d={`${path(points)}L${x(now.t).toFixed(1)} ${y(0).toFixed(1)}L${x(points[0].t).toFixed(1)} ${y(0).toFixed(1)}Z`}
              />
              <path className="g-burn" d={path(points)} />
            </>
          )}
          {forecast && forecast.length > 1 && <path className="g-fc" strokeDasharray="5 5" d={path(forecast)} />}
          {h && <line className="g-hair" x1={hx} x2={hx} y1={T} y2={y(0)} />}
          {h && h.p !== now && <circle className="g-dot2" r={3.5} cx={hx} cy={y(h.p.v)} />}
          {now && <circle className="g-dot" r={4.5} cx={x(now.t)} cy={y(now.v)} />}
          <rect
            className="bdt-hit"
            x={L}
            y={0}
            width={Math.max(0, W - L - R)}
            height={H}
            fill="transparent"
            onPointerMove={onMove}
            onPointerDown={onMove}
            onPointerLeave={() => setHover(null)}
          />
        </svg>
      </div>
      <div className={h ? 'bdt-tip on' : 'bdt-tip'} style={h ? { left: tipLeft, top: 18 } : undefined} aria-hidden="true">
        {h && (
          <>
            <div className="d">{dateTime(new Date(h.p.t).toISOString())}</div>
            <div className="r">
              <span><i className={h.fc ? 'k2' : 'k1'} />{h.fc ? 'Forecast' : h.p === now ? 'Spent so far' : 'Spent'}</span>
              <b>{amountOf(metric, h.p.v)}</b>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
