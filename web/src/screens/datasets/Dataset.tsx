// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A dataset's page at #/datasets/<name>: its counts, its cases with the held-out ones marked (the open ones
// in the address, ?case=<id>), a sheet that adds cases from a .jsonl file and the drawer that edits its
// description. CallEval puts a call's scores and "Add to dataset" in the call viewer. Case text, captured
// text and score comments come from outside callers: they are only ever React text, never markup, a link
// or an image source, and never logged.
import { useCallback, useEffect, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components, operations } from '../../api/schema';
import type { CallRow, CaptureText } from '../../api/types';
import { count, dateShort, NONE, twoDecimals } from '../../lib/format';
import { valueLine } from '../../lib/valueWords';
import { useApi } from '../../lib/useApi';
import { can, type Session, useSession } from '../../session/session';
import { href, replaceHash, useRoute } from '../../shell/route';
import { useColumns } from '../../ui/columns';
import { ColumnsMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Section, Select } from '../../ui/form';
import { Icon } from '../../ui/Icon';
import { Button, Card, EmptyState, ErrorState, Field, PageHeader, Pill, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { MessageCard } from '../../ui/MessageCard';
import { NoteField } from '../../ui/NoteField';
import { SetApplied } from '../../ui/SetApplied';
import { Sheet } from '../../ui/Sheet';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { ValueRows } from '../../ui/ValueRows';
import { TurnCards } from '../calls/CallParts';
import { type Parsed, parseRequest, parseResponse } from '../calls/capture';
import { SUBJECTS } from '../evals/suite';
import { headerProblem } from '../registry/registry';
import { EditDescriptionDrawer, kindWord } from './DatasetsBulk';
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

// seesHoldout reports whether the session may see held-out cases: a signed-in person of any role,
// or an admin key. Held-out cases decide gates, so a key below admin sees their counts only.
export const seesHoldout = (s: Session) => s.principal?.kind === 'user' || s.principal?.role === 'admin';

// oneLine is text on one line, cut at 120 characters. It counts code points, not UTF-16 units, so
// the cut never splits an emoji.
function oneLine(text: string): string {
  const flat = [...text.replace(/\s+/g, ' ').trim()];
  return flat.length > 120 ? `${flat.slice(0, 120).join('')}...` : flat.join('');
}

// ask is a case's input in its row: one line on a wide screen and two on a phone, where one line told too little to
// tell two cases apart (datasets.css cuts it); all of it is in its tooltip, as the table gives a text it cuts.
// An input with no text is nothing, so the table draws its dash.
const ask = (text: string) => (text ? <span className="ds-ask" title={text}>{text}</span> : '');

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
  const choices = Object.entries(l.choices).map(([name, key]) => `${name} = ${String(key)}`).join(', ') || NONE;
  const codes = Array.isArray(l.codes) && l.codes.length ? ` (codes: ${l.codes.join(', ')})` : '';
  return `${who}: ${choices}${codes}`;
}

// expectedText is the expected answer on one line: a string as it is, labels as "ana: helpful = yes"
// joined by "; ", any other value in words (valueLine), and nothing for none: the table draws its dash there.
function expectedText(v: unknown): string {
  if (v === undefined || v === null) return '';
  if (isLabels(v)) return oneLine(v.map(labelText).join('; '));
  return oneLine(valueLine(v, Infinity));
}

// Expected is the expected answer whole: a string as it is, each person's labels on a line, any other
// value as rows (ValueRows), and the dash for none.
function Expected({ v }: { v: unknown }) {
  if (v === undefined || v === null) return <dd className="muted">{NONE}</dd>;
  if (isLabels(v)) return <dd className="ds-pre">{v.map(labelText).join('\n')}</dd>;
  if (typeof v === 'string') return <dd className="ds-pre">{v}</dd>;
  return <dd><ValueRows value={v} /></dd>;
}

// Facts is what the dataset belongs to and holds: its operation or rubric as a tag (for a dataset of traces or
// sessions, the words for them), its description, and its counts. The kind is the header's chip. A row with
// nothing to show is left out, and so is the list when no row is left.
function Facts({ d, holdout }: { d: DatasetInfo; holdout: boolean }) {
  const subject = d.subject && d.subject !== 'call' ? SUBJECTS.find((s) => s.value === d.subject)?.label : undefined;
  return (
    <Card className="ds-facts">
      {(d.operation || d.rubric || subject || d.description) && (
        <dl className="ds-dl">
          {d.operation && <div><dt>Operation</dt><dd><EntityLink kind="operation" name={d.operation} variant="tag" /></dd></div>}
          {d.rubric && <div><dt>Rubric</dt><dd><EntityLink kind="label" name={d.rubric} variant="tag" /></dd></div>}
          {subject && <div><dt>Cases are</dt><dd>{subject}</dd></div>}
          {d.description && <div><dt>Description</dt><dd>{d.description}</dd></div>}
        </dl>
      )}
      <p className="ds-counts">{`${plural(d.cases, 'case', 'cases')}, ${count(d.dev)} dev, ${count(d.holdout)} held out`}</p>
      {!holdout && d.holdout > 0 && (
        <p className="ds-hidden muted">
          {`${plural(d.holdout, 'held-out case is', 'held-out cases are')} hidden from this key. People signed in and admin keys see them.`}
        </p>
      )}
    </Card>
  );
}

// Turns is a request's or a response's turns as the message cards the trace and call pages draw (a tool call's
// arguments as rows, thinking folded away), or its text as it is in a code card.
function Turns({ parsed, part }: { parsed: Parsed; part: 'request' | 'response' }) {
  if ('raw' in parsed) return <div className="ds-turns"><MessageCard role={part} text={parsed.raw} format="code" meta={parsed.cut ? 'cut' : undefined} /></div>;
  if (!parsed.turns.length) return <span className="muted">{NONE}</span>;
  return <div className="ds-turns"><TurnCards turns={parsed.turns} /></div>;
}

// CaseDetail is a case in full under its row: the whole input, the expected answer and the recorded output.
function CaseDetail({ c }: { c: Case }) {
  return (
    <dl className="ds-detail">
      <div><dt>Input</dt><dd><Turns part="request" parsed={parseRequest(JSON.stringify(c.input ?? null))} /></dd></div>
      <div><dt>Expected</dt><Expected v={c.expected} /></div>
      <div>
        <dt>Output</dt>
        <dd>{c.recorded ? <Turns part="response" parsed={parseResponse(JSON.stringify(c.recorded))} /> : <span className="muted">{NONE}</span>}</dd>
      </div>
    </dl>
  );
}

// A plain tuple, not `as const`: ListBody's noun is `string | [one: string, many: string]`, and a readonly pair
// is not assignable to it.
const CASE_NOUN: [string, string] = ['case', 'cases'];

// Cases is the table of a dataset's cases, a page at a time. A click on a row, or on its id, opens the case in
// full under it; a click on its call link only follows the link. The open cases are the address's ?case=<id>,
// one for each, so a link to the page opens them again and a reload keeps them; opening one adds no history
// entry. reloads counts the writes the page made, and onAdd opens the sheet that adds cases, for who may.
function Cases({ d, holdout, reloads, onAdd }: { d: DatasetInfo; holdout: boolean; reloads: number; onAdd?(): void }) {
  const name = d.name;
  const [side, setSide] = useState<Side>('all');
  const query = { split: side === 'all' ? undefined : side, include_holdout: holdout ? true : undefined };
  const first = useApi<CasePage>(casesPath(name), query);
  // more holds the pages after the first; it counts only while base is the first page it followed.
  const [more, setMore] = useState<{ base?: CasePage; cases: Case[]; next?: string }>({ cases: [] });
  // moreError is why a later page did not load; like more, it counts only for the first page it followed.
  const [moreError, setMoreError] = useState<{ base: CasePage; error: unknown }>();
  const [busy, setBusy] = useState(false);
  const address = useRoute().query;
  const asked = address.getAll('case').join('\n');
  const open = useMemo<ReadonlySet<string>>(() => new Set(asked ? asked.split('\n') : []), [asked]);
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
      setMoreError({ base, error: e });
    } finally {
      setBusy(false);
    }
  };
  const failedMore = moreError && moreError.base === base ? moreError.error : undefined;

  const toggle = useCallback((id: string) => {
    const now = new Set(open);
    if (!now.delete(id)) now.add(id);
    const q = new URLSearchParams(address);
    q.delete('case');
    for (const c of now) q.append('case', c);
    const rest = q.toString();
    replaceHash(`${href('datasets', name)}${rest ? `?${rest}` : ''}`);
  }, [open, address, name]);
  const columns = useMemo<Column<Case>[]>(() => [
    {
      key: 'case', header: 'Case', cell: (c) => (
        <button type="button" className="ds-id" title={c.id} aria-expanded={open.has(c.id)} onClick={() => toggle(c.id)}>
          <Icon name={open.has(c.id) ? 'chev' : 'chevr'} size={12} />
          <span className="mono">{c.id}</span>
        </button>
      ),
    },
    {
      key: 'side', header: 'Side', phone: 'end', phoneLabel: false,
      // A side is a kind of case: plain text in the secondary tone.
      cell: (c) => <span className="muted">{c.split === 'holdout' ? 'held out' : 'dev'}</span>,
    },
    { key: 'input', header: 'Input', maxWidth: '300px', phone: 'line', phoneLabel: true, cell: (c) => ask(oneLine(lastAsk(c.input))) },
    { key: 'expected', header: 'Expected', maxWidth: '220px', phone: 'line', phoneLabel: true, cell: (c) => expectedText(c.expected) },
    { key: 'output', header: 'Output', phone: 'hide', phoneLabel: true, cell: (c) => (c.recorded != null ? 'recorded' : '') },
    {
      key: 'call', header: 'Call', phone: 'hide', phoneLabel: true,
      cell: (c) => (c.meta?.call_id ? <a className="ent mono ds-call" title={c.meta.call_id} href={href('calls', c.meta.call_id)}>{c.meta.call_id}</a> : ''),
    },
    { key: 'changed', header: 'Changed', align: 'right', phone: 'hide', phoneLabel: true, cell: (c) => (c.valid_from ? dateShort(c.valid_from) : '') },
  ], [open, toggle]);
  const cols = useColumns('dataset-cases', columns);

  const sides: { value: Side; label: string }[] = [{ value: 'all', label: 'All' }, { value: 'dev', label: 'Dev' }];
  if (holdout) sides.push({ value: 'holdout', label: 'Held out' });
  // total is how many cases the side holds; a key that sees no held-out case counts the dev ones.
  const total = side === 'dev' ? d.dev : side === 'holdout' ? d.holdout : holdout ? d.cases : d.dev;

  return (
    <Card className="ds-list">
      <Toolbar label="Cases" end={<ColumnsMenu {...cols.menu} />}>
        <Segmented<Side> label="Side" value={side} options={sides} onChange={setSide} />
      </Toolbar>
      <ListBody label="Cases" className="ds-cases" noun={CASE_NOUN} loading={first.loading && !base}
        error={first.error ?? failedMore} onRetry={first.error ? first.reload : () => void loadMore()}
        count={base ? rows.length : undefined} total={total} filtered={side !== 'all'} onClear={() => setSide('all')}
        empty={{
          icon: 'table', title: 'No cases here', body: 'Cases added from a file, from a call or with bobr dataset add show here.',
          action: onAdd && <Button onClick={onAdd}>Add from a file</Button>,
        }}
        onMore={next ? () => void loadMore() : undefined} busy={busy}>
        <DataTable label="Cases" rows={rows} columns={cols.columns} rowKey={(c) => c.id} onRowClick={(c) => toggle(c.id)}
          subRows={(c) => (open.has(c.id) ? <CaseDetail c={c} /> : undefined)} />
      </ListBody>
    </Card>
  );
}

// AddFile is the sheet that sends a .jsonl file's text to putCases as it is: Check as a dry run, Add for real.
// After an add it closes and a toast says what was written. Its buttons stand as a run's do: Cancel, the dry
// run, then the filled one.
function AddFile({ name, onClose, onAdded }: { name: string; onClose(): void; onAdded(): void }) {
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
      reason: reason.trim() ? headerProblem(reason) : undefined,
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
        reason: reason.trim() || undefined,
        onBehalfOf: behalf.trim() || undefined,
        dryRun,
      });
      if (dryRun) {
        setAnswer(`${count(c.added)} to add, ${count(c.changed)} to change, ${count(c.unchanged)} unchanged`);
      } else {
        onAdded();
        onClose();
        toast(`Added ${plural(c.added, 'case', 'cases')} to ${name}, changed ${count(c.changed)} and left ${count(c.unchanged)} unchanged.`);
      }
    } catch (e) {
      setFailure(messageOf(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Sheet title="Add cases from a file" onClose={onClose}
      primary={
        <>
          <Button disabled={busy} onClick={() => void send(true)}>Check</Button>
          <Button variant="primary" disabled={busy} onClick={() => void send(false)}>Add</Button>
        </>
      }
      footer={failure
        ? <p className="ds-say ds-bad" role="alert">{failure}</p>
        : answer && <span className="ds-say" role="status">{answer}</span>}>
      <Section title="Cases" hint="One case per line, as bobr dataset add reads it.">
        <Field label="File" error={problems.file}>
          <input className="input ds-file" type="file" accept=".jsonl,.ndjson" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
        </Field>
      </Section>
      <Section title="Note" hint="Kept with the change in the history.">
        <NoteField value={reason} onChange={setReason} error={problems.reason} />
        <Field label="On behalf of" hint="Optional: the issue or person this is for" error={problems.behalf}>
          <input className="input" value={behalf} autoComplete="off" onChange={(e) => setBehalf(e.target.value)} />
        </Field>
      </Section>
    </Sheet>
  );
}

export function DatasetPage({ name }: { name: string }) {
  const session = useSession();
  const holdout = seesHoldout(session);
  const ds = useApi<DatasetInfo>(`/admin/v1/eval/datasets/${encodeURIComponent(name)}`);
  const [adding, setAdding] = useState(false);
  const [reloads, setReloads] = useState(0);
  const [editing, setEditing] = useState(false);
  const [edited, setEdited] = useState<{ message: string; result: Parameters<Parameters<typeof EditDescriptionDrawer>[0]['onApplied']>[0] }>();
  const d = ds.data;
  // A labels dataset is written only by its label queue: it has neither button.
  const canAdd = d?.kind === 'cases' && can(session, 'change');

  let body;
  if (is404(ds.error)) {
    body = <EmptyState gone icon="table" title={`No dataset named ${name}`} action={<Button href={href('datasets')}>All datasets</Button>} />;
  } else if (ds.error) {
    body = <ErrorState error={ds.error} onRetry={ds.reload} />;
  } else if (d) {
    body = (
      <>
        <Facts d={d} holdout={holdout} />
        <Cases d={d} holdout={holdout} reloads={reloads} onAdd={canAdd ? () => setAdding(true) : undefined} />
      </>
    );
  }
  // The kind stands beside the title in plain text, as the list's Kind column says it: a dataset has no state, and
  // no id but its name, so the header has no chip.
  return (
    <>
      <PageHeader
        icon="table" title={name} label={name}
        crumbs={[{ label: 'Datasets', href: '#/datasets' }]}
        status={d && <span className="muted">{kindWord(d.kind)}</span>}
        actions={canAdd && (
          <>
            <Button size="sm" onClick={() => setEditing(true)}>Edit description</Button>
            <Button size="sm" variant="primary" onClick={() => setAdding(true)}>Add from a file</Button>
          </>
        )}
      />
      <div className="scroll">
        <div className="content">{body}</div>
      </div>
      {adding && canAdd && (
        <AddFile name={name} onClose={() => setAdding(false)}
          onAdded={() => {
            ds.reload();
            setReloads((n) => n + 1);
          }} />
      )}
      {editing && canAdd && d && (
        <EditDescriptionDrawer picked={[d]}
          onClose={() => {
            setEditing(false);
            ds.reload();
          }}
          onApplied={(result, message) => {
            setEditing(false);
            setEdited({ result, message });
            ds.reload();
          }} />
      )}
      {edited && <SetApplied message={edited.message} result={edited.result} onClose={() => setEdited(undefined)} onUndone={ds.reload} />}
    </>
  );
}

// ---- the call viewer ----

function ScoreRow({ s }: { s: Score }) {
  let shown;
  if (s.state === 'grader_error') shown = <StatusMark value={s.state} word />;
  else if (s.state === 'unscored') shown = <span className="muted">unscored</span>;
  else shown = <span className="ds-sv">{s.choice ?? (s.value != null ? twoDecimals(s.value) : NONE)}</span>;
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
        {/* Where the score came from, a judge's too, is an outlined pill: violet is for what is selected. */}
        <Pill>{source}</Pill>
      </div>
      {s.comment && <div className="ds-sc-c muted">{s.comment}</div>}
    </div>
  );
}

// onCount hears how many scores the call has: 0 when the route has none for it, and nothing (undefined) while they
// load and when they cannot be read, which the line below then says itself.
function Scores({ callId, onCount }: { callId: string; onCount?(n: number | undefined): void }) {
  const { data, error, reload } = useApi<CallScores>(`/admin/v1/calls/${encodeURIComponent(callId)}/scores`);
  const n = data ? (data.scores?.length ?? 0) : error && is404(error) ? 0 : undefined;
  useEffect(() => {
    onCount?.(n);
  }, [n, onCount]);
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
    const p = reason.trim() ? headerProblem(reason) : undefined;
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
      const c = await api.sendText<CaseCounts>('POST', casesPath(name), `${JSON.stringify(line)}\n`, NDJSON, { reason: reason.trim() || undefined });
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
          <Select value={name} options={options.map((d) => ({ value: d.name, label: d.name }))} onChange={setPicked} />
        </Field>
        <NoteField value={reason} onChange={setReason} error={problem} />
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
// attempt's; the call id is the first attempt's. onCount hears how many scores the call has, as the list here
// reads them: a holder that shows the count (the call's Feedback tab) needs no second read of the same route.
export function CallEval({ id, attempts, onCount }: { id: string; attempts: CallRow[]; onCount?(n: number | undefined): void }) {
  const session = useSession();
  const [open, setOpen] = useState(false);
  const callId = attempts[0]?.call_id || id;
  const offer = can(session, 'change') && offers(attempts);
  return (
    <div className="ds-ev">
      <h3 className="ps-h">Scores</h3>
      <Scores callId={callId} onCount={onCount} />
      {offer && (open
        ? <AddCall id={id} callId={callId} attempts={attempts} />
        : <Button size="sm" className="ds-ev-btn" onClick={() => setOpen(true)}>Add to dataset</Button>)}
    </div>
  );
}
