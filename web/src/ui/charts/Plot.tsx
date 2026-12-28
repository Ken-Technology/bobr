// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Plot is what LineChart and BarChart share: the axes, the series colors, the reading of one bucket and the
// legend. The marks are lines, one per series, or bars, the series of a bucket stacked.
//
// The reading. A pointer over the plot marks the nearest bucket with a dashed hairline and shows one tooltip
// for every series there, a line each: a tooltip longer than a short plot lies over what is under the plot, the
// legend and the card's edge, and moves up by what would leave the window, or the box that scrolls around the
// chart. Only past twelve lines it lists the largest and says how many more. A tooltip with links
// (tooltipHref, a series' href) takes the pointer:
// it stays while the pointer travels to it, and the reading holds still on the way. On a touch screen there
// is no floating tooltip: the reading is pinned under the plot, and clears when another chart is touched or
// anything else is tapped. From the keyboard the plot is one stop: left and right move the reading, Home and
// End jump, Escape clears it and leaves the focus on the plot (also from a link of the reading), Enter clicks
// the point. Escape clears a pointer's or a pinned reading too, and uses the key: a panel, a peek or a sheet
// around the chart stays open for the next press. A chart also has a visually hidden table of its values, a
// row per bucket, so no screen writes one: in a ChartCard and on its own, unless told not to (table false).
//
// links false draws the chart with no link at all: not on a legend name, not in the tooltip or the pinned
// reading. It is for a preview inside a form, where a link would leave the form.
//
// A line chart may also show a baseline band (band: the room between two values, in the neutral gray, with
// its label) and flagged points (flags, LineChart's marks: an amber ring on the point of a bucket). Both are
// in the hidden table: the band in its caption, the flags in a last column. A series of a line chart may have
// a band of its own (LineSeries' band: a low and a high per point), drawn in its color behind the lines and
// written beside its value in the hidden table; bandsLabel says in the legend what those bands are.
//
// The caller words everything: the values (format), the y labels (axis), the x labels (tick), the reading's
// heading (when). A y label is written once: a gridline whose label repeats one under it (a caller's rounding
// made two alike) keeps its line and has no label. ui/charts/axis.ts words a gridline with the digits it has, and
// the gridlines of one axis in one unit and one precision: the chart words them inside onAxis, so a caller's
// axis={(v) => axisText(v, unit)} needs to know nothing of the other lines.
//
// The legend names the series with a line or a bar to see. One with no value over or under zero lies on the
// zero line under the others, or is not drawn at all: those fold into a last "+N more", which names them in its
// title. The selected series, one that says its value and a comparison are always named, and so is every
// series of a chart where none has a value. A folded series is still drawn, read and in the hidden table.
// A chart whose maker says what its rest holds (ChartRest, frame.ts) writes "5 others" in place of "Others" and of
// "+N more". The rest of a rate or a percentile, which does not add up, is a thin gray line per series with one name
// in the legend (fold.ts). Where its plot is ROW wide such a legend is one row, so the plots of two cards side by
// side are equally high: the last name gives way first, each has its whole name in its title, and the count of the
// others is never cut. A narrower one wraps, and keeps its names whole; so does one that explains its lines (a
// dashed step, a threshold), whose names are not cut to make room for that.
//
// The last bucket may still run (today, this hour): it holds a part of what it will hold, so it is drawn apart
// from the closed ones and never reads as a drop. Each line is solid, with its area, up to the last closed bucket
// and dashed from there, and a bar there is lighter. A chart given the time its values were read at (now) decides it
// by itself where its buckets are times an hour, a day or a week apart: the last one runs while now is inside it, a
// minute after midnight as at noon. open is the caller's own say, and wins: false for a range that was cut before
// now, true for buckets that are no times. A chart given neither draws every bucket whole: its points may be
// moments (a budget's burn, an hourly report), which no clock makes a part of anything.
// Buckets that are times say how long one is, so the reading names the one that runs and says how far it has run,
// by now or else by the clock: "Today so far, 00:30", "This hour so far, 10:20", "This week so far, Nov 25, 14:05";
// a day that began at 00:00 UTC and not at the browser's midnight has its time in UTC, "Today so far, 00:30 UTC".
// Read at a time that is not in the bucket, it is named by its date, "Today so far, Nov 24", and an hour by its own
// time, "Nov 24, 10:00, so far". The legend explains it too, as its last names: "Today so far" after a dashed swatch in
// the line's own color where the chart is told by its strokes (one series, or one beside its comparison), in no
// series' color where every line has the step, and after a lighter bar in a bar chart. legend "running" draws that
// entry alone, and no legend when no bucket runs: for a lone line that its card's title names.
//
// A threshold's label sits over the end of its line and clear of the series (place.ts). Its line is red, or amber
// with tone warn: for a limit that warns and stops nothing. With legend the label leaves the plot and is the
// legend's last entry, after a dashed swatch of the line's color: for a label too long to sit over a busy line, and
// a chart that names its lines under the plot anyway.
import { type CSSProperties, type KeyboardEvent, type MouseEvent, type PointerEvent, type ReactElement, type ReactNode, useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { dateTime, timeOfDay, utcStamp, utcTime } from '../../lib/format';
import { Icon } from '../Icon';
import { roomOf } from '../Popover';
import { onAxis } from './axis';
import { foldRest } from './fold';
import { ChartFrame, ChartRest } from './frame';
import { isClear, labelY, type Run } from './place';
import { axisTicks, niceMax } from './scale';
import '../../styles/charts.css';

// ChartPoint is a bucket of a chart: its name as the caller gave it, and its place.
export interface ChartPoint { bucket: string; index: number }
// SeriesPoint is one series' value at a bucket.
export interface SeriesPoint extends ChartPoint { key: string; value: number }

// A series: its key, its name in the legend and the tooltip, and one point per bucket, null for none. tone
// takes it out of the numbered colors: other is the folded rest, ok a pass rate, fail errors, compare the
// same measure over another time (dashed, in the muted gray). value follows the name in the legend ("Previous
// 7 days, $3,312.48"), link makes the name there a link to the series' own page, and fill draws a faint area
// under a line. href is where the series' row in the tooltip leads, for the bucket it is read at, and linkTitle the
// tooltip of both links, for a list behind them that is not what the series counts. color is its
// place in the series colors, from 0, when that is not its place in the chart: a vendor that keeps one color
// in every card. band is a line's own band: per point its low and its high, either way round, null for none.
export interface LineSeries {
  key: string;
  label: string;
  points: (number | null)[];
  tone?: 'other' | 'ok' | 'fail' | 'compare';
  color?: number;
  band?: ([number, number] | null)[];
  value?: string;
  link?: string;
  linkTitle?: string;
  fill?: boolean;
  href?(point: SeriesPoint): string | undefined;
}

export interface PlotProps {
  series: LineSeries[];
  buckets: string[];
  format(v: number): string;
  threshold?: { value: number; label: string; tone?: 'fail' | 'warn'; legend?: boolean };
  height?: number;
  label: string;
  axis?(v: number): string;
  tick?(bucket: string): string;
  when?(bucket: string): string;
  // Whether the last bucket still runs. Not said, a chart given now decides it from its buckets.
  open?: boolean;
  // When the values were read. With it the chart knows by itself whether its last bucket still runs, and how far.
  now?: Date;
  selected?: string;
  onPoint?(seriesKey: string, bucket: string): void;
  // "running" draws only the entry that explains the bucket that still runs, and nothing when none does.
  legend?: boolean | 'running';
  // Where the reading's first line leads (the calls of that bucket), and its words: "View calls" when not told.
  tooltipHref?(point: ChartPoint): string | undefined;
  tooltipLabel?(point: ChartPoint): string;
  // The visually hidden table of the values, a row per bucket. Every chart has it, in a ChartCard or on its
  // own, unless this is false: for a screen that draws a table of the same values right under the chart.
  table?: boolean;
  // false draws no link: a series' link and href, tooltipHref and tooltipLabel are left out. For a preview in a form.
  links?: boolean;
  // What the series' own bands are ("Baseline ± 0.1"): a last line of the legend, and in the hidden table's caption.
  bandsLabel?: string;
}

// ChartBand is a baseline band of a line chart: the room between two values of the y axis, either way round,
// and what it is ("Baseline").
export interface ChartBand { from: number; to: number; label: string }
// ChartMark flags a point of a line chart: x is its bucket, as buckets names it, and label what is flagged
// there ("Shift"). The ring is on the series with the key series, or on the first series with a value there.
export interface ChartMark { x: string; label: string; series?: string }

const R = 6;
const T = 10;
const B = 26;
// The tooltip is TIP_MIN to TIP_MAX wide, as charts.css has it, and sits GAP from the hairline. It starts
// TIP_TOP under the top gridline and lists TIP_ROWS lines at most, the last of them the count of the rest. It
// keeps EDGE to the end of its room.
const TIP_MIN = 180;
const TIP_MAX = 280;
const GAP = 16;
const TIP_TOP = 6;
const TIP_ROWS = 12;
const EDGE = 8;
// The legend's swatch of a dashed step: the line's own color, dashed as a comparison's swatch is.
const DASHED: CSSProperties = { width: 14, borderRadius: 0, background: 'repeating-linear-gradient(90deg,var(--c) 0 4px,transparent 4px 7px)' };
// The width from which a legend with a rest is one row, and what makes it one: its items on a line, 9px apart. The
// row ends where the plot does, so the card's padding stays at its right.
const ROW = 420;
const IN_ROW: CSSProperties = { flexWrap: 'nowrap', columnGap: 9 };
const NAME: CSSProperties = { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' };
// How long a tooltip with links waits for the pointer on its way to it.
const HOLD = 160;
// What a character of an 11px label takes, about.
const CHAR = 6.4;

// seriesClass is a series' color class: its tone's, or ch-s1 to ch-s8 by its place, the one it names (color)
// or its place in the chart. The ninth starts over with ch-rep beside it: the same color drawn dashed, with a
// ring in the legend.
export function seriesClass(s: { tone?: LineSeries['tone']; color?: number }, i: number): string {
  const at = s.color !== undefined && Number.isInteger(s.color) && s.color >= 0 ? s.color : i;
  return s.tone ? `ch-${s.tone}` : `ch-s${(at % 8) + 1}${at >= 8 ? ' ch-rep' : ''}`;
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

// area closes each unbroken run of two values or more down to the zero line.
function area(values: (number | null)[], x: (i: number) => number, y: (v: number) => number): string {
  let out = '';
  let run: number[] = [];
  const close = () => {
    if (run.length > 1) {
      out += `M${x(run[0]).toFixed(1)},${y(0).toFixed(1)}${run.map((i) => `L${x(i).toFixed(1)},${y(values[i]!).toFixed(1)}`).join('')}L${x(run[run.length - 1]).toFixed(1)},${y(0).toFixed(1)}Z`;
    }
    run = [];
  };
  values.forEach((v, i) => (v === null ? close() : run.push(i)));
  close();
  return out;
}

// ribbon is a series' band: each unbroken run of two points or more that have a low and a high, closed along
// the highs and back along the lows.
function ribbon(ends: ([number, number] | null)[], x: (i: number) => number, y: (v: number) => number): string {
  let out = '';
  let run: number[] = [];
  const at = (i: number, end: 0 | 1) => `${x(i).toFixed(1)},${y(ends[i]![end]).toFixed(1)}`;
  const close = () => {
    if (run.length > 1) out += `M${run.map((i) => at(i, 1)).join('L')}L${[...run].reverse().map((i) => at(i, 0)).join('L')}Z`;
    run = [];
  };
  ends.forEach((e, i) => (e === null ? close() : run.push(i)));
  close();
  return out;
}

// runsOf is a line's unbroken stretches as they are drawn, for what must keep clear of them.
function runsOf(values: (number | null)[], x: (i: number) => number, y: (v: number) => number): Run[] {
  const out: Run[] = [[]];
  values.forEach((v, i) => (v === null ? out.push([]) : out[out.length - 1].push([x(i), y(v)])));
  return out;
}

// lone is the places of the values with no value on either side: a line cannot show them, so each is a dot. A
// series of the gray rest of a rate (fold.ts: apart) draws none: its thin lines have one name in the legend, and
// a gray dot at the plot's edge belongs to nothing a person can name. The reading still lists its value.
function lone(values: (number | null)[]): number[] {
  return values.flatMap((v, i) => (v !== null && (values[i - 1] ?? null) === null && (values[i + 1] ?? null) === null ? [i] : []));
}

// cut is text no wider than width at about CHAR a character, ended with an ellipsis when it is cut.
function cut(text: string, width: number): string {
  const room = Math.max(1, Math.floor(width / CHAR));
  return text.length > room ? `${text.slice(0, room - 1)}…` : text;
}

// lastOf is the last bucket of buckets that are times: when it starts, how many hours one is (by how far apart the
// last two are) and its name while it runs. undefined when they are no times, or no hour, day or week apart.
const TIME = /^\d{4}-\d\d-\d\dT/;
const HOUR = 3_600_000;
const LASTS: Record<number, string> = { 1: 'This hour', 24: 'Today', 168: 'This week' };
function lastOf(buckets: string[]): { from: number; hours: number; name: string } | undefined {
  const [a, b] = buckets.slice(-2);
  if (b === undefined || !TIME.test(a) || !TIME.test(b)) return undefined;
  const from = Date.parse(b);
  const hours = (from - Date.parse(a)) / HOUR;
  return LASTS[hours] === undefined ? undefined : { from, hours, name: LASTS[hours] };
}

// reach is how far a bucket that began at from has run by at: the time of day, with its date for a week. A day or
// a week that began at 00:00 UTC and not at the browser's own midnight is a UTC one, and has its time in UTC.
function reach(from: number, hours: number, at: number): string {
  const [start, iso] = [new Date(from), new Date(at).toISOString()];
  const utc = hours > 1 && (start.getHours() !== 0 || start.getMinutes() !== 0) && start.getUTCHours() === 0 && start.getUTCMinutes() === 0;
  if (utc) return `${hours > 24 ? utcStamp(iso) : utcTime(iso, false)} UTC`;
  return hours > 24 ? dateTime(iso) : timeOfDay(iso).slice(0, 5);
}

// One chart shows a pinned or keyboard reading at a time, the chart touched last: latest clears that chart's reading
// when another is touched.
let latest: (() => void) | null = null;

export function Plot({
  marks, series: given, buckets, format, threshold, height, label, axis = format, tick = (b) => b, when = tick, open: said, now: readAt, selected, onPoint, legend = true,
  tooltipHref, tooltipLabel, table, links: linked = true, band: zone, flags, bandsLabel,
}: PlotProps & { marks: 'lines' | 'bars'; band?: ChartBand; flags?: ChartMark[] }): ReactElement | null {
  const root = useRef<HTMLDivElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const tip = useRef<HTMLDivElement>(null);
  const down = useRef<{ touch: boolean; shown: boolean }>({ touch: false, shown: false });
  const wait = useRef<{ timer: number; next: number | null }>({ timer: 0, next: null });
  const [width, setWidth] = useState(720);
  // In a chart card the plot takes the height the card gives it, never less than it asked for, so two cards in a
  // row end their legends on one line.
  const [room, setRoom] = useState(0);
  // The bucket read, and what reads it: a pointer (the tooltip), a finger (pinned under the plot) or the keys.
  const [read, setRead] = useState<{ at: number; by: 'pointer' | 'touch' | 'keys' } | null>(null);
  const framed = useContext(ChartFrame);
  const empty = !given.length || !buckets.length;
  // What the chart's maker knows of its rest, and the series with that rest folded.
  const rest = useContext(ChartRest)(label);
  const fold = rest && foldRest(given, rest, selected);
  const series = fold?.series ?? given;

  // The plot's box exists only while there is something to draw, so the observer follows it.
  useLayoutEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    if (el.clientWidth) setWidth(el.clientWidth);
    if (framed && el.clientHeight) setRoom(el.clientHeight);
    const ro = new ResizeObserver(([e]) => {
      const [w, h] = [Math.round(e.contentRect.width), Math.round(e.contentRect.height)];
      if (w > 0) setWidth(w);
      if (framed && h > 0) setRoom(h);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [empty, framed]);

  const stop = () => {
    window.clearTimeout(wait.current.timer);
    wait.current = { timer: 0, next: null };
  };
  const clear = useRef(() => {
    stop();
    setRead(null);
  });
  useEffect(() => () => {
    stop();
    if (latest === clear.current) latest = null;
  }, []);

  // A pinned reading goes when anything outside the chart is tapped, and a pointer's when Escape is pressed.
  const by = read?.by;
  useEffect(() => {
    if (!by || by === 'keys') return;
    const out = (e: Event) => {
      if (!root.current?.contains(e.target as Node)) clear.current();
    };
    // The key is used here: whatever is around the chart and hears it later (a panel on the window) stays open.
    // One that something else already used is left alone.
    const esc = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      e.preventDefault();
      clear.current();
    };
    if (by === 'touch') document.addEventListener('click', out);
    document.addEventListener('keydown', esc);
    return () => {
      document.removeEventListener('click', out);
      document.removeEventListener('keydown', esc);
    };
  }, [by]);

  // A tooltip is as long as its lines, so in a short plot it ends under the plot. It moves up by what would leave
  // its room (the window, or the box that scrolls around the chart), and never past the room's top, where its
  // first lines are. One that starts under its room is out of sight with its plot, and stays where it is.
  // Measured again whenever the reading or the chart's size changes.
  useLayoutEffect(() => {
    const el = tip.current;
    if (!el) return;
    el.style.removeProperty('translate');
    if (!el.classList.contains('on')) return;
    const r = el.getBoundingClientRect();
    const space = roomOf(el);
    const up = Math.min(r.bottom - (space.bottom - EDGE), r.top - (space.top + EDGE));
    if (r.height > 0 && up > 0 && r.top < space.bottom) el.style.setProperty('translate', `0px -${Math.round(up)}px`);
  }, [read?.at, by, given, buckets, width, room, height]);

  if (empty) return null;

  const W = width;
  const narrow = W < 520;
  const asked = height ?? (narrow ? 190 : 236);
  const H = framed ? Math.max(asked, room) : asked;
  const n = buckets.length;
  const bars = marks === 'bars';
  // The bucket that still runs: the last one, while the time the values were read at is inside it. The caller's own
  // say (open) wins over the chart's, and a chart told neither draws no bucket apart.
  const final = lastOf(buckets);
  const within = (t: number) => final !== undefined && t >= final.from && t < final.from + final.hours * HOUR;
  const open = said ?? (readAt !== undefined && within(readAt.getTime()));
  // How far it has run, by the time the values were read at, else by the clock: none when that is not in the bucket.
  const clock = (readAt ?? new Date()).getTime();
  const far = open && final !== undefined && within(clock) ? reach(final.from, final.hours, clock) : undefined;
  // A value that is no number is a gap, and a point past the last bucket is not drawn. A bar has no depth under zero.
  const pts = series.map((s) => buckets.map((_, i) => {
    const v = s.points[i] ?? null;
    return v === null || !Number.isFinite(v) ? null : bars ? Math.max(0, v) : v;
  }));
  // A line's own band, per bucket its low and its high: null where it has none or an edge is no number.
  const ends = series.map((s) => (bars || !s.band ? null : buckets.map((_, i): [number, number] | null => {
    const e = s.band![i];
    return e && Number.isFinite(e[0]) && Number.isFinite(e[1]) ? [Math.min(e[0], e[1]), Math.max(e[0], e[1])] : null;
  })));
  const banded = ends.some((e) => e?.some((b) => b !== null));
  // The axis reaches every value, and both edges of every band.
  const tops = bars ? buckets.map((_, i) => pts.reduce((sum, p) => sum + (p[i] ?? 0), 0))
    : [...pts.flatMap((p) => p.map((v) => v ?? 0)), ...ends.flatMap((e) => (e ?? []).flatMap((b) => b ?? []))];
  // A band is a line chart's, between two numbers; the axis reaches both of its edges.
  const shade = !bars && zone && Number.isFinite(zone.from) && Number.isFinite(zone.to) ? { lo: Math.min(zone.from, zone.to), hi: Math.max(zone.from, zone.to), label: zone.label } : null;
  const most = Math.max(0, threshold?.value ?? 0, shade?.hi ?? 0, ...tops);
  const least = Math.min(0, shade?.lo ?? 0, ...tops);
  // From zero up in three round steps; with a value under zero, the same steps as far down as it reaches.
  const step = niceMax(Math.max(most, -least)) / 3;
  const [lo, hi] = least < 0 ? [-Math.ceil(-least / step - 1e-9) * step, Math.max(1, Math.ceil(most / step - 1e-9)) * step] : [0, step * 3];
  const lines = Math.round((hi - lo) / step);
  // A label is written once: a gridline whose label repeats one under it has none.
  const worded = new Set<string>();
  // The labels are worded as one axis (onAxis): ui/charts/axis.ts then writes them in one unit and one precision.
  const lineAt = axisTicks(hi - lo, lines).map((v) => Number((v + lo).toPrecision(12)));
  const grid = onAxis(lineAt, () => lineAt.map((v) => {
    const text = axis(v);
    const again = worded.has(text);
    worded.add(text);
    return { v, text: again ? '' : text };
  }));
  // The y labels end 10px left of the plot, at about 6.6px a character.
  const L = Math.max(44, Math.ceil(10 + 6.6 * Math.max(...grid.map((g) => g.text.length))));
  const span = Math.max(1, n - 1);
  const band = (W - L - R) / n;
  // A line runs from edge to edge, a lone bucket sits in the middle, and a bar in the middle of its share.
  const x = (i: number) => (bars || n === 1 ? L + band * (i + 0.5) : L + (i * (W - L - R)) / span);
  const y = (v: number) => T + ((hi - v) / (hi - lo)) * (H - T - B);
  const floor = H - B;
  // The threshold's label sits over the end of its line, clear of the series. The band's sits over the band's top
  // edge at the right, or inside the edge: at the top of the plot, and where the threshold's line or label is. A
  // series that crosses it there moves it to the left end, when that is clear.
  const thrText = threshold && !threshold.legend ? cut(threshold.label, W - L - R) : undefined;
  const runs = bars ? [] : pts.flatMap((p) => runsOf(p, x, y));
  const thrY = thrText === undefined ? undefined : labelY(y(threshold!.value), W - R - thrText.length * CHAR, W - R, runs);
  const zoneText = shade && cut(shade.label, W - L - R);
  const over = shade ? y(shade.hi) - 5 : 0;
  const met = thrY !== undefined && (Math.abs(thrY - over) < 12 || Math.abs(y(threshold!.value) - 4 - over) < 12);
  const bandY = shade ? (over >= T + 8 && !met ? over : y(shade.hi) + 13) : 0;
  const zoneW = zoneText ? zoneText.length * CHAR : 0;
  const atLeft = met && !isClear(bandY, W - R - 4 - zoneW, W - R - 4, runs) && isClear(bandY, L + 4, L + 4 + zoneW, runs);
  const thick = Math.max(2, Math.min(band * 0.56, 44));

  // The x labels sit an even number of buckets apart, five at most, the last bucket labeled too when it has
  // room; fewer in a narrow plot or when the labels are long, down to the first and the last, or the first alone.
  const names = buckets.map(tick);
  const wide = Math.max(...names.map((t) => t.length)) * CHAR + 24;
  const fit = Math.max(1, Math.min(5, Math.floor((W - L - R) / wide)));
  const every = Math.max(1, Math.ceil((n - 1) / Math.max(1, fit - 1)));
  const ticks = fit === 1 ? [0] : Array.from({ length: Math.floor((n - 1) / every) + 1 }, (_, k) => k * every);
  if (fit > 1 && n - 1 - ticks[ticks.length - 1] >= every / 2) ticks.push(n - 1);
  const anchor = (i: number) => (bars || n === 1 ? 'middle' : i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle');

  const ranked = series.map((s, i) => ({ s, cls: seriesClass(s, i), p: pts[i], ends: ends[i] }));
  const has = selected !== undefined && series.some((s) => s.key === selected);
  // The selected line is drawn last, so it sits on top; a rest the chart folded itself lies under what it names.
  const onTop = ({ s }: { s: LineSeries }) => (has && s.key === selected ? 2 : fold && s.tone === 'other' ? 0 : 1);
  const drawn = bars ? ranked : [...ranked].sort((a, b) => onTop(a) - onTop(b));
  const classOf = (key: string, cls: string, mark = 'ch-line') => `${mark} ${cls}${has ? (key === selected ? ' ch-selected' : ' ch-faded') : ''}`;
  // With the last bucket open, each line is solid up to the bucket before it and dashed from there; the area under
  // a line ends with its solid part.
  const tail = open && n > 1 ? n - 1 : n;
  // One series, or one beside its comparison, is told by its stroke: the legend shows lines, not dots.
  const strokes = !bars && (series.length === 1 || series.some((s) => s.tone === 'compare'));
  const swatch = (r: { s: LineSeries; cls: string }) => (strokes || r.s.tone === 'compare' ? `${r.cls} ch-ln` : r.cls);
  // The legend names what has a line or a bar to see. A series with no value but zero has none, and folds into
  // "+N more", unless it is the selected one, says its value or is a comparison. With no series over zero
  // nothing folds: the legend is then all that names the chart.
  const flat = ranked.filter((r) => r.p.every((v) => v === null || v === 0));
  const folded = rest || flat.length === ranked.length ? [] : flat.filter((r) => r.s.tone !== 'compare' && r.s.value === undefined && !(has && r.s.key === selected));
  const named = ranked.filter((r) => !folded.includes(r) && !(fold?.apart && r.s.tone === 'other'));
  // The bucket that still runs, by name, and what the legend explains of it: the line with a dashed step into it,
  // or the series with a lighter bar in it.
  const now = open ? final?.name : undefined;
  const stepped = now === undefined ? undefined
    : bars ? ranked.find((r) => (r.p[n - 1] ?? 0) > 0)
      : ranked.find((r) => r.s.tone !== 'compare' && r.p[n - 1] !== null && r.p[n - 2] !== null);
  // The entry of the bucket that runs. A dashed step's swatch is the one line's own color in a chart told by its
  // strokes, and no series' color (ch-any) where every color has the step; a lighter bar's is the one series' color,
  // or no series' where several are stacked.
  const running = stepped && (
    <li className="ch-key">
      {bars ? <i className={`${series.length === 1 ? stepped.cls : 'ch-any'} ch-open-k`} /> : <i className={`${strokes ? stepped.cls : 'ch-any'} ch-ln`} style={DASHED} />}
      <span>{now} so far</span>
    </li>
  );
  // What the legend says after its names: how to read the bucket that runs, the bands and a threshold.
  const how = (running || (banded && bandsLabel) || threshold?.legend) && (
    <>
      {running}
      {banded && bandsLabel && <li className="ch-key"><i className="ch-rib-k" /><span>{bandsLabel}</span></li>}
      {threshold?.legend && <li className="ch-key"><i className={threshold.tone === 'warn' ? 'ch-thr-k warn' : 'ch-thr-k'} /><span>{threshold.label}</span></li>}
    </>
  );
  // A legend with a rest is one row where its plot is wide and it has only names: the last name gives way first,
  // down to 52px, and the count of the rest never does. One that also explains its lines wraps as a narrow one
  // does, so no name is cut to make room for the explanation.
  const row = fold !== undefined && W >= ROW && !how;
  const last = named.filter((r) => r.s.tone !== 'other').at(-1);
  const shrink = (r: (typeof ranked)[number]): CSSProperties | undefined => (!row ? undefined : r === last ? { flexShrink: 999, minWidth: 52 } : r.s.tone === 'other' ? { flex: 'none' } : undefined);

  const bucketAt = (e: { currentTarget: Element; clientX: number }) => {
    const r = e.currentTarget.getBoundingClientRect();
    const share = r.width > 0 ? (e.clientX - r.left) / r.width : 0;
    return Math.max(0, Math.min(n - 1, bars ? Math.floor(share * n) : Math.round(share * span)));
  };

  // A flag is on a bucket the chart draws, at the point of its series or of the first series with a value there.
  const flagged = bars ? [] : (flags ?? []).flatMap((f) => {
    const i = buckets.indexOf(f.x);
    const own = f.series === undefined ? pts.find((p) => p[i] !== null && p[i] !== undefined) : pts[series.findIndex((x) => x.key === f.series)];
    const v = i < 0 ? null : own?.[i] ?? null;
    return v === null ? [] : [{ ...f, i, v }];
  });

  const at = read && read.at < n ? read.at : null;
  // The reading lists the series that have a value at the bucket: lines largest first, bars as they are stacked.
  const rows = at === null ? [] : ranked.flatMap((r) => {
    const v = r.p[at];
    return v === null ? [] : [{ ...r, v, href: linked ? r.s.href?.({ bucket: buckets[at], index: at, key: r.s.key, value: v }) : undefined }];
  });
  // A comparison follows the series it is compared with, and the folded rest is last, whatever their values.
  const late = (r: { s: LineSeries }) => (r.s.tone === 'other' ? 2 : r.s.tone === 'compare' ? 1 : 0);
  if (!bars) rows.sort((a, b) => late(a) - late(b) || b.v - a.v);
  // The bucket that still runs is read by its name and how far it has run. Read at a time that is not in it, a day
  // or a week is named by its date, and an hour by its own time, which says it better.
  const soFar = at !== null && open && at === n - 1;
  const heading = at === null ? '' : !soFar ? when(buckets[at])
    : far !== undefined ? `${now} so far, ${far}`
      : now === undefined || now === LASTS[1] ? `${when(buckets[at])}, so far` : `${now} so far, ${when(buckets[at])}`;
  const all = at === null || !linked ? undefined : tooltipHref?.({ bucket: buckets[at], index: at });
  const allText = at === null || all === undefined ? '' : tooltipLabel?.({ bucket: buckets[at], index: at }) ?? 'View calls';
  const links = all !== undefined || rows.some((r) => r.href !== undefined);
  const pinned = read?.by === 'touch';
  // What is flagged at the bucket read: a line each under the series.
  const notes = at === null ? [] : flagged.filter((f) => f.i === at).map((f) => f.label);
  // The tooltip lists every series, whatever the plot's height. Past TIP_ROWS lines the last one says how many
  // series are left out; the selected series and the folded rest are never among those.
  const kept = rows.filter((r) => (r.s.tone === 'other' && !fold?.apart) || (has && r.s.key === selected));
  const top = rows.filter((r) => !kept.includes(r)).slice(0, Math.max(0, TIP_ROWS - 1 - kept.length));
  const listed = pinned || rows.length <= TIP_ROWS ? rows : rows.filter((r) => kept.includes(r) || top.includes(r));
  const more = rows.length - listed.length;

  // The tooltip sits right of the hairline, or left of it near the right edge, and is never wider than the
  // room on its side, so a long name is cut and not the tooltip. In a plot with no room for its least width
  // on either side it keeps to the right edge, over the hairline.
  const tipAt = (cx: number): CSSProperties => {
    if (cx + GAP + TIP_MIN + GAP <= W) return { left: cx + GAP, maxWidth: Math.min(TIP_MAX, W - cx - GAP) };
    // It ends GAP before the hairline, or at the plot's right edge: placed from the right, so it is as wide as
    // its lines need and not as the strip left of the edge allows.
    const end = cx >= GAP + TIP_MIN ? cx - GAP : W;
    return { right: W - end, maxWidth: Math.min(TIP_MAX, end) };
  };

  const show = (i: number, how: 'pointer' | 'touch' | 'keys') => {
    stop();
    setRead({ at: i, by: how });
  };
  // claim makes this the one chart with a pinned or keyboard reading.
  const claim = () => {
    if (latest && latest !== clear.current) latest();
    latest = clear.current;
  };
  const later = (next: number | null) => {
    wait.current.next = next;
    if (wait.current.timer) return;
    wait.current.timer = window.setTimeout(() => {
      const to = wait.current.next;
      stop();
      setRead(to === null ? null : { at: to, by: 'pointer' });
    }, HOLD);
  };

  const move = (e: PointerEvent<SVGRectElement>) => {
    const i = bucketAt(e);
    if (e.pointerType === 'touch') return show(i, 'touch');
    // A tooltip with links follows the hairline, so a move toward it would take it along: the reading waits
    // a moment, and the pointer is on the tooltip by then or gets the bucket it moved to.
    if (links && read?.by === 'pointer' && at !== null && i !== at && (i > at) === !('right' in tipAt(x(at)))) return later(i);
    show(i, 'pointer');
  };
  const leave = (e: PointerEvent<SVGRectElement>) => {
    if (e.pointerType === 'touch' || read?.by !== 'pointer') return;
    if (links) {
      stop();
      later(null);
    } else clear.current();
  };

  // point is the clicked series: the selected one, else the line whose value at the bucket is nearest the
  // pointer, or the part of the bar under it.
  const point = (e: MouseEvent<SVGRectElement>) => {
    if (!onPoint || (down.current.touch && !down.current.shown)) return;
    const r = e.currentTarget.getBoundingClientRect();
    const i = bucketAt(e);
    const py = r.height > 0 ? ((e.clientY - r.top) / r.height) * H : 0;
    let stack = 0;
    // A series with a gap at the bucket has no point there to click.
    const there = ranked.flatMap(({ s, p }) => {
      const v = p[i];
      if (v === null) return [];
      if (!bars) return [{ key: s.key, far: Math.abs(y(v) - py) }];
      const [from, to] = [y(stack), y((stack += v))];
      return [{ key: s.key, far: py > from ? py - from : py < to ? to - py : 0 }];
    });
    const key = has ? selected : there.length ? there.reduce((a, b) => (b.far < a.far ? b : a)).key : undefined;
    if (key !== undefined) onPoint(key, buckets[i]);
  };

  const keys = (e: KeyboardEvent<SVGSVGElement>) => {
    const to = e.key === 'ArrowRight' ? (at === null ? 0 : Math.min(n - 1, at + 1))
      : e.key === 'ArrowLeft' ? (at === null ? n - 1 : Math.max(0, at - 1))
        : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : null;
    if (to !== null) {
      e.preventDefault();
      claim();
      show(to, 'keys');
    } else if ((e.key === 'Enter' || e.key === ' ') && at !== null && onPoint) {
      e.preventDefault();
      const key = has ? selected : rows[0]?.s.key;
      if (key !== undefined) onPoint(key, buckets[at]);
    }
  };

  const line = ({ s, cls, v, href }: (typeof rows)[number]): ReactNode => {
    const inner = <><span><i className={swatch({ s, cls })} />{s.label}</span><b>{format(v)}</b></>;
    return href === undefined ? <div key={s.key} className="r">{inner}</div> : <a key={s.key} className="r" href={href} title={s.linkTitle}>{inner}</a>;
  };
  const reading = at !== null && (
    <>
      <div className="d">{heading}</div>
      {all !== undefined && <a className="ch-tip-a" href={all}>{allText}<Icon name="arrow" size={12} /></a>}
      {listed.map(line)}
      {more > 0 && <div className="ch-more">{more} more</div>}
      {notes.map((text, i) => <div key={i} className="ch-flagged"><i />{text}</div>)}
    </>
  );

  let base = buckets.map(() => 0);
  return (
    <div
      className={bars ? 'ch ch-b' : 'ch'}
      ref={root}
      onBlur={(e) => read?.by === 'keys' && !e.currentTarget.contains(e.relatedTarget as Node | null) && clear.current()}
      onKeyDown={(e) => {
        // Escape on the plot or on a link of its reading: the reading goes first, and the sheet or peek around
        // the chart takes the next Escape.
        if (e.key !== 'Escape' || read?.by !== 'keys') return;
        e.preventDefault();
        e.stopPropagation();
        // A link of the reading leaves the page with it: the focus goes back to the plot, not to the page.
        const plot = e.currentTarget.querySelector<SVGSVGElement>('.ch-plot > svg');
        if (e.target !== plot) plot?.focus();
        clear.current();
      }}
    >
      <div className="ch-plot" ref={box} style={framed ? { minHeight: asked } : undefined}>
        {/* One stop for the keyboard. A pointer reads the plot without taking focus: no ring around a plot that was only touched. */}
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={label} tabIndex={0} onKeyDown={keys} onMouseDown={(e) => e.preventDefault()}>
          {grid.map(({ v, text }) => (
            <g key={v}>
              <line className={v === 0 && lo < 0 ? 'ch-grid ch-zero' : 'ch-grid'} x1={L} x2={W - R} y1={y(v)} y2={y(v)} />
              {text !== '' && <text x={L - 10} y={y(v) + 4} textAnchor="end">{text}</text>}
            </g>
          ))}
          {ticks.map((i) => (
            <text key={i} className="ch-x" x={x(i)} y={H - 6} textAnchor={anchor(i)}>{names[i]}</text>
          ))}
          {shade && (
            <g className="ch-zone">
              <rect className="ch-band" x={L} width={Math.max(0, W - L - R)} y={y(shade.hi)} height={Math.max(0, y(shade.lo) - y(shade.hi))} aria-label={shade.label} />
              <text className="ch-band-t" x={atLeft ? L + 4 : W - R - 4} y={bandY} textAnchor={atLeft ? 'start' : 'end'}>{zoneText}</text>
            </g>
          )}
          {bars ? ranked.map(({ s, cls, p }) => {
            const from = base;
            base = base.map((b, i) => b + (p[i] ?? 0));
            return (
              <g key={s.key} data-series={s.key} className={classOf(s.key, cls, 'ch-bars')}>
                {p.map((v, i) => v !== null && v > 0 && (
                  <rect
                    key={i}
                    className={`ch-bar${at !== null && at !== i ? ' ch-dim' : ''}${open && i === n - 1 ? ' ch-open' : ''}`}
                    x={x(i) - thick / 2}
                    y={y(from[i] + v)}
                    width={thick}
                    height={Math.max(0, y(from[i]) - y(from[i] + v))}
                  />
                ))}
              </g>
            );
          }) : (
            <>
              {drawn.map(({ s, cls, ends: e }) => e && (
                <path key={s.key} data-band={s.key} className={classOf(s.key, cls, 'ch-rib')} d={ribbon(e, x, y)} />
              ))}
              {drawn.filter(({ s }) => s.fill).map(({ s, cls, p }) => (
                <path key={s.key} data-area={s.key} className={classOf(s.key, cls, 'ch-area')} d={area(p.map((v, j) => (j < tail ? v : null)), x, y)} />
              ))}
              {drawn.map(({ s, cls, p }) => (
                <path key={s.key} data-series={s.key} className={classOf(s.key, cls)} d={path(p.map((v, j) => (j < tail ? v : null)), x, y)} />
              ))}
              {tail < n && drawn.filter(({ p }) => p[n - 1] !== null).map(({ s, cls, p }) => (
                <path key={s.key} data-open={s.key} className={`${classOf(s.key, cls)} ch-open`} d={path(p.map((v, j) => (j >= tail - 1 ? v : null)), x, y)} />
              ))}
              {drawn.filter(({ s }) => !(fold?.apart && s.tone === 'other')).flatMap(({ s, cls, p }) => lone(p).map((i) => (
                <circle key={`${s.key} ${i}`} data-dot={s.key} className={classOf(s.key, cls, 'ch-dot')} cx={x(i)} cy={y(p[i]!)} r={3} />
              )))}
            </>
          )}
          {threshold && (
            <g className="ch-thr">
              <line x1={L} x2={W - R} y1={y(threshold.value)} y2={y(threshold.value)} aria-label={threshold.label} style={threshold.tone === 'warn' ? { stroke: 'var(--amber-dot)' } : undefined} />
              {thrText !== undefined && <text x={W - R} y={thrY} textAnchor="end" style={threshold.tone === 'warn' ? { fill: 'var(--amber)' } : undefined}>{thrText}</text>}
            </g>
          )}
          {flagged.map((f) => <circle key={`${f.x} ${f.series ?? ''} ${f.label}`} className="ch-flag" data-flag={f.x} aria-label={f.label} cx={x(f.i)} cy={y(f.v)} r={5} />)}
          {at !== null && !bars && <line className="ch-hair" x1={x(at)} x2={x(at)} y1={T} y2={floor} />}
          {at !== null && !bars && listed.map(({ s, cls, v }) => <circle key={s.key} className={`ch-mark ${cls}`} cx={x(at)} cy={y(v)} r={4} />)}
          <rect
            className={onPoint ? 'ch-hit ch-click' : 'ch-hit'}
            x={L}
            y={0}
            width={Math.max(0, W - L - R)}
            height={H}
            fill="transparent"
            onPointerMove={move}
            onPointerDown={(e) => {
              const i = bucketAt(e);
              const touch = e.pointerType === 'touch';
              down.current = { touch, shown: at === i };
              claim();
              show(i, touch ? 'touch' : 'pointer');
            }}
            onPointerLeave={leave}
            onClick={point}
          />
        </svg>
      </div>
      <div
        ref={tip}
        className={at === null || pinned ? 'ch-tip' : links ? 'ch-tip on act' : 'ch-tip on'}
        style={at === null || pinned ? undefined : { ...tipAt(x(at)), top: T + TIP_TOP }}
        aria-hidden={at !== null && !pinned && links ? undefined : true}
        onPointerEnter={stop}
        onPointerLeave={() => read?.by === 'pointer' && later(null)}
      >
        {!pinned && reading}
      </div>
      {pinned && <div className="ch-pin">{reading}</div>}
      {legend === 'running' ? running && <ul className="ch-legend" aria-label="Legend">{running}</ul> : legend && (
        <ul className="ch-legend" aria-label="Legend" style={row ? IN_ROW : undefined}>
          {named.map((r) => (
            <li key={r.s.key} className={has && r.s.key !== selected ? 'ch-faded' : undefined} title={!fold ? undefined : r.s.tone === 'other' ? fold.names.join(', ') || undefined : r.s.label} style={shrink(r)}>
              <i className={swatch(r)} />
              <span style={row ? NAME : undefined}>{linked && r.s.link ? <a href={r.s.link} title={r.s.linkTitle}>{r.s.label}</a> : r.s.label}{r.s.value !== undefined && <span className="ch-lv">, {r.s.value}</span>}</span>
            </li>
          ))}
          {folded.length > 0 && <li className="ch-fold" title={folded.map((r) => r.s.label).join(', ')}>+{folded.length} more</li>}
          {fold?.apart && <li title={fold.names.join(', ')} style={row ? { flex: 'none' } : undefined}><i className="ch-other" /><span>{fold.apart}</span></li>}
          {how}
        </ul>
      )}
      {/* What a move by keyboard reads out; a pointer's reading is only looked at. */}
      <span className="ch-sr" aria-live="polite">{read?.by === 'keys' && at !== null ? `${heading}: ${rows.map((r) => `${r.s.label} ${format(r.v)}`).join(', ')}${notes.map((t) => `. ${t}`).join('')}` : ''}</span>
      {table !== false && (
        <div className="ch-sr">
          <table>
            <caption>{[label, threshold?.label, shade && `${shade.label} ${format(shade.lo)} to ${format(shade.hi)}`, banded && bandsLabel].filter(Boolean).join(', ')}</caption>
            <thead>
              <tr>
                <th scope="col">Time</th>
                {series.map((s) => <th key={s.key} scope="col">{s.label}</th>)}
                {flagged.length > 0 && <th scope="col">Flagged</th>}
              </tr>
            </thead>
            <tbody>
              {buckets.map((b, i) => (
                <tr key={i}>
                  <th scope="row">{when(b)}{open && i === n - 1 ? ', so far' : ''}</th>
                  {pts.map((p, k) => {
                    const e = ends[k]?.[i];
                    return <td key={series[k].key}>{[p[i] === null ? '' : format(p[i]!), e ? `(${format(e[0])} to ${format(e[1])})` : ''].filter(Boolean).join(' ')}</td>;
                  })}
                  {flagged.length > 0 && <td>{flagged.filter((f) => f.i === i).map((f) => f.label).join(', ')}</td>}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
