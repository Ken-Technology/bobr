// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One experiment: its header (the name, the state as a status mark with its word, the Results and History tabs,
// the actions with Conclude the filled one, and a line of facts), its result in one sentence and what each variant
// ran (Result.tsx), and a phase picker. Results reads the report of one phase (the split check, the metrics with
// their intervals, the guardrails and the newest replay), each a card that holds the kit's table; History is
// History.tsx. A person with the change role can edit a draft or a running experiment in the experiment form
// (ExperimentForm.tsx), start a draft (Start.tsx) and replay a phase on an eval suite (Replay.tsx), each on a sheet,
// and ramp, stop or conclude it in a small dialog, each time with a reason. Each write ends in a toast.
import './page.css';
import { type ReactNode, useId, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { ago, count, dateShort, delta, NONE } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate, useRoute } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Dialog, Select } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, PageHeader, Segmented, Tabs } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { headerProblem } from '../registry/registry';
import { EditExperiment } from './ExperimentForm';
import { History } from './History';
import { places } from './places';
import { change, minusSigns, MINUS, value } from './units';
import { ReplayPanel } from './Replay';
import { ArmsSentCard, ExperimentResultCard } from './Result';
import { StartExperiment } from './Start';

type S = components['schemas'];
type Detail = S['ExperimentDetail'];
type Metric = S['MetricResult'];
type Comparison = S['Comparison'];
type Guard = S['GuardrailResult'];
// Replay is the newest replay as the page reads it. The API leaves summary and gate as free
// objects, filled by the evals workstream: summary.diffs names the arm in variant (or candidate).
export type Replay = Omit<S['ReplaySummary'], 'summary' | 'gate'> & {
  summary?: {
    status?: string;
    diffs?: { variant?: string; candidate?: string; diff?: number | null; low?: number | null; high?: number | null; n?: number }[];
  };
  gate?: { answer?: S['GateAnswer']; reasons?: string[]; need_more?: number };
};
type Report = Omit<S['Report'], 'replay'> & { replay?: Replay };

const fin = (v: number | null | undefined): v is number => typeof v === 'number' && Number.isFinite(v);

// What the split check, a verdict and the replay gate say beside their marks is not here, nor the experiment's own
// state: ui/status.ts reads their words and tones (the split check as a split's, an arm's verdict as a
// comparison's), so the list and this page say one thing.
// SPLIT_TITLE says what the split check's status means, on its mark's tooltip (internal/ab/stats/srm.go).
const SPLIT_TITLE: Record<string, string> = {
  ok: 'Units per arm match the weights',
  too_few: 'Under 100 units: too few to check the split',
  mismatch: 'Units per arm do not match the weights',
  leak: 'Units reached an arm of weight 0, or more than 1 in 100 units reached more than one arm',
};
// UNTRUSTED says why a failed split check makes the report untrustworthy, as the server's result sentence does.
const UNTRUSTED: Record<string, string> = {
  mismatch: 'the arms did not get the shares of units their weights ask for',
  leak: 'units reached an arm of weight 0, or more than one arm',
};

// Values: their units are units.ts's.
const sig3 = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 3 });
const diffFmt = new Intl.NumberFormat('en-US', { minimumSignificantDigits: 2, maximumSignificantDigits: 3, signDisplay: 'exceptZero' });

// A metrics row writes its arms' values with one count of decimals and its comparisons with another.
const valuePlaces = (m: Metric) => places(m.arms.map((a) => a.value));
const changePlaces = (m: Metric) => places((m.comparisons ?? []).flatMap((c) => [c.change, c.low, c.high]));

// guardNum writes a guardrail's number as the metrics table writes its metric: in the metric's unit, or in percent
// of the control's value when the guardrail is relative. An error_rate change of 0.25 is "+25.0%", as in the table.
const guardNum = (g: Guard, v?: number) =>
  (!fin(v) ? NONE : g.relative ? delta(v) : change(g.metric, places([g.max_worse, g.change, g.low, g.high]), v));

// share is a fraction as a percent with one decimal, without a trailing ".0": "54.7%", "50%".
const share = (f: number) => (f * 100).toFixed(1).replace(/\.0$/, '') + '%';
// diffNum is a replay's paired difference with its sign, the minus sign for one under zero.
const diffNum = (v: number) => diffFmt.format(v).replace(/^-/, MINUS);

const VERB = { ramp: 'Ramp', stop: 'Stop', conclude: 'Conclude' } as const;
type Action = keyof typeof VERB;
const ALLOWED: Record<string, Action[]> = { running: ['ramp', 'stop', 'conclude'], stopped: ['conclude'] };
// EDITABLE are the states the experiment form edits; while it runs, operation, control and split are read only there.
const EDITABLE = new Set(['draft', 'running']);

// The page itself, keyed by name so another experiment starts with its forms closed.
export function Page({ name, query }: { name: string; query: URLSearchParams }) {
  return <ExperimentPage key={name} name={name} query={query} />;
}

function ExperimentPage({ name, query }: { name: string; query: URLSearchParams }) {
  const session = useSession();
  const tab = useRoute().rest[1] === 'history' ? 'history' : 'results';
  const asked = /^[1-9]\d*$/.test(query.get('phase') ?? '') ? Number(query.get('phase')) : undefined;
  const path = `/admin/v1/experiments/${encodeURIComponent(name)}`;
  const exp = useApi<Detail>(path);
  const d = exp.data;
  const state = d?.spec.state ?? 'draft'; // the server leaves state out for a draft
  const draft = d !== undefined && state === 'draft';
  // A draft has no report: it waits for the experiment before asking.
  const report = useApi<Report>(d && !draft ? `${path}/report` : null, asked ? { phase: asked } : undefined);
  const [action, setAction] = useState<Action | null>(null);
  const [editing, setEditing] = useState(false);
  const [starting, setStarting] = useState(false);
  // replaying is the phase the replay panel replays, kept while the page reads another phase.
  const [replaying, setReplaying] = useState<number | null>(null);
  const reload = () => {
    exp.reload();
    report.reload();
  };

  // Edit, then the moves the state allows, for the change role and up: Conclude, which ends the test, is the page's
  // filled button and comes last. None leaves the header without a box.
  const changer = d !== undefined && can(session, 'change');
  const offered = changer ? (ALLOWED[state] ?? []) : [];
  const buttons = [
    ...(changer && EDITABLE.has(state) ? [<Button key="edit" size="sm" onClick={() => setEditing(true)}>Edit</Button>] : []),
    // The action dialog and the replay sheet are both modal: opening one closes the other.
    ...offered.map((a) => <Button key={a} size="sm" variant={a === 'conclude' ? 'primary' : undefined} onClick={() => {
      setReplaying(null);
      setAction(a);
    }}>{VERB[a]}</Button>),
  ];
  // A draft's page is its empty state, which holds Start: the page's one filled button, and the only Start.
  const actions = buttons.length ? buttons : null;
  const keep = asked ? `?phase=${asked}` : '';
  const at = (t: string) => (t === 'history' ? href('experiments', name, 'history') : href('experiments', name));
  // A running experiment's mark is the spinner: the words say since when, so it does not read as "loading".
  const since = state === 'running' && d?.spec.started_at ? `Running since ${dateShort(d.spec.started_at)}` : undefined;
  const shown = asked ?? (d?.phases ?? []).reduce((n, p) => Math.max(n, p.number), 0);
  const header = (
    <PageHeader
      icon="experiment"
      crumbs={[{ label: 'Experiments', href: href('experiments') }]}
      title={name}
      status={d && <StatusMark value={state} word label={since} />}
      // A draft has no report and no history: its header has no tabs.
      tabs={d && !draft ? (
        <Tabs value={tab} tabs={[
          { value: 'results', label: 'Results', href: at('results') + keep },
          { value: 'history', label: 'History', href: at('history') + keep },
        ]} />
      ) : undefined}
      actions={actions}
      facts={d && (
        <Facts d={d} phase={draft ? undefined : (
          <PhaseFact d={d} shown={shown} r={report.data} onPick={(n) => navigate(`${at(tab)}?phase=${n}`)} />
        )} />
      )}
    />
  );
  if (exp.error) return <div className="exp-page">{header}<ErrorState own error={exp.error} onRetry={exp.reload} /></div>;
  if (!d) return <div className="exp-page">{header}</div>;

  const r = report.data;
  return (
    <div className="exp-page">
      {header}
      <div className="scroll">
        <div className="content">
          {draft ? (
            <EmptyState icon="experiment" title="Not started yet"
              action={changer ? <Button variant="primary" onClick={() => setStarting(true)}>Start</Button> : undefined}>
              {changer ? (
                <>Start sends <EntityLink kind="operation" name={d.spec.operation} />'s live calls to its variants at the shares you pick. Until then nothing changes for users.</>
              ) : (
                <>
                  Starting it sends <EntityLink kind="operation" name={d.spec.operation} />'s live calls to its variants at the shares picked then. Until then
                  nothing changes for users. A person with the change role starts it here.
                </>
              )}
            </EmptyState>
          ) : (
            <>
              {r && <StateLines r={r} />}
              {r && <ExperimentResultCard r={r} />}
              {r && !r.result && <Banner r={r} />}
              {r && <ArmsSentCard r={r} />}
              {tab === 'history' ? (
                <History name={name} />
              ) : report.error ? (
                <ErrorState error={report.error} onRetry={report.reload} />
              ) : (
                r && <Results r={r} onEdit={changer && EDITABLE.has(state) ? () => setEditing(true) : undefined} onReplay={changer ? () => {
                  setAction(null);
                  setReplaying(r.phase);
                } : undefined} />
              )}
            </>
          )}
        </div>
      </div>
      {action && (
        <ActionForm
          action={action}
          d={d}
          onClose={() => setAction(null)}
          onDone={() => {
            setAction(null);
            reload();
          }}
        />
      )}
      {editing && (
        <EditExperiment name={name} onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            reload();
          }} />
      )}
      {starting && (
        <StartExperiment d={d} onClose={() => setStarting(false)} onEdited={exp.reload}
          onStarted={() => {
            setStarting(false);
            reload();
          }} />
      )}
      {replaying !== null && (
        // Keyed by the phase: Replay on another phase's card starts a new review, so a plan never starts a phase it was not asked for.
        <ReplayPanel key={replaying} name={name} phase={replaying} operation={d.spec.operation} onClose={() => setReplaying(null)} onStarted={report.reload} />
      )}
    </div>
  );
}

// fact is one chip of the header's line of facts, as the operation's, the model's and the vendor's pages draw
// theirs: tinted, what it is in grey, then its value. The ringed chip with an icon is for a link to a record.
const fact = (label: string, value?: string) => <Chip><span className="faint">{label}</span>{value && ` ${value}`}</Chip>;

// PhaseFact is which phase the page reads, in the header's line of facts, since everything under it is that phase's:
// a switch when there is more than one, a fact when there is one and nothing to pick; then from when to when it ran,
// and when its report was computed, once the report is read.
function PhaseFact({ d, shown, r, onPick }: { d: Detail; shown: number; r?: Report; onPick(n: string): void }) {
  const p = d.phases.find((x) => x.number === shown);
  const ran = p && `${dateShort(p.start)} to ${p.end ? dateShort(p.end) : 'now'}`;
  const many = d.phases.length > 1;
  return (
    <span className="exp-phase">
      {many ? (
        <Segmented label="Phase" size="sm" className="exp-phases" value={String(shown)} onChange={onPick}
          options={d.phases.map((x) => ({ value: String(x.number), label: `Phase ${x.number}` }))} />
      ) : fact(`Phase ${shown}`, ran)}
      <span className="exp-ran">
        {[many ? ran : undefined, r && `${many ? 'computed' : 'Computed'} ${ago(r.computed_at)}`].filter(Boolean).join(', ')}
      </span>
    </span>
  );
}

// Facts is the header's line of facts: the operation as a tag, then a fact chip each for the control and what the
// split randomizes on, how it ended, and the phase the page reads; the state is beside the name. The end's reason
// is left out when it only repeats the state: a running experiment's conclude says "concluded".
function Facts({ d, phase }: { d: Detail; phase?: ReactNode }) {
  const s = d.spec;
  const state = s.state ?? 'draft';
  const why = s.end_reason && s.end_reason !== state ? `, ${s.end_reason}` : '';
  return (
    <>
      <EntityLink kind="operation" name={s.operation} variant="tag" />
      {fact('Control', s.control ?? 'default')}
      {fact('Split by', s.unit ?? 'unit')}
      {s.shipped && fact('Shipped', s.shipped)}
      {/* The reason a person gave is a sentence of any length: text that wraps, not a chip. */}
      {s.ended_at && <span className="exp-ended">{`Ended ${dateShort(s.ended_at)}${why}`}</span>}
      {phase}
    </>
  );
}

// Banner warns, from the experiment's verdict, when the split cannot be trusted or a guardrail broke. A report with
// a result says so in its sentence instead; only an older server's report, with none, shows this.
function Banner({ r }: { r: Report }) {
  if (r.verdict.status === 'untrustworthy') {
    return (
      <div className="exp-banner exp-bad" role="status">
        {`Untrustworthy: ${UNTRUSTED[r.split_check.status] ?? 'the split check failed'}. Do not read the metrics until the cause is found.`}
      </div>
    );
  }
  const g = r.guardrails?.find((x) => x.broken);
  if (r.verdict.status === 'guardrail' && g) {
    const n = (v?: number) => guardNum(g, v);
    return (
      <div className="exp-banner exp-warn" role="status">
        {`Guardrail broken: ${g.metric} on ${g.variant}, change ${n(g.change)}, between ${n(g.low)} and ${n(g.high)}, limit ${n(g.max_worse)}.`}
      </div>
    );
  }
  return null;
}

// StateLines open the page with what may make the report wrong, and draw nothing when nothing does. An older
// server's report, with no result sentence, says its verdict here. A control with a weight and no units yet, as
// right after a start, means no result yet, not a fault; only a control of weight 0 is warned of. Which phase the
// report reads and when it was computed is in the header (PhaseFact).
function StateLines({ r }: { r: Report }) {
  const weighted = r.arms.some((a) => a.control && a.weight > 0);
  let verdict = '';
  if (!r.result && r.verdict.status === 'no_control') verdict = weighted ? 'No result yet: the control has had no units.' : '';
  else if (!r.result) verdict = `Verdict: ${r.verdict.status}${r.verdict.winner ? `, winner ${r.verdict.winner}` : ''}.`;
  const warns = [
    r.stale && 'This report is stale: the last two runs did not finish.',
    r.no_control && !weighted && 'No control: the control has weight 0 in this phase, so no arm is compared with it.',
    r.not_in_force && 'Not in force: another experiment runs on this operation.',
  ].filter((w): w is string => !!w);
  if (!verdict && !warns.length) return null;
  return (
    <div className="exp-lines">
      {verdict && <p>{verdict}</p>}
      {warns.map((w) => <p key={w} className="exp-warn-t">{w}</p>)}
    </div>
  );
}

// onEdit opens the experiment's editor, for who may edit it while its state allows: the next step of a card that
// is empty because the experiment names nothing for it.
function Results({ r, onEdit, onReplay }: { r: Report; onEdit?: () => void; onReplay?: () => void }) {
  // The arms in the report's order, control first when the report lists it so.
  const arms = r.arms.length ? r.arms.map((a) => a.variant) : Object.keys(r.split_check.units);
  return (
    <>
      <SplitCard r={r} arms={arms} />
      <MetricsCard r={r} arms={arms} />
      <GuardrailsCard r={r} onEdit={onEdit} />
      <ReplayCard r={r} onReplay={onReplay} />
    </>
  );
}

function SplitCard({ r, arms }: { r: Report; arms: string[] }) {
  const sc = r.split_check;
  const total = Object.values(sc.units).reduce((n, u) => n + u, 0);
  // An arm with no share to show answers nothing, and the table draws its dash.
  const columns: Column<string>[] = [
    // An arm is a variant by its name, and a metric is a name too: both in the text face, as the page's headline
    // writes them. The code font is for a raw id.
    { key: 'arm', header: 'Arm', cell: (a) => a },
    { key: 'units', header: 'Units', align: 'right', phone: 'line', phoneLabel: true, cell: (a) => count(lookup(sc.units, a) ?? 0) },
    { key: 'observed', header: 'Observed', align: 'right', phone: 'line', phoneLabel: true, cell: (a) => (total ? share((lookup(sc.units, a) ?? 0) / total) : null) },
    { key: 'expected', header: 'Expected', align: 'right', phone: 'line', phoneLabel: true, cell: (a) => (fin(lookup(sc.expected, a)) ? share(lookup(sc.expected, a)!) : null) },
  ];
  return (
    <Card className="exp-card">
      <CardHeader title="Split check">
        <StatusMark value={sc.status} of="split" word title={SPLIT_TITLE[sc.status]} />
      </CardHeader>
      <DataTable label="Split check" rows={arms} columns={columns} rowKey={(a) => a} />
      <div className="exp-cb">
        <dl className="exp-kv">
          <dt>Crossovers</dt><dd>{count(sc.crossovers)}</dd>
          {sc.leak_units > 0 && <><dt>Units in an arm of weight 0</dt><dd>{count(sc.leak_units)}</dd></>}
          <dt>Calls without a unit key</dt><dd>{count(sc.no_unit_calls)}</dd>
        </dl>
        <p className="exp-foot">
          {fin(sc.evidence)
            ? `Evidence against the planned shares: ${sig3.format(sc.evidence)}. At 1,000 or more the shares count as off plan.`
            : 'Under 100 units: too few to check the split.'}
        </p>
      </div>
    </Card>
  );
}

// scaleOf is the half-width of a row's interval bars: the largest absolute low, high or change of
// its comparisons, times 1.1.
function scaleOf(m: Metric): number {
  const vals = (m.comparisons ?? []).flatMap((c) => [c.low, c.high, c.change]).filter(fin).map(Math.abs);
  const s = Math.max(0, ...vals) * 1.1;
  return s > 0 ? s : 1;
}

// IntervalBar draws a comparison's interval on its row's scale, or says it has none. It never
// draws an interval the report did not give, nor a zero-width one. It is grey whatever the verdict, whose mark
// beside it has the color.
function IntervalBar({ m, c, scale, dp }: { m: Metric; c: Comparison; scale: number; dp: number }) {
  if (!fin(c.low) || !fin(c.high) || !(c.high > c.low)) return <span className="exp-none">no interval</span>;
  const x = (v: number) => 60 + (60 * v) / scale;
  return (
    <svg
      className="exp-bar"
      width={120}
      height={16}
      viewBox="0 0 120 16"
      role="img"
      aria-label={`change ${change(m.metric, dp, c.change)}, interval ${change(m.metric, dp, c.low)} to ${change(m.metric, dp, c.high)}`}
    >
      <line className="exp-zero" x1={60} x2={60} y1={1} y2={15} />
      <rect className="exp-ci" x={x(c.low)} y={6} width={x(c.high) - x(c.low)} height={4} rx={2} />
      {fin(c.change) && <circle className="exp-dot" cx={x(c.change)} cy={8} r={3} />}
    </svg>
  );
}

function CompareCell({ m, c, scale, dp }: { m: Metric; c: Comparison; scale: number; dp: number }) {
  const descriptive = m.role === 'descriptive';
  const advisory = m.role === 'advisory';
  return (
    <div className="exp-cmp">
      <div className="exp-chg">
        <span title="Change against the control">{change(m.metric, dp, c.change)}</span>
        {fin(c.relative) && <span className="muted" title="Relative change">{delta(c.relative)}</span>}
      </div>
      {!descriptive && (
        <div className="exp-chg">
          <IntervalBar m={m} c={c} scale={scale} dp={dp} />
          {advisory ? (
            <StatusMark tone="none" word={statusOf(c.verdict, { of: 'comparison' }).word} title="Shown only: a judge below gate does not decide" />
          ) : (
            <StatusMark value={c.verdict} of="comparison" word />
          )}
        </div>
      )}
      {!descriptive && c.verdict === 'undecided' && (c.units_needed_over_10x || fin(c.units_needed)) && (
        <div className="exp-need">
          {c.units_needed_over_10x ? 'more than 10x the current count' : `about ${count(c.units_needed!)} units per arm to decide`}
        </div>
      )}
    </div>
  );
}

// MetricsCard is the report's metrics in the kit's table: the metric with what it is for (primary, descriptive,
// advisory) after its name, each arm's value over its units, then each treatment against the control. A metric
// that does not decide is drawn quieter. A treatment the report did not compare answers nothing: the table's dash.
function MetricsCard({ r, arms }: { r: Report; arms: string[] }) {
  const treatments = arms.filter((a) => a !== r.control);
  const quiet = (m: Metric) => (m.role !== 'decides' ? 'exp-quiet' : undefined);
  const columns: Column<Metric>[] = [
    {
      key: 'metric', header: 'Metric', cut: false, cell: (m) => m.metric,
      after: (m) => (m === r.metrics[0] || m.role !== 'decides' ? (
        <span className="exp-tags">
          {m === r.metrics[0] && <Chip outline>primary</Chip>}
          {m.role !== 'decides' && <Chip outline>{m.role}</Chip>}
        </span>
      ) : null),
    },
    ...arms.map((a): Column<Metric> => ({
      key: `arm:${a}`, header: a, label: a, phone: 'line', phoneLabel: true,
      cell: (m) => {
        const v = m.arms.find((x) => x.variant === a);
        return (
          <span className="exp-val">
            <span>{value(m.metric, valuePlaces(m), v?.value)}</span>
            {v && <span className="exp-n">{`n=${count(v.n)}`}</span>}
          </span>
        );
      },
    })),
    ...treatments.map((t): Column<Metric> => ({
      key: `vs:${t}`, header: `${t} vs ${r.control}`, phone: 'line', phoneLabel: true,
      cell: (m) => {
        const c = m.comparisons?.find((x) => x.variant === t);
        return c ? <CompareCell m={m} c={c} scale={scaleOf(m)} dp={changePlaces(m)} /> : null;
      },
    })),
  ];
  return (
    <Card className="exp-card">
      <CardHeader title="Metrics" />
      {r.metrics.length ? (
        <DataTable label="Metrics" rows={r.metrics} columns={columns} rowKey={(m) => m.metric} rowClass={quiet} />
      ) : (
        <EmptyState className="sm" icon="chart" title="No metrics in this report">
          Each metric shows here with every arm's value and its change against the control, once the report has calls of this phase to read.
        </EmptyState>
      )}
    </Card>
  );
}

const GUARD_COLUMNS: Column<Guard>[] = [
  { key: 'metric', header: 'Metric', cut: false, cell: (g) => g.metric },
  { key: 'arm', header: 'Arm', phone: 'line', phoneLabel: true, cell: (g) => g.variant },
  { key: 'limit', header: 'Limit', align: 'right', phone: 'line', phoneLabel: true, cell: (g) => guardNum(g, g.max_worse) },
  {
    key: 'change', header: 'Change', align: 'right', phone: 'line', phoneLabel: true,
    cell: (g) => {
      const n = (v?: number) => guardNum(g, v);
      const interval = fin(g.low) && fin(g.high) && g.high > g.low; // never a zero-width interval
      return (
        <span className="exp-gchg">
          <span>{n(g.change)}</span>{' '}
          {interval ? <span className="muted" title={`${n(g.change)} [${n(g.low)}, ${n(g.high)}]`}>{`${n(g.low)} to ${n(g.high)}`}</span> : <span className="exp-none">no interval</span>}
        </span>
      );
    },
  },
  {
    key: 'status', header: 'Status', phone: 'end',
    cell: (g) => <StatusMark tone={g.broken ? 'fail' : 'ok'} word={g.broken ? 'Broken' : 'Holding'} />,
  },
];

// GuardrailsCard is each guardrail of the report: its limit, the change with its interval, and whether it holds,
// as a status mark with its word.
function GuardrailsCard({ r, onEdit }: { r: Report; onEdit?: () => void }) {
  const rows: Guard[] = r.guardrails ?? [];
  return (
    <Card className="exp-card">
      <CardHeader title="Guardrails" />
      {rows.length ? (
        <DataTable label="Guardrails" rows={rows} columns={GUARD_COLUMNS} rowKey={(g) => `${g.metric}/${g.variant}`} />
      ) : (
        <EmptyState className="sm" icon="shield" title="No guardrails"
          action={onEdit && <Button size="sm" onClick={onEdit}>Edit the experiment</Button>}>
          A guardrail is a limit a variant must not break, such as a higher error rate.
        </EmptyState>
      )}
    </Card>
  );
}

type Diff = NonNullable<NonNullable<Replay['summary']>['diffs']>[number];
// A replay's arms: the paired difference against the baseline, its interval and how many cases it compared. A
// number the run did not give answers nothing, and the table draws its dash.
const DIFF_COLUMNS: Column<Diff>[] = [
  { key: 'arm', header: 'Arm', cell: (x) => x.variant ?? x.candidate?.replace(/^variant:/, '') },
  { key: 'diff', header: 'Paired diff', align: 'right', phone: 'line', phoneLabel: true, cell: (x) => (fin(x.diff) ? diffNum(x.diff) : null) },
  {
    key: 'interval', header: 'Interval', align: 'right', phone: 'line', phoneLabel: true,
    cell: (x) => (fin(x.low) && fin(x.high) ? <span title={`[${diffNum(x.low)}, ${diffNum(x.high)}]`}>{`${diffNum(x.low)} to ${diffNum(x.high)}`}</span> : <span className="exp-none">no interval</span>),
  },
  { key: 'cases', header: 'Cases', align: 'right', phone: 'line', phoneLabel: true, cell: (x) => (fin(x.n) ? count(x.n) : null) },
];

// ReplayCard is the phase's newest replay, its gate's answer in words; onReplay, for the change role, opens the
// replay sheet from Replay in its header.
function ReplayCard({ r, onReplay }: { r: Report; onReplay?: () => void }) {
  const button = onReplay && <Button size="xs" onClick={onReplay}>Replay</Button>;
  const p = r.replay;
  if (!p) {
    return (
      <Card className="exp-card">
        <CardHeader title="Replay">{button}</CardHeader>
        <p className="exp-note">
          {onReplay
            ? 'No replay of this phase yet. Replay runs a suite on calls captured in this phase, each arm as it is set up now, and compares the arms case by case.'
            : 'No replay of this phase yet. A person with the change role starts one with Replay.'}
        </p>
      </Card>
    );
  }
  const diffs = p.summary?.diffs ?? [];
  // The gate's answer reads as an eval run's does: one that could not decide waits on a person, in amber.
  return (
    <Card className="exp-card">
      <CardHeader title="Replay">
        {p.gate?.answer && <StatusMark value={p.gate.answer} word />}
        {button}
      </CardHeader>
      <div className="exp-cb">
        <dl className="exp-kv">
          {/* The run is a link here too, not only in the toast that said the replay started. */}
          <dt>Run</dt><dd><EntityLink kind="run" name={p.run_id} variant="tag" /></dd>
          <dt>Dataset</dt><dd><EntityLink kind="dataset" name={p.dataset} variant="tag" /></dd>
          <dt>Started</dt><dd>{ago(p.started_at)}</dd>
          {p.summary?.status && <><dt>Status</dt><dd><StatusMark value={p.summary.status} word /></dd></>}
        </dl>
      </div>
      {diffs.length > 0 && <DataTable label="Replay, arm by arm" rows={diffs} columns={DIFF_COLUMNS} rowKey={(x) => String(diffs.indexOf(x))} />}
      {(p.gate?.reasons?.length || p.changed?.length) ? (
        <div className="exp-cb">
          {/* The gate's own words, their negative numbers with the minus sign the table above has. */}
          {p.gate?.reasons?.map((why, i) => <p key={`r${i}`} className="exp-line">{minusSigns(why)}</p>)}
          {p.changed?.map((a) => (
            <p key={`c${a}`} className="exp-line exp-warn-t">{`${a}'s settings changed since this phase; the replay ran its current settings.`}</p>
          ))}
        </div>
      ) : null}
    </Card>
  );
}

// STAY is the close of a dialog whose write is being sent: it stays until the answer.
const STAY = () => {};

// DONE is what the toast says once the server applied each action, before "the experiment" and its name.
const DONE: Record<Action, string> = { ramp: 'Ramped', stop: 'Stopped', conclude: 'Concluded' };

// ActionForm ramps, stops or concludes the experiment in the kit's small dialog, with an optional note in
// X-Bobr-Reason: Stop is a confirm with a note, Ramp and Conclude are short forms. A refusal stays in the dialog
// and says no toast; a write the server applied says one, closes the dialog and the page reads the experiment
// and the report again. A write an advisory eval gate let through answers its failed checks: the dialog shows
// them in place of the form until Done, or its close, which also reads the page again, since the write was
// applied. While the write is being sent the dialog stays: Cancel waits, and Escape and the close button do
// nothing, since the server may apply it, and a dialog closed by then would lose the warnings and leave the page
// as it was before. Inside it an arm and an operation are plain text: a tag's hover card would take the dialog's
// Escape.
function ActionForm({ action, d, onClose, onDone }: { action: Action; d: Detail; onClose(): void; onDone(): void }) {
  const current = d.phases.find((p) => p.number === Math.max(...d.phases.map((x) => x.number)));
  // The weights in the phase's variant order, control first; the server's map comes sorted by name.
  const order = [d.spec.control ?? 'default', ...(current?.variants ?? []).map((v) => v.name)];
  const rank = (k: string) => (order.includes(k) ? order.indexOf(k) : order.length);
  const [weights, setWeights] = useState<[string, string][]>(() =>
    Object.entries(current?.weights ?? {}).sort(([a], [b]) => rank(a) - rank(b)).map(([k, v]) => [k, String(v)]),
  );
  const [ship, setShip] = useState('');
  const [reason, setReason] = useState('');
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [warnings, setWarnings] = useState<S['CheckResult'][]>();
  const formId = useId();
  const arms = [...new Set(d.phases.flatMap((p) => p.arms))];

  const go = async () => {
    let payload: unknown;
    if (action === 'ramp') {
      if (weights.some(([, w]) => !/^\d+$/.test(w.trim()))) return setError('Weights are whole numbers of 0 or more.');
      const w = Object.fromEntries(weights.map(([k, v]) => [k, Number(v.trim())]));
      if (Object.values(w).every((n) => n === 0)) return setError('At least one weight must be above 0.');
      // The server writes nothing for the current weights and starts no phase, so the form does not send them.
      if (current && Object.entries(w).every(([k, n]) => current.weights[k] === n)) {
        return setError('These are the current weights. Change one to start a new phase.');
      }
      payload = { weights: w };
    }
    if (action === 'conclude') {
      if (!ship) return setError('Pick the variant to ship.');
      payload = { ship };
    }
    const why = reason.trim() ? headerProblem(reason) : undefined;
    if (why) return setError(why);
    setBusy(true);
    setError(undefined);
    try {
      const res = await api.send<S['ABWriteResult']>('POST', `/admin/v1/experiments/${encodeURIComponent(d.name)}/${action}`, payload, { reason: reason.trim() || undefined });
      // The write is applied, with or without warnings.
      toast(`${DONE[action]} the experiment ${d.name}.`);
      if (res.warnings?.length) return setWarnings(res.warnings);
      onDone();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Something went wrong.');
      setBusy(false);
    }
  };

  return (
    <Dialog title={`${VERB[action]} ${d.name}`} size={action === 'stop' ? 'sm' : 'md'} className="exp-act"
      aria-busy={(busy && !warnings) || undefined} onClose={warnings ? onDone : busy ? STAY : onClose}
      actions={warnings ? <Button variant="primary" onClick={onDone}>Done</Button> : (
        <>
          <Button held={busy} onClick={onClose}>Cancel</Button>
          <Button type="submit" form={formId} variant="primary" disabled={busy}>{VERB[action]}</Button>
        </>
      )}>
      {warnings ? warnings.map((w, i) => (
        <p key={i} className="exp-warned" role="status">{`Warning: ${w.message ?? w.name}`}</p>
      )) : (
        <form
          id={formId}
          className="exp-form"
          onSubmit={(e) => {
            e.preventDefault();
            void go();
          }}
        >
          {action === 'ramp' && (
            <>
              <p className="muted exp-hint">A ramp starts a new phase.</p>
              {weights.map(([k, v], i) => (
                <Field key={k} label={k}>
                  <input
                    className="input mono"
                    inputMode="numeric"
                    autoComplete="off"
                    value={v}
                    onChange={(e) => setWeights((ws) => ws.map((x, j) => (j === i ? [x[0], e.target.value] : x)))}
                  />
                </Field>
              ))}
            </>
          )}
          {action === 'conclude' && (
            <Field label="Ship">
              <Select value={ship} placeholder="Pick a variant" options={arms.map((a) => ({ value: a, label: a }))} onChange={setShip} />
            </Field>
          )}
          <NoteField value={reason} onChange={setReason} autoFocus />
          {error && <div className="dlg-err" role="alert">{error}</div>}
        </form>
      )}
    </Dialog>
  );
}
