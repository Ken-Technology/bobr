// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a run tested, right after its result: the operation, the data, who started the run and what it cost,
// what each side ran, the checks on every case and the bar to pass. TestedCard is the card alone, which the
// start form's preview draws too. A run whose answer says nothing on it (none does since the server always sends
// it) shows only its imported-run line.
import { Fragment, type ReactElement, type ReactNode } from 'react';
import { ago, money, NONE } from '../../lib/format';
import { EntityLink } from '../../ui/EntityLink';
import { CardHeader, EmptyState, Pill } from '../../ui/kit';
import { barOf } from '../judges/judges';
import { type EvalRunDetail, importOf, recorded, type RunCheck, type RunSide, type RunTested as Tested } from './evals';
import { RunCost } from './RunState';
import {
  calibrationPassWords, casesWords, checkWords, NOT_RECORDED, passWords, ROLE_WORDS, type SideCell, type SideNote, sideNote, sideRows,
} from './tested';
import './run-tested.css';

function Fact({ label, children, className }: { label: string; children: ReactNode; className?: string }) {
  return <div className={className}><dt>{label}</dt><dd>{children}</dd></div>;
}

// Cell is one side's value in a row: each vendor a link, a model or prompt a link (with its hover card), any other
// name in mono with its whole value on hover, for the phone, where it is cut with an ellipsis.
function Cell({ c }: { c?: SideCell }) {
  if (!c) return <span className="faint">{NONE}</span>;
  let name: ReactNode;
  if (c.vendors) name = c.vendors.map((v, i) => <Fragment key={v}>{i > 0 && ', then '}<EntityLink kind="vendor" name={v} preview={false} /></Fragment>);
  else if (c.link) name = <EntityLink kind={c.link} name={c.value} title={c.value} />;
  else name = <span className={c.mono ? 'mono' : undefined} title={c.mono ? c.value : undefined}>{c.value}</span>;
  return (
    <span className="rt-val">
      {name}
      {c.version && <span className="rt-ver">{` ${c.version}`}</span>}
      {c.note && <small>{c.note}</small>}
    </span>
  );
}

function Note({ n }: { n: SideNote }): ReactElement {
  switch (n.kind) {
    case 'not_recorded':
      return <span className="muted">{NOT_RECORDED}</span>;
    case 'error':
      return <span className="rt-err">{`Could not be resolved when the run started: ${n.error}`}</span>;
    case 'recorded':
      return n.run
        ? <span>{'From recorded run '}<EntityLink kind="run" name={n.run} /></span>
        : <span>From the answers recorded on each case</span>;
    case 'runner':
      return <span>{'Runs '}<span className="mono">{n.runner}</span>{n.model && <>{' with '}<EntityLink kind="model" name={n.model} /></>}</span>;
  }
}

// Breakable is a candidate's name that wraps after each colon on a narrow screen ("variant:" then "concise"),
// not inside a word.
function Breakable({ name }: { name: string }) {
  const parts = name.split(':');
  return <>{parts.map((p, i) => <Fragment key={i}>{i > 0 && <wbr />}{i < parts.length - 1 ? `${p}:` : p}</Fragment>)}</>;
}

// Sides is "What each side ran": one column per side, headed by its role (when there are two or more) and its
// name; one row per fact a side set, marked with a grey "differs" pill when the sides that show facts disagree. A
// side that shows a note has one cell spanning the rows, and sides next to each other that were not recorded share
// one cell, so the table says it once. Each cell carries its side's name (data-side), which a phone, where the
// table becomes blocks, draws on the cell's left. With no row of facts there is no column of row labels either:
// the sides start at the card's left edge, under the heading.
function Sides({ sides }: { sides: RunSide[] }) {
  if (!sides.length) {
    return <EmptyState className="sm" icon="flask" title="No candidates">This run names no candidate, so there is no model or setting to show here.</EmptyState>;
  }
  const rows = sideRows(sides);
  const notes = sides.map(sideNote);
  const unrecorded = (j: number) => notes[j]?.kind === 'not_recorded';
  // span is how many sides the note cell that starts at side j covers: 0 for a side the cell before it covers.
  const span = (j: number): number => {
    if (!unrecorded(j)) return 1;
    if (unrecorded(j - 1)) return 0;
    let n = 1;
    while (unrecorded(j + n)) n++;
    return n;
  };
  // whose names the sides a note cell covers, for the phone's label.
  const whose = (j: number, n: number) => (n === 1 ? sides[j].candidate : n < sides.length ? sides.slice(j, j + n).map((s) => s.candidate).join(', ') : n === 2 ? 'Both sides' : 'All sides');
  return (
    <table className="rt-cmp" aria-label="What each side ran">
      <thead>
        <tr>
          {rows.length > 0 && <td />}
          {sides.map((s) => <th key={s.candidate} scope="col">{sides.length > 1 && ROLE_WORDS[s.role]}<b><Breakable name={s.candidate} /></b></th>)}
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <tr>
            {sides.map((s, j) => {
              const n = notes[j];
              const cols = span(j);
              if (cols === 0) return null;
              return <td key={s.candidate} data-side={whose(j, cols)} colSpan={cols > 1 ? cols : undefined} className="rt-note">{n ? <Note n={n} /> : <span className="faint">{NONE}</span>}</td>;
            })}
          </tr>
        ) : rows.map((row, i) => (
          <tr key={row.key} className={row.differs ? 'dif' : undefined}>
            <th scope="row">
              {row.label}
              {row.differs && <Pill tone="neutral" className="rt-dif">differs</Pill>}
            </th>
            {sides.map((s, j) => {
              const n = notes[j];
              const cols = span(j);
              if (n) return i === 0 && cols > 0 ? <td key={s.candidate} data-side={whose(j, cols)} rowSpan={rows.length} colSpan={cols > 1 ? cols : undefined} className="rt-note"><Note n={n} /></td> : null;
              return <td key={s.candidate} data-side={s.candidate}><Cell c={row.cells[j]} /></td>;
            })}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

// Checks is "Checks on every case": each check's sentence and kind, its name and what it does to a case, and
// for a judge check the judge and its models, with whether its scores count when status is set, then its
// questions when it has several. A run's page leaves status out: its Results by check says it. A run with no
// suite has none: the kit's small empty state, with no step, as the run is what it is.
function Checks({ checks, status }: { checks: RunCheck[]; status: boolean }) {
  if (!checks.length) return <EmptyState className="sm" icon="suite" title="No checks">This run has no suite, so no check scored its answers.</EmptyState>;
  return (
    <ul className="rt-checks" aria-label="Checks on every case">
      {checks.map((c) => {
        const w = checkWords(c);
        return (
          <li key={c.name}>
            <span>{w.says}</span>
            <Pill className="rt-kind">{w.kind}</Pill>
            <small className="rt-meta"><span className="mono">{c.name}</span>{w.notes.map((n) => <span key={n}>{n}</span>)}</small>
            {w.judge && (
              <small className="rt-judge">
                {'Judge '}<EntityLink kind="judge" name={w.judge.name} />
                {w.judge.version ? ` v${w.judge.version}` : ''}
                {w.judge.models.length > 0 && <>{' on '}{w.judge.models.map((m, i) => <Fragment key={m}>{i > 0 && ' and '}<EntityLink kind="model" name={m} preview={false} /></Fragment>)}</>}
                {status && `, ${w.judge.status}`}
              </small>
            )}
            {w.questions.length > 0 && <ol className="rt-qs">{w.questions.map((q) => <li key={q}>{q}</li>)}</ol>}
          </li>
        );
      })}
    </ul>
  );
}

// TestedCard is what a run tested, or what a run about to start will test: the facts (the operation and the
// dataset as their tags, the shape each has in a list's cell, what one case is when it is not one call, the
// dataset's cases, then facts from the caller, a group of their own that moves to a second line whole where the
// strip has no room for both: no fact breaks in the middle of its sentence), what each side ran,
// the checks on every case, and the bar to pass. running counts the cases so far, for a run that has not ended,
// of total, the cases it reads, when that is known. pass replaces the gate's words, for a calibration run, and
// judgeStatus says whether each judge's scores count. title is the card's own title, in its header: the run page
// gives it, and a form that draws the card as its preview, under its own words, does not.
export function TestedCard({ tested: t, facts, running = false, total, pass, judgeStatus = true, title }: {
  tested: Tested; facts?: ReactNode; running?: boolean; total?: number; pass?: string[]; judgeStatus?: boolean; title?: string;
}): ReactElement {
  return (
    <section className="card rt-card" aria-label="What was tested">
      {title && <CardHeader title={title} />}
      <div className="rt-props">
        <dl>
          {t.operation && <Fact label="Operation"><EntityLink kind="operation" name={t.operation} variant="tag" className="sm" /></Fact>}
          {t.subject && t.subject !== 'call' && <Fact label="Each case">{t.subject === 'trace' ? 'A whole trace' : 'A whole session'}</Fact>}
          <Fact label={t.dataset ? 'Dataset' : 'Cases'} className="rt-grow">
            {t.dataset ? <><EntityLink kind="dataset" name={t.dataset} variant="tag" className="sm" />{' '}<small>{casesWords(t, running, total)}</small></> : casesWords(t, running, total)}
          </Fact>
        </dl>
        {facts && <dl>{facts}</dl>}
      </div>
      <div className="rt-two">
        <div>
          <h3 className="rt-sub">What each side ran</h3>
          <Sides sides={t.sides} />
        </div>
        <div>
          <h3 className="rt-sub">Checks on every case</h3>
          <Checks checks={t.checks} status={judgeStatus} />
          <p className="rt-bar"><b>To pass:</b>{' '}{(pass ?? passWords(t)).join(' ')}</p>
        </div>
      </div>
    </section>
  );
}

// RunTested is the run page's section: the card, titled in its header, with who started the run and what it cost, then
// the imported-run line. Without `tested` it is the imported-run line alone. total is the cases a run that has
// not ended reads, when known. A calibration run's bar is its judge's rubric's, not a gate.
export function RunTested({ run, total }: { run: EvalRunDetail; total?: number }): ReactElement | null {
  const imp = importOf(run);
  const line = imp && (
    <p className="ev-imp">{`Imported from ${imp.format} (${imp.source}). Imported runs show in history and never decide a gate.`}</p>
  );
  if (!run.tested) return line || null;
  const by = run.created_by_kind === 'key' ? `key ${run.created_by}` : run.created_by;
  return (
    <>
      <TestedCard
        title="What was tested"
        tested={run.tested}
        running={run.status === 'running' || run.status === 'paused'}
        total={total}
        judgeStatus={false}
        pass={run.kind === 'calibration' ? calibrationPassWords(barOf(Object.values(run.specs?.judges ?? {})[0]?.rubric)) : undefined}
        facts={(
          <>
            <Fact label="Started">{`by ${by}, ${ago(run.created_at)}`}</Fact>
            {recorded(run.spent_usd, run.kind === 'import') && <Fact label="Cost"><RunCost run={run} size="sm" />{run.cap_usd > 0 && ` of ${money(run.cap_usd)}`}</Fact>}
          </>
        )}
      />
      {line}
    </>
  );
}
