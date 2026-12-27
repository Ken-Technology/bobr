// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One experiment: its header (the name, the state as a status mark with its word, the Results and History tabs,
// the actions), its result in one sentence and what each variant ran (Result.tsx), and a phase picker. Results
// reads the report of one phase (the split check, the metrics with their intervals, the guardrails and the newest
// replay); History is History.tsx. A person with the change role can edit a draft or a running experiment in the
// experiment form (ExperimentForm.tsx), start a draft (Start.tsx) and replay a phase on an eval suite (Replay.tsx),
// each on a sheet, and ramp, stop or conclude it in a small dialog, each time with a reason. Each write ends in a
// toast.
import './page.css';
import { useId, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { ago, count, dateShort, delta } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate, useRoute } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { Dialog } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, PageHeader, Segmented, Tabs } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { headerProblem } from '../registry/registry';
import { EditExperiment } from './ExperimentForm';
import { History } from './History';
import { places } from './places';
import { change, value } from './units';
import { ReplayPanel } from './Replay';
import { ArmsSentCard, ExperimentResultCard } from './Result';
import { StartExperiment } from './Start';

type S = components['schemas'];
type Detail = S['ExperimentDetail'];
type Metric = S['MetricResult'];
type Comparison = S['Comparison'];
type Guard = S['GuardrailResult'];
// A chip's tone is the kit's: neutral unless the word passes (ok), warns (warn) or is the row's problem (fail).
type Tone = 'neutral' | 'ok' | 'warn' | 'fail';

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

const cx = (...n: (string | false | undefined)[]) => n.filter(Boolean).join(' ');
const fin = (v: number | null | undefined): v is number => typeof v === 'number' && Number.isFinite(v);

// What the split check, a verdict and the replay gate say on their chips. The experiment's own state is not here:
// the status mark in the header draws it, from ui/status.ts.
const SPLIT_TONE: Record<string, Tone> = { ok: 'ok', too_few: 'neutral', mismatch: 'fail', leak: 'fail' };
const VERDICT_TONE: Record<string, Tone> = { better: 'ok', worse: 'fail' };
const GATE_TONE: Record<string, Tone> = { pass: 'ok', regression: 'fail' };
// SPLIT_WORDS say the split check's status on its chip, with a title that says what it means (internal/ab/stats/srm.go).
const SPLIT_WORDS: Record<string, { word: string; title: string }> = {
  ok: { word: 'Split as planned', title: 'Units per arm match the weights' },
  too_few: { word: 'Too few units yet', title: 'Under 100 units: too few to check the split' },
  mismatch: { word: 'Shares off plan', title: 'Units per arm do not match the weights' },
  leak: { word: 'Units leaked', title: 'Units reached an arm of weight 0, or more than 1 in 100 units reached more than one arm' },
};
// UNTRUSTED says why a failed split check makes the report untrustworthy, as the server's result sentence does.
const UNTRUSTED: Record<string, string> = {
  mismatch: 'the arms did not get the shares of units their weights ask for',
  leak: 'units reached an arm of weight 0, or more than one arm',
};
const GATE_WORDS: Record<string, string> = { pass: 'Passed', regression: 'Got worse', undecided: 'Undecided' };

// Values: their units are units.ts's.
const sig3 = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 3 });
const diffFmt = new Intl.NumberFormat('en-US', { minimumSignificantDigits: 2, maximumSignificantDigits: 3, signDisplay: 'exceptZero' });

// A metrics row writes its arms' values with one count of decimals and its comparisons with another.
const valuePlaces = (m: Metric) => places(m.arms.map((a) => a.value));
const changePlaces = (m: Metric) => places((m.comparisons ?? []).flatMap((c) => [c.change, c.low, c.high]));

// guardNum writes a guardrail's number as the metrics table writes its metric: in the metric's unit, or in percent
// of the control's value when the guardrail is relative. An error_rate change of 0.25 is "+25.0%", as in the table.
const guardNum = (g: Guard, v?: number) =>
  (!fin(v) ? '-' : g.relative ? delta(v) : change(g.metric, places([g.max_worse, g.change, g.low, g.high]), v));

// share is a fraction as a percent with one decimal, without a trailing ".0": "54.7%", "50%".
const share = (f: number) => (f * 100).toFixed(1).replace(/\.0$/, '') + '%';
const diffNum = (v: number | null | undefined) => (fin(v) ? diffFmt.format(v) : '-');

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

  // Edit, then the moves the state allows, for the change role and up. None leaves the header without a box.
  const changer = d !== undefined && can(session, 'change');
  const offered = changer ? (ALLOWED[state] ?? []) : [];
  const buttons = [
    ...(changer && EDITABLE.has(state) ? [<Button key="edit" size="sm" onClick={() => setEditing(true)}>Edit</Button>] : []),
    // The action dialog and the replay sheet are both modal: opening one closes the other.
    ...offered.map((a) => <Button key={a} size="sm" onClick={() => {
      setReplaying(null);
      setAction(a);
    }}>{VERB[a]}</Button>),
    ...(changer && draft ? [<Button key="start" size="sm" variant="primary" onClick={() => setStarting(true)}>Start</Button>] : []),
  ];
  const actions = buttons.length ? buttons : null;
  const keep = asked ? `?phase=${asked}` : '';
  const at = (t: string) => (t === 'history' ? href('experiments', name, 'history') : href('experiments', name));
  // A running experiment's mark is the spinner: the words say since when, so it does not read as "loading".
  const since = state === 'running' && d?.spec.started_at ? `Running since ${dateShort(d.spec.started_at)}` : undefined;
  const header = (
    <PageHeader
      icon="flask"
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
    />
  );
  if (exp.error) return <div className="exp-page">{header}<ErrorState error={exp.error} onRetry={exp.reload} /></div>;
  if (!d) return <div className="exp-page">{header}</div>;

  const newest = d.phases.reduce((n, p) => Math.max(n, p.number), 0);
  const shown = asked ?? newest;
  const r = report.data;
  return (
    <div className="exp-page">
      {header}
      <div className="scroll">
        <div className="content">
          <Info d={d} />
          {draft ? (
            <EmptyState icon="flask" title="Not started yet"
              action={changer ? <Button onClick={() => setStarting(true)}>Start</Button> : undefined}>
              {changer ? (
                <>Start sends <span className="mono">{d.spec.operation}</span>'s live calls to its variants at the shares you pick. Until then nothing changes for users.</>
              ) : (
                <>
                  Starting it sends <span className="mono">{d.spec.operation}</span>'s live calls to its variants at the shares picked then. Until then
                  nothing changes for users. Someone with the change role starts it here.
                </>
              )}
            </EmptyState>
          ) : (
            <>
              {r && <ExperimentResultCard r={r} />}
              {r && !r.result && <Banner r={r} />}
              {r && <ArmsSentCard r={r} />}
              {r && <StateLines r={r} />}
              <div className="exp-nav">
                <Segmented
                  label="Phase"
                  className="exp-phases"
                  value={String(shown)}
                  options={d.phases.map((p) => ({ value: String(p.number), label: `Phase ${p.number}` }))}
                  onChange={(n) => navigate(`${at(tab)}?phase=${n}`)}
                />
              </div>
              {tab === 'history' ? (
                <History name={name} />
              ) : report.error ? (
                <ErrorState error={report.error} onRetry={report.reload} />
              ) : (
                r && <Results r={r} onReplay={changer ? () => {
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

// Info is the line under the header: the operation as a tag, the control, what the split randomizes on, and how it
// ended; the state is in the header. The end's reason is left out when it only repeats the state: a running
// experiment's conclude says "concluded".
function Info({ d }: { d: Detail }) {
  const s = d.spec;
  const state = s.state ?? 'draft';
  const why = s.end_reason && s.end_reason !== state ? `, ${s.end_reason}` : '';
  return (
    <div className="exp-info">
      <EntityLink kind="operation" name={s.operation} variant="tag" />
      <span>Control {s.control ?? 'default'}</span>
      <span>Split by {s.unit ?? 'unit'}</span>
      {s.ended_at && <span>{`Ended ${dateShort(s.ended_at)}${why}`}</span>}
      {s.shipped && <span>{`shipped ${s.shipped}`}</span>}
    </div>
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
        {`Guardrail broken: ${g.metric} on ${g.variant}, change ${n(g.change)} [${n(g.low)}, ${n(g.high)}], limit ${n(g.max_worse)}.`}
      </div>
    );
  }
  return null;
}

// StateLines say which phase the report reads, when it was computed, and what may make it wrong. An older
// server's report, with no result sentence, keeps its verdict here. A control with a weight and no units yet, as
// right after a start, means no result yet, not a fault; only a control of weight 0 is warned of.
function StateLines({ r }: { r: Report }) {
  const weighted = r.arms.some((a) => a.control && a.weight > 0);
  let verdict = '';
  if (!r.result && r.verdict.status === 'no_control') verdict = weighted ? ' No result yet: the control has had no units.' : '';
  else if (!r.result) verdict = ` Verdict: ${r.verdict.status}${r.verdict.winner ? `, winner ${r.verdict.winner}` : ''}.`;
  return (
    <div className="exp-lines">
      <p>{`Phase ${r.phase}, ${dateShort(r.start)} to ${r.end ? dateShort(r.end) : 'now'}.${verdict}`}</p>
      <p>{`Computed ${ago(r.computed_at)}`}</p>
      {r.stale && <p className="exp-warn-t">This report is stale: the last two runs did not finish.</p>}
      {r.no_control && !weighted && <p className="exp-warn-t">No control: the control has weight 0 in this phase, so no arm is compared with it.</p>}
      {r.not_in_force && <p className="exp-warn-t">Not in force: another experiment runs on this operation.</p>}
    </div>
  );
}

function Results({ r, onReplay }: { r: Report; onReplay?: () => void }) {
  // The arms in the report's order, control first when the report lists it so.
  const arms = r.arms.length ? r.arms.map((a) => a.variant) : Object.keys(r.split_check.units);
  return (
    <>
      <SplitCard r={r} arms={arms} />
      <MetricsCard r={r} arms={arms} />
      <GuardrailsCard r={r} />
      <ReplayCard r={r} onReplay={onReplay} />
    </>
  );
}

function SplitCard({ r, arms }: { r: Report; arms: string[] }) {
  const sc = r.split_check;
  const total = Object.values(sc.units).reduce((n, u) => n + u, 0);
  return (
    <Card className="exp-card">
      <CardHeader title="Split check">
        <Chip tone={SPLIT_TONE[sc.status] ?? 'neutral'} title={SPLIT_WORDS[sc.status]?.title}>{SPLIT_WORDS[sc.status]?.word ?? sc.status}</Chip>
      </CardHeader>
      <table className="exp-table">
        <thead>
          <tr><th>Arm</th><th>Units</th><th>Observed</th><th>Expected</th></tr>
        </thead>
        <tbody>
          {arms.map((a) => (
            <tr key={a}>
              <td className="mono" data-label="Arm">{a}</td>
              <td data-label="Units">{count(sc.units[a] ?? 0)}</td>
              <td data-label="Observed">{total ? share((sc.units[a] ?? 0) / total) : '-'}</td>
              <td data-label="Expected">{fin(sc.expected[a]) ? share(sc.expected[a]) : '-'}</td>
            </tr>
          ))}
        </tbody>
      </table>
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
// draws an interval the report did not give, nor a zero-width one.
function IntervalBar({ m, c, scale, gray, dp }: { m: Metric; c: Comparison; scale: number; gray: boolean; dp: number }) {
  if (!fin(c.low) || !fin(c.high) || !(c.high > c.low)) return <span className="exp-none">no interval</span>;
  const x = (v: number) => 60 + (60 * v) / scale;
  const tone = gray ? 'exp-gray' : c.verdict === 'better' ? 'exp-better' : c.verdict === 'worse' ? 'exp-worse' : 'exp-gray';
  return (
    <svg
      className={cx('exp-bar', tone)}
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

function CompareCell({ m, c, scale, dp }: { m: Metric; c?: Comparison; scale: number; dp: number }) {
  if (!c) return <span className="muted">-</span>;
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
          <IntervalBar m={m} c={c} scale={scale} gray={advisory} dp={dp} />
          {advisory ? (
            <Chip outline className="exp-verdict" title="Shown only: a judge below gate does not decide">{c.verdict}</Chip>
          ) : (
            <Chip tone={VERDICT_TONE[c.verdict] ?? 'neutral'} className="exp-verdict">{c.verdict}</Chip>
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

function MetricsCard({ r, arms }: { r: Report; arms: string[] }) {
  const treatments = arms.filter((a) => a !== r.control);
  return (
    <Card className="exp-card">
      <CardHeader title="Metrics" />
      {r.metrics.length ? (
        <div className="exp-wrap">
          <table className="exp-table exp-metrics">
            <thead>
              <tr>
                <th>Metric</th>
                {arms.map((a) => <th key={a} className="mono">{a}</th>)}
                {treatments.map((t) => <th key={`vs-${t}`}>{`${t} vs ${r.control}`}</th>)}
              </tr>
            </thead>
            <tbody>
              {r.metrics.map((m, i) => {
                const scale = scaleOf(m);
                const vdp = valuePlaces(m);
                const cdp = changePlaces(m);
                return (
                  <tr key={m.metric} className={cx(m.role !== 'decides' && 'exp-quiet')}>
                    <th scope="row">
                      <span className="mono">{m.metric}</span>
                      <span className="exp-tags">
                        {i === 0 && <Chip>primary</Chip>}
                        {m.role !== 'decides' && <Chip outline>{m.role}</Chip>}
                      </span>
                    </th>
                    {arms.map((a) => {
                      const v = m.arms.find((x) => x.variant === a);
                      return (
                        <td key={a} data-label={a}>
                          <div>{value(m.metric, vdp, v?.value)}</div>
                          {v && <div className="exp-n">{`n=${count(v.n)}`}</div>}
                        </td>
                      );
                    })}
                    {treatments.map((t) => (
                      <td key={`vs-${t}`} data-label={`${t} vs ${r.control}`}>
                        <CompareCell m={m} c={m.comparisons?.find((c) => c.variant === t)} scale={scale} dp={cdp} />
                      </td>
                    ))}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="exp-note">No metrics in this report.</p>
      )}
    </Card>
  );
}

function GuardrailsCard({ r }: { r: Report }) {
  const rows: Guard[] = r.guardrails ?? [];
  return (
    <Card className="exp-card">
      <CardHeader title="Guardrails" />
      {rows.length ? (
        <table className="exp-table">
          <thead>
            <tr><th>Metric</th><th>Arm</th><th>Limit</th><th>Change</th><th>Status</th></tr>
          </thead>
          <tbody>
            {rows.map((g) => {
              const n = (v?: number) => guardNum(g, v);
              const interval = fin(g.low) && fin(g.high) && g.high > g.low; // never a zero-width interval
              return (
                <tr key={`${g.metric}/${g.variant}`}>
                  <td className="mono" data-label="Metric">{g.metric}</td>
                  <td className="mono" data-label="Arm">{g.variant}</td>
                  <td data-label="Limit">{n(g.max_worse)}</td>
                  <td data-label="Change">
                    <span>{n(g.change)}</span>{' '}
                    {interval ? <span className="muted">{`[${n(g.low)}, ${n(g.high)}]`}</span> : <span className="exp-none">no interval</span>}
                  </td>
                  <td data-label="Status">{g.broken ? <Chip tone="fail">broken</Chip> : <Chip tone="ok">holding</Chip>}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      ) : (
        <p className="exp-note">No guardrails.</p>
      )}
    </Card>
  );
}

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
  return (
    <Card className="exp-card">
      <CardHeader title="Replay">
        {p.gate?.answer && <Chip tone={GATE_TONE[p.gate.answer] ?? 'neutral'}>{GATE_WORDS[p.gate.answer] ?? p.gate.answer}</Chip>}
        {button}
      </CardHeader>
      <div className="exp-cb">
        <dl className="exp-kv">
          <dt>Run</dt><dd className="mono">{p.run_id}</dd>
          <dt>Dataset</dt><dd>{p.dataset}</dd>
          <dt>Started</dt><dd>{ago(p.started_at)}</dd>
          {p.summary?.status && <><dt>Status</dt><dd>{p.summary.status}</dd></>}
        </dl>
      </div>
      {diffs.length > 0 && (
        <table className="exp-table">
          <thead>
            <tr><th>Arm</th><th>Paired diff</th><th>Interval</th><th>Cases</th></tr>
          </thead>
          <tbody>
            {diffs.map((x, i) => (
              <tr key={i}>
                <td className="mono" data-label="Arm">{x.variant ?? x.candidate?.replace(/^variant:/, '') ?? '-'}</td>
                <td data-label="Paired diff">{diffNum(x.diff)}</td>
                <td data-label="Interval">{fin(x.low) && fin(x.high) ? `[${diffNum(x.low)}, ${diffNum(x.high)}]` : 'no interval'}</td>
                <td data-label="Cases">{fin(x.n) ? count(x.n) : '-'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {(p.gate?.reasons?.length || p.changed?.length) ? (
        <div className="exp-cb">
          {p.gate?.reasons?.map((why, i) => <p key={`r${i}`} className="exp-line">{why}</p>)}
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
              <select className="input" value={ship} onChange={(e) => setShip(e.target.value)}>
                <option value="">Pick a variant</option>
                {arms.map((a) => <option key={a} value={a}>{a}</option>)}
              </select>
            </Field>
          )}
          <NoteField value={reason} onChange={setReason} autoFocus />
          {error && <div className="dlg-err" role="alert">{error}</div>}
        </form>
      )}
    </Dialog>
  );
}
