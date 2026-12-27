// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's charts: LineChart and BarList, each state once, and the series colors.
import { type ReactNode, useState } from 'react';
import { count, duration, money, percent } from '../lib/format';
import { BarList } from './charts/BarList';
import { LineChart, type LineSeries, seriesClass } from './charts/LineChart';

const DAYS = ['Dec 21', 'Dec 22', 'Dec 23', 'Dec 24', 'Dec 25', 'Dec 26', 'Dec 27'];
const HOURS = ['08:00', '09:00', '10:00', '11:00', '12:00', '13:00', '14:00', '15:00', '16:00'];
const COST: LineSeries[] = [
  { key: 'support.reply', label: 'support.reply', points: [132.1, 140.4, 128.0, 151.9, 137.2, 144.02, 96.4] },
  { key: 'agents.plan', label: 'agents.plan', points: [81.5, 84.2, 78.9, 88.0, 83.3, 90.1, 52.7] },
  { key: 'search.rerank', label: 'search.rerank', points: [58.0, 55.1, 60.4, 53.9, 57.7, 61.33, 30.2] },
  { key: 'support.classify', label: 'support.classify', points: [36.6, 37.9, 34.2, 38.8, 35.5, 34.21, 21.0] },
  { key: '_other', label: '10 others', points: [17.4, 16.2, 18.9, 15.8, 17.7, 18.4, 9.1], tone: 'other' },
];
// The eighth has a long name: the tooltip cuts it with an ellipsis, the legend wraps it.
const EIGHT: LineSeries[] = Array.from({ length: 8 }, (_, i) => ({
  key: `op-${i + 1}`, label: i === 7 ? 'series 8, with a name too long for the tooltip to hold' : `series ${i + 1}`, points: DAYS.map((_, d) => 90 - i * 10 + ((d * (i + 3)) % 7)),
}));
const RATE: LineSeries[] = [{ key: 'error', label: 'Error rate', points: [0.012, 0.014, 0.011, 0.03, 0.071, 0.064, 0.022, 0.016, 0.012], tone: 'fail' }];
const P95: LineSeries[] = [{ key: 'p95', label: 'p95 latency', points: [4200, 4400, null, null, 5100, null, 4600, 4300, 4450] }];

// Frame is a stand-in for the card a chart sits in (the kit's ChartCard): the well, and a title.
function Frame({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="kit-frame well pad">
      <h3 style={{ margin: '0 0 12px', fontSize: 13.5, fontWeight: 600 }}>{title}</h3>
      {children}
    </div>
  );
}
const GRID = { display: 'grid', gridTemplateColumns: 'repeat(auto-fit,minmax(min(100%,420px),1fr))', gap: 14 } as const;

function Clickable() {
  const [picked, setPicked] = useState<{ key: string; day: string }>();
  return (
    <Frame title={picked ? `Picked ${picked.key} on ${picked.day}` : 'Click a point: the table would select its series'}>
      <LineChart series={COST} buckets={DAYS} format={money} label="Cost by operation, clickable" selected={picked?.key} onPoint={(key, day) => setPicked({ key, day })} />
    </Frame>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'LineChart: the top series and the rest, the last day still open; one selected',
    render: () => (
      <div style={GRID}>
        <Frame title="Cost by operation"><LineChart series={COST} buckets={DAYS} format={money} label="Cost by operation" open /></Frame>
        <Clickable />
      </div>
    ),
  },
  {
    title: 'LineChart: a threshold, a failing series, a fixed height, no legend; and gaps',
    render: () => (
      <div style={GRID}>
        <Frame title="Error rate, last 9 hours">
          <LineChart series={RATE} buckets={HOURS} format={percent} label="Error rate" threshold={{ value: 0.05, label: `Threshold ${percent(0.05)}` }} height={168} legend={false} open />
        </Frame>
        <Frame title="p95 latency, hours with no calls left out">
          <LineChart series={P95} buckets={HOURS} format={duration} label="p95 latency" height={168} />
        </Frame>
      </div>
    ),
  },
  {
    title: 'The series colors: eight by place, then Others, passing and failing',
    render: () => (
      <div style={GRID}>
        <Frame title="Eight series"><LineChart series={EIGHT} buckets={DAYS} format={count} label="Eight series" /></Frame>
        <Frame title="Tones">
          <ul className="ch-legend" aria-label="Tones">
            {(['other', 'ok', 'fail'] as const).map((tone) => <li key={tone}><i className={seriesClass({ tone }, 0)} /><span>{tone}</span></li>)}
          </ul>
        </Frame>
      </div>
    ),
  },
  {
    title: 'BarList: ranked keys, one linked, one with nothing',
    render: () => (
      <div style={GRID}>
        <Frame title="Spend by vendor">
          <BarList label="Spend by vendor" format={money} rows={[
            { key: 'fake-a', label: 'fake-a', value: 1902.4, href: '#/kit/charts' },
            { key: 'fake-b', label: 'fake-b', value: 722.18 },
            { key: 'fake-c', label: 'fake-c', value: 228.44 },
            { key: 'fake-d', label: 'fake-d-with-a-long-name-that-is-cut', value: 0 },
          ]} />
        </Frame>
      </div>
    ),
  },
];
