// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges list and one judge's page. The page leads with whether the judge's scores count and why,
// then what it judges, where it disagreed with people and its recent verdicts; under "The numbers" it
// shows the status of each version and, for its newest calibration, kappa per criterion against the bar,
// the confusion matrix, the bias checks, the people's own agreement and the drift. The list edits many judges
// at once (JudgesBulk.tsx) and creates one with New judge; its toolbar searches it and filters it by status, kind
// and rubric, in the address; a judge's page edits it with Edit (JudgeEditor.tsx) and calibrates it with Calibrate
// (Calibrate.tsx).
import { type ReactNode, useEffect, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, dateShort, NONE, percent, utcTime } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useSelection } from '../../lib/selection';
import { usePhone } from '../../lib/usePhone';
import { useApi } from '../../lib/useApi';
import { editRole } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { ChartCard } from '../../ui/ChartCard';
import { LineChart } from '../../ui/charts/LineChart';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { WhereUsed } from '../../ui/WhereUsed';
import { calibratable } from './Calibrate';
import { JudgeDisagreements } from './JudgeDisagreements';
import { EditJudgeButton, NewJudgeButton } from './JudgeEditor';
import { judgeActions } from './JudgesBulk';
import { JudgeSteps, JudgeTrustCard } from './JudgeTrust';
import { JudgeRecentVerdicts } from './JudgeVerdicts';
import { JudgeWhatCard } from './JudgeWhat';
import {
  type Bar, barOf, type Calibration, type CalibrationAnswer, choiceOrder, type CriterionMetrics, type DriftPoint, driftPoints,
  fewestLabels, fmtKappa, heldOutWords, type JudgeObject, type JudgeOverview, type JudgeSpec, kappaWords, labelsLine, type RubricObject,
  type RubricSpec, versionStatuses, type VersionStatus, weakestCriterion,
} from './judges';

// The list reads at most this many calibrations at once; a row past it says its status was not read.
const MAX_READS = 50;
// A judge's length bias is flagged above this difference.
const LENGTH_FLAG = 0.2;

const calPath = (name: string) => `/admin/v1/eval/judges/${encodeURIComponent(name)}/calibration`;
const overviewPath = (name: string) => `/admin/v1/eval/judges/${encodeURIComponent(name)}`;
const rubricPath = (name: string) => `/admin/v1/objects/rubric/${encodeURIComponent(name)}`;
// A share the calibration has not is nothing: the table draws its dash.
const pct = (n: number | null | undefined) => (n === null || n === undefined ? undefined : percent(n));
const plural = (n: number, one: string) => `${count(n)} ${n === 1 ? one : `${one}s`}`;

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

// distance is the Against the bar cell, on one line: the bar a judge's own page leads with, its fewest held-out
// labels of the labels the rubric's bar asks, with the number beside it, then the server's reason in the secondary
// tone, said here once (the status mark holds the state's color). The agreement the bar checks, the lowest likely
// agreement of the weakest criterion, is on hover with the labels in words, and on the judge's page. A judge past
// the bar has a full bar. With no calibration there is no bar to draw: the cell is the reason alone, or nothing, and
// the table then draws its dash. A phone's row says the reason in its Status line (wordColumn), so not here again.
function distance(a: CalibrationAnswer | null | undefined, rubric?: RubricSpec | null): ReactNode {
  if (!a) return undefined;
  const why = a.reason ? <span className="muted jg-why hide-phone" title={a.reason}>{a.reason}</span> : undefined;
  const fewest = a.calibration ? fewestLabels(a.calibration) : null;
  if (!a.calibration || fewest === null) return why && <span className="jg-dist">{why}</span>;
  const bar = barOf(rubric);
  const weakest = weakestCriterion(a.calibration);
  const need = a.min_labels ?? bar.min_labels;
  const held = heldOutWords(fewest, need);
  const agreement = weakest ? `. ${kappaWords(weakest.kappa, weakest.kappa_lower, a.min_kappa ?? bar.min_kappa)}` : '';
  return (
    <span className="jg-dist">
      <span className="jg-track jg-lb" role="progressbar" aria-label="Held-out labels" aria-valuemin={0} aria-valuemax={need}
        aria-valuenow={Math.min(fewest, need)} aria-valuetext={held}>
        <i className="jg-fill" style={{ width: `${(need > 0 ? Math.min(1, fewest / need) : 1) * 100}%` }} />
      </span>
      <span className="jg-n" title={`${held}${agreement}`}>{`${count(fewest)} of ${count(need)} labels`}</span>
      {why}
    </span>
  );
}

// KIND_WORDS are a judge's kinds as a person reads them, in sentence case, as every list writes a kind.
const KIND_WORDS: Record<string, string> = { classify: 'Classify', pairwise: 'Pairwise' };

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
        // The kit's mark and word for the status (ui/status.ts), then the server's reason.
        return <StatusMark value={a.status} label={a.reason ? `${statusOf(a.status).word}: ${a.reason}` : undefined} />;
      },
    },
    {
      // The name is the row's link (rowHref), with its version after it and nothing else on its line: the server's
      // reason is with the bar it explains (distance). A phone has no tooltip and little room: its row says the
      // status in words on its second line (wordColumn).
      key: 'judge', header: 'Judge', hideable: false, maxWidth: '520px', cell: (j) => j.name,
      after: (j) => <span className="muted jg-v">v{j.version}</span>,
    },
    { key: 'kind', header: 'Kind', phone: 'hide', cell: (j) => <span className="muted">{lookup(KIND_WORDS, j.spec.kind) ?? j.spec.kind}</span> },
    // A judge that names no model, panel or runner has nothing here: null, so the table draws its dash.
    // The column holds what the judge runs on (a model, a panel's models or a runner), as its page's "Runs on" says.
    { key: 'runs', header: 'Runs on', phone: 'line', phoneLabel: true, cell: (j) => (j.spec.runner || j.spec.model || j.spec.panel?.length ? <span className="jg-runs"><Runs spec={j.spec} /></span> : null) },
    // The kit's tag, as every reference to another object is drawn: a link to the rubric's page. A rubric is often
    // named as its judge; the tag's icon and its column say which of the two a name is.
    { key: 'rubric', header: 'Rubric', phone: 'hide', cell: (j) => <EntityLink kind="label" name={j.spec.rubric} variant="tag" /> },
    { key: 'dist', header: 'Against the bar', phone: 'line', phoneLabel: true, cell: (j) => distance(read(j), details?.rubrics.get(j.spec.rubric)) },
  ];
}

// wordColumn is the status in words, with the server's reason: a phone card's values start with it, since a phone has
// no tooltip to read the status mark with. It is no column of the wide table and not in the columns menu.
function wordColumn(order: Map<string, number>, details?: Details): Column<JudgeObject> {
  return {
    key: 'word', header: 'Status', phone: 'line', phoneLabel: true, hideable: false,
    cell: (j) => {
      const a = answerOf(j, order.get(j.name) ?? MAX_READS, details);
      if (a === undefined) return null;
      if (a === null) return <span className="muted">Status not read</span>;
      return <span className="jg-word">{a.reason ? `${statusOf(a.status).word}: ${a.reason}` : statusOf(a.status).word}</span>;
    },
  };
}

const STATUSES = ['uncalibrated', 'advisory', 'gate'];
// A status in the filter reads as it does beside its mark: "Not trusted yet" for advisory.
const STATUS_WORDS = Object.fromEntries(STATUSES.map((s) => [s, statusOf(s).word]));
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
    { key: 'status', label: 'Status', values: STATUSES, words: STATUS_WORDS, first: 'advisory', get: (j) => details?.cals.get(j.name)?.status },
    { key: 'kind', label: 'Kind', values: Object.keys(KIND_WORDS), words: KIND_WORDS, get: (j) => j.spec.kind },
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
  // On a phone the status in words follows the name, whatever columns the person keeps.
  const phone = usePhone();
  const shown = useMemo(() => {
    if (!phone) return cols.columns;
    const at = cols.columns.findIndex((c) => c.key === 'judge') + 1;
    return [...cols.columns.slice(0, at), wordColumn(order, details), ...cols.columns.slice(at)];
  }, [phone, cols.columns, order, details]);
  const [density, setDensity] = useDensity('judges');
  // With no judge at all the page is its empty state, whatever filter the address holds: New judge sits there,
  // and there is nothing to search.
  const none = !!judges && judges.length === 0;
  return (
    <>
      <SectionHeader tab="judges" counts={{ judges: judges?.length }} actions={none ? undefined : <NewJudgeButton header />} />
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
            : 'A judge grades answers with a rubric. A person with the change role creates one here.',
          // NewJudgeButton draws its editor beside its button, so here inside the empty state (a sheet has no
          // portal): .jg-new gives the editor back the page's alignment and text colour.
          action: mayCreate ? <span className="jg-new"><NewJudgeButton /></span> : undefined,
        }}>
        {/* A judge is worked on (edited, calibrated), so its row opens its page, as an experiment's and a dataset's do. */}
        <DataTable label="Judges" rows={tools.rows} columns={shown} rowKey={(j) => j.name} rowHref={(j) => href('judges', j.name)} stickyHeader
          density={density} selected={changer ? sel.selected : undefined} onSelect={changer ? sel.onSelect : undefined} />
      </ListBody>
      {/* The bar of the ticked judges is docked under the list (dock "foot"), and stays while the rows scroll. */}
      {changer && bulk.bar}
      {bulk.drawer}
    </>
  );
}

// ---- one judge ----

// The judge page's tables are the kit's table in a card, as Recent verdicts is: a phone row is the name and one
// value, then the other values under their columns' names.

function Versions({ answer }: { answer: CalibrationAnswer }) {
  const columns: Column<VersionStatus>[] = [
    { key: 'version', header: 'Version', mono: true, cell: (v) => `v${v.version}` },
    { key: 'status', header: 'Status', phone: 'line', phoneLabel: false, cell: (v) => <StatusMark value={v.status} word /> },
    { key: 'reason', header: 'Why', phone: 'line', phoneLabel: false, cell: (v) => (v.reason ? <span className="muted">{v.reason}</span> : null) },
    {
      key: 'calibrated', header: 'Calibrated', align: 'right', phone: 'end',
      cell: (v) => (v.calibrated ? dateShort(v.calibrated) : <span className="muted">Never</span>),
    },
  ];
  const versions = versionStatuses(answer);
  if (!versions.length) return null;
  return (
    <Card>
      <CardHeader title="Versions" />
      <DataTable label="Versions" rows={versions} columns={columns} rowKey={(v) => String(v.version)} />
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
      aria-label={known ? `Interval ${fmtKappa(lo)} to ${fmtKappa(hi)} on −1 to 1, the bar at ${fmtKappa(bar.min_kappa)}` : `No interval, the bar at ${fmtKappa(bar.min_kappa)}`}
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

// Confusion is one criterion's confusion matrix as a table: a row per choice people gave, a column per choice the
// judge gave, with the count where both agree marked, then the choice's precision and recall. A count the
// calibration has not is the table's dash.
function Confusion({ m, rubric }: { m: CriterionMetrics; rubric?: RubricSpec }) {
  const order = choiceOrder(m, rubric?.criteria.find((r) => r.name === m.criterion)?.choices.map((c) => c.key));
  const codes = Object.entries(m.codes ?? {});
  type Row = (typeof order)[number];
  const columns: Column<Row>[] = [
    { key: 'people', header: 'People said', mono: true, cell: (row) => row.key },
    ...order.map((col): Column<Row> => ({
      key: `judge:${col.key}`, header: col.key, label: `Judge said ${col.key}`, group: 'Judge said', align: 'right', phone: 'line', phoneLabel: true,
      cell: (row) => {
        const n = m.confusion[row.at]?.[col.at];
        if (n === undefined || n === null) return null;
        return row.key === col.key
          ? <span className="jg-agree" title="The judge and people agree"><i className="jg-adot" aria-hidden="true" />{count(n)}</span>
          : count(n);
      },
    })),
    { key: 'precision', header: 'Precision', align: 'right', phone: 'line', phoneLabel: true, cell: (row) => pct(lookup(m.precision, row.key)) },
    { key: 'recall', header: 'Recall', align: 'right', phone: 'line', phoneLabel: true, cell: (row) => pct(lookup(m.recall, row.key)) },
  ];
  return (
    <Card>
      <CardHeader title="Confusion matrix">
        <span className="mono muted">{m.criterion}</span>
      </CardHeader>
      <DataTable label={`Confusion matrix of ${m.criterion}`} rows={order} columns={columns} rowKey={(row) => row.key} />
      {codes.length > 0 && (
        <div className="jg-codes">
          <span className="muted">Agreement on codes</span>
          {codes.map(([code, v]) => (
            <span key={code} className="jg-code">
              <span className="mono">{code}</span>
              <span>{pct(v) ?? NONE}</span>
            </span>
          ))}
        </div>
      )}
    </Card>
  );
}

// A bias check: what it is, what it measures, its number and what the number means.
interface BiasCheck { label: string; hint: string; value?: string; status?: { tone: 'ok' | 'warn' | 'none'; text: string } }

const NOT_COMPUTED = { tone: 'none', text: 'not computed' } as const;

const CHECK_COLUMNS: Column<BiasCheck>[] = [
  { key: 'check', header: 'Check', cut: false, cell: (k) => k.label },
  { key: 'hint', header: 'What it measures', phone: 'line', phoneLabel: false, cell: (k) => <span className="muted jg-hint">{k.hint}</span> },
  { key: 'value', header: 'Value', align: 'right', phone: 'line', phoneLabel: true, cell: (k) => k.value },
  { key: 'status', header: 'Result', phone: 'end', cell: (k) => k.status && <StatusMark tone={k.status.tone} word={k.status.text} /> },
];

function Bias({ c, kind }: { c: Calibration; kind: string }) {
  const b = c.metrics.bias;
  const diff = b?.length_corr_diff;
  const family = b?.same_family;
  const flips = b?.flip_rate;
  const checks: BiasCheck[] = [
    {
      label: 'Length bias',
      hint: "How much more the judge's score follows output length than the people's does",
      value: diff === null || diff === undefined ? undefined : fmtKappa(diff),
      status: diff === null || diff === undefined ? NOT_COMPUTED : diff > LENGTH_FLAG ? { tone: 'warn', text: 'flagged' } : { tone: 'ok', text: `within ${LENGTH_FLAG}` },
    },
    {
      label: 'Same model family as the candidate',
      hint: 'A judge may favor outputs of its own family',
      status: family === null || family === undefined ? NOT_COMPUTED : family ? { tone: 'warn', text: 'yes' } : { tone: 'ok', text: 'no' },
    },
    ...(kind === 'pairwise' ? [{
      label: 'Position flips',
      hint: 'The share of pairs whose answer changed when the two outputs swapped places',
      value: flips === null || flips === undefined ? undefined : percent(flips),
      status: flips === null || flips === undefined ? NOT_COMPUTED : undefined,
    }] : []),
  ];
  return (
    <Card>
      <CardHeader title="Bias checks" />
      <DataTable label="Bias checks" rows={checks} columns={CHECK_COLUMNS} rowKey={(k) => k.label} />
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
              Krippendorff's alpha <b className="jg-num">{fmtKappa(alpha)}</b> on <b>{`${count(items)} ${items === 1 ? 'item' : 'items'}`}</b> two people labelled.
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

// Drift is the lowest likely agreement of each calibration of the newest version, oldest left, as the kit's line
// chart in its card: the bar is the chart's threshold line, a calibration its point, read by pointer, touch or
// keys, with the hidden table of the values a screen reader gets. Two calibrations made at one instant are two
// points: a bucket is the calibration's time and its place.
function Drift({ points, bar }: { points: DriftPoint[]; bar: Bar }) {
  if (!points.length) return null;
  const when = (bucket: string) => dateShort(points[Number(bucket)].at);
  return (
    <ChartCard title="Drift" subtitle="Lowest likely agreement per calibration">
      <LineChart
        label={`Lowest likely agreement of ${plural(points.length, 'calibration')}, the bar at ${fmtKappa(bar.min_kappa)}`}
        series={[{ key: 'lower', label: 'Lowest likely agreement', points: points.map((p) => p.lower) }]}
        buckets={points.map((_, i) => String(i))}
        format={fmtKappa} tick={when} when={(b) => `${when(b)}, ${utcTime(points[Number(b)].at, false)} UTC`}
        threshold={{ value: bar.min_kappa, label: `bar ${fmtKappa(bar.min_kappa)}` }}
        height={168} legend={false} />
      {points.length === 1 && <p className="jg-p muted jg-one">One calibration so far</p>}
    </ChartCard>
  );
}

const CALIBRATE_DOCS = {
  label: 'How calibration works', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/evals.md#calibrate', newTab: true,
};

// NotCalibrated stands in for the numbers while the judge has no calibration: why, and the next step. Where one can
// start, a session that may change judges gets Calibrate here too: slot is given the element the header's own button
// draws its second in, so the two are one calibration. With nothing labelled yet, or for one who may only read, the
// step is to label. A runner judge gets its editor, where a model or a panel is picked; one that compares two answers
// has no step, because the server calibrates none, and links the docs.
function NotCalibrated({ overview, onChanged, slot }: { overview: JudgeOverview; onChanged(): void; slot(el: HTMLElement | null): void }) {
  const { what } = overview;
  const mayCalibrate = can(useSession(), 'change');
  return (
    <Card>
      <CardHeader title="Calibration" />
      {what.runner ? (
        // The editor is drawn beside its button (Panel has no portal): .jg-new, as on the list's empty state.
        <EmptyState icon="scale" title="Not run" link={CALIBRATE_DOCS}
          action={mayCalibrate && <span className="jg-new"><EditJudgeButton name={overview.judge} onSaved={onChanged} /></span>}>
          This version runs no runner judge: a run or calibration that uses it is refused.{' '}
          {mayCalibrate ? 'Pick a model or a panel with Edit to calibrate it.' : (
            <>Name a <code className="mono">model</code> or a <code className="mono">panel</code> to calibrate it.</>
          )}
        </EmptyState>
      ) : what.kind === 'pairwise' ? (
        <EmptyState icon="scale" title="No numbers" link={CALIBRATE_DOCS}>
          A judge that compares two answers is not calibrated yet, so it has no numbers to show.
        </EmptyState>
      ) : (
        <EmptyState icon="scale" title="Not calibrated yet"
          action={mayCalibrate && calibratable(overview) ? <span ref={slot} /> : <Button href={href('labels', what.rubric)}>Label answers</Button>}>
          Label outputs in <a className="link" href={href('labels', what.rubric)}>Label queues</a>, then{' '}
          {mayCalibrate ? (
            'calibrate it against them.'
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
  // runs is where the lead card draws the line about a calibration run, which the header's Calibrate starts.
  const [runs, setRuns] = useState<HTMLElement | null>(null);
  // again is where the header's Calibrate draws its second button, in the empty state under The numbers.
  const [again, setAgain] = useState<HTMLElement | null>(null);
  // Every state sits in the scroll content, as the other pages', so a missing judge or an error
  // shows at the top.
  let body;
  if (error instanceof ApiError && error.status === 404) {
    body = <EmptyState gone icon="scale" title={`No judge named ${name}`} action={<Button href={href('judges')}>All judges</Button>} />;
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
        <JudgeTrustCard overview={o} onChanged={reload} steps={false} runSlot={setRuns} />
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
          <NotCalibrated overview={o} onChanged={reload} slot={setAgain} />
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
        // The kit's header: the name, its version as the outlined chip, then its state; the actions with the
        // outline buttons first and the page's one filled button, the next step, last.
        status={o && !error && (
          <span className="jg-hst">
            <Chip size="sm" outline title={`Version ${count(o.version)}`}>v{o.version}</Chip>
            <StatusMark value={o.trust.status} word />
          </span>
        )}
        actions={o && !error && (
          <>
            <EditJudgeButton name={name} onSaved={reload} />
            <JudgeSteps overview={o} onChanged={reload} size="sm" runInto={runs} alsoInto={again} />
          </>
        )}
      />
      <div className="scroll">
        <div className="content jg-stack">{body}</div>
      </div>
    </>
  );
}
