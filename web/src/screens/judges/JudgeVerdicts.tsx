// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// JudgeRecentVerdicts lists the newest verdicts the judge's current version gave across every run
// (GET /admin/v1/eval/judges/{name}/verdicts): the case on its run (with the candidate it judged when there are
// several), when, the first line of the answer it judged, its choice and its reason, newest first, a page at a time.
// On a phone the case is each card's title, with the time beside it. While the version is not trusted, a
// line says its verdicts are shown and not counted. A held-out verdict this key may not see is left out,
// and a line says how many.
import { type ReactElement, type ReactNode, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { ago, count, decimal, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { Button, Card, ErrorState, Pill, Status } from '../../ui/kit';
import type { JudgeOverview } from './judges';
import '../../styles/entity.css';
import './judge-verdicts.css';

// VerdictsAnswer is the route's answer: the name JudgeVerdicts would read as this file's component.
type VerdictsAnswer = components['schemas']['JudgeVerdicts'];
type Verdict = components['schemas']['JudgeVerdict'];
// Row is a verdict with its place in the loaded list, which is its key: a verdict has no id of its own.
type Row = { n: number; v: Verdict };

// LIMIT is how many verdicts a page reads.
export const LIMIT = 20;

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

// where links the verdict's case, with the candidate it judged under it when the list holds several (cand), then
// its run; or its call; or its run alone.
function where(v: Verdict, cand: boolean): ReactNode {
  const run = v.run && <a className="ent mono" href={href('evals', 'runs', v.run)}>{v.run}</a>;
  if (v.run && v.case) {
    return (
      <span className="jgv-where">
        <span className="jgv-case">
          <a className="ent mono" href={caseHref(v.run, v.case)}>{v.case}</a>
          {v.held_out && <Pill tone="neutral">held out</Pill>}
        </span>
        {cand && v.candidate && <span className="mono jgv-cand">{v.candidate}</span>}
        <span className="jgv-run">{run}</span>
      </span>
    );
  }
  if (v.call) return <a className="ent mono" href={href('calls', v.call)}>{v.call}</a>;
  return run || '';
}

// choice is the judge's choice, named by its question in mono when the rubric asks more than one.
function choice(v: Verdict, manyQuestions: boolean): ReactNode {
  const words = choiceWords(v);
  if (!words) return '';
  const shown = v.state === 'grader_error'
    ? <Status tone="warn">{words}</Status>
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

export function JudgeRecentVerdicts({ overview }: { overview: JudgeOverview }): ReactElement | null {
  // A new judge, version or calibration starts the pages again.
  const key = `${overview.judge}/${overview.version}/${overview.trust.calibrated_at ?? ''}`;
  return <Verdicts key={key} overview={overview} />;
}

function Verdicts({ overview }: { overview: JudgeOverview }): ReactElement | null {
  const path = `/admin/v1/eval/judges/${encodeURIComponent(overview.judge)}/verdicts`;
  const query = { version: overview.version, limit: LIMIT };
  const first = useApi<VerdictsAnswer>(path, query);
  // older holds the pages "Show more" added, and the cursor after the last of them.
  const [older, setOlder] = useState<{ verdicts: Verdict[]; next?: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [moreError, setMoreError] = useState<unknown>(null);
  const heading = <h2 className="jg-h2">{TITLE}</h2>;

  if (first.error) {
    return (
      <>
        {heading}
        <Card><ErrorState error={first.error} onRetry={first.reload} /></Card>
      </>
    );
  }
  if (!first.data) return null;
  const next = older ? older.next : first.data.next_cursor;
  const all = [...first.data.verdicts, ...(older?.verdicts ?? [])];
  if (all.length === 0) {
    return (
      <>
        {heading}
        <p className="jgv-none">No verdicts yet.</p>
      </>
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
  return (
    <>
      {heading}
      <Card className="jgv">
        {!overview.trust.counts && <p className="jgv-p">{NOT_COUNTED}</p>}
        {rows.length > 0 && (
          <DataTable label={TITLE} rows={rows} rowKey={(r) => String(r.n)} columns={columns(overview.what.criteria.length > 1, manyCandidates)} />
        )}
        {hidden > 0 && <p className="jgv-p muted">{leftOutLine(hidden)}</p>}
        {next && (
          <div className="jgv-more">
            <Button size="sm" held={busy} onClick={() => void more()}>{busy ? 'Loading' : 'Show more'}</Button>
            {moreError !== null && (
              <span className="jgv-err" role="alert">{moreError instanceof ApiError ? moreError.message : 'Something went wrong.'}</span>
            )}
          </div>
        )}
      </Card>
    </>
  );
}
