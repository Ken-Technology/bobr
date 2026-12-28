// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// JudgeRecentVerdicts lists the newest verdicts the judge's current version gave across every run
// (GET /admin/v1/eval/judges/{name}/verdicts): the case, with the candidate it judged (when there are several) and
// its run on one line under it, when, the first line of the answer it judged, its choice as a pill and its reason,
// newest first, a page at a time. Show verdicts picks one choice of a one-question rubric, or the verdicts it could
// not score, among those read so far. On a phone the case is each card's title, with the time beside it. While the
// version is not trusted, a line says its verdicts are shown and not counted. A held-out verdict this key may not
// see is left out, and a line says how many.
import { type ReactElement, type ReactNode, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { ago, count, decimal, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Button, Card, CardHeader, EmptyState, ErrorState, Pill, Segmented, Status } from '../../ui/kit';
import type { JudgeOverview } from './judges';
import '../../styles/entity.css';
import './judge-verdicts.css';

// VerdictsAnswer is the route's answer: the name JudgeVerdicts would read as this file's component.
type VerdictsAnswer = components['schemas']['JudgeVerdicts'];
type Verdict = components['schemas']['JudgeVerdict'];
// Row is a verdict with its place in the loaded list, which is its key: a verdict has no id of its own.
type Row = { n: number; v: Verdict };

// LIMIT is how many verdicts a page reads.
export const LIMIT = 10;

export const NOT_COUNTED = 'Shown and not counted: this version is not trusted yet.';

const TITLE = 'Recent verdicts';

// choiceWords is what the judge chose: its choice, else its value, else why it gave none.
export function choiceWords(v: Verdict): string {
  if (v.state === 'grader_error') return 'Could not score';
  if (v.state === 'unscored') return 'Not scored';
  if (v.choice) return v.choice;
  return v.value === undefined ? '' : decimal(v.value);
}

// leftOutLine says how many held-out verdicts the table leaves out.
export function leftOutLine(n: number): string {
  return `${count(n)} held-out ${n === 1 ? 'verdict is' : 'verdicts are'} left out: your key may not see held-out answers.`;
}

// caseHref opens a case of a run on the run's page, expanded in place.
export function caseHref(run: string, caseId: string): string {
  return `${href('evals', 'runs', run)}?case=${encodeURIComponent(caseId)}`;
}

// hiddenHeldOut is a held-out verdict this key may not see: the server sent it with no case and no call.
const hiddenHeldOut = (v: Verdict) => Boolean(v.held_out) && !v.case && !v.call;

// where links the verdict's case, with the candidate it judged when the list holds several (cand) and its run on
// one line under it; or its call; or its run alone. The run is the run's record tag, as the case over it is.
function where(v: Verdict, cand: boolean): ReactNode {
  const run = v.run && <EntityLink kind="run" name={v.run} variant="tag" />;
  if (v.run && v.case) {
    return (
      <span className="jgv-where">
        <span className="jgv-case">
          <EntityLink kind="run" name={v.run} href={caseHref(v.run, v.case)} variant="tag">{v.case}</EntityLink>
          {v.held_out && <Pill tone="neutral">held out</Pill>}
        </span>
        <span className="jgv-run">
          {cand && v.candidate && <><span className="mono jgv-cand">{v.candidate}</span>{' · '}</>}
          {run}
        </span>
      </span>
    );
  }
  if (v.call) return <a className="ent mono" href={href('calls', v.call)}>{v.call}</a>;
  return run || '';
}

// choice is the judge's choice, a pill as What it judges draws the rubric's choices, named by its question in mono
// when the rubric asks more than one.
function choice(v: Verdict, manyQuestions: boolean): ReactNode {
  const words = choiceWords(v);
  if (!words) return '';
  const shown = v.state === 'grader_error'
    ? <Status tone="warn">{words}</Status>
    : v.state === 'scored' && v.choice ? <Pill>{words}</Pill>
    : <span className={v.state === 'scored' ? 'jgv-v' : 'muted'}>{words}</span>;
  if (!manyQuestions || !v.criterion) return shown;
  return (
    <span className="jgv-choice">
      <span className="mono jgv-q">{v.criterion}</span>
      {shown}
    </span>
  );
}

// columns lead with the case, the phone card's title, and put the time beside it there.
function columns(manyQuestions: boolean, manyCandidates: boolean): Column<Row>[] {
  return [
    { key: 'where', header: 'Case', cell: ({ v }) => where(v, manyCandidates) },
    {
      key: 'at', header: 'When', width: '96px', phoneAside: true,
      cell: ({ v }) => <span className="jgv-at" title={`${utcStamp(v.at)} UTC`}>{ago(v.at)}</span>,
    },
    { key: 'answer', header: 'Answer', width: '34%', cell: ({ v }) => (v.answer ? <span className="jgv-ex" title={v.answer}>{v.answer}</span> : '') },
    { key: 'choice', header: 'Choice', cell: ({ v }) => choice(v, manyQuestions) },
    { key: 'why', header: 'Why', width: '28%', cell: ({ v }) => (v.reason ? <span className="jgv-why">{v.reason}</span> : '') },
  ];
}

// Show is the filter above the table: every verdict, one choice of a one-question rubric, or those the judge could
// not score. The route has no filter, so it reads the verdicts loaded so far.
type Show = 'all' | 'error' | `choice:${string}`;
const shows = (v: Verdict, show: Show) =>
  show === 'all' || (show === 'error' ? v.state === 'grader_error' : v.state === 'scored' && `choice:${v.choice}` === show);

export function JudgeRecentVerdicts({ overview }: { overview: JudgeOverview }): ReactElement | null {
  // A new judge, version or calibration starts the pages again.
  const key = `${overview.judge}/${overview.version}/${overview.trust.calibrated_at ?? ''}`;
  return <Verdicts key={key} overview={overview} />;
}

function Verdicts({ overview }: { overview: JudgeOverview }): ReactElement | null {
  const path = `/admin/v1/eval/judges/${encodeURIComponent(overview.judge)}/verdicts`;
  const query = { version: overview.version, limit: LIMIT };
  const first = useApi<VerdictsAnswer>(path, query);
  // older holds the pages "Load more" added, and the cursor after the last of them.
  const [older, setOlder] = useState<{ verdicts: Verdict[]; next?: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [moreError, setMoreError] = useState<unknown>(null);
  const [show, setShow] = useState<Show>('all');
  // The title is the card's header, as the page's other sections have theirs.
  const heading = <CardHeader title={TITLE} />;

  if (first.error) {
    return (
      <Card>
        {heading}
        <ErrorState error={first.error} onRetry={first.reload} />
      </Card>
    );
  }
  if (!first.data) return null;
  const next = older ? older.next : first.data.next_cursor;
  const all = [...first.data.verdicts, ...(older?.verdicts ?? [])];
  if (all.length === 0) {
    return (
      <Card>
        {heading}
        <EmptyState className="sm" icon="eval" title="No verdicts yet" action={<Button size="sm" href={href('evals')}>Open eval runs</Button>}>
          This version has judged no answer yet: its verdicts show here after an eval run that uses it.
        </EmptyState>
      </Card>
    );
  }

  const more = async () => {
    if (!next) return;
    setBusy(true);
    try {
      const page = await api.get<VerdictsAnswer>(path, { ...query, cursor: next });
      setOlder((o) => ({ verdicts: [...(o?.verdicts ?? []), ...page.verdicts], next: page.next_cursor }));
      setMoreError(null);
    } catch (e) {
      setMoreError(e);
    } finally {
      setBusy(false);
    }
  };

  const hidden = all.filter(hiddenHeldOut).length;
  const rows: Row[] = all.map((v, n) => ({ n, v })).filter((r) => !hiddenHeldOut(r.v));
  const manyCandidates = new Set(rows.map((r) => r.v.candidate).filter(Boolean)).size > 1;
  const criteria = overview.what.criteria;
  const options: { value: Show; label: string }[] = [
    { value: 'all', label: 'All' },
    ...(criteria.length === 1 ? criteria[0].choices.map((c) => ({ value: `choice:${c.key}` as Show, label: c.key })) : []),
    { value: 'error', label: 'Could not score' },
  ];
  const listed = rows.filter((r) => shows(r.v, show));
  // A filter reads only the verdicts read so far: it says so while older ones can be read.
  const readMore = next ? ' Load more reads older ones.' : '';
  const none = (rows.length === 1 ? 'The one verdict read so far is not one of these.' : `None of the ${count(rows.length)} verdicts read so far.`) + readMore;
  const some = `${count(listed.length)} of the ${count(rows.length)} verdicts read so far.${readMore}`;
  return (
    <Card className="jgv">
      {heading}
      {!overview.trust.counts && <p className="jgv-p">{NOT_COUNTED}</p>}
      {rows.length > 0 && (
        <div className="jgv-filter"><Segmented<Show> label="Show verdicts" value={show} onChange={setShow} options={options} /></div>
      )}
      {listed.length > 0 && (
        <DataTable label={TITLE} rows={listed} rowKey={(r) => String(r.n)} columns={columns(criteria.length > 1, manyCandidates)} />
      )}
      {rows.length > 0 && listed.length === 0 && <p className="jgv-p muted">{none}</p>}
      {show !== 'all' && next && listed.length > 0 && <p className="jgv-p muted">{some}</p>}
      {hidden > 0 && <p className="jgv-p muted">{leftOutLine(hidden)}</p>}
      {next && (
        <div className="jgv-more">
          <Button size="sm" held={busy} onClick={() => void more()}>{busy ? 'Loading' : 'Load more'}</Button>
          {moreError !== null && (
            <span className="jgv-err" role="alert">{moreError instanceof ApiError ? moreError.message : 'Something went wrong.'}</span>
          )}
        </div>
      )}
    </Card>
  );
}
