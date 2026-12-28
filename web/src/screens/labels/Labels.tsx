// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The label queue. #/labels lists each rubric's queue in a table under the list toolbar; #/labels/<rubric> shows one output at a time
// to mark on the rubric's criteria. The judge's choice stays out of sight until the person's own
// marks are in: the screen never asks for it before submit, and drops it from a next answer.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { count as num } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { editRole } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Card, CardHeader, EmptyState, ErrorState, Kbd, PageHeader } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { MessageCard } from '../../ui/MessageCard';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { Transcript } from '../../ui/Transcript';
import '../evals/phone-pairs.css';
import { TurnCards } from '../calls/CallParts';
import { parseRequest } from '../calls/capture';
import { EditRubricLink, RubricEditor } from '../judges/RubricEditor';
import {
  agreement, blind, choiceForKey, type Criterion, isTyping, type Item, judgeChoice, judgeNeeds, type Marks, NO_TALLY, type NextAnswer,
  type NextBody, progress, type Queue, type Queues, reasonText, rubricSpec, type SubmitAnswer, type SubmitBody, tally, type Tally,
} from './labels';

const QUEUES = '/admin/v1/eval/labels';
const itemPath = (id: string, action: 'submit' | 'skip') => `${QUEUES}/${encodeURIComponent(id)}/${action}`;
const LOST = "This item's lock ran out.";

const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');

// A submit or skip answering 404 or 409 means the item's lock ran out: the queue moves on.
const lostLock = (e: unknown) => e instanceof ApiError && (e.status === 404 || e.status === 409);
const is404 = (e: unknown) => e instanceof ApiError && e.status === 404;

// JudgeNeeds names each judge of the queue's rubric that still needs held-out labels, with the count its page shows, as
// a sentence on the queue's own page. The judge is the kit's tag of a judge, as it is drawn everywhere, and opens its
// page.
function JudgeNeeds({ queue }: { queue: Queue }) {
  if (queue.judges.length === 0) return null;
  return (
    <span className="lb-needs muted">
      {queue.judges.map((j, i) => (
        <span key={j.judge}>{i > 0 && ' '}Judge <EntityLink kind="judge" name={j.judge} variant="tag" className="sm" /> {judgeNeeds(j)}.</span>
      ))}
    </span>
  );
}

// QueueJudges is the same in the list's Judge column, where the header says what the names are: each judge's tag, then
// what it needs.
function QueueJudges({ judges }: { judges: Queue['judges'] }) {
  return (
    <span className="lb-judges muted">
      {judges.map((j) => (
        <span key={j.judge} className="lb-judge"><EntityLink kind="judge" name={j.judge} variant="tag" />{' '}<span>{judgeNeeds(j)}</span></span>
      ))}
    </span>
  );
}

// NewRubric opens the editor on a new rubric and, once saved, that rubric's queue. It is the list's filled button
// while no queue has an answer to label; with one, Start labelling is, and outline draws this one before it.
// The editor is drawn inside a header or the empty state (a sheet has no portal), so .rb-host gives it back
// the page's alignment and text size, as RubricEditor's own buttons do, and .lb-host the page's text colour,
// which the empty state mutes. header draws it at the size of a list header's button, as every list's create button
// is; in the empty state it is the page's one action, at the full size.
function NewRubric({ header, outline }: { header?: boolean; outline?: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant={outline ? 'outline' : 'primary'} icon="plus" size={header ? 'sm' : 'md'} onClick={() => setOpen(true)}>New rubric</Button>
      {open && (
        <div className="rb-host lb-host">
          <RubricEditor onClose={() => setOpen(false)} onSaved={(o) => {
            setOpen(false);
            navigate(href('labels', o.name));
          }} />
        </div>
      )}
    </>
  );
}

// What the filter builder offers, and what the plain words of the search look in.
const QUEUE_FIELDS: ListField<Queue>[] = [
  { key: 'pending', label: 'To label', number: true, get: (q) => q.pending },
  { key: 'done', label: 'Labelled', number: true, get: (q) => q.done },
];
const queueText = (q: Queue) => [q.rubric, ...q.judges.map((j) => j.judge)];

// A row is one label queue, named by its rubric. Its status mark comes first: the empty ring while answers wait
// (work left is not a warning) and the green check once every one is labelled. The rubric is the row's link
// (rowHref): a queue is worked on, so its row opens its page, as an experiment's and a dataset's do. Labelled is
// the progress, labelled of all the queue holds, and the row ends with Label, which starts on its answers: an
// outline button, since the page's filled one is the header's. On a phone the counts keep their labels on the
// second line and Label stays at the end of the first.
const QUEUE_COLUMNS: Column<Queue>[] = [
  { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
    cell: (q) => <StatusMark value={q.pending > 0 ? 'open' : 'done'} /> },
  { key: 'rubric', header: 'Rubric', hideable: false, cell: (q) => q.rubric },
  { key: 'done', header: 'Labelled', align: 'right', phone: 'line', phoneLabel: true, nowrap: true, cell: (q) => `${num(q.done)} of ${num(q.done + q.pending)}` },
  { key: 'pending', header: 'To label', align: 'right', phone: 'line', phoneLabel: true, cell: (q) => num(q.pending) },
  // The judges of the rubric that still need labels, each its tag; a queue whose judges all have enough shows the dash.
  { key: 'judges', header: 'Judge', phone: 'line', phoneLabel: true, cell: (q) => (q.judges.length ? <QueueJudges judges={q.judges} /> : null) },
  { key: 'actions', header: <span className="sr">Actions</span>, label: 'Actions', align: 'right', phone: 'end', phoneLabel: false, hideable: false,
    cell: (q) => (q.pending > 0 ? <Button size="sm" href={href('labels', q.rubric)} aria-label={`Label ${q.rubric}`}>Label</Button> : null) },
];

export function LabelQueues() {
  const { data, error, reload } = useApi<Queues>(QUEUES);
  const queues = data?.queues;
  const open = (queues ?? []).filter((q) => q.pending > 0);
  const only = data && open.length === 1 ? open[0].rubric : undefined;
  const mayCreate = can(useSession(), editRole('rubric'));

  // With one queue to work on, go straight to it. replace keeps #/labels out of the history, so Back
  // leaves the queue instead of opening it again.
  useEffect(() => {
    if (only) location.replace(href('labels', only));
  }, [only]);

  const tools = useListTools({ path: 'labels', rows: queues, fields: QUEUE_FIELDS, text: queueText, noun: ['label queue', 'label queues'] });
  const cols = useColumns('labels', QUEUE_COLUMNS);
  const [density, setDensity] = useDensity('labels');
  // none: no rubric has a queue yet. idle: there are queues, and none has an answer left: the page says how
  // answers reach one, in place of a table of finished queues. The server lists a queue only for a rubric that
  // has answers sent to it, so a queue says a rubric exists and an empty list says nothing about rubrics: with
  // none the one action is New rubric, with idle it is the way to the eval runs and New rubric stays in the header.
  // The header's filled button is the page's next step: Start labelling, which opens the first queue with answers,
  // while there is one, and New rubric before it as an outline button; else New rubric alone, filled.
  const none = !!queues && queues.length === 0;
  const idle = !!queues && open.length === 0;
  const first = only ? undefined : open[0];
  const empty: ListEmpty = none ? {
    icon: 'label', title: 'No label queues yet',
    body: `A rubric says what people and judges mark, and its queue shows here once answers are sent to it to label.${mayCreate ? '' : ' A person with the change role creates a rubric here.'}`,
    action: mayCreate ? <NewRubric /> : undefined,
  } : {
    icon: 'label', title: 'Nothing to label',
    body: 'Answers reach a queue from an eval run: tick its cases, then Ask people to label, or send a trace with Send to labels.',
    action: <Button href={href('evals')}>Open eval runs</Button>,
  };
  return (
    <div className="lb-page">
      <SectionHeader tab="labels" counts={{ labels: queues?.length }} actions={none || (!mayCreate && !first) ? undefined : (
        <>
          {mayCreate && <NewRubric header outline={!!first} />}
          {first && <Button variant="primary" size="sm" href={href('labels', first.rubric)}>Start labelling</Button>}
        </>
      )} />
      {!idle && !only && !!queues && (
        <Toolbar label="Label queues" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <SearchField {...tools.search} placeholder="Search label queues" help />
          <FilterBuilder {...tools.builder} />
        </Toolbar>
      )}
      <ListBody label="Label queues" className="phone-pairs" density={density} loading={(!data && !error) || !!only} error={error} onRetry={reload}
        {...tools.body} count={idle ? 0 : tools.count} filtered={!idle && tools.filtered} empty={empty}>
        <DataTable label="Label queues" rows={tools.rows} columns={cols.columns} rowKey={(q) => q.rubric} rowHref={(q) => href('labels', q.rubric)}
          stickyHeader density={density} />
      </ListBody>
    </div>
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
    if (criteria.some((c) => !lookup(work.marks, c.name))) {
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
        gone
        icon="label"
        title={`No rubric named ${rubric}`}
        action={<Button href={href('labels')}>All label queues</Button>}
      />
    );
  } else if (view === 'refused') {
    body = (
      <EmptyState icon="label" title="Only people label" action={<Button href={href('labels')}>All label queues</Button>}>
        Sign in as a person with change rights. On a server with no sign-in, use an admin key.
      </EmptyState>
    );
  } else if (view === 'error') {
    body = <ErrorState error={error} onRetry={() => void load()} />;
  } else if (view === 'empty') {
    body = (
      <EmptyState
        icon="check"
        title={`Nothing left to label in ${rubric}`}
        action={<Button href={href('labels')}>All label queues</Button>}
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
              mark={lookup(work.marks, c.name)}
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
        crumbs={[{ label: 'Label queues', href: href('labels') }]}
        actions={!missing && (
          <span className="lb-agree">
            <span className="muted hide-phone">Judge agrees with you</span>
            <span className="muted only-phone">Judge agrees</span>
            <Chip title={agree.title}>{agree.text}</Chip>
            {/* New rubric is the Labels list's button: a session works on one rubric, which it edits here. */}
            <EditRubricLink name={rubric} onSaved={spec.reload} onDeleted={() => navigate(href('labels'))} />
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

// A system prompt longer than this, or of more than two lines, starts folded to one line.
const FOLD = 180;

// InputCard is what the answer was asked: the request's messages as the message cards the trace and call pages
// draw (a card per turn, a tool call's arguments as rows, thinking folded away), the system prompt first and
// folded when it is long, so the question a person labels by is in view. A request that is no JSON is shown as
// it is, in a code card. Keyed by the item, so the next one starts folded again.
function InputCard({ input }: { input: Item['input'] }) {
  const parsed = parseRequest(JSON.stringify(input));
  if ('raw' in parsed) {
    return (
      <Card className="lb-in">
        <CardHeader title="Input" />
        <div className="lb-turns"><MessageCard role="request" text={parsed.raw} format="code" meta={parsed.cut ? 'cut' : undefined} /></div>
      </Card>
    );
  }
  const system = parsed.turns.filter((t) => t.role === 'System').map((t) => t.text).join('\n\n');
  const fold = system.length > FOLD || system.split('\n').length > 2;
  return (
    <Card className="lb-in">
      <CardHeader title="Input" />
      <div className="lb-turns">
        {system && <MessageCard role="System" text={system} fold={fold} />}
        <TurnCards turns={parsed.turns.filter((t) => t.role !== 'System')} />
      </div>
    </Card>
  );
}

// OutputCard is the answer to label, as the message card of the model's turn, then where it came from: the run,
// the operation and the model are the kit's entity links, each to its own page, and a case or a variant is an id.
function OutputCard({ item }: { item: Item }) {
  return (
    <Card className="lb-out">
      <CardHeader title="Output" />
      <div className="lb-turns lb-output"><MessageCard role="Assistant" text={item.output} /></div>
      <div className="lb-meta">
        {item.call_id && <span>call <a className="ent mono" href={href('calls', item.call_id)}>{item.call_id}</a></span>}
        {!item.call_id && item.run_id && (
          <span>run <EntityLink kind="run" name={item.run_id} />{item.case_id && <>, case <span className="mono">{item.case_id}</span></>}</span>
        )}
        {item.operation && <EntityLink kind="operation" name={item.operation} />}
        {item.variant && <span className="mono">{item.variant}</span>}
        {item.model && <EntityLink kind="model" name={item.model} />}
        <span>{reasonText(item.reason)}</span>
      </div>
    </Card>
  );
}

// CriterionRow is one criterion's question and choices. A picked choice is drawn as a selection, in violet, whatever
// its score: green and red say passing and failing, and a choice a person picks is neither. judge is undefined
// before submit, the judge's choice after it, and "" when the judge gave no answer.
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
              className={cx('lb-choice', on && 'on')}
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
        ? <StatusMark tone={judge === mark ? 'ok' : 'fail'} word={`Judge: ${judge}`} className="lb-judge" />
        : <StatusMark tone="none" word="Judge: no answer" className="lb-judge" />)}
    </div>
  );
}
