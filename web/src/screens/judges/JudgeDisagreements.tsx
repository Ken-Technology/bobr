// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// JudgeDisagreements lists where the judge chose differently from people on its newest calibration
// (GET /admin/v1/eval/judges/{name}/disagreements): the answer it judged and what was asked, what people
// chose, what it chose and its reason, and a link to the case on the calibration run. Lines above and under
// the table say how many answers were compared and agreed, and what is left out. It is one card with its title in
// the card's header, as the page's other sections have theirs. It draws nothing while it reads and for a judge
// never calibrated.
import { type ReactElement, useEffect } from 'react';
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Card, CardHeader, ErrorState, Pill } from '../../ui/kit';
import type { JudgeOverview } from './judges';
import './judge-disagreements.css';

// DisagreementsAnswer is the route's answer: the component already holds the name JudgeDisagreements.
type DisagreementsAnswer = components['schemas']['JudgeDisagreements'];
type Disagreement = components['schemas']['Disagreement'];

// LIMIT is how many disagreements the page lists.
export const LIMIT = 10;

const TITLE = 'Where it disagreed with people';
// ID is the card's id: the run page's link opens the judge's page scrolled to it.
const ID = 'disagreements';

// labelled is "22 labelled answers", "1 labelled answer".
const labelled = (n: number) => `${count(n)} labelled ${n === 1 ? 'answer' : 'answers'}`;

// countsLine ties the answers compared to the trust card's held-out count, for one calibration of a one-question
// rubric: the held-out part of what was compared is the trust card's labels, the rest is dev. Undefined when the
// numbers do not fit together.
function countsLine(d: DisagreementsAnswer, t: JudgeOverview['trust']): string | undefined {
  const dev = d.compared - t.labels;
  const missed = d.compared - d.agreed;
  const heldMissed = t.labels - t.agreed;
  const devMissed = missed - heldMissed;
  if (!d.run || d.run !== t.run || dev < 0 || missed <= 0 || heldMissed < 0 || devMissed < 0) return undefined;
  const first = `On the ${count(d.compared)} ${d.compared === 1 ? 'answer' : 'answers'} people labelled (${count(t.labels)} held out, ${count(dev)} dev), it agreed on ${count(d.agreed)}.`;
  if (heldMissed === 0) {
    return `${first} ${missed === 1 ? 'The one it missed is a dev answer, so it does not count against trust.' : `The ${count(missed)} it missed are dev answers, so they do not count against trust.`}`;
  }
  if (devMissed === 0) {
    return `${first} ${missed === 1 ? 'The one it missed is held out, so it counts against trust.' : `The ${count(missed)} it missed are held out, so they count against trust.`}`;
  }
  const held = heldMissed === 1 ? '1 is held out and counts' : `${count(heldMissed)} are held out and count`;
  const devs = devMissed === 1 ? '1 is a dev answer' : `${count(devMissed)} are dev answers`;
  return `${first} Of the ${count(missed)} it missed, ${held} against trust, and ${devs}.`;
}

// disagreementLines are the lines above the table: how the answers compared relate to the trust card (or that it
// agreed on all of them), then, when the calibration read measured another version than the page shows, a note
// that says so. With no trust, several questions or numbers that do not fit, the first line says how many were
// compared and agreed: compared counts both splits, the trust card above counts held-out answers only.
export function disagreementLines(d: DisagreementsAnswer, version: number, trust?: JudgeOverview['trust'], questions = 1): string[] {
  const all = d.compared > 0 && d.agreed === d.compared;
  const tied = !all && trust && questions <= 1 && d.version === version ? countsLine(d, trust) : undefined;
  const out = [all
    ? 'It agreed with people on every labelled answer, dev and held out.'
    : tied ?? `Compared on ${labelled(d.compared)}, dev and held out, it agreed on ${count(d.agreed)}.`];
  if (d.version !== version) {
    out.push(`These are from version ${d.version}, its newest calibration: version ${version} has not been calibrated yet.`);
  }
  return out;
}

// leftOutLines are the lines under the table: held-out disagreements this caller may not see, then
// disagreements past the page's limit.
export function leftOutLines(d: DisagreementsAnswer): string[] {
  const out: string[] = [];
  if (d.hidden > 0) {
    out.push(`${count(d.hidden)} more held-out ${d.hidden === 1 ? 'answer is' : 'answers are'} left out: your key may not see held-out answers.`);
  }
  const more = d.compared - d.agreed - d.hidden - d.examples.length;
  if (more > 0) out.push(`${count(more)} more ${more === 1 ? 'disagreement is' : 'disagreements are'} not listed.`);
  return out;
}

// caseHref opens a case of a run on the run's page, its case panel open.
export function caseHref(run: string, caseId: string): string {
  return `${href('evals', 'runs', run)}?case=${encodeURIComponent(caseId)}`;
}

// columns are the table's: a Question column only when the rubric has several, so each row says which one
// it is about.
function columns(run: string, manyQuestions: boolean): Column<Disagreement>[] {
  const cols: Column<Disagreement>[] = [
    {
      key: 'answer', header: 'Answer', width: '34%',
      cell: (d) => (
        <span className="jdg-cell">
          <span className="jdg-ex" title={d.answer || undefined}>{d.answer || 'No answer was recorded'}</span>
          {d.input && <span className="jdg-ask">{`Asked: ${d.input}`}</span>}
        </span>
      ),
    },
    { key: 'people', header: 'People said', cell: (d) => <span className="jdg-v">{d.people_choice}</span> },
    // The judge's choice as the people's beside it: every row of this table is a disagreement, so no mark says so
    // again, and a red cross never stands beside a "yes".
    { key: 'judge', header: 'Judge said', cell: (d) => <span className="jdg-v">{d.judge_choice}</span> },
    { key: 'why', header: 'Why', width: '30%', cell: (d) => (d.reason ? <span className="jdg-why">{d.reason}</span> : '') },
    {
      key: 'case', header: 'Case',
      cell: (d) => (
        <span className="jdg-case">
          {/* The kit's tag of a linked record: it opens the calibration run at this case. */}
          <EntityLink kind="run" name={run} href={caseHref(run, d.case)} variant="tag">{d.case}</EntityLink>
          {d.split === 'holdout' && <Pill tone="neutral">held out</Pill>}
        </span>
      ),
    },
  ];
  if (manyQuestions) cols.splice(1, 0, { key: 'criterion', header: 'Question', mono: true, cell: (d) => d.criterion });
  return cols;
}

export function JudgeDisagreements({ overview, focus = false }: { overview: JudgeOverview; focus?: boolean }): ReactElement | null {
  const path = `/admin/v1/eval/judges/${encodeURIComponent(overview.judge)}/disagreements`;
  const { data, error, reload } = useApi<DisagreementsAnswer>(path, { limit: LIMIT });
  // focus scrolls the card into view once it has drawn: the run page's "See where it disagreed with people" opens here.
  const drawn = Boolean(data?.run) || Boolean(error);
  useEffect(() => {
    if (focus && drawn) document.getElementById(ID)?.scrollIntoView?.({ block: 'start' });
  }, [focus, drawn]);
  if (error) {
    return (
      <Card id={ID}>
        <CardHeader title={TITLE} />
        <ErrorState error={error} onRetry={reload} />
      </Card>
    );
  }
  // Still reading, or never calibrated: nothing to show.
  if (!data?.run) return null;
  const run = data.run;
  return (
    <Card className="jdg" id={ID}>
      <CardHeader title={TITLE} />
      {disagreementLines(data, overview.version, overview.trust, overview.what.criteria.length).map((l) => <p key={l} className="jdg-p">{l}</p>)}
      {data.examples.length > 0 && (
        <DataTable
          label={TITLE}
          rows={data.examples}
          rowKey={(d) => `${d.case}/${d.criterion}`}
          columns={columns(run, overview.what.criteria.length > 1)}
        />
      )}
      {leftOutLines(data).map((l) => <p key={l} className="jdg-p muted">{l}</p>)}
    </Card>
  );
}
