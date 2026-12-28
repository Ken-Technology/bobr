// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sheet that adds a chart to a dashboard, or changes one: a metric, a grouping, a filter and a chart type
// at the left, the chart they make, drawn from the project's calls, at the right. A chart is one entry of a
// saved view's list: it has no versions, so the sheet has no review step, and its one filled button stores it.
import { type ReactElement, useId, useState } from 'react';
import { ChartCard } from '../../ui/ChartCard';
import { ChartRest } from '../../ui/charts/frame';
import { Combobox, type Option } from '../../ui/Combobox';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Section } from '../../ui/form';
import { Button, EmptyState, Field, Segmented } from '../../ui/kit';
import { RadioCards } from '../../ui/RadioCards';
import { Sheet } from '../../ui/Sheet';
import { viewWords } from '../../ui/ViewPicker';
import { BYS, measureLabel, MEASURES, type SavedView } from '../analytics/analytics';
import { TRACE_FIELDS } from '../traces/filterKeys';
import { bysOf, TRACE_MEASURES, traceMeasure } from '../traces/list';
import type { DashAddress } from './address';
import { useCards } from './Board';
import { DASH_FIELDS } from './DashBar';
import { DashChart } from './DashChart';
import { emptyOf, subtitleOf } from './DashGrid';
import { planFor, type Scope, shapeOf, windowOf } from './plan';
import type { ChartDef, DashboardChart } from './presets';
import { headTotal } from './total';
import { useClock } from './useDashboard';

// Draft is the form's state. measure is '' until one is picked; by is a dimension, or "none".
export interface Draft { title: string; measure: string; by: string; type: DashboardChart['type']; span: 1 | 2; where: string }

const NONE = 'none';
// What each type draws is DashChart's: a line per key over time, the kit's bar list of the range's top keys,
// the one value of the range, a table with a row per key.
const TYPES: { value: DashboardChart['type']; title: string; hint: string }[] = [
  { value: 'line', title: 'Line', hint: 'How it moves over the range' },
  { value: 'bar', title: 'Bar list', hint: 'The top keys, side by side' },
  { value: 'number', title: 'Number', hint: 'One value for the range' },
  { value: 'table', title: 'Table', hint: 'A row per key' },
];
const GRAIN: Record<string, string> = { traces: 'Traces', spans: 'Steps' };
export const METRICS: Option[] = [
  ...MEASURES.map((m) => ({ value: m.name, label: m.label, group: 'Calls' })),
  ...TRACE_MEASURES.map((m) => ({ value: m.name, label: m.label, group: GRAIN[m.grain] })),
];
// A dimension as a person reads it: "vendor_model" is "Vendor model".
export const sentence = (key: string) => key[0].toUpperCase() + key.slice(1).replace(/_/g, ' ');
// The dimensions a metric can be grouped by: its grain's.
const dimsOf = (measure: string): { name: string }[] => bysOf(measure) || BYS;
// A trace or span metric filters traces, with the trace list's keys; any other filters calls.
const ofTraces = (measure: string) => traceMeasure(measure) !== undefined;
const needsBy = (d: Draft) => (d.type === 'bar' || d.type === 'table') && d.by === NONE;
const same = (a: Draft, b: Draft) => (Object.keys(a) as (keyof Draft)[]).every((k) => a[k] === b[k]);

// draftOf opens the form on a chart, or on nothing picked: a line, not grouped, half wide.
export function draftOf(c?: DashboardChart): Draft {
  if (!c) return { title: '', measure: '', by: NONE, type: 'line', span: 1, where: '' };
  return { title: c.title, measure: c.query.measures?.[0] ?? '', by: c.query.by?.[0] ?? NONE, type: c.type, span: c.span, where: c.query.where ?? '' };
}

// titleOf is the title a chart gets when the person types none: "Cost by operation", "Error rate".
export function titleOf(d: Pick<Draft, 'measure' | 'by'>): string {
  return d.by === NONE ? measureLabel(d.measure) : `${measureLabel(d.measure)} by ${d.by.replace(/_/g, ' ')}`;
}

// problemOf says what the draft still needs before it can be stored, or ''. A bar list and a table draw a row
// per key, so they need a grouping.
export function problemOf(d: Draft): string {
  if (!d.measure) return 'Pick a metric.';
  if (needsBy(d)) return 'A bar list and a table need a grouping.';
  return '';
}

// alsoOf are the measures a stored chart draws after its first: the form has no control for them.
const alsoOf = (c?: DashboardChart): string[] => c?.query.measures?.slice(1) ?? [];

// chartOf is the chart the draft stores. A number is not split, so it keeps no grouping. from is the stored
// chart being changed: the draft starts from its query and overwrites only what the form holds, the first
// measure, the first grouping and the filter. So a chart made through the API keeps its other measures, its
// grain, its second grouping and its window. Another metric makes a chart of that metric alone: the measures
// and the grain that went with the old one go, and a second grouping stays when the new metric's grain has it.
export function chartOf(d: Draft, from?: DashboardChart): DashboardChart {
  const split = d.by !== NONE && d.type !== 'number';
  const was = from?.query ?? {};
  const kept = was.measures?.[0] === d.measure;
  const query: DashboardChart['query'] = { ...was, measures: kept ? [d.measure, ...alsoOf(from)] : [d.measure] };
  if (!kept) delete query.grain;
  const second = (was.by ?? []).slice(1).filter((b) => b !== d.by && dimsOf(d.measure).some((x) => x.name === b));
  if (split) query.by = [d.by, ...second];
  else delete query.by;
  if (d.where.trim()) query.where = d.where.trim();
  else delete query.where;
  return { ...from, title: d.title.trim() || titleOf(split ? d : { ...d, by: NONE }), type: d.type, span: d.span, query };
}

// Preview draws the draft as its card will be: its own request over the dashboard's range and filter, with
// the chart's own grouping. A press on a point or a name would leave the sheet and lose the form, so the chart
// is drawn with no link: it still reads under a pointer, by keyboard and to a screen reader. With no metric yet the
// card is there with the kit's empty state in it, where the chart will be, and its button goes to the metric (onPick).
function Preview({ chart, address, onPick }: { chart?: DashboardChart; address: DashAddress; onPick(): void }): ReactElement {
  const clock = useClock(`${address.range} ${address.since ?? ''} ${address.until ?? ''}`);
  const scope: Scope = { ...windowOf(address, clock.now), where: address.where };
  const c: ChartDef | undefined = chart && { ...chart, key: 'preview' };
  const charts = c ? [c] : [];
  const plan = planFor({ lead: 'calls', charts }, scope);
  const { cards, restOf } = useCards(charts, plan);
  const a = c ? cards.answerOf(c.key) : undefined;
  const shape = c && a?.data ? shapeOf(c, scope, a.data, plan.buckets) : undefined;
  const none = a?.data !== undefined && a.data.rows.length === 0;
  return (
    <>
      <h3>Preview</h3>
      <p>Over the dashboard's range{address.where.trim() ? ' and filter' : ''}, grouped as the chart is saved.</p>
      {!c || !a ? (
        <ChartCard title="New chart" empty={(
          <EmptyState className="sm" icon="chart" title="No metric yet" action={<Button size="sm" onClick={onPick}>Pick a metric</Button>}>
            The chart shows here once it has one.
          </EmptyState>
        )}>{null}</ChartCard>
      ) : (
        <ChartCard title={c.title} subtitle={subtitleOf(c, scope)} loading={a.loading} error={a.error}
          empty={none ? emptyOf(c, scope) : undefined}
          total={shape && c.type !== 'number' && shape.total !== null ? headTotal(shape.total, shape.unit) : undefined}>
          {shape && (
            <ChartRest.Provider value={() => restOf(c.key)}>
              <DashChart chart={c} shape={shape} scope={scope} buckets={plan.buckets} now={clock.now} height={220} links={false} />
            </ChartRest.Provider>
          )}
        </ChartCard>
      )}
    </>
  );
}

export function AddChart({ editing, dashboard, shared, address, views, onSave, onClose }: {
  editing?: DashboardChart; // the chart being changed; none adds one
  dashboard?: string; // the dashboard's name as a person reads it, for the title of a new chart's sheet
  shared?: boolean; // the dashboard is the project's, not the person's own: the sheet says who gets the chart
  address: DashAddress; // the dashboard's range and filter, which the preview draws with
  views: SavedView[]; // every saved view, for "From a saved view"
  onSave(chart: DashboardChart): Promise<void>;
  onClose(): void;
}): ReactElement {
  const [d, setD] = useState<Draft>(() => draftOf(editing));
  const [from, setFrom] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const metric = useId();
  const [error, setError] = useState('');
  const set = (patch: Partial<Draft>) => setD((x) => ({ ...x, ...patch }));
  // The views of the analytics page the person sees, each name once: their own in place of the project's.
  const analytics = views.filter((v) => v.page === 'analytics' && v.query.measures?.length);
  const saved = analytics.filter((v) => v.owner !== '' || !analytics.some((x) => x.name === v.name && x.owner !== ''));
  const problem = problemOf(d);
  // The filled button waits for what the chart needs and, on a stored chart, for a change.
  const unchanged = editing !== undefined && same(d, draftOf(editing));
  const waits = problem !== '' || unchanged;
  const things = ofTraces(d.measure) ? 'traces' : 'calls';
  // A chart stored with more measures than the form's one: the sheet says so, and what another metric does to them.
  const also = alsoOf(editing).map(measureLabel).join(', ');
  const alsoHint = !also ? undefined
    : editing?.query.measures?.[0] === d.measure ? `This chart also draws ${also}. Another metric makes it a chart of that metric alone.`
      : `Saving makes this a chart of ${measureLabel(d.measure)} alone: it no longer draws ${also}.`;
  const save = () => {
    if (waits || busy) return;
    setBusy(true);
    setError('');
    onSave(chartOf(d, editing)).then(onClose, (e: unknown) => {
      setBusy(false);
      setError(e instanceof Error ? e.message : 'The chart was not saved.');
    });
  };
  // Another metric keeps the grouping when its grain has it, and the filter when it filters the same things.
  const pick = (measure: string) => set({
    measure,
    by: dimsOf(measure).some((b) => b.name === d.by) ? d.by : NONE,
    where: ofTraces(measure) === ofTraces(d.measure) ? d.where : '',
  });
  const copy = (name: string | null) => {
    setFrom(name);
    const q = saved.find((v) => v.name === name)?.query;
    const measure = q?.measures?.[0];
    if (!q || !measure || name === null) return;
    const by = q.by?.[0];
    set({ title: viewWords(name), measure, by: by && dimsOf(measure).some((b) => b.name === by) ? by : NONE, where: q.where ?? '' });
  };

  return (
    <Sheet title={editing ? 'Edit chart' : dashboard ? `Add a chart to ${dashboard}` : 'Add chart'} onClose={onClose}
      preview={<Preview chart={d.measure ? chartOf(d, editing) : undefined} address={address} onPick={() => document.getElementById(metric)?.focus()} />}
      // A save the server refused: its message stays in view under the form. Over the project's dashboard the
      // same place says, quietly, who gets the chart: the person's own dashboard needs no such line.
      footer={error ? <span className="dash-err" role="alert">{error}</span>
        : shared ? <span className="muted dash-who">Everyone in the project sees this chart.</span> : undefined}
      primary={(
        <Button variant="primary" disabled={waits} title={problem || (unchanged ? 'Nothing has changed yet.' : undefined)} held={busy} onClick={save}>
          {editing ? 'Save chart' : 'Add chart'}
        </Button>
      )}>
      <Section title="Data" hint="What the chart counts.">
        {saved.length > 0 && !editing && (
          <Field label="From a saved view" hint="Copies the view's metric, grouping and filter. The view itself stays as it is.">
            <Combobox value={from} placeholder="Pick a view to copy" options={saved.map((v) => ({ value: v.name, label: viewWords(v.name) }))} onChange={copy} />
          </Field>
        )}
        <Field label="Metric" hint={alsoHint}>
          <Combobox id={metric} value={d.measure || null} placeholder="Pick a metric" options={METRICS} onChange={(m) => m && pick(m)} />
        </Field>
        <Field label="Group by" error={needsBy(d) ? 'A bar list and a table need a grouping.' : undefined}
          hint={d.type === 'number' ? 'A number is one value: it is not grouped.' : undefined}>
          <Combobox value={d.by} disabled={d.type === 'number'} onChange={(by) => set({ by: by ?? NONE })}
            options={[{ value: NONE, label: 'Nothing' }, ...dimsOf(d.measure).map((b) => ({ value: b.name, label: sentence(b.name) }))]} />
        </Field>
      </Section>
      <Section title={`Only these ${things}`} hint="A filter of this chart alone, on top of the dashboard's own.">
        <div className="dash-only">
          <FilterBuilder label="Filter this chart" fields={ofTraces(d.measure) ? TRACE_FIELDS : DASH_FIELDS} value={d.where} onChange={(w) => set({ where: w.trim() })} />
        </div>
      </Section>
      <Section title="Chart" hint="How the card draws it.">
        <RadioCards label="Chart type" value={d.type} onChange={(type) => set({ type })}
          options={TYPES.map((t) => ({ ...t, disabled: (t.value === 'bar' || t.value === 'table') && d.by === NONE && d.type !== t.value ? 'Pick a grouping first.' : undefined }))} />
        <Field label="Title" hint="Left empty, the chart is named after its metric and grouping.">
          <input className="input" value={d.title} placeholder={d.measure ? chartOf({ ...d, title: '' }).title : 'Cost by operation'} maxLength={120}
            onChange={(e) => set({ title: e.target.value })} />
        </Field>
        <Field label="Width">
          <Segmented label="Width" value={String(d.span)} onChange={(v) => set({ span: v === '2' ? 2 : 1 })}
            options={[{ value: '1', label: 'Half' }, { value: '2', label: 'Full width' }]} />
        </Field>
      </Section>
    </Sheet>
  );
}
