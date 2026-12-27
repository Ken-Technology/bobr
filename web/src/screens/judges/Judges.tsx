// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges list and one judge's page. The page leads with whether the judge's scores count and why,
// then what it judges, where it disagreed with people and its recent verdicts; under "The numbers" it
// shows the status of each version and, for its newest calibration, kappa per criterion against the bar,
// the confusion matrix, the bias checks, the people's own agreement and the drift. The list edits many judges
// at once (JudgesBulk.tsx) and creates one with New judge; its toolbar searches it and filters it by status, kind
// and rubric, in the address; a judge's page edits it with Edit judge (JudgeEditor.tsx) and calibrates it with Calibrate
// (Calibrate.tsx).
import { type ReactNode, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, dateShort, percent } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { editRole } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import type { StatusTone } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { WhereUsed } from '../../ui/WhereUsed';
import { JudgeDisagreements } from './JudgeDisagreements';
import { EditJudgeButton, NewJudgeButton } from './JudgeEditor';
import { judgeActions } from './JudgesBulk';
import { JudgeTrustCard } from './JudgeTrust';
import { JudgeRecentVerdicts } from './JudgeVerdicts';
import { JudgeWhatCard } from './JudgeWhat';
import {
  type Bar, barOf, type Calibration, type CalibrationAnswer, choiceOrder, type CriterionMetrics, type DriftPoint, driftPoints,
  fewestLabels, fmtKappa, heldOutWords, type JudgeObject, type JudgeOverview, type JudgeSpec, type JudgeStatus, kappaWords, labelsLine, type RubricObject,
  type RubricSpec, VERSION_WORDS, versionStatuses, weakestCriterion,
} from './judges';

// The list reads at most this many calibrations at once; a row past it says its status was not read.
const MAX_READS = 50;
// A judge's length bias is flagged above this difference.
const LENGTH_FLAG = 0.2;

const calPath = (name: string) => `/admin/v1/eval/judges/${encodeURIComponent(name)}/calibration`;
const overviewPath = (name: string) => `/admin/v1/eval/judges/${encodeURIComponent(name)}`;
const rubricPath = (name: string) => `/admin/v1/objects/rubric/${encodeURIComponent(name)}`;
const pct = (n: number | null | undefined) => (n === null || n === undefined ? '-' : percent(n));
const plural = (n: number, one: string) => `${count(n)} ${n === 1 ? one : `${one}s`}`;

// A judge's status as the kit's status mark. ui/status.ts does not read these three words yet, so the tone is
// given here; when it does, this map goes and the marks take the status as their value.
const TONE: Record<JudgeStatus, StatusTone> = { gate: 'ok', advisory: 'warn', uncalibrated: 'none' };
const WORD: Record<JudgeStatus, string> = { gate: 'Gate', advisory: 'Advisory', uncalibrated: 'Uncalibrated' };
const upper = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// Runs names what a judge runs: its model or its panel's models as tags, or its runner (never run here).
function Runs({ spec }: { spec: JudgeSpec }) {
  if (spec.runner) {
    return (
      <>
        <span className="jg-ell" title={`runner ${spec.runner}`}>runner {spec.runner}</span>
        <Chip size="sm" outline title="This version runs no runner judge">not run</Chip>
      </>
    );
  }
  const models = spec.panel?.length ? spec.panel : spec.model ? [spec.model] : [];
  return <>{models.map((m) => <EntityLink key={m} kind="model" name={m} variant="tag" />)}</>;
}

// ---- the list ----

interface Details { cals: Map<string, CalibrationAnswer | null>; rubrics: Map<string, RubricSpec | null> }

// useDetails reads the calibration of the first MAX_READS judges and the rubric of each, all at
// once. A failed read is null, so one judge's error never breaks the list.
function useDetails(judges: JudgeObject[] | undefined): Details | undefined {
  const read = judges?.slice(0, MAX_READS);
  const key = read ? JSON.stringify(read.map((j) => [j.name, j.version, j.spec.rubric])) : null;
  const [state, setState] = useState<{ key: string; details: Details }>();
  useEffect(() => {
    if (!read || key === null) return;
    let live = true;
    const settle = <T,>(p: Promise<T>): Promise<T | null> => p.catch(() => null);
    const rubrics = [...new Set(read.map((j) => j.spec.rubric))];
    void Promise.all([
      Promise.all(read.map((j) => settle(api.get<CalibrationAnswer>(calPath(j.name))))),
      Promise.all(rubrics.map((r) => settle(api.get<RubricObject>(rubricPath(r))))),
    ]).then(([cals, objs]) => {
      if (!live) return;
      setState({
        key,
        details: { cals: new Map(read.map((j, i) => [j.name, cals[i]])), rubrics: new Map(rubrics.map((r, i) => [r, objs[i]?.spec ?? null])) },
      });
    });
    return () => {
      live = false;
    };
    // key holds the names, versions and rubrics read, so the reads run again only when one changes.
  }, [key]);
  return state && state.key === key ? state.details : undefined;
}

// answerOf is a judge's calibration answer: undefined while the calibrations load, null when it was not read (the
// judge is past MAX_READS, or its read failed).
function answerOf(j: JudgeObject, index: number, details?: Details): CalibrationAnswer | null | undefined {
  if (index >= MAX_READS) return null;
  return details ? details.cals.get(j.name) ?? null : undefined;
}

// distance is the Against the bar cell: the fewest held-out labels and the weakest agreement against the rubric's
// bar. With no calibration it is nothing, and the table draws its dash.
function distance(a: CalibrationAnswer | null | undefined, rubric?: RubricSpec | null): ReactNode {
  if (!a?.calibration) return undefined;
  const bar = barOf(rubric);
  const fewest = fewestLabels(a.calibration);
  const weakest = weakestCriterion(a.calibration);
  return (
    <span className="jg-dist">
      {fewest !== null && <span>{heldOutWords(fewest, a.min_labels ?? bar.min_labels)}</span>}
      {weakest && <span className="muted">{kappaWords(weakest.kappa, weakest.kappa_lower, a.min_kappa ?? bar.min_kappa)}</span>}
    </span>
  );
}

// judgeColumns are the list's columns: the status mark first, then the name. order is each judge's place in the
// list, which decides whether its calibration was read.
function judgeColumns(order: Map<string, number>, details?: Details): Column<JudgeObject>[] {
  const read = (j: JudgeObject) => answerOf(j, order.get(j.name) ?? MAX_READS, details);
  return [
    {
      // As narrow as its icon: the header is for a screen reader and the columns menu.
      key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (j) => {
        const a = read(j);
        if (a === undefined) return null;
        if (a === null) return <StatusMark tone="none" label="Status not read" />;
        return <StatusMark tone={TONE[a.status]} label={a.reason ? `${WORD[a.status]}: ${a.reason}` : WORD[a.status]} />;
      },
    },
    {
      // The space reads "helpful v2" to a screen reader and in the row's checkbox name; the flex row draws the gap.
      key: 'judge', header: 'Judge', hideable: false, cell: (j) => {
        const a = read(j);
        return (
          <span className="jg-who">
            <a className="ent jg-name" href={href('judges', j.name)}>{j.name}</a>{' '}
            <span className="muted jg-v">v{j.version}</span>{' '}
            {a?.reason && <Chip size="sm" tone={a.status === 'advisory' ? 'warn' : 'neutral'} className="jg-why" title={a.reason}>{a.reason}</Chip>}
          </span>
        );
      },
    },
    { key: 'kind', header: 'Kind', phone: 'hide', cell: (j) => <span className="muted">{j.spec.kind}</span> },
    // A judge that names no model, panel or runner has nothing here: null, so the table draws its dash.
    { key: 'runs', header: 'Runs', phone: 'line', phoneLabel: false, cell: (j) => (j.spec.runner || j.spec.model || j.spec.panel?.length ? <span className="jg-runs"><Runs spec={j.spec} /></span> : null) },
    // Plain text: the one link that carries a judge's name is its own, and a rubric is often named as its judge.
    { key: 'rubric', header: 'Rubric', phone: 'hide', cell: (j) => j.spec.rubric },
    { key: 'dist', header: 'Against the bar', phone: 'line', phoneLabel: false, cell: (j) => distance(read(j), details?.rubrics.get(j.spec.rubric)) },
  ];
}

const KINDS = ['classify', 'pairwise'];
const STATUSES = ['uncalibrated', 'advisory', 'gate'];
// What the plain words of the search look in.
const judgeText = (j: JudgeObject) => [j.name, j.spec.rubric, j.spec.model, j.spec.runner, ...(j.spec.panel ?? [])];

export function JudgeList() {
  const { data, error, reload } = useApi<JudgeObject[]>('/admin/v1/objects/judge');
  const judges = useMemo(() => (data ? [...data].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)) : undefined), [data]);
  const details = useDetails(judges);
  // A person with the change role ticks judges; the bar docked under the list holds the list's actions.
  const session = useSession();
  const changer = can(session, 'change');
  // New judge draws nothing for a role that may not write a judge: the empty state then has no action.
  const mayCreate = can(session, editRole('judge'));
  const rubrics = useMemo(() => [...new Set((judges ?? []).map((j) => j.spec.rubric))].sort(), [judges]);
  // A judge's status is known once its calibration is read, which the list does for the first MAX_READS judges:
  // a judge with none has no value, so a status filter never keeps it.
  const fields = useMemo<ListField<JudgeObject>[]>(() => [
    { key: 'status', label: 'Status', values: STATUSES, words: WORD, first: 'advisory', get: (j) => details?.cals.get(j.name)?.status },
    { key: 'kind', label: 'Kind', values: KINDS, get: (j) => j.spec.kind },
    { key: 'rubric', label: 'Rubric', values: rubrics, get: (j) => j.spec.rubric },
  ], [details, rubrics]);
  const tools = useListTools({ path: 'judges', rows: judges, fields, text: judgeText, noun: ['judge', 'judges'] });
  const byStatus = /(^|\s)-?status:/.test(tools.builder.value);
  // A status filter waits for the calibrations, so it never says "No judges match" before they come.
  const waiting = byStatus && !details && !!judges?.length;
  const sel = useSelection(tools.scope, judges ? tools.rows.map((j) => j.name) : undefined);
  const picked = tools.rows.filter((j) => sel.selected.has(j.name));
  const bulk = useBulk({ noun: 'judges', actions: judgeActions(), picked, onClear: sel.clear, reload, dock: 'foot' });
  const order = useMemo(() => new Map((judges ?? []).map((j, i) => [j.name, i])), [judges]);
  const columns = useMemo(() => judgeColumns(order, details), [order, details]);
  const cols = useColumns('judges', columns);
  const [density, setDensity] = useDensity('judges');
  // With no judge at all the page is its empty state, whatever filter the address holds: New judge sits there,
  // and there is nothing to search.
  const none = !!judges && judges.length === 0;
  return (
    <>
      <SectionHeader tab="judges" actions={none ? undefined : <NewJudgeButton />} />
      {!none && (
        <Toolbar label="Judges" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <SearchField {...tools.search} placeholder="Search judges" help />
          <FilterBuilder {...tools.builder} />
        </Toolbar>
      )}
      {byStatus && (judges?.length ?? 0) > MAX_READS && (
        <p className="jg-fnote">Status is read for the first {count(MAX_READS)} judges by name; a judge past them never matches a status filter.</p>
      )}
      {changer && bulk.banner}
      {/* A reload after a bulk write keeps the rows it has until the answer comes. */}
      <ListBody label="Judges" density={density} loading={(!judges && !error) || waiting} error={error} onRetry={reload} {...tools.body}
        filtered={tools.body.filtered && !none}
        empty={{
          icon: 'scale', title: 'No judges yet',
          body: mayCreate
            ? 'A judge grades answers with a rubric, so an eval can score what code cannot check.'
            : 'A judge grades answers with a rubric. Someone with the change role creates one here.',
          // NewJudgeButton draws its editor beside its button, so here inside the empty state (a sheet has no
          // portal): .jg-new gives the editor back the page's alignment and text colour.
          action: mayCreate ? <span className="jg-new"><NewJudgeButton /></span> : undefined,
        }}>
        <DataTable label="Judges" rows={tools.rows} columns={cols.columns} rowKey={(j) => j.name} stickyHeader density={density}
          selected={changer ? sel.selected : undefined} onSelect={changer ? sel.onSelect : undefined} />
      </ListBody>
      {/* The bar of the ticked judges is docked under the list (dock "foot"), and stays while the rows scroll. */}
      {changer && bulk.bar}
      {bulk.drawer}
    </>
  );
}

// ---- one judge ----

function Versions({ answer }: { answer: CalibrationAnswer }) {
  return (
    <Card>
      <CardHeader title="Versions" />
      {versionStatuses(answer).map((v) => (
        <div key={v.version} className="jg-ver">
          <span className="mono jg-vn">v{v.version}</span>
          <StatusMark tone={TONE[v.status]} word={VERSION_WORDS[v.status]} />
          <span className="muted jg-ell">{v.reason}</span>
          <span className="muted jg-r">{v.calibrated ? `Calibrated ${dateShort(v.calibrated)}` : 'Never calibrated'}</span>
        </div>
      ))}
    </Card>
  );
}

// at is a kappa's place on the interval bar from -1 to 1, as a percent of its width.
const at = (k: number) => ((Math.max(-1, Math.min(1, k)) + 1) / 2) * 100;

function Interval({ m, bar }: { m: CriterionMetrics; bar: Bar }) {
  const lo = m.kappa_lower;
  const hi = m.kappa_upper;
  const known = lo !== null && lo !== undefined && hi !== null && hi !== undefined;
  return (
    <span
      className="jg-track jg-iv"
      role="img"
      aria-label={known ? `Interval ${fmtKappa(lo)} to ${fmtKappa(hi)} on -1 to 1, the bar at ${fmtKappa(bar.min_kappa)}` : `No interval, the bar at ${fmtKappa(bar.min_kappa)}`}
    >
      {/* An interval of one point is a dot at its value. */}
      {known && (hi > lo
        ? <i className="jg-fill" style={{ left: `min(${at(lo)}%, 100% - 2px)`, width: `${at(hi) - at(lo)}%` }} />
        : <i className="jg-dot" style={{ left: `${at(lo)}%` }} />)}
      <i className="jg-tick" style={{ left: `${at(bar.min_kappa)}%` }} />
    </span>
  );
}

// CriterionRow is one criterion in two labelled lines, each with its bar under it: its agreement against the bar over
// the range it likely lies in, and its held-out labels against the bar.
function CriterionRow({ m, question, bar }: { m: CriterionMetrics; question?: string; bar: Bar }) {
  return (
    <div className="jg-crit">
      <div className="jg-ch">
        <span className="mono jg-cname">{m.criterion}</span>
        {m.weighted && <Pill tone="neutral" title="Linear-weighted kappa: the criterion is ordinal">weighted</Pill>}
        {question && <span className="muted jg-q">{question}</span>}
      </div>
      <div className="jg-line">
        <span>{kappaWords(m.kappa, m.kappa_lower, bar.min_kappa)}</span>
        <Interval m={m} bar={bar} />
      </div>
      <div className="jg-line">
        <span>{labelsLine(m.held_out, bar.min_labels)}</span>
        <span className="jg-track jg-pb" aria-hidden="true">
          <i className="jg-fill" style={{ width: `${Math.min(1, m.held_out / bar.min_labels) * 100}%` }} />
        </span>
      </div>
    </div>
  );
}

function Agreement({ c, rubric, bar }: { c: Calibration; rubric?: RubricSpec; bar: Bar }) {
  return (
    <Card>
      <CardHeader title="Agreement by criterion">
        <span className="muted jg-hint">{`Held-out labels; the bar is ${count(bar.min_labels)} labels and a lowest likely agreement of ${fmtKappa(bar.min_kappa)}`}</span>
      </CardHeader>
      {c.metrics.criteria.map((m) => (
        <CriterionRow key={m.criterion} m={m} bar={bar} question={rubric?.criteria.find((r) => r.name === m.criterion)?.question} />
      ))}
      {!c.metrics.criteria.length && <p className="jg-note">This calibration has no criteria.</p>}
    </Card>
  );
}

function Confusion({ m, rubric }: { m: CriterionMetrics; rubric?: RubricSpec }) {
  const order = choiceOrder(m, rubric?.criteria.find((r) => r.name === m.criterion)?.choices.map((c) => c.key));
  const codes = Object.entries(m.codes ?? {});
  return (
    <Card>
      <CardHeader title="Confusion matrix">
        <span className="mono muted">{m.criterion}</span>
      </CardHeader>
      <div className="jg-body">
        <div className="jg-cmbox">
          <div className="jg-wide">
            <table className="jg-cm" aria-label={`Confusion matrix of ${m.criterion}`}>
              <thead>
                <tr>
                  <td />
                  {order.map((col) => <th key={col.key} scope="col">Judge: {col.key}</th>)}
                </tr>
              </thead>
              <tbody>
                {order.map((row) => (
                  <tr key={row.key}>
                    <th scope="row">People: {row.key}</th>
                    {order.map((col) => {
                      const agree = row.key === col.key;
                      return (
                        <td key={col.key} className={agree ? 'jg-agree' : undefined}>
                          {agree && <i className="jg-adot" aria-hidden="true" />}
                          {m.confusion[row.at]?.[col.at] ?? '-'}
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="jg-kv">
            <span className="jg-kvh">Choice</span>
            <span className="jg-kvh jg-r">Precision</span>
            <span className="jg-kvh jg-r">Recall</span>
            {order.map((o) => (
              <span key={o.key} className="jg-kvr">
                <span className="mono">{o.key}</span>
                <span className="jg-r">{pct(m.precision?.[o.key])}</span>
                <span className="jg-r">{pct(m.recall?.[o.key])}</span>
              </span>
            ))}
          </div>
        </div>
        {codes.length > 0 && (
          <div className="jg-codes">
            <span className="muted">Agreement on codes</span>
            {codes.map(([code, v]) => (
              <span key={code} className="jg-code">
                <span className="mono">{code}</span>
                <span>{pct(v)}</span>
              </span>
            ))}
          </div>
        )}
      </div>
    </Card>
  );
}

function Check({ label, hint, value, status }: { label: string; hint: string; value?: string; status?: { tone: 'ok' | 'warn' | 'none'; text: string } }) {
  return (
    <div className="jg-check">
      <span className="jg-cl">
        <span>{label}</span>
        <span className="muted jg-hint">{hint}</span>
      </span>
      <span className="mono jg-r">{value}</span>
      <span className="jg-r">{status && <StatusMark tone={status.tone} word={status.text} />}</span>
    </div>
  );
}

const NOT_COMPUTED = { tone: 'none', text: 'not computed' } as const;

function Bias({ c, kind }: { c: Calibration; kind: string }) {
  const b = c.metrics.bias;
  const diff = b?.length_corr_diff;
  const family = b?.same_family;
  const flips = b?.flip_rate;
  return (
    <Card>
      <CardHeader title="Bias checks" />
      <Check
        label="Length bias"
        hint="How much more the judge's score follows output length than the people's does"
        value={diff === null || diff === undefined ? undefined : fmtKappa(diff)}
        status={diff === null || diff === undefined ? NOT_COMPUTED : diff > LENGTH_FLAG ? { tone: 'warn', text: 'flagged' } : { tone: 'ok', text: `within ${LENGTH_FLAG}` }}
      />
      <Check
        label="Same model family as the candidate"
        hint="A judge may favor outputs of its own family"
        status={family === null || family === undefined ? NOT_COMPUTED : family ? { tone: 'warn', text: 'yes' } : { tone: 'ok', text: 'no' }}
      />
      {kind === 'pairwise' && (
        <Check
          label="Position flips"
          hint="The share of pairs whose answer changed when the two outputs swapped places"
          value={flips === null || flips === undefined ? undefined : percent(flips)}
          status={flips === null || flips === undefined ? NOT_COMPUTED : undefined}
        />
      )}
    </Card>
  );
}

function People({ c }: { c: Calibration }) {
  const alpha = c.metrics.people_alpha;
  const items = c.metrics.people_items ?? 0;
  return (
    <Card>
      <CardHeader title="People's agreement" />
      <div className="jg-body">
        {alpha === null || alpha === undefined ? (
          <p className="jg-p">Not computed: no item has two labels yet. Give the rubric a Labelled twice share with Edit rubric, under What it judges, so a second person labels some items.</p>
        ) : (
          <>
            <p className="jg-p">
              Krippendorff's alpha <b className="mono">{fmtKappa(alpha)}</b> on <b>{`${count(items)} ${items === 1 ? 'item' : 'items'}`}</b> two people labelled.
            </p>
            <p className="jg-p muted">The ceiling a judge cannot be expected to beat.</p>
          </>
        )}
      </div>
    </Card>
  );
}

function Dev({ c }: { c: Calibration }) {
  const d = c.metrics.dev;
  if (!d) return null;
  return (
    <Card>
      <CardHeader title="Dev labels" />
      <div className="jg-body">
        <p className="jg-p">{`${plural(d.pairs, 'pair')}, ${plural(d.disagreements, 'disagreement')}, ${plural(d.grader_errors, 'grader error')}`}</p>
        <p className="jg-p muted">Dev labels tune the judge and never count for the bar.</p>
      </div>
    </Card>
  );
}

// useWidth is the width of the box ref points at, measured once shown is true, so a chart draws at
// its real size and its text stays 11px on a phone; fallback until it is measured.
function useWidth(fallback: number, shown: boolean) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(fallback);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    if (el.clientWidth) setWidth(el.clientWidth);
    const ro = new ResizeObserver(([e]) => {
      const w = Math.round(e.contentRect.width);
      if (w > 0) setWidth(w);
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [shown]);
  return { ref, width };
}

// Drift draws the lowest kappa lower bound of each calibration of the newest version, oldest left,
// with the bar as a dashed line and the first and last dates under the axis.
function Drift({ points, bar }: { points: DriftPoint[]; bar: Bar }) {
  const { ref, width } = useWidth(640, points.length > 0);
  if (!points.length) return null;
  const W = width;
  const H = 168;
  const PX = 24;
  const PY = 16;
  const PB = 34; // room under the 0 line for the dates
  const lo = Math.min(0, bar.min_kappa, ...points.map((p) => p.lower));
  const hi = 1;
  const x = (i: number) => (points.length === 1 ? W / 2 : PX + (i * (W - 2 * PX)) / (points.length - 1));
  const y = (v: number) => PY + ((hi - v) / (hi - lo)) * (H - PY - PB);
  const last = points.length - 1;
  const dates = last ? [{ i: 0, anchor: 'start' } as const, { i: last, anchor: 'end' } as const] : [{ i: 0, anchor: 'middle' } as const];
  return (
    <Card>
      <CardHeader title="Drift">
        <span className="muted jg-hint">Lowest likely agreement per calibration</span>
      </CardHeader>
      <div className="jg-body">
        <div ref={ref}>
          <svg className="jg-drift" width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`Lowest likely agreement of ${points.length} calibrations, the bar at ${fmtKappa(bar.min_kappa)}`}>
            <line className="jg-axis" x1={PX} x2={W - PX} y1={y(0)} y2={y(0)} />
            <text className="jg-svgt" x={PX - 8} y={y(0) + 4} textAnchor="end">0</text>
            <text className="jg-svgt" x={PX - 8} y={y(1) + 4} textAnchor="end">1</text>
            <line className="jg-barline" x1={PX} x2={W - PX} y1={y(bar.min_kappa)} y2={y(bar.min_kappa)} strokeDasharray="5 4" />
            <text className="jg-svgt" x={W - PX} y={y(bar.min_kappa) - 5} textAnchor="end">{`bar ${fmtKappa(bar.min_kappa)}`}</text>
            {points.length > 1 && <polyline className="jg-line" points={points.map((p, i) => `${x(i)},${y(p.lower)}`).join(' ')} />}
            {points.map((p, i) => (
              <circle key={`${p.at}-${i}`} className="jg-pt" cx={x(i)} cy={y(p.lower)} r={4}>
                <title>{`${dateShort(p.at)}: ${fmtKappa(p.lower)}`}</title>
              </circle>
            ))}
            {dates.map((d) => (
              <text key={d.i} className="jg-svgt jg-date" x={x(d.i)} y={H - 8} textAnchor={d.anchor}>{dateShort(points[d.i].at)}</text>
            ))}
          </svg>
        </div>
        {points.length === 1 && <p className="jg-p muted">One calibration so far</p>}
      </div>
    </Card>
  );
}

// NotCalibrated stands in for the numbers while the judge has no calibration: why, and what to do. A session
// that may change judges calibrates with Calibrate in the card at the top, so this card points there; one that
// may only read is told who calibrates.
function NotCalibrated({ overview }: { overview: JudgeOverview }) {
  const { what } = overview;
  const mayCalibrate = can(useSession(), 'change');
  return (
    <Card>
      <CardHeader title="Calibration" />
      {what.runner ? (
        <EmptyState icon="scale" title="Not run">
          This version runs no runner judge: a run or calibration that uses it is refused.{' '}
          {mayCalibrate ? 'Pick a model or a panel with Edit judge to calibrate it.' : (
            <>Name a <code className="mono">model</code> or a <code className="mono">panel</code> to calibrate it.</>
          )}
        </EmptyState>
      ) : what.kind === 'pairwise' ? (
        <EmptyState icon="scale" title="No numbers">A judge that compares two answers is not calibrated yet, so it has no numbers to show.</EmptyState>
      ) : (
        <EmptyState icon="scale" title="Not calibrated yet">
          Label outputs in <a className="link" href={href('labels', what.rubric)}>Labels</a>, then{' '}
          {mayCalibrate ? (
            'calibrate it with Calibrate at the top of the page.'
          ) : (
            <span className="muted">a person with the change role calibrates it with Calibrate at the top of the page.</span>
          )}
        </EmptyState>
      )}
    </Card>
  );
}

// JudgePage reads one route, the judge's overview, which carries its calibration answer, its kind and what
// answers for it, and its rubric's questions and bar. show 'disagreements' scrolls to where it disagreed with people.
export function JudgePage({ name, show }: { name: string; show?: string }) {
  const { data: o, error, reload } = useApi<JudgeOverview>(overviewPath(name));
  // Every state sits in the scroll content, as the other pages', so a missing judge or an error
  // shows at the top.
  let body;
  if (error instanceof ApiError && error.status === 404) {
    body = <EmptyState icon="scale" title={`No judge named ${name}`} action={<a className="link" href={href('judges')}>All judges</a>} />;
  } else if (error) {
    body = <ErrorState error={error} onRetry={reload} />;
  } else if (!o) {
    body = null;
  } else {
    const a = o.calibration;
    const c = a.calibration;
    const bar: Bar = { min_labels: o.trust.min_labels, min_kappa: o.trust.min_kappa, double_label_share: 0 };
    // Agreement and Confusion read only the rubric's criteria: their questions and choice order.
    const rubric: RubricSpec = { criteria: o.what.criteria };
    body = (
      <>
        <JudgeTrustCard overview={o} onChanged={reload} />
        <JudgeWhatCard overview={o} onChanged={reload} />
        {/* Keyed by the newest calibration, so a new one reads its disagreements again. */}
        <JudgeDisagreements key={o.trust.calibrated_at ?? 'none'} overview={o} focus={show === 'disagreements'} />
        <JudgeRecentVerdicts overview={o} />
        <h2 className="jg-h2">The numbers</h2>
        <Versions answer={a} />
        {c ? (
          <>
            <Agreement c={c} rubric={rubric} bar={bar} />
            {c.metrics.criteria.map((m) => <Confusion key={m.criterion} m={m} rubric={rubric} />)}
            <Bias c={c} kind={o.what.kind} />
            <People c={c} />
            <Dev c={c} />
            <Drift points={driftPoints(a)} bar={bar} />
          </>
        ) : (
          <NotCalibrated overview={o} />
        )}
        <WhereUsed kind="judge" name={name} />
      </>
    );
  }
  return (
    <>
      <PageHeader
        icon="scale"
        crumbs={[{ label: 'Judges', href: href('judges') }]}
        title={name}
        status={o && !error && (
          <span className="jg-hst">
            <StatusMark tone={TONE[o.trust.status]} word={upper(VERSION_WORDS[o.trust.status])} />
            <Chip size="sm" outline title={`Version ${count(o.version)}`}>v{o.version}</Chip>
          </span>
        )}
        actions={o && !error && <EditJudgeButton name={name} onSaved={reload} />}
      />
      <div className="scroll">
        <div className="content jg-stack">{body}</div>
      </div>
    </>
  );
}
