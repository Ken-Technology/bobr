// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The label queue. #/labels lists each rubric's queue; #/labels/<rubric> shows one output at a time
// to mark on the rubric's criteria. The judge's choice stays out of sight until the person's own
// marks are in: the screen never asks for it before submit, and drops it from a next answer.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, Card, CardHeader, EmptyState, ErrorState, Kbd, PageHeader, Pill, Status } from '../../ui/kit';
import { Transcript } from '../../ui/Transcript';
import { parseRequest } from '../calls/capture';
import { EditRubricLink, NewRubricButton } from '../judges/RubricEditor';
import {
  agreement, blind, choiceForKey, type Criterion, isTyping, type Item, judgeChoice, judgeNeeds, type Marks, NO_TALLY, type NextAnswer,
  type NextBody, progress, type Queue, type Queues, reasonText, rubricSpec, scoreTone, type SubmitAnswer, type SubmitBody, tally, type Tally,
} from './labels';

const QUEUES = '/admin/v1/eval/labels';
const itemPath = (id: string, action: 'submit' | 'skip') => `${QUEUES}/${encodeURIComponent(id)}/${action}`;
const LOST = "This item's lock ran out.";

const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');

// A submit or skip answering 404 or 409 means the item's lock ran out: the queue moves on.
const lostLock = (e: unknown) => e instanceof ApiError && (e.status === 404 || e.status === 409);
const is404 = (e: unknown) => e instanceof ApiError && e.status === 404;

// JudgeNeeds names each judge of the queue's rubric that still needs held-out labels, with the count its page shows.
function JudgeNeeds({ queue }: { queue: Queue }) {
  if (queue.judges.length === 0) return null;
  return (
    <span className="lb-needs muted">
      {queue.judges.map((j, i) => (
        <span key={j.judge}>{i > 0 && ' '}Judge <span className="mono">{j.judge}</span> {judgeNeeds(j)}.</span>
      ))}
    </span>
  );
}

export function LabelQueues() {
  const { data, error, reload } = useApi<Queues>(QUEUES);
  const queues = data?.queues ?? [];
  const open = queues.filter((q) => q.pending > 0);
  const only = data && open.length === 1 ? open[0].rubric : undefined;

  // With one queue to work on, go straight to it. replace keeps #/labels out of the history, so Back
  // leaves the queue instead of opening it again.
  useEffect(() => {
    if (only) location.replace(href('labels', only));
  }, [only]);

  let body: ReactNode = null;
  if (error) {
    body = <ErrorState error={error} onRetry={reload} />;
  } else if (data && open.length === 0) {
    body = (
      <EmptyState title="Nothing to label">
        Outputs reach a queue from an <a className="link" href={href('evals')}>eval run</a>: tick its cases, then Ask people to label. A trace can be sent too, with Send to labels.
      </EmptyState>
    );
  } else if (data && !only) {
    body = (
      <Card>
        <ul className="lb-queues">
          {queues.map((q) => (
            <li key={q.rubric} className="lb-qrow">
              <span className="lb-qwho">
                <a className="ent lb-qname" href={href('labels', q.rubric)}>{q.rubric}</a>
                <JudgeNeeds queue={q} />
              </span>
              <span className="lb-sp" />
              <span>{`${q.pending} to label`}</span>
              <span className="muted">{`${q.done} done`}</span>
            </li>
          ))}
        </ul>
      </Card>
    );
  }
  return (
    <>
      <SectionHeader tab="labels" actions={<NewRubricButton />} />
      <div className="scroll">
        <div className="content lb-col">{body}</div>
      </div>
    </>
  );
}

// Work is the item on screen and the person's marks on it; answer is set once the submit is in, and
// n is the item's number in the queue as the screen showed it then, which stays until Next.
interface Work { item: Item; marks: Marks; codes: string[]; current: number; answer?: SubmitAnswer; n?: number }
type View = 'loading' | 'item' | 'empty' | 'refused' | 'error';

export function LabelSession({ rubric }: { rubric: string }) {
  const queues = useApi<Queues>(QUEUES);
  const spec = useApi<ApiObject>(`/admin/v1/objects/rubric/${encodeURIComponent(rubric)}`);
  const rub = spec.data ? rubricSpec(spec.data.spec) : undefined;
  const criteria = rub?.criteria ?? [];
  const codes = rub?.codes ?? [];

  const [view, setView] = useState<View>('loading');
  const [error, setError] = useState<unknown>();
  const [work, setWork] = useState<Work | null>(null);
  const [warn, setWarn] = useState('');
  const [notice, setNotice] = useState('');
  // failure is a submit or skip that failed for a reason other than a lost lock; retry runs the
  // action again from the current render, so it sends the marks on screen now.
  const [failure, setFailure] = useState<{ error: unknown; action: 'submit' | 'skip' } | null>(null);
  const [count, setCount] = useState<Tally>(NO_TALLY);
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const working = (on: boolean) => {
    busyRef.current = on;
    setBusy(on);
  };

  async function load() {
    if (busyRef.current) return;
    working(true);
    setFailure(null);
    try {
      const { item } = await api.send<NextAnswer>('POST', `${QUEUES}/next`, { rubric } satisfies NextBody);
      setWarn('');
      if (item) {
        // A trace or session item keeps its transcript: the steps a person labels from, never a judge's choice.
        setWork({ item: { ...blind(item), trace: item.trace }, marks: {}, codes: [], current: 0 });
        setView('item');
      } else {
        setWork(null);
        setView('empty');
      }
    } catch (e) {
      setWork(null);
      setError(e);
      setView(e instanceof ApiError && e.status === 403 ? 'refused' : 'error');
    } finally {
      working(false);
    }
  }

  // Take the first item once. StrictMode runs effects twice; a second next would lock a second item.
  const started = useRef(false);
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    void load();
  }, []);

  // after runs once a submit or skip is done: the counts are read again, and a lost lock moves on.
  async function after(e: unknown, action: 'submit' | 'skip'): Promise<boolean> {
    if (e === undefined) {
      setNotice('');
      queues.reload();
      return true;
    }
    if (!lostLock(e)) {
      setFailure({ error: e, action });
      return false;
    }
    setNotice(LOST);
    queues.reload();
    await load();
    return false;
  }

  async function submit() {
    if (!work || work.answer || busyRef.current) return;
    if (criteria.some((c) => !work.marks[c.name])) {
      setWarn('Mark every line first.');
      return;
    }
    const body: SubmitBody = { choices: Object.fromEntries(criteria.map((c) => [c.name, work.marks[c.name]])) };
    const picked = codes.filter((c) => work.codes.includes(c.key)).map((c) => c.key);
    if (picked.length) body.codes = picked;
    // The counts read again after the submit count this item done; until Next it keeps its number.
    const shown = queues.data?.queues.find((q) => q.rubric === rubric);
    const n = shown && progress(shown).n;
    working(true);
    setFailure(null);
    let answer: SubmitAnswer | undefined;
    let failed: unknown;
    try {
      answer = (await api.send<SubmitAnswer>('POST', itemPath(work.item.id, 'submit'), body)) ?? { judge: null };
    } catch (e) {
      failed = e ?? new Error('submit failed');
    } finally {
      working(false);
    }
    if (!(await after(failed, 'submit')) || !answer) return;
    const judge = answer.judge;
    setWork((w) => w && w.item.id === work.item.id ? { ...w, answer: { judge }, n } : w);
    setCount((t) => tally(t, body.choices, judge?.choices));
  }

  async function skip() {
    if (!work || work.answer || busyRef.current) return;
    working(true);
    setFailure(null);
    let failed: unknown;
    try {
      await api.send('POST', itemPath(work.item.id, 'skip'));
    } catch (e) {
      failed = e ?? new Error('skip failed');
    } finally {
      working(false);
    }
    if (await after(failed, 'skip')) await load();
  }

  // next is Enter and the Next button: submit the marks, or once they are in, take the next item.
  function next() {
    if (!work || busyRef.current) return;
    if (work.answer) void load();
    else void submit();
  }

  function pick(index: number, key: string) {
    if (busyRef.current) return;
    setWarn('');
    setWork((w) => w && !w.answer
      ? { ...w, marks: { ...w.marks, [criteria[index].name]: key }, current: Math.min(index + 1, Math.max(criteria.length - 1, 0)) }
      : w);
  }

  function toggleCode(key: string) {
    if (busyRef.current) return;
    setWork((w) => w && !w.answer ? { ...w, codes: w.codes.includes(key) ? w.codes.filter((c) => c !== key) : [...w.codes, key] } : w);
  }

  // The keys listen on the document; the latest render's handler answers, so it sees current state. While a
  // dialog is open over the queue (the rubric drawer), the queue behind it takes no key, even one pressed
  // with nothing focused after a click on the dialog's text.
  const onKey = useRef<(e: KeyboardEvent) => void>(() => {});
  onKey.current = (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.repeat || isTyping(e.target)) return;
    if (e.target instanceof Element && e.target.closest('[role="dialog"]')) return;
    if (document.querySelector('[aria-modal="true"]')) return;
    if (view !== 'item' || !work || !rub || busyRef.current) return;
    if (e.key === 'Enter') {
      // A focused link or button (the sidebar, Skip, Show all) takes its own Enter. A choice or a
      // code does not: after a click on one, Enter goes on to the next output.
      const t = e.target instanceof Element ? e.target.closest('a, button') : null;
      if (t && !t.matches('.lb-choice, .lb-code')) return;
      e.preventDefault();
      next();
    } else if (e.key === 's' || e.key === 'S') {
      if (work.answer) return;
      e.preventDefault();
      void skip();
    } else if (!work.answer) {
      const c = criteria[work.current];
      const key = c && choiceForKey(c, e.key);
      if (key) {
        e.preventDefault();
        pick(work.current, key);
      }
    }
  };
  useEffect(() => {
    const listen = (e: KeyboardEvent) => onKey.current(e);
    document.addEventListener('keydown', listen);
    return () => document.removeEventListener('keydown', listen);
  }, []);

  const agree = agreement(count);
  const queue = queues.data?.queues.find((q) => q.rubric === rubric);
  // A rubric that does not exist says so first: the queue of a name with no rubric is not empty, it is not there.
  const missing = is404(spec.error);

  let body: ReactNode = null;
  if (missing) {
    body = (
      <EmptyState
        title={`No rubric named ${rubric}`}
        action={<a className="link" href={href('labels')}>All label queues</a>}
      />
    );
  } else if (view === 'refused') {
    body = <EmptyState title="Only people label.">Sign in as a person with change rights. On a server with no sign-in, use an admin key.</EmptyState>;
  } else if (view === 'error') {
    body = <ErrorState error={error} onRetry={() => void load()} />;
  } else if (view === 'empty') {
    body = (
      <EmptyState
        title={`Nothing left to label in ${rubric}.`}
        action={<a className="link" href={href('labels')}>Back to Labels</a>}
      >
        {queue && queue.judges.length > 0 ? <JudgeNeeds queue={queue} /> : undefined}
      </EmptyState>
    );
  } else if (spec.error) {
    body = <ErrorState error={spec.error} onRetry={spec.reload} />;
  } else if (view === 'item' && work && rub) {
    const done = !!work.answer;
    body = (
      <>
        {queue && <><JudgeNeeds queue={queue} /><Progress queue={queue} n={work.n} /></>}
        {work.item.trace ? (
          <Card className="lb-in">
            <CardHeader title="Run" />
            <div className="lb-turns"><Transcript transcript={work.item.trace} /></div>
          </Card>
        ) : <InputCard key={work.item.id} input={work.item.input} />}
        <OutputCard item={work.item} />
        <Card className="lb-crit">
          {criteria.map((c, i) => (
            <CriterionRow
              key={c.name}
              criterion={c}
              current={!done && i === work.current}
              mark={work.marks[c.name]}
              judge={work.answer && (judgeChoice(work.answer.judge?.choices, c.name) ?? '')}
              locked={done || busy}
              onPick={(key) => pick(i, key)}
            />
          ))}
          {codes.length > 0 && (
            <div role="group" aria-label="Codes" className="lb-row">
              <div className="lb-ask"><b>Codes</b></div>
              <div className="lb-choices">
                {codes.map((c) => {
                  const on = work.codes.includes(c.key);
                  return (
                    <button
                      key={c.key}
                      type="button"
                      className={cx('lb-code', on && 'on')}
                      aria-pressed={on}
                      title={c.description}
                      disabled={done || busy}
                      onClick={() => toggleCode(c.key)}
                    >
                      {c.key}
                    </button>
                  );
                })}
              </div>
            </div>
          )}
        </Card>
        {failure && <ErrorState error={failure.error} onRetry={() => void (failure.action === 'submit' ? submit() : skip())} />}
        <div className="lb-foot">
          <span className={warn ? 'lb-warn' : 'muted'}>{warn || 'Mark each line, then go to the next output.'}</span>
          <span className="lb-sp" />
          <Button variant="ghost" disabled={done || busy} onClick={() => void skip()}>Skip <Kbd>S</Kbd></Button>
          <Button variant="primary" disabled={busy} onClick={next}>Next <Kbd>Enter</Kbd></Button>
        </div>
      </>
    );
  }

  return (
    <>
      <PageHeader
        icon="label"
        title={rubric}
        crumbs={[{ label: 'Labels', href: href('labels') }]}
        actions={!missing && (
          <span className="lb-agree">
            <span className="muted hide-phone">Judge agrees with you</span>
            <span className="muted only-phone">Judge agrees</span>
            <Pill tone="violet" title={agree.title}>{agree.text}</Pill>
            <EditRubricLink name={rubric} onSaved={spec.reload} onDeleted={() => navigate(href('labels'))} />
            <NewRubricButton />
          </span>
        )}
      />
      <div className="scroll">
        <div className="content lb-col lb-sess">
          {notice && <p className="lb-notice" role="status">{notice}</p>}
          {body}
        </div>
      </div>
    </>
  );
}

// Progress is where the person is in the queue. n, when set, is the number of the answered item on
// screen, which the counts read after its submit would show as the next one.
function Progress({ queue, n: pinned }: { queue: Queue; n?: number }) {
  const { n: next, total, left } = progress(queue);
  const n = pinned ?? next;
  const share = total > 0 ? Math.min(1, queue.done / total) : 0;
  return (
    <div className="lb-prog">
      <span>{`${n} of ${total}`}</span>
      <span className="lb-bar" role="progressbar" aria-label="Labelled" aria-valuemin={0} aria-valuemax={total} aria-valuenow={queue.done}>
        <i style={{ width: `${share * 100}%` }} />
      </span>
      <span className="muted">{`${left} left`}</span>
    </div>
  );
}

// A system prompt longer than this, or of more than two lines, folds to two lines.
const FOLD = 180;

function InputCard({ input }: { input: Item['input'] }) {
  const [all, setAll] = useState(false);
  const parsed = parseRequest(JSON.stringify(input));
  if ('raw' in parsed) {
    return (
      <Card className="lb-in">
        <CardHeader title="Input" />
        <div className="lb-turns"><div className="lb-text">{parsed.raw}{parsed.cut && <span className="muted"> (cut)</span>}</div></div>
      </Card>
    );
  }
  const system = parsed.turns.filter((t) => t.role === 'System').map((t) => t.text).join('\n\n');
  const fold = system.length > FOLD || system.split('\n').length > 2;
  return (
    <Card className="lb-in">
      <CardHeader title="Input" />
      <div className="lb-turns">
        {system && (
          <div className="lb-turn lb-sys">
            <div className="lb-role">System</div>
            <div className={cx('lb-text', fold && !all && 'lb-fold')}>{system}</div>
            {fold && <button type="button" className="lb-more" onClick={() => setAll(!all)}>{all ? 'Show less' : 'Show all'}</button>}
          </div>
        )}
        {parsed.turns.filter((t) => t.role !== 'System').map((t, i) => (
          <div key={i} className="lb-turn">
            <div className="lb-role">
              {t.role}
              {t.kind === 'tool_call' && <> - tool call <span className="mono">{t.name}</span></>}
              {t.kind === 'tool_result' && ' - tool result'}
              {t.kind === 'thinking' && ' - thinking'}
            </div>
            <div className={cx('lb-text', (t.kind === 'tool_call' || t.kind === 'tool_result') && 'mono')}>{t.text}</div>
          </div>
        ))}
      </div>
    </Card>
  );
}

function OutputCard({ item }: { item: Item }) {
  return (
    <Card className="lb-out">
      <CardHeader title="Output" />
      <div className="lb-text lb-output">{item.output}</div>
      <div className="lb-meta">
        {item.call_id && <span>call <a className="ent mono" href={href('calls', item.call_id)}>{item.call_id}</a></span>}
        {!item.call_id && item.run_id && (
          <span>run <span className="mono">{item.run_id}</span>{item.case_id && <>, case <span className="mono">{item.case_id}</span></>}</span>
        )}
        {item.operation && <span className="mono">{item.operation}</span>}
        {item.variant && <span className="mono">{item.variant}</span>}
        {item.model && <span className="mono">{item.model}</span>}
        <span>{reasonText(item.reason)}</span>
      </div>
    </Card>
  );
}

// CriterionRow is one criterion's question and choices. judge is undefined before submit, the
// judge's choice after it, and "" when the judge gave no answer.
function CriterionRow({ criterion, current, mark, judge, locked, onPick }: {
  criterion: Criterion;
  current: boolean;
  mark?: string;
  judge?: string;
  locked: boolean;
  onPick(key: string): void;
}) {
  return (
    <div role="group" aria-label={criterion.name} className={cx('lb-row', current && 'lb-current')}>
      <div className="lb-ask">
        <b>{criterion.name}</b>
        <span className="muted">{criterion.question}</span>
      </div>
      <div className="lb-choices">
        {criterion.choices.map((c, i) => {
          const on = mark === c.key;
          return (
            <button
              key={c.key}
              type="button"
              className={cx('lb-choice', on && `lb-${scoreTone(c.score)}`)}
              aria-pressed={on}
              disabled={locked}
              onClick={() => onPick(c.key)}
            >
              {i < 9 && <Kbd>{i + 1}</Kbd>}
              <span className="lb-ck">{c.key}</span>
            </button>
          );
        })}
      </div>
      {judge !== undefined && (judge
        ? <Status tone={judge === mark ? 'ok' : 'fail'} className="lb-judge">{`Judge: ${judge}`}</Status>
        : <Status tone="none" className="lb-judge">Judge: no answer</Status>)}
    </div>
  );
}
