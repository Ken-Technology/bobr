// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a run tested, right after its result: the operation, the data, who started the run and what it cost,
// what each side ran, the checks on every case and the bar to pass. TestedCard is the card alone, which the
// start form's preview draws too. A run whose answer says nothing on it keeps its facts line.
import { Fragment, type ReactElement, type ReactNode } from 'react';
import { ago, dateShort, money, NONE } from '../../lib/format';
import { EntityLink } from '../../ui/EntityLink';
import { Pill } from '../../ui/kit';
import { type EvalRun, type EvalRunDetail, importOf, plural, type RunCheck, type RunSide, type RunTested as Tested } from './evals';
import { casesWords, checkWords, NOT_RECORDED, passWords, ROLE_WORDS, type SideCell, type SideNote, sideNote, sideRows } from './tested';
import './run-tested.css';

// Facts is the facts line a run whose answer has no `tested` keeps (an older server): kind, split, dataset,
// repeats, executor, spend and dates.
function Facts({ run }: { run: EvalRun }) {
  const facts: string[] = [run.kind, `split ${run.split}`];
  if (run.dataset) facts.push(`dataset ${run.dataset}${run.dataset_as_of ? ` as of ${dateShort(run.dataset_as_of)}` : ''}`);
  facts.push(plural(run.repeats, 'repeat'), `executor ${run.executor}`);
  if (run.cap_usd > 0) facts.push(`${money(run.spent_usd)} of ${money(run.cap_usd)}`);
  facts.push(`created ${dateShort(run.created_at)}`);
  if (run.finished_at) facts.push(`finished ${dateShort(run.finished_at)}`);
  return <div className="ev-facts">{facts.map((f) => <span key={f}>{f}</span>)}</div>;
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return <div><dt>{label}</dt><dd>{children}</dd></div>;
}

function Cell({ c }: { c?: SideCell }) {
  if (!c) return <span className="faint">{NONE}</span>;
  return (
    <>
      {c.link ? <EntityLink kind={c.link} name={c.value} /> : <span className={c.mono ? 'mono' : undefined}>{c.value}</span>}
      {c.version && <span className="rt-ver">{` ${c.version}`}</span>}
      {c.note && <small>{c.note}</small>}
    </>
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
// name; one row per fact a side set, marked "differs" when the sides that show facts disagree. A side that shows
// a note has one cell spanning the rows.
function Sides({ sides }: { sides: RunSide[] }) {
  if (!sides.length) return <p className="rt-none">No candidates.</p>;
  const rows = sideRows(sides);
  const notes = sides.map(sideNote);
  return (
    <table className="rt-cmp" aria-label="What each side ran">
      <thead>
        <tr>
          <td />
          {sides.map((s) => <th key={s.candidate} scope="col">{sides.length > 1 && ROLE_WORDS[s.role]}<b className="mono"><Breakable name={s.candidate} /></b></th>)}
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <tr>
            <td />
            {sides.map((s, j) => {
              const n = notes[j];
              return <td key={s.candidate} className="rt-note">{n ? <Note n={n} /> : <span className="faint">{NONE}</span>}</td>;
            })}
          </tr>
        ) : rows.map((row, i) => (
          <tr key={row.key} className={row.differs ? 'dif' : undefined}>
            <th scope="row">
              {row.label}
              {row.differs && <span className="rt-dif"><span className="rt-dot" aria-hidden="true" />differs</span>}
            </th>
            {sides.map((s, j) => {
              const n = notes[j];
              if (n) return i === 0 ? <td key={s.candidate} rowSpan={rows.length} className="rt-note"><Note n={n} /></td> : null;
              return <td key={s.candidate}><Cell c={row.cells[j]} /></td>;
            })}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

// Checks is "Checks on every case": each check's sentence and kind, its name and what it does to a case, and
// for a judge check the judge, its models and whether its scores count, then its questions when it has several.
function Checks({ checks }: { checks: RunCheck[] }) {
  if (!checks.length) return <p className="rt-none">No checks: the run has no suite.</p>;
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
                {w.judge.models.length > 0 && <>{' on '}{w.judge.models.map((m, i) => <Fragment key={m}>{i > 0 && ' and '}<span className="mono">{m}</span></Fragment>)}</>}
                {`, ${w.judge.status}`}
              </small>
            )}
            {w.questions.length > 0 && <ol className="rt-qs">{w.questions.map((q) => <li key={q}>{q}</li>)}</ol>}
          </li>
        );
      })}
    </ul>
  );
}

// TestedCard is what a run tested, or what a run about to start will test: the facts (the operation, what one
// case is when it is not one call, the dataset and its cases, then facts from the caller), what each side ran,
// the checks on every case, and the bar to pass.
export function TestedCard({ tested: t, facts }: { tested: Tested; facts?: ReactNode }): ReactElement {
  return (
    <section className="card rt-card" aria-label="What was tested">
      <dl className="rt-props">
        {t.operation && <Fact label="Operation"><EntityLink kind="operation" name={t.operation} /></Fact>}
        {t.subject && t.subject !== 'call' && <Fact label="Each case">{t.subject === 'trace' ? 'A whole trace' : 'A whole session'}</Fact>}
        <Fact label={t.dataset ? 'Dataset' : 'Cases'}>
          {t.dataset ? <><EntityLink kind="dataset" name={t.dataset} />{' '}<small>{casesWords(t)}</small></> : casesWords(t)}
        </Fact>
        {facts}
      </dl>
      <div className="rt-two">
        <div>
          <h3 className="rt-sub">What each side ran</h3>
          <Sides sides={t.sides} />
        </div>
        <div>
          <h3 className="rt-sub">Checks on every case</h3>
          <Checks checks={t.checks} />
          <p className="rt-bar"><b>To pass:</b>{' '}{passWords(t).join(' ')}</p>
        </div>
      </div>
    </section>
  );
}

// RunTested is the run page's section: the heading and the card with who started the run and what it cost, then
// the imported-run line. Without `tested` (an older server) it is the facts line and the imported-run line.
export function RunTested({ run }: { run: EvalRunDetail }): ReactElement | null {
  const imp = importOf(run);
  const line = imp && (
    <p className="ev-imp">{`Imported from ${imp.format} (${imp.source}). Imported runs show in history and never decide a gate.`}</p>
  );
  if (!run.tested) return <><Facts run={run} />{line}</>;
  const by = run.created_by_kind === 'key' ? `key ${run.created_by}` : run.created_by;
  return (
    <>
      <h2 className="ev-h2">What was tested</h2>
      <TestedCard
        tested={run.tested}
        facts={(
          <>
            <Fact label="Started">{`by ${by}, ${ago(run.created_at)}`}</Fact>
            <Fact label="Cost">{run.cap_usd > 0 ? `${money(run.spent_usd)} of ${money(run.cap_usd)}` : money(run.spent_usd)}</Fact>
          </>
        )}
      />
      {line}
    </>
  );
}
