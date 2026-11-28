// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The daily spend chart: the shown month as a violet line with its area, the month before as a dashed
// line, both by day of the month. Hovering shows a hairline and a tooltip; a click opens that day.
import { type PointerEvent, useLayoutEffect, useRef, useState } from 'react';
import { count, money, tokens } from '../../lib/format';
import { niceMax } from './data';

export interface ChartProps {
  days: number; // days in the shown month
  current: number[]; // dollars per day, index 0 is day 1; only the days that have passed
  previous: number[]; // the previous month's dollars per day
  label: (day: number) => string; // "Nov 23"
  previousLabel: (day: number) => string; // "Oct 23"
  monthName: string; // "November"
  previousName: string; // "October"
  today?: number; // the current month's day number, for "so far"
  ariaLabel: string;
  onOpen?: (day: number) => void; // a click on a day; a touch screen's second tap on it
}

const R = 6;
const T = 10;
const B = 26;

// axis is a y label: "$0", "$400", "$1.2k".
function axis(v: number): string {
  if (v >= 1000) return '$' + tokens(v);
  return Number.isInteger(v) ? '$' + count(v) : money(v);
}

export function Chart({ days, current, previous, label, previousLabel, monthName, previousName, today, ariaLabel, onOpen }: ChartProps) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(720);
  const [hover, setHover] = useState<number | null>(null);
  const touched = useRef(false); // the last pointer was a finger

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
  const shownPrev = previous.slice(0, Math.min(previous.length, days));
  const max = Math.max(0, ...current, ...shownPrev);
  const { top, step } = niceMax(max);
  // With nothing spent there is no scale to read: only the $0 baseline is drawn.
  const grid = (max > 0 ? [0, step, 2 * step, top] : [0]).map((v) => ({ v, text: axis(v) }));
  // The y labels end 10px left of the plot. 44px holds "$1.2k"; a label under a dollar, "$0.0030", needs
  // more, at about 6.6px a character.
  const L = Math.max(44, Math.ceil(10 + 6.6 * Math.max(...grid.map((g) => g.text.length))));
  const span = Math.max(1, days - 1);
  const x = (i: number) => L + (i * (W - L - R)) / span;
  const y = (v: number) => T + (1 - v / top) * (H - T - B);
  const path = (a: number[]) => a.map((v, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)} ${y(v).toFixed(1)}`).join('');
  const last = current.length - 1;
  const ticks = (narrow ? [1, 15, days] : [1, 8, 15, 22, days]).filter((d, i, all) => d <= days && all.indexOf(d) === i);

  const dayAt = (e: PointerEvent<SVGRectElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const i = r.width > 0 ? Math.round(((e.clientX - r.left) / r.width) * span) : 0;
    return Math.max(0, Math.min(days - 1, i));
  };
  const onMove = (e: PointerEvent<SVGRectElement>) => {
    touched.current = e.pointerType === 'touch';
    if (!touched.current) setHover(dayAt(e));
  };
  const onUp = (e: PointerEvent<SVGRectElement>) => {
    if (e.button !== 0) return; // a finger and the main mouse button are 0; a right or middle click opens nothing
    touched.current = e.pointerType === 'touch';
    const i = dayAt(e);
    // A finger has no hover: the first tap shows the day, a second tap on it opens it.
    if (touched.current && hover !== i) setHover(i);
    else onOpen?.(i + 1);
  };

  const h = hover;
  const dot = h !== null && h <= last ? h : last;
  // The tooltip sits 16px right of the hairline, or 166px left of it near the right edge when the
  // left has room (a phone's narrow chart keeps it right).
  const tipLeft = (cx: number) => (cx + 182 <= W || cx < 166 ? cx + 16 : cx - 166);
  return (
    <div className="spend-chart-wrap">
      <div className="spend-chart" ref={box}>
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={ariaLabel}>
          {grid.map(({ v, text }) => (
            <g key={v}>
              <line className="g-line" x1={L} x2={W - R} y1={y(v)} y2={y(v)} />
              <text x={L - 10} y={y(v) + 4} textAnchor="end">{text}</text>
            </g>
          ))}
          {ticks.map((d) => (
            <text key={d} x={x(d - 1)} y={H - 6} textAnchor={d === 1 ? 'start' : d === days ? 'end' : 'middle'}>{label(d)}</text>
          ))}
          {shownPrev.length > 0 && <path className="g-prev" d={path(shownPrev)} />}
          {current.length > 0 && (
            <>
              <path className="g-area" d={`${path(current)}L${x(last).toFixed(1)} ${y(0).toFixed(1)}L${x(0).toFixed(1)} ${y(0).toFixed(1)}Z`} />
              <path className="g-cur" d={path(current)} />
            </>
          )}
          {h !== null && (
            <>
              <line className="g-hair" x1={x(h)} x2={x(h)} y1={T} y2={y(0)} />
              {h < shownPrev.length && <circle className="g-dot2" r={3.5} cx={x(h)} cy={y(shownPrev[h])} />}
            </>
          )}
          {current.length > 0 && (h === null || h <= last) && <circle className="g-dot" r={4.5} cx={x(dot)} cy={y(current[dot])} />}
          <rect
            className={onOpen ? 'spend-hit' : undefined}
            x={L}
            y={0}
            width={Math.max(0, W - L - R)}
            height={H}
            fill="transparent"
            onPointerMove={onMove}
            onPointerUp={onUp}
            onPointerLeave={() => !touched.current && setHover(null)}
          />
        </svg>
      </div>
      <div
        className={h === null ? 'spend-tip' : 'spend-tip on'}
        style={h === null ? undefined : { left: tipLeft(x(h)), top: 18 }}
        aria-hidden="true"
      >
        {h !== null && (
          <>
            <div className="d">{label(h + 1)}{today === h + 1 ? ', so far' : ''}</div>
            <div className="r">
              <span><i className="k1" />{monthName}</span>
              <b>{h <= last ? money(current[h]) : '-'}</b>
            </div>
            <div className="r">
              <span><i className="k2" />{h < shownPrev.length ? previousLabel(h + 1) : previousName}</span>
              <b>{h < shownPrev.length ? money(shownPrev[h]) : '-'}</b>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
