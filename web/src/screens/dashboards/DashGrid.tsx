// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The grid of a dashboard: one card per chart, two in a row. A card names its chart, shows the value of the
// range at the right of its header as a link to the calls behind it, and has a control that opens it large.
import type { ReactElement, ReactNode } from 'react';
import { ChartCard } from '../../ui/ChartCard';
import type { Rest } from '../../ui/charts/fold';
import { ChartRest } from '../../ui/charts/frame';
import { traceMeasure } from '../traces/list';
import { DashChart, drillFor, opensFailed } from './DashChart';
import { groupOf, type Plan, type Scope, shapeOf, whereOf } from './plan';
import type { ChartDef } from './presets';
import { headTotal } from './total';
import type { Answer } from './useDashboard';

// subtitleOf says how a chart is split and bucketed: "By operation, per day", "Per hour", "In this range".
// byLabel is the page's word for a caller when it has a better one ("agent", where the callers are the agents).
export function subtitleOf(c: ChartDef, scope: Scope, byLabel?: string): string {
  const by = (c.query.measures?.length ?? 0) > 1 || c.type === 'number' ? undefined : groupOf(c, scope);
  const per = c.type === 'line' ? `per ${scope.interval}` : 'in this range';
  return by ? `By ${byWord(by, byLabel)}, ${per}` : per[0].toUpperCase() + per.slice(1);
}

// byWord is a dimension as a line reads it: "cache status", and the page's word for a caller in place of "caller".
export function byWord(by: string, byLabel?: string): string {
  return by === 'caller' && byLabel ? byLabel : by.replace(/_/g, ' ');
}

// emptyOf says why a chart has nothing to draw: its filter, the dashboard's or its own, matches nothing, or the
// range holds nothing. A stored dashboard has no page-wide empty state, so each card says it.
export function emptyOf(c: ChartDef, scope: Scope): string {
  const things = traceMeasure(c.query.measures?.[0] ?? '') ? 'traces' : 'calls';
  return whereOf(c, scope) ? `No ${things} match this filter` : `No ${things} in this range`;
}

export function DashGrid({ charts, scope, plan, answerOf, restOf, reload, now, expandFor, byLabel, cardActions, words }: {
  charts: ChartDef[];
  scope: Scope;
  plan: Plan;
  answerOf(id: string): Answer;
  restOf?(key: string): Rest | undefined; // what a chart says of its rest (useCards), by the chart's key
  reload(): void;
  now: Date;
  expandFor(c: ChartDef): string;
  byLabel?: string;
  cardActions?(c: ChartDef): ReactNode;
  words?: [now: string, before: string]; // the comparison's two names, for DashChart
}): ReactElement {
  return (
    <div className="cgrid dash-grid">
      {charts.map((c) => {
        const a = answerOf(plan.of[c.key]);
        const shape = a.data && shapeOf(c, scope, a.data, plan.buckets, plan.sides?.[c.key]);
        const none = a.data !== undefined && a.data.rows.length === 0;
        return (
          <ChartCard key={c.key} title={c.title} subtitle={subtitleOf(c, scope, byLabel)} span={c.span} expandHref={expandFor(c)}
            loading={a.loading} error={a.error} onRetry={reload}
            empty={none ? emptyOf(c, scope) : undefined}
            // The value of the range, in the card's own header slot, a link to the calls behind the chart. A number
            // card says its value once, large, in its body, and a range with no value has none to head the card.
            total={shape && c.type !== 'number' && shape.total !== null ? headTotal(shape.total, shape.unit, opensFailed(c)) : undefined}
            totalHref={shape ? drillFor(c, shape, scope) : undefined}
            actions={cardActions?.(c)}>
            {shape && (
              // The card answers for its own chart alone, whatever the chart is titled: another card may have the title too.
              <ChartRest.Provider value={() => restOf?.(c.key)}>
                <DashChart chart={c} shape={shape} scope={scope} buckets={plan.buckets} now={now} words={words} />
              </ChartRest.Provider>
            )}
          </ChartCard>
        );
      })}
    </div>
  );
}
