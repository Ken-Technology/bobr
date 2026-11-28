// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A dataset's page at #/datasets/<name>: its counts, its cases with the held-out ones marked, and
// adding cases from a .jsonl file. CallEval puts a call's scores and "Add to dataset" in the call
// viewer. Case text, captured text and score comments come from outside callers: they are only ever
// React text, never markup, a link or an image source, and never logged.
import { useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components, operations } from '../../api/schema';
import type { CallRow, CaptureText } from '../../api/types';
import { count, dateShort } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, type Session, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Icon } from '../../ui/Icon';
import { Button, Card, EmptyState, ErrorState, Field, PageHeader, Pill, Segmented, Status } from '../../ui/kit';
import { type Parsed, parseRequest, parseResponse } from '../calls/capture';
import { headerProblem } from '../registry/registry';
import './datasets.css';

type S = components['schemas'];
// Ok is an operation's 200 JSON answer. Indexing operations[Op] directly does not type-check for a
// generic Op, so the answer is read with infer.
type Ok<Op extends keyof operations> = operations[Op]['responses'] extends { 200: { content: { 'application/json': infer T } } } ? T : never;
export type DatasetInfo = Ok<'getDataset'>;
export type CasePage = Ok<'listCases'>;
export type CaseCounts = Ok<'putCases'>;
export type CallScores = Ok<'listCallScores'>;
export type Case = S['Case'];
type Score = S['Score'];
type Label = S['CaseLabel'];
type DatasetList = Ok<'listDatasets'>;
type Side = 'all' | 'dev' | 'holdout';

const NDJSON = 'application/x-ndjson';
const MAX_FILE = 10 * 1024 * 1024;
const casesPath = (name: string) => `/admin/v1/eval/datasets/${encodeURIComponent(name)}/cases`;
const is404 = (e: unknown) => e instanceof ApiError && e.status === 404;
const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : 'bobr did not answer. Try again.');
const plural = (n: number, one: string, many: string) => (n === 1 ? `1 ${one}` : `${count(n)} ${many}`);
const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');

// seesHoldout reports whether the session may see held-out cases: a signed-in person of any role,
// or an admin key. Held-out cases decide gates, so a key below admin sees their counts only.
export const seesHoldout = (s: Session) => s.principal?.kind === 'user' || s.principal?.role === 'admin';

// oneLine is text on one line, cut at 120 characters. It counts code points, not UTF-16 units, so
// the cut never splits an emoji.
function oneLine(text: string): string {
  const flat = [...text.replace(/\s+/g, ' ').trim()];
  return flat.length > 120 ? `${flat.slice(0, 120).join('')}...` : flat.join('');
}

// lastAsk is the text of the input's last user message.
function lastAsk(input: Case['input']): string {
  const m = [...(input?.messages ?? [])].reverse().find((x) => x.role === 'user');
  return (m?.content ?? []).filter((p) => p.type === 'text').map((p) => p.text ?? '').join(' ');
}

// isLabels reports whether an expected answer is a labelled example's labels: a list of CaseLabel.
function isLabels(v: unknown): v is Label[] {
  return Array.isArray(v) && v.length > 0 && v.every((l) => isObj(l) && typeof l.labeler === 'string' && isObj(l.choices));
}

// labelText is one person's labels as "ana: helpful = yes": the labeler's name before the @, then
// each criterion's choice, then any codes.
function labelText(l: Label): string {
  const at = l.labeler.indexOf('@');
  const who = at > 0 ? l.labeler.slice(0, at) : l.labeler;
  const choices = Object.entries(l.choices).map(([name, key]) => `${name} = ${String(key)}`).join(', ') || '-';
  const codes = Array.isArray(l.codes) && l.codes.length ? ` (codes: ${l.codes.join(', ')})` : '';
  return `${who}: ${choices}${codes}`;
}

// expectedText is the expected answer on one line: a string as it is, labels as "ana: helpful = yes"
// joined by "; ", any other JSON as compact JSON, and "-" for none.
function expectedText(v: unknown): string {
  if (v === undefined || v === null) return '-';
  if (isLabels(v)) return oneLine(v.map(labelText).join('; '));
  return oneLine(typeof v === 'string' ? v : JSON.stringify(v));
}

// expectedFull is the expected answer whole: a string as it is, each person's labels on a line, any
// other JSON indented, and "-" for none.
function expectedFull(v: unknown): string {
  if (v === undefined || v === null) return '-';
  if (isLabels(v)) return v.map(labelText).join('\n');
  return typeof v === 'string' ? v : JSON.stringify(v, null, 2);
}

function Facts({ d, holdout }: { d: DatasetInfo; holdout: boolean }) {
  return (
    <Card className="ds-facts">
      <dl className="ds-dl">
        <div><dt>Kind</dt><dd>{d.kind}</dd></div>
        {d.kind === 'labels'
          ? <div><dt>Rubric</dt><dd className="mono">{d.rubric || '-'}</dd></div>
          : <div><dt>Operation</dt><dd className="mono">{d.operation || '-'}</dd></div>}
        {d.description && <div><dt>Description</dt><dd>{d.description}</dd></div>}
      </dl>
      <p className="ds-counts">{`${plural(d.cases, 'case', 'cases')}, ${count(d.dev)} dev, ${count(d.holdout)} held out`}</p>
      {!holdout && d.holdout > 0 && (
        <p className="ds-hidden muted">
          {`${plural(d.holdout, 'held-out case is', 'held-out cases are')} hidden from this key. People signed in and admin keys see them.`}
        </p>
      )}
    </Card>
  );
}

// Turns is a request's or a response's turns, each under its role, or its text as it is.
function Turns({ parsed }: { parsed: Parsed }) {
  if ('raw' in parsed) return <div className="ds-pre">{parsed.raw}{parsed.cut && <span className="muted"> (cut)</span>}</div>;
  if (!parsed.turns.length) return <span className="muted">-</span>;
  return (
    <div className="ds-turns">
      {parsed.turns.map((t, i) => (
        <div key={i}>
          <div className="ds-role">
            {t.role}
            {t.kind === 'tool_call' && <> - tool call <span className="mono">{t.name}</span></>}
            {t.kind === 'tool_result' && ' - tool result'}
            {t.kind === 'thinking' && ' - thinking'}
          </div>
          <div className={cx('ds-pre', (t.kind === 'tool_call' || t.kind === 'tool_result') && 'mono')}>{t.text}</div>
        </div>
      ))}
    </div>
  );
}

// CaseDetail is a case in full under its row: the whole input, the expected answer and the recorded output.
function CaseDetail({ c }: { c: Case }) {
  const none = c.expected === undefined || c.expected === null;
  const json = !none && typeof c.expected !== 'string' && !isLabels(c.expected);
  return (
    <dl className="ds-detail">
      <div><dt>Input</dt><dd><Turns parsed={parseRequest(JSON.stringify(c.input ?? null))} /></dd></div>
      <div><dt>Expected</dt><dd className={cx('ds-pre', json && 'mono', none && 'muted')}>{expectedFull(c.expected)}</dd></div>
      <div>
        <dt>Output</dt>
        <dd>{c.recorded ? <Turns parsed={parseResponse(JSON.stringify(c.recorded))} /> : <span className="muted">-</span>}</dd>
      </div>
    </dl>
  );
}

// CaseRow is a case on one line. A click on the row, or Enter on its id, opens the case in full
// under it; a click on its call link only follows the link.
function CaseRow({ c }: { c: Case }) {
  const [open, setOpen] = useState(false);
  const callId = c.meta?.call_id;
  return (
    <div className={cx('ds-case', open && 'on')}>
      <div
        className="ds-cr"
        onClick={(e) => {
          if (!(e.target instanceof Element && e.target.closest('a'))) setOpen((o) => !o);
        }}
      >
        <button type="button" className="ds-id" aria-expanded={open}>
          <Icon name={open ? 'chev' : 'chevr'} size={12} />
          <span className="mono ds-name">{c.id}</span>
        </button>
        <span>{c.split === 'holdout' ? <Pill tone="amber">held out</Pill> : <Pill tone="outline">dev</Pill>}</span>
        <span className="ds-ell ds-in">{oneLine(lastAsk(c.input))}</span>
        <span className="ds-ell ds-ex muted">{expectedText(c.expected)}</span>
        <span className="muted ds-opt">{c.recorded != null ? 'recorded' : '-'}</span>
        <span className="ds-ell ds-opt">{callId ? <a className="mono" href={href('calls', callId)}>{callId}</a> : <span className="muted">-</span>}</span>
        <span className="muted ds-r ds-opt">{c.valid_from ? dateShort(c.valid_from) : '-'}</span>
      </div>
      {open && <CaseDetail c={c} />}
    </div>
  );
}

// Cases is the table of a dataset's cases, a page at a time. reloads counts the writes the page made.
function Cases({ name, holdout, reloads }: { name: string; holdout: boolean; reloads: number }) {
  const [side, setSide] = useState<Side>('all');
  const query = { split: side === 'all' ? undefined : side, include_holdout: holdout ? true : undefined };
  const first = useApi<CasePage>(casesPath(name), query);
  // more holds the pages after the first; it counts only while base is the first page it followed.
  const [more, setMore] = useState<{ base?: CasePage; cases: Case[]; next?: string }>({ cases: [] });
  const [moreError, setMoreError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const { reload } = first;
  useEffect(() => {
    if (reloads) reload();
  }, [reloads, reload]);

  const base = first.data;
  const mine = base !== undefined && more.base === base;
  const rows = [...(base?.cases ?? []), ...(mine ? more.cases : [])];
  const next = mine ? more.next : base?.next_cursor;

  const loadMore = async () => {
    if (!base || !next) return;
    setBusy(true);
    setMoreError(undefined);
    try {
      const page = await api.get<CasePage>(casesPath(name), { ...query, cursor: next });
      setMore((m) => ({ base, cases: [...(m.base === base ? m.cases : []), ...page.cases], next: page.next_cursor }));
    } catch (e) {
      setMoreError(e);
    } finally {
      setBusy(false);
    }
  };

  const sides: { value: Side; label: string }[] = [{ value: 'all', label: 'All' }, { value: 'dev', label: 'Dev' }];
  if (holdout) sides.push({ value: 'holdout', label: 'Held out' });

  let body;
  if (first.error) body = <ErrorState error={first.error} onRetry={first.reload} />;
  else if (!base) body = null;
  else if (!rows.length) body = <EmptyState title="No cases here" />;
  else {
    body = (
      <>
        <div className="ds-cr th">
          <span>Case</span>
          <span>Side</span>
          <span>Input</span>
          <span>Expected</span>
          <span className="ds-opt">Output</span>
          <span className="ds-opt">Call</span>
          <span className="ds-r ds-opt">Changed</span>
        </div>
        {rows.map((c) => <CaseRow key={c.id} c={c} />)}
        {(next || moreError !== undefined) && (
          <div className="ds-more">
            {moreError !== undefined && <span className="ds-err">{messageOf(moreError)}</span>}
            {next && <Button size="sm" disabled={busy} onClick={() => void loadMore()}>Load more</Button>}
          </div>
        )}
      </>
    );
  }
  return (
    <>
      <div className="ds-bar">
        <Segmented<Side> label="Side" value={side} options={sides} onChange={setSide} />
      </div>
      <Card className="ds-list">{body}</Card>
    </>
  );
}

// AddFile sends a .jsonl file's text to putCases as it is: Check as a dry run, Add for real.
function AddFile({ name, onAdded }: { name: string; onAdded(): void }) {
  const [file, setFile] = useState<File | null>(null);
  const [reason, setReason] = useState('');
  const [behalf, setBehalf] = useState('');
  const [problems, setProblems] = useState<{ file?: string; reason?: string; behalf?: string }>({});
  const [answer, setAnswer] = useState<string>();
  const [failure, setFailure] = useState<string>();
  const [busy, setBusy] = useState(false);

  const send = async (dryRun: boolean) => {
    const found = {
      file: !file ? 'Pick a file.' : file.size > MAX_FILE ? 'This file is over 10 MiB. Use bobr dataset add --file.' : undefined,
      reason: reason.trim() ? headerProblem(reason) : 'Say why you add these cases.',
      behalf: headerProblem(behalf),
    };
    setProblems(found);
    setAnswer(undefined);
    setFailure(undefined);
    if (!file || found.file || found.reason || found.behalf) return;
    setBusy(true);
    try {
      const text = await file.text();
      const c = await api.sendText<CaseCounts>('POST', casesPath(name), text, NDJSON, {
        reason: reason.trim(),
        onBehalfOf: behalf.trim() || undefined,
        dryRun,
      });
      setAnswer(dryRun
        ? `${count(c.added)} to add, ${count(c.changed)} to change, ${count(c.unchanged)} unchanged`
        : `Added ${count(c.added)}, changed ${count(c.changed)}, ${count(c.unchanged)} unchanged`);
      if (!dryRun) onAdded();
    } catch (e) {
      setFailure(messageOf(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="ds-add">
      <form aria-label="Add cases from a file" onSubmit={(e) => e.preventDefault()}>
        <div className="ds-fields">
          <Field label="File" hint="One case per line, as bobr dataset add reads it" error={problems.file}>
            <input className="input ds-file" type="file" accept=".jsonl,.ndjson" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
          </Field>
          <Field label="Reason" error={problems.reason}>
            <input className="input" value={reason} autoComplete="off" onChange={(e) => setReason(e.target.value)} />
          </Field>
          <Field label="On behalf of" hint="Optional: the issue or person this is for" error={problems.behalf}>
            <input className="input" value={behalf} autoComplete="off" onChange={(e) => setBehalf(e.target.value)} />
          </Field>
        </div>
        <div className="ds-acts">
          <Button size="sm" disabled={busy} onClick={() => void send(true)}>Check</Button>
          <Button size="sm" variant="primary" disabled={busy} onClick={() => void send(false)}>Add</Button>
          {answer && <span className="ds-ans" role="status">{answer}</span>}
        </div>
        {failure && <p className="ds-err" role="alert">{failure}</p>}
      </form>
    </Card>
  );
}

export function DatasetPage({ name }: { name: string }) {
  const session = useSession();
  const holdout = seesHoldout(session);
  const ds = useApi<DatasetInfo>(`/admin/v1/eval/datasets/${encodeURIComponent(name)}`);
  const [adding, setAdding] = useState(false);
  const [reloads, setReloads] = useState(0);
  const d = ds.data;
  const canAdd = d?.kind === 'cases' && can(session, 'change');

  let body;
  if (is404(ds.error)) {
    body = <EmptyState title={`No dataset named ${name}`} action={<a className="link" href="#/datasets">All datasets</a>} />;
  } else if (ds.error) {
    body = <ErrorState error={ds.error} onRetry={ds.reload} />;
  } else if (d) {
    body = (
      <>
        {adding && canAdd && (
          <AddFile
            name={name}
            onAdded={() => {
              ds.reload();
              setReloads((n) => n + 1);
            }}
          />
        )}
        <Facts d={d} holdout={holdout} />
        <Cases name={name} holdout={holdout} reloads={reloads} />
      </>
    );
  }
  return (
    <>
      <PageHeader
        icon="table"
        title={<span className="mono">{name}</span>}
        crumbs={[{ label: 'Datasets', href: '#/datasets' }]}
        actions={canAdd && <Button size="sm" aria-expanded={adding} onClick={() => setAdding((a) => !a)}>Add from a file</Button>}
      />
      <div className="scroll">
        <div className="content">{body}</div>
      </div>
    </>
  );
}

// ---- the call viewer ----

function ScoreRow({ s }: { s: Score }) {
  let shown;
  if (s.state === 'grader_error') shown = <Status tone="warn">grader error</Status>;
  else if (s.state === 'unscored') shown = <span className="muted">unscored</span>;
  else shown = <span className="ds-sv">{s.choice ?? (s.value != null ? s.value.toFixed(2) : '-')}</span>;
  const source = s.source === 'judge'
    ? ['judge', s.judge, s.judge_version != null && `v${s.judge_version}`].filter(Boolean).join(' ')
    : s.source;
  return (
    <div className="ds-sc">
      <div className="ds-sc-r">
        <span className="ds-sc-n">
          <span className="mono">{s.name}</span>
          {s.criterion && <span className="muted"> {s.criterion}</span>}
        </span>
        {shown}
        <Pill tone={s.source === 'judge' ? 'violet' : 'outline'}>{source}</Pill>
      </div>
      {s.comment && <div className="ds-sc-c muted">{s.comment}</div>}
    </div>
  );
}

function Scores({ callId }: { callId: string }) {
  const { data, error, reload } = useApi<CallScores>(`/admin/v1/calls/${encodeURIComponent(callId)}/scores`);
  if (error && !is404(error)) {
    return (
      <p className="ds-none muted">
        Scores could not be read. <button type="button" className="ds-link" onClick={reload}>Try again</button>
      </p>
    );
  }
  if (!data && !error) return null;
  const scores = data?.scores ?? [];
  if (!scores.length) return <p className="ds-none muted">No scores on this call.</p>;
  return <div className="ds-scores">{scores.map((s, i) => <ScoreRow key={s.id || i} s={s} />)}</div>;
}

// parseObject is text parsed as JSON when it is an object, else undefined.
function parseObject(text: string): Record<string, unknown> | undefined {
  try {
    const v: unknown = JSON.parse(text);
    return isObj(v) ? v : undefined;
  } catch {
    return undefined;
  }
}

// caseLine is the case a captured call becomes: its request as the input, its response as the
// recorded output, and where it came from. It has no expected answer. Undefined when the request
// is not a JSON object.
export function caseLine(callId: string, attempts: CallRow[], capture: CaptureText): Case | undefined {
  const input = parseObject(capture.request ?? '');
  if (!input) return undefined;
  const recorded = parseObject(capture.response ?? '');
  const last = attempts[attempts.length - 1];
  const meta = Object.fromEntries(
    Object.entries({ call_id: callId, tenant: last?.tenant, entity: last?.entity, unit: last?.unit_key }).filter(([, v]) => v),
  ) as Case['meta'];
  return {
    id: callId,
    input: input as Case['input'],
    ...(recorded && { recorded: recorded as S['Response'] }),
    meta,
  };
}

// offers reports whether a call may become a case: a production call (source gateway, no run tag)
// that kept its text, with no sensitive attempt and no privacy requirement.
function offers(attempts: CallRow[]): boolean {
  const first = attempts[0];
  return (
    first !== undefined &&
    (!first.source || first.source === 'gateway') &&
    !first.run &&
    !attempts.some((a) => a.sensitive || a.privacy) &&
    attempts.some((a) => a.has_capture)
  );
}

const DONE: Record<'added' | 'changed' | 'unchanged', (name: string) => string> = {
  added: (n) => `Added to ${n}.`,
  changed: (n) => `Updated in ${n}.`,
  unchanged: (n) => `Already in ${n}.`,
};

function AddCall({ id, callId, attempts }: { id: string; callId: string; attempts: CallRow[] }) {
  const op = attempts[0]?.operation ?? '';
  const list = useApi<DatasetList>('/admin/v1/eval/datasets');
  const options = (list.data?.datasets ?? []).filter((d) => d.kind === 'cases' && d.operation === op);
  const [picked, setPicked] = useState('');
  const [reason, setReason] = useState('');
  const [problem, setProblem] = useState<string>();
  const [failure, setFailure] = useState<string>();
  const [done, setDone] = useState<{ name: string; text: string }>();
  const [busy, setBusy] = useState(false);
  const name = options.some((d) => d.name === picked) ? picked : (options[0]?.name ?? '');

  if (list.error) {
    return (
      <p className="ds-none muted">
        Datasets could not be read. <button type="button" className="ds-link" onClick={list.reload}>Try again</button>
      </p>
    );
  }
  if (!list.data) return null;
  if (!options.length) {
    return <p className="ds-none muted">{`No dataset for ${op}. Create one: bobr dataset create <name> --op ${op}`}</p>;
  }

  const add = async () => {
    const p = reason.trim() ? headerProblem(reason) : 'Say why you add this call.';
    setProblem(p);
    setFailure(undefined);
    setDone(undefined);
    if (p) return;
    setBusy(true);
    try {
      const capture = await api.get<CaptureText>(`/admin/v1/calls/${encodeURIComponent(id)}/capture`);
      if (capture.truncated) {
        setFailure('The captured text was cut, so this call cannot become a case.');
        return;
      }
      const line = caseLine(callId, attempts, capture);
      if (!line) {
        setFailure('The captured request is not JSON, so this call cannot become a case.');
        return;
      }
      const c = await api.sendText<CaseCounts>('POST', casesPath(name), `${JSON.stringify(line)}\n`, NDJSON, { reason: reason.trim() });
      const how = c.added ? 'added' : c.changed ? 'changed' : 'unchanged';
      setDone({ name, text: DONE[how](name) });
    } catch (e) {
      setFailure(messageOf(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form
      className="ds-ev-form"
      aria-label="Add to dataset"
      onSubmit={(e) => {
        e.preventDefault();
        void add();
      }}
    >
      <div className="ds-fields">
        <Field label="Dataset">
          <select className="input" value={name} onChange={(e) => setPicked(e.target.value)}>
            {options.map((d) => <option key={d.name} value={d.name}>{d.name}</option>)}
          </select>
        </Field>
        <Field label="Reason" error={problem}>
          <input className="input" value={reason} autoComplete="off" onChange={(e) => setReason(e.target.value)} />
        </Field>
      </div>
      <div className="ds-acts">
        <Button type="submit" size="sm" variant="primary" disabled={busy}>Add</Button>
        {done && (
          <span className="ds-ans" role="status">
            <span>{done.text}</span> <a href={href('datasets', done.name)}>Open {done.name}</a>
          </span>
        )}
      </div>
      {failure && <p className="ds-err" role="alert">{failure}</p>}
    </form>
  );
}

// CallEval is the call viewer's evals part: the call's scores, and "Add to dataset" when the call
// can become a case and the session may change datasets. id is the panel's id, which may be an
// attempt's; the call id is the first attempt's.
export function CallEval({ id, attempts }: { id: string; attempts: CallRow[] }) {
  const session = useSession();
  const [open, setOpen] = useState(false);
  const callId = attempts[0]?.call_id || id;
  const offer = can(session, 'change') && offers(attempts);
  return (
    <div className="ds-ev">
      <h3 className="ps-h">Scores</h3>
      <Scores callId={callId} />
      {offer && (open
        ? <AddCall id={id} callId={callId} attempts={attempts} />
        : <Button size="sm" className="ds-ev-btn" onClick={() => setOpen(true)}>Add to dataset</Button>)}
    </div>
  );
}
