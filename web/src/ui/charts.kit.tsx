// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's charts: the chart widget whole, a LineChart, a BarChart or a BarList in its ChartCard with one
// legend, and then each state of the charts once and the series colors.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { count, dateShort, delta, duration, money, percent, tokens } from '../lib/format';
import { ChartCard } from './ChartCard';
import { axisText } from './charts/axis';
import { BarChart } from './charts/BarChart';
import { BarList } from './charts/BarList';
import { ChartRest } from './charts/frame';
import { LineChart, type LineSeries, seriesClass } from './charts/LineChart';
import { Button, Card, EmptyState } from './kit';

const DAYS = ['Dec 21', 'Dec 22', 'Dec 23', 'Dec 24', 'Dec 25', 'Dec 26', 'Dec 27'];
const HOURS = ['08:00', '09:00', '10:00', '11:00', '12:00', '13:00', '14:00', '15:00', '16:00'];
// The plot of a chart in a card: 150px between the top gridline and the floor, and the x labels under it.
const H = 186;
// Where a link of these specimens leads: nowhere but this page.
const HERE = '#/kit/charts';
const sum = (values: (number | null)[]) => values.reduce<number>((a, v) => a + (v ?? 0), 0);

const SPEND = [468, 502.8, 456, 489.6, 517.8, 534, 511.92];
const BEFORE = [455.4, 471, 462.6, 459, 480.6, 498, 485.88];
// Each series' row in the tooltip leads to its calls on that day, and its name in the legend to its own page.
const op = (key: string, points: number[]): LineSeries => ({ key, label: key, points, link: HERE, href: (p) => `${HERE}?operation=${p.key}&day=${p.index}` });
const COST: LineSeries[] = [
  op('support.reply', [152.1, 166.32, 148.86, 160.2, 168.48, 176.14, 170.28]),
  op('agents.plan', [89.82, 91.8, 85.5, 91.62, 101.16, 96.74, 89.1]),
  op('search.rerank', [54.18, 57.96, 52.38, 56.52, 58.86, 61.93, 59.04]),
  op('support.classify', [32.04, 34.56, 31.14, 33.3, 34.2, 36.1, 35.1]),
  { key: '_other', label: '10 others', points: [140.04, 152.1, 138.06, 147.6, 155.34, 162.84, 158.71], tone: 'other', href: () => HERE },
];
// The same series with nowhere to lead: a click on a point selects instead.
const PLAIN: LineSeries[] = COST.map((s) => ({ key: s.key, label: s.label, points: s.points, tone: s.tone }));
const CALLS = [3412, 3690, 3377, 3581, 3742, 3678, 3937];
const TOKENS_IN = [88e6, 95e6, 86e6, 92e6, 98e6, 100e6, 98.1e6];
const TOKENS_OUT = [9.2e6, 10.4e6, 8.9e6, 9.6e6, 10.1e6, 10.3e6, 9.3e6];
const MODELS = [
  { key: 'large-1', label: 'large-1', value: 2200.38 },
  { key: 'small-2', label: 'small-2', value: 548.75 },
  { key: 'small-1', label: 'small-1', value: 366.22 },
  { key: 'embed-1', label: 'embed-1', value: 209.27 },
  { key: 'rerank-1', label: 'rerank-1', value: 96.1 },
  { key: '_other', label: '2 others', value: 59.4 },
];

const RATE: LineSeries[] = [{ key: 'error', label: 'Error rate', points: [0.012, 0.014, 0.011, 0.03, 0.071, 0.064, 0.022, 0.016, 0.012], tone: 'fail' }];
const P95: LineSeries[] = [{ key: 'p95', label: 'p95 latency', points: [4200, 4400, null, null, 5100, null, 4600, 4300, 4450] }];
// The last has a long name with no space in it: the tooltip cuts it with an ellipsis, the legend wraps it.
const TEN: LineSeries[] = Array.from({ length: 10 }, (_, i) => ({
  key: `op-${i + 1}`, label: i === 9 ? 'series-10-with-a-name-too-long-for-the-tooltip-to-hold-and-no-space-to-break-it-at' : `series ${i + 1}`,
  points: DAYS.map((_, d) => 110 - i * 10 + ((d * (i + 3)) % 7)),
}));
const TONES: LineSeries[] = [
  { key: 'one', label: 'A series', points: [62, 66, 61, 70, 68, 73, 71] },
  { key: 'before', label: 'compare, the time before', points: [58, 60, 63, 61, 66, 64, 69], tone: 'compare' },
  { key: 'rest', label: 'other, the folded rest', points: [30, 28, 33, 31, 29, 34, 32], tone: 'other' },
  { key: 'ok', label: 'ok, passing', points: [88, 90, 87, 91, 92, 90, 93], tone: 'ok' },
  { key: 'fail', label: 'fail, failing', points: [8, 6, 11, 7, 5, 9, 4], tone: 'fail' },
];

// Whole is a dashboard's cards: each chart in its ChartCard, which has the title, the subtitle, the total and
// the expand control, while the chart draws the one legend.
function Whole() {
  const [said, setSaid] = useState('');
  const expand = (title: string) => () => setSaid(`Expanded ${title}`);
  return (
    <>
      <div className="cgrid">
        <ChartCard title="Spend per day" subtitle="Dollars, against the 7 days before" total={money(sum(SPEND))} totalHref={HERE} onExpand={expand('Spend per day')}>
          <LineChart
            label="Spend per day, last 7 days against the 7 days before"
            series={[
              { key: 'now', label: 'Last 7 days', points: SPEND, fill: true },
              { key: 'before', label: 'Previous 7 days', points: BEFORE, tone: 'compare', value: money(sum(BEFORE)) },
            ]}
            buckets={DAYS}
            format={money}
            axis={(v) => axisText(v, 'usd')}
            height={H}
            tooltipHref={() => HERE}
            tooltipLabel={(p) => `View ${count(CALLS[p.index])} calls`}
          />
        </ChartCard>
        <ChartCard title="Cost by operation" subtitle="Dollars per day, top 4 and the rest" total={money(sum(COST.flatMap((s) => s.points)))} totalHref={HERE} expandHref={HERE}>
          <LineChart
            label="Cost by operation per day"
            series={COST}
            buckets={DAYS}
            format={money}
            axis={(v) => axisText(v, 'usd')}
            height={H}
            tooltipHref={() => HERE}
            tooltipLabel={(p) => `View ${count(CALLS[p.index])} calls`}
          />
        </ChartCard>
        <ChartCard title="Tokens in and out per day" subtitle="Tokens, input under output" total={tokens(sum(TOKENS_IN) + sum(TOKENS_OUT))} totalHref={HERE} onExpand={expand('Tokens in and out per day')}>
          <BarChart
            label="Tokens in and out per day"
            series={[
              { key: 'in', label: 'Input', points: TOKENS_IN, value: tokens(sum(TOKENS_IN)) },
              { key: 'out', label: 'Output', points: TOKENS_OUT, value: tokens(sum(TOKENS_OUT)), tone: 'other' },
            ]}
            buckets={DAYS}
            format={tokens}
            height={H}
            tooltipHref={() => HERE}
            tooltipLabel={(p) => `View ${count(CALLS[p.index])} calls`}
          />
        </ChartCard>
        <ChartCard title="Cost by model" subtitle="Dollars, last 7 days" total={money(sum(MODELS.map((m) => m.value)))} totalHref={HERE} onExpand={expand('Cost by model')}>
          <BarList label="Cost by model" format={money} tall rows={MODELS.map((m) => ({ ...m, href: HERE }))} />
        </ChartCard>
        <ChartCard title="Cache savings per day" subtitle="Dollars saved by the cache, per day"
          empty={<EmptyState className="sm" icon="chart" title="No cached calls in this range">Turn the response cache on for an operation and its savings chart here.</EmptyState>}>
          {null}
        </ChartCard>
        <ChartCard title="Latency p95" subtitle="Seconds per day, by model" loading onExpand={expand('Latency p95')}>{null}</ChartCard>
      </div>
      <p className="muted" role="status" style={{ margin: '10px 0 0', fontSize: 13 }}>{said}</p>
    </>
  );
}

function Clickable() {
  const [picked, setPicked] = useState<{ key: string; day: string }>();
  return (
    <ChartCard title="Cost by operation" subtitle={picked ? `Picked ${picked.key} on ${picked.day}` : 'Click a point: the table beside a chart selects its series'}>
      <LineChart series={PLAIN} buckets={DAYS} format={money} axis={(v) => axisText(v, 'usd')} label="Cost by operation, clickable" height={H} open selected={picked?.key} onPoint={(key, day) => setPicked({ key, day })} />
    </ChartCard>
  );
}

// Read shows the reading of the chart inside it when the address ends in ?read=<id>, for a screenshot of its
// tooltip: the plot takes the focus and the End key, as a person at the keyboard gives it.
function Read({ id, children }: { id: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('read') !== id) return;
    const plot = box.current?.querySelector<SVGSVGElement>('.ch-plot > svg');
    plot?.focus();
    plot?.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }));
  }, [id]);
  return <div ref={box} style={{ display: 'contents' }}>{children}</div>;
}

// Nine operations and the folded rest, as a dashboard grouped by operation draws them; and fourteen, two more
// than the tooltip lists.
const many = (n: number): LineSeries[] => Array.from({ length: n }, (_, i) => ({
  key: `op-${i + 1}`, label: ['support.reply', 'agents.plan', 'search.rerank', 'support.classify', 'tools.route', 'tools.extract', 'docs.summarize', 'mail.draft', 'voice.transcribe'][i] ?? `batch.job-${i - 8}`,
  points: DAYS.map((_, d) => Math.round((176 - i * 11) * (0.86 + ((d * (i + 2)) % 5) * 0.04) * 100) / 100),
}));
const NINE: LineSeries[] = [...many(9), { key: '_other', label: '5 others', points: [14.2, 15.1, 13.8, 14.9, 15.6, 16.2, 15.8], tone: 'other' }];

// Two vendors' daily pass rate, each over its own baseline band: the baseline plus and minus five points. fake-b
// is the third vendor of the project, so it has the third color in every card (color), and a day with no baseline.
const VENDORS: LineSeries[] = [
  { key: 'fake-a', label: 'fake-a', points: [0.91, 0.9, 0.92, 0.89, 0.78, 0.9, 0.91], band: DAYS.map(() => [0.85, 0.95] as [number, number]) },
  { key: 'fake-b', label: 'fake-b', color: 2, points: [0.72, 0.74, 0.7, 0.73, 0.71, 0.75, 0.74], band: [[0.66, 0.76], [0.66, 0.76], [0.66, 0.76], null, [0.68, 0.78], [0.68, 0.78], [0.68, 0.78]] },
];

const PASS: LineSeries[] = [{ key: 'fake-a', label: 'fake-a', points: [0.91, 0.9, 0.92, 0.89, 0.78, 0.9, 0.91] }];

// Reloading is a card whose range changes: fixed keeps it in the state between two plots, the last one dimmed;
// without it the button asks for the next plot, which arrives after a second and a half.
function Reloading({ fixed }: { fixed?: boolean }) {
  const [loading, setLoading] = useState(false);
  const [week, setWeek] = useState(true);
  // The card has drawn its plot once before it loads the next.
  useEffect(() => {
    if (fixed) setLoading(true);
  }, [fixed]);
  useEffect(() => {
    if (fixed || !loading) return;
    const t = window.setTimeout(() => {
      setWeek((w) => !w);
      setLoading(false);
    }, 1500);
    return () => window.clearTimeout(t);
  }, [fixed, loading]);
  const points = week ? SPEND : [...SPEND].reverse().map((v) => v / 7);
  return (
    <ChartCard title={fixed ? 'Spend per day, the next range loading' : 'Spend per day'} subtitle={week ? 'Dollars, last 7 days' : 'Dollars, the 7 days before'}
      total={money(sum(points))} loading={loading}
      actions={fixed ? undefined : <Button size="xs" variant="ghost" onClick={() => setLoading(true)}>Change range</Button>}>
      <LineChart label={fixed ? 'Spend per day, kept while the next loads' : 'Spend per day, with a range to change'}
        series={[{ key: 'now', label: week ? 'Last 7 days' : 'The 7 days before', points, fill: true }]} buckets={DAYS} format={money} axis={(v) => axisText(v, 'usd')} height={H} />
    </ChartCard>
  );
}

// SeriesTable is the table beside an expanded chart: each series with its swatch (ch-sw and the series' class),
// its total and its change. The ninth series' swatch is a ring, a comparison's a dashed line.
function SeriesTable() {
  const rows = [...COST.map((s, i) => ({ s, cls: seriesClass(s, i), change: [0.058, 0.079, -0.026, 0.031, 0.062][i] })),
    { s: { key: 'ninth', label: 'a ninth series', points: [12, 14, 11, 13, 12, 15, 14] } as LineSeries, cls: seriesClass({}, 8), change: 0 },
    { s: { key: 'before', label: 'Previous 7 days', points: BEFORE, tone: 'compare' } as LineSeries, cls: `${seriesClass({ tone: 'compare' }, 0)} ch-ln`, change: -0.004 }];
  return (
    <Card style={{ maxWidth: 520 }}>
      <table className="dtbl" aria-label="Series">
        <thead><tr className="dtbl-hd"><th scope="col">Operation</th><th scope="col" className="r">Total</th><th scope="col" className="r">Against the 7 days before</th></tr></thead>
        <tbody>
          {rows.map(({ s, cls, change }) => (
            <tr key={s.key} className="dtbl-row">
              <td><span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}><i className={`ch-sw ${cls}`} />{s.label}</span></td>
              <td className="r">{money(sum(s.points))}</td>
              <td className="r">{delta(change)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  );
}

// Days as times, so a chart can say which bucket still runs: "Today so far".
const ISO_DAYS = DAYS.map((_, i) => `2026-12-${21 + i}T00:00:00Z`);
const VENDOR_P95: LineSeries[] = [
  { key: 'fake-a', label: 'fake-a', points: [2100, 2300, 2250, 2400, 2200, 2350, 2500] },
  { key: 'fake-b', label: 'fake-b', points: [4200, 4100, 4500, 4300, 3900, 3400, 4400] },
  { key: 'fake-c', label: 'fake-c', points: [900, 950, 880, 1020, 990, 940, 1100] },
];
const VENDOR_ERRORS: LineSeries[] = [
  { key: 'fake-a', label: 'fake-a', points: [0.031, 0.026, 0.029, 0.024, 0.027, 0.022, 0.035] },
  { key: 'fake-b', label: 'fake-b', points: [0.035, 0.02, 0.028, 0.03, 0.016, 0.006, 0.132] },
  { key: 'fake-c', label: 'fake-c', points: [0.011, 0.012, 0.017, 0.023, 0.016, 0.012, 0.021] },
];
// The same days read half an hour into the last one, and at its noon: the day that still runs holds a part of its calls.
const EARLY = new Date('2026-12-27T00:30:00Z');
const NOON = new Date('2026-12-27T12:00:00Z');
const callsBy = (today: number): LineSeries[] => [
  { key: 'now', label: 'Last 7 days', points: [2110, 2090, 2060, 2010, 2450, 1340, today], fill: true },
  { key: 'before', label: 'Previous 7 days', points: [2020, 2100, 2080, 2110, 1300, 1380, 2120], tone: 'compare', value: count(13_110) },
];
const costBy = (share: number): LineSeries[] => [
  { key: 'agents.plan', label: 'agents.plan', points: [115, 141, 126, 121, 80, 95, 95 * share] },
  { key: 'support.reply', label: 'support.reply', points: [5, 6, 5, 5, 4, 3, 3 * share] },
  { key: 'docs.summarize', label: 'docs.summarize', points: [1, 1, 1, 1, 3, 1, share] },
  { key: '_other', label: 'Others', points: [2, 2, 2, 2, 1, 1, share], tone: 'other' },
];
// A rate by operation, the top two named: one of them and two of the rest have a value on one day only.
const alone = (key: string, at: number, v: number): LineSeries => ({ key, label: key, points: DAYS.map((_, i) => (i === at ? v : null)) });
const PER_CALL: LineSeries[] = [
  { key: 'agents.plan', label: 'agents.plan', points: [0.51, 0.46, 0.48, 0.47, 0.47, 0.47, 0.5] },
  alone('support.reply', 2, 0.21),
  { key: 'docs.summarize', label: 'docs.summarize', points: [0.03, 0.03, 0.02, 0.03, 0.03, 0.02, 0.03] },
  alone('shop.search', 6, 0.02),
  alone('tools.route', 6, 0.09),
];

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'A chart in its ChartCard, one legend: a comparison line, the top series and the rest, stacked bars, a bar list, nothing to draw, loading',
    render: () => <Whole />,
  },
  {
    title: 'LineChart: a threshold over a failing series, gaps, and a point to click with the last day still open',
    render: () => (
      <div className="cgrid">
        <ChartCard title="Error rate" subtitle="Last 9 hours, the last one still open">
          <LineChart series={RATE} buckets={HOURS} format={percent} label="Error rate" threshold={{ value: 0.05, label: `Threshold ${percent(0.05)}` }} height={H} open />
        </ChartCard>
        <ChartCard title="p95 latency" subtitle="Hours with no calls left out">
          <LineChart series={P95} buckets={HOURS} format={duration} label="p95 latency" height={H} />
        </ChartCard>
        <ChartCard title="Error rate" subtitle="The threshold named in the legend, off its line: a limit that only warns">
          <LineChart series={RATE} buckets={HOURS} format={percent} label="Error rate against a warning" threshold={{ value: 0.05, label: `Warns over ${percent(0.05)} for 10 minutes`, tone: 'warn', legend: true }} height={H} />
        </ChartCard>
        <Clickable />
        <ChartCard title="Calls by outcome" subtitle="Per day, today so far">
          <BarChart
            label="Calls by outcome per day"
            series={[
              { key: 'ok', label: 'Success', points: [3310, 3602, 3301, 3471, 3655, 3598, 1204] },
              { key: 'error', label: 'Error', points: [102, 88, 76, 110, 87, 80, 31], tone: 'fail' },
            ]}
            buckets={DAYS}
            format={count}
            axis={tokens}
            height={H}
            open
          />
        </ChartCard>
      </div>
    ),
  },
  {
    title: 'LineChart: one unit and one precision down an axis, a legend of colors that explains its dashed step, and a value alone',
    render: () => (
      <div className="cgrid">
        <ChartCard title="Latency p95" subtitle="By vendor, per day: seconds down to 0 s, and the dashed step named">
          <LineChart series={VENDOR_P95} buckets={ISO_DAYS} tick={dateShort} format={duration} axis={(v) => axisText(v, 'ms')} label="Latency p95 by vendor" height={H} open />
        </ChartCard>
        <ChartCard title="Error rate" subtitle="By vendor, per day: whole percents on every line">
          <LineChart series={VENDOR_ERRORS} buckets={ISO_DAYS} tick={dateShort} format={percent} axis={(v) => axisText(v, 'ratio')} label="Error rate by vendor" height={H} open />
        </ChartCard>
        <ChartRest.Provider value={() => ({ sums: false, top: 2 })}>
          <ChartCard title="Cost per call" subtitle="A named series with one value is a point; one of the gray rest draws none">
            <LineChart series={PER_CALL} buckets={ISO_DAYS} tick={dateShort} format={money} axis={(v) => axisText(v, 'usd')} label="Cost per call by operation" height={H} open />
          </ChartCard>
        </ChartRest.Provider>
        <ChartCard title="Calls" subtitle="A gridline under a thousand keeps the axis whole">
          <LineChart series={[{ key: 'calls', label: 'Last 7 days', points: [1310, 1340, 1260, 1255, 1290, 790, 910] }]} buckets={ISO_DAYS} tick={dateShort} format={count} axis={(v) => axisText(v, 'count')} label="Calls per day" height={H} open />
        </ChartCard>
      </div>
    ),
  },
  {
    title: 'The bucket that still runs, drawn apart by the time the values were read at (now): half an hour into the day and at noon, a lone line that says only that (legend "running"), the lighter bar named, and the day after',
    render: () => (
      <div className="cgrid">
        <ChartCard title="Calls" subtitle="Read at 00:30: solid to the last whole day" total={count(11_869)}>
          <LineChart series={callsBy(21)} buckets={ISO_DAYS} now={EARLY} tick={dateShort} format={count} axis={(v) => axisText(v, 'count')} label="Calls per day, read just after midnight" height={H} />
        </ChartCard>
        <ChartCard title="Calls" subtitle="Read at noon: not closed either" total={count(12_888)}>
          <LineChart series={callsBy(1040)} buckets={ISO_DAYS} now={NOON} tick={dateShort} format={count} axis={(v) => axisText(v, 'count')} label="Calls per day, read at noon" height={H} />
        </ChartCard>
        <ChartCard title="Cost per call" subtitle="A lone line: the one entry">
          <LineChart series={[{ key: 'per', label: 'Cost per call', points: [0.058, 0.072, 0.064, 0.063, 0.036, 0.073, 0.055] }]} buckets={ISO_DAYS} now={EARLY} legend="running"
            tick={dateShort} format={money} axis={(v) => axisText(v, 'usd')} label="Cost per call per day" height={H} />
        </ChartCard>
        <ChartCard title="Cost" subtitle="Read at 00:30: the lighter bar named" total={money(725.91)}>
          <BarChart series={costBy(0.05)} buckets={ISO_DAYS} now={EARLY} tick={dateShort} format={money} axis={(v) => axisText(v, 'usd')} label="Cost by operation, read just after midnight" height={H} />
        </ChartCard>
        <ChartCard title="Wasted cost" subtitle="One series at noon: its own color" total={money(1.81)}>
          <BarChart series={[{ key: 'wasted', label: 'Wasted cost', points: [0.31, 0.22, 0.27, 0.35, 0.18, 0.29, 0.19] }]} buckets={ISO_DAYS} now={NOON} legend="running"
            tick={dateShort} format={money} axis={(v) => axisText(v, 'usd')} label="Wasted cost per day" height={H} />
        </ChartCard>
        <ChartCard title="Cost per call" subtitle="Read the day after: every day whole">
          <LineChart series={[{ key: 'per', label: 'Cost per call', points: [0.058, 0.072, 0.064, 0.063, 0.036, 0.073, 0.055] }]} buckets={ISO_DAYS} now={new Date('2026-12-28T00:30:00Z')} legend="running"
            tick={dateShort} format={money} axis={(v) => axisText(v, 'usd')} label="Cost per call per day, closed" height={H} />
        </ChartCard>
      </div>
    ),
  },
  {
    title: 'LineChart: a baseline band with flagged points, and a preview with no links (links false)',
    render: () => (
      <div className="cgrid">
        <ChartCard title="Pass rate of fake-a" subtitle="Per day, over its baseline; Dec 25 is flagged">
          <LineChart series={PASS} buckets={DAYS} format={percent} label="Pass rate of fake-a per day" height={H}
            band={{ from: 0.86, to: 0.96, label: 'Baseline' }} marks={[{ x: 'Dec 25', label: 'Shift: 12 points under the baseline' }]} />
        </ChartCard>
        <ChartCard title="Preview" subtitle="In a form: no name, total or tooltip row is a link">
          <LineChart label="Cost by operation, a preview" series={COST} buckets={DAYS} format={money} axis={(v) => axisText(v, 'usd')} height={H}
            tooltipHref={() => HERE} links={false} />
        </ChartCard>
      </div>
    ),
  },
  {
    title: 'LineChart: a tooltip that lists every series, longer than a short plot (?read=nine, ?read=many), and a band per series in its color',
    render: () => (
      <div className="cgrid">
        <Read id="nine">
          <ChartCard title="Cost by operation" subtitle="Nine operations and the rest: the tooltip lists all ten and lies over the legend">
            <LineChart label="Cost by operation, nine and the rest" series={NINE} buckets={DAYS} format={money} axis={(v) => axisText(v, 'usd')} height={150}
              tooltipHref={() => HERE} tooltipLabel={(p) => `View ${count(CALLS[p.index])} calls`} />
          </ChartCard>
        </Read>
        <Read id="many">
          <ChartCard title="Cost by operation, fourteen" subtitle="Past twelve lines the tooltip lists the eleven largest and says how many more">
            <LineChart label="Cost by operation, fourteen" series={many(14)} buckets={DAYS} format={money} axis={(v) => axisText(v, 'usd')} height={150} />
          </ChartCard>
        </Read>
        <Read id="bands">
          <ChartCard title="Pass rate by vendor" subtitle="Each line over its own baseline band; Dec 25 is flagged for fake-a">
            <LineChart label="Pass rate by vendor per day" series={VENDORS} buckets={DAYS} format={percent} height={H} bandsLabel="Baseline ± 5 points"
              marks={[{ x: 'Dec 25', label: 'Shift: fake-a is 12 points under its baseline', series: 'fake-a' }]} />
          </ChartCard>
        </Read>
        <ChartCard title="Cost by operation" subtitle="Nothing to draw, and something to do about it" empty="No calls in this range"
          emptyAction={<Button size="sm" href={HERE}>Clear the filter</Button>}>
          {null}
        </ChartCard>
      </div>
    ),
  },
  {
    title: 'ChartCard while the next plot loads: the last one stays, dimmed, with its total; press Change range to see it pass',
    render: () => (
      <div className="cgrid">
        <Reloading fixed />
        <Reloading />
      </div>
    ),
  },
  { title: 'A series table beside a chart: a swatch per series with ch-sw, a ring for a color used twice, a dashed line for a comparison', render: () => <SeriesTable /> },
  {
    title: 'The series colors: eight by place, a ninth and a tenth dashed in the first two again, and the tones',
    render: () => (
      <div className="cgrid">
        <ChartCard title="Ten series" subtitle="Data colors only: none is the violet of selection, amber, red or green">
          <LineChart series={TEN} buckets={DAYS} format={count} label="Ten series" />
        </ChartCard>
        <ChartCard title="Tones" subtitle="A comparison, the folded rest, passing and failing">
          <LineChart series={TONES} buckets={DAYS} format={count} label="Tones" />
        </ChartCard>
      </div>
    ),
  },
  {
    title: 'BarList: ranked keys, rows that lead to their calls and rows that do not, a failing one, one with nothing, a long name; a name in the text face, a raw id in the code font',
    render: () => (
      <div className="cgrid">
        <ChartCard title="Spend by vendor" subtitle="Dollars, last 7 days" total={money(2853.02)}>
          <BarList label="Spend by vendor" format={money} rows={[
            { key: 'fake-a', label: 'fake-a', value: 1902.4, href: HERE },
            { key: 'fake-b', label: 'fake-b', value: 722.18, href: HERE },
            { key: 'fake-c', label: 'fake-c', value: 228.44 },
            { key: 'fake-d', label: 'fake-d-with-a-long-name-that-is-cut', value: 0 },
          ]} />
        </ChartCard>
        <ChartCard title="Errors by model" subtitle="Failed calls, last 7 days" total={count(574)}>
          <BarList label="Errors by model" format={count} rows={[
            { key: 'large-1', label: 'large-1', value: 412, tone: 'fail', href: HERE },
            { key: 'small-2', label: 'small-2', value: 131, tone: 'fail', href: HERE },
            { key: 'embed-1', label: 'embed-1', value: 31, tone: 'fail', href: HERE },
          ]} />
        </ChartCard>
        {/* A vendor and a model are names, in the text face. Only a raw id is in the code font: a session has no
            name, so its rows say mono. */}
        <ChartCard title="Cost by session" subtitle="Dollars, last 7 days" total={money(21.94)}>
          <BarList label="Cost by session" format={money} rows={[
            { key: 'sess-7f3a91c2', label: 'sess-7f3a91c2', value: 12.4, mono: true, href: HERE },
            { key: 'sess-0b44e8d1', label: 'sess-0b44e8d1', value: 6.18, mono: true, href: HERE },
            { key: 'sess-c19d5e07', label: 'sess-c19d5e07', value: 3.36, mono: true, href: HERE },
          ]} />
        </ChartCard>
      </div>
    ),
  },
];
