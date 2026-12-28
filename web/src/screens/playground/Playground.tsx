// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The playground: one run of up to four columns side by side, each a real call through the
// gateway with the same variables and messages, as test spend. Values, messages and answers live
// in this screen's state only: nothing is kept in the browser's storage.
import { useEffect, useId, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Select, TextArea } from '../../ui/form';
import { Button, Card, CardHeader, IconButton, PageHeader } from '../../ui/kit';
import type { PromptSpec, PromptVariable, PromptVersion, Summaries } from '../prompts/shared/types';
import { VariablesForm } from '../prompts/shared/VariablesForm';
import { runModel } from '../registry/opsThinking';
import { byName, opView, type Registry, useRegistry } from '../registry/registry';
import { Column } from './Column';
import { LoadFromCall } from './LoadFromCall';
import { type ColumnResult, columnProblem, type ColumnState, columnVariables, type MessageRow, type Role, runBody, type RunResult, variablesOf } from './run';

const MAX_COLUMNS = 4;
const NO_ROLE = 'Running needs a key with role change or admin';
const FULL = `${MAX_COLUMNS} columns at most`;
const NEEDED = 'The prompt needs a value here';
const ROLES: { value: Role; label: string }[] = [
  { value: 'user', label: 'User' },
  { value: 'assistant', label: 'Assistant' },
  { value: 'system', label: 'System' },
];

interface Entry { key: number; col: ColumnState; result?: ColumnResult }
interface Ref { name: string; version?: number; label?: string }
interface Loaded { data?: PromptVersion; error?: unknown }

const PROMPTS = { label: 'Prompts', href: href('prompts') };

// startColumn is the column the query asks for: prompt with version or label (a prompt alone is
// its latest), and op for the operation.
function startColumn(q: URLSearchParams): ColumnState {
  const col: ColumnState = { source: 'none', prompt: '', operation: q.get('op') ?? '', model: '', thinking: '' };
  const prompt = q.get('prompt');
  if (!prompt) return col;
  const version = Number(q.get('version'));
  if (Number.isInteger(version) && version > 0) return { ...col, source: 'version', prompt, version };
  return { ...col, source: 'label', prompt, label: q.get('label') || 'latest' };
}

// baseRef is the version a column shows, or its draft started from; none for no prompt.
function baseRef(c: ColumnState): Ref | undefined {
  if (!c.prompt) return undefined;
  if (c.source === 'version') return c.version ? { name: c.prompt, version: c.version } : undefined;
  if (c.source === 'label') return c.label ? { name: c.prompt, label: c.label } : undefined;
  if (c.source === 'draft') return { name: c.prompt, version: c.baseVersion };
  return undefined;
}

const refKey = (r: Ref) => `${r.name}@${r.version ?? ''}@${r.label ?? ''}`;

// useVersions reads each version the columns need once, with its includes resolved, and keeps it
// while the screen is open. A read that failed is asked again the next time the refs change.
// refresh, for after a save, asks again for every read by label or newest version: a saved draft
// moves latest, and a label may have moved meanwhile.
function useVersions(refs: (Ref | undefined)[]): { versionOf: (r?: Ref) => Loaded | undefined; refresh: () => void } {
  const [loaded, setLoaded] = useState<Record<string, Loaded>>({});
  const [round, setRound] = useState(0);
  const asked = useRef(new Map<string, boolean>()); // each key read, and whether its version can move
  const wanted = refs.filter((r): r is Ref => r !== undefined);
  const keys = wanted.map(refKey).join('\n');
  useEffect(() => {
    for (const r of wanted) {
      const k = refKey(r);
      if (asked.current.has(k)) continue;
      asked.current.set(k, r.version === undefined);
      const query = r.version !== undefined ? { version: r.version } : r.label ? { label: r.label } : {};
      api.get<PromptVersion>('/admin/v1/prompts/' + encodeURIComponent(r.name), { ...query, resolve: true }).then(
        (data) => setLoaded((l) => ({ ...l, [k]: { data } })),
        (error: unknown) => {
          asked.current.delete(k);
          setLoaded((l) => ({ ...l, [k]: { error } }));
        },
      );
    }
    // keys holds every ref, so the effect runs again only when one changes, or on a refresh.
  }, [keys, round]);
  function refresh() {
    for (const [k, moves] of asked.current) if (moves) asked.current.delete(k);
    setRound((n) => n + 1);
  }
  return { versionOf: (r) => (r ? loaded[refKey(r)] : undefined), refresh };
}

// specOf is the spec a column fills: its draft as edited, else the version loaded for it.
function specOf(c: ColumnState, loaded?: Loaded): PromptSpec | undefined {
  if (c.source === 'none') return undefined;
  if (c.source === 'draft') return c.draft ?? loaded?.data?.spec;
  return loaded?.data?.spec;
}

// opModelOf is the model the column's operation runs, as the registry resolves it; undefined for an operation it
// does not hold (the column's thinking select then offers the six levels).
function opModelOf(r: Registry, name: string): string | undefined {
  const o = name ? byName(r.operations, name) : undefined;
  return o ? runModel(opView(r, o)) : undefined;
}

export function Playground({ query }: { query: URLSearchParams }) {
  const allowed = can(useSession(), 'change');
  const summaries = useApi<Summaries>('/admin/v1/prompts');
  const models = useApi<ApiObject[]>('/admin/v1/objects/model');
  const r = useRegistry();
  const nextKey = useRef(1);
  // The prompt the page was opened on, from its page or its list: the header says which, with the way back to it.
  const opened = query.get('prompt') || undefined;
  const [entries, setEntries] = useState<Entry[]>(() => [{ key: 0, col: startColumn(query) }]);
  const [values, setValues] = useState<Record<string, string>>({});
  const [filled, setFilled] = useState<string[]>([]); // names from an example or a call, listed even when no column declares them
  const [messages, setMessages] = useState<MessageRow[]>([{ role: 'user', text: '' }]);
  const [busy, setBusy] = useState(false);
  const [run, setRun] = useState<string>();
  const [runError, setRunError] = useState<string>();
  // The required variables a press on Run found without a value: each says so under its field until it has one.
  const [missing, setMissing] = useState<string[]>([]);
  const [asked, setAsked] = useState(0);
  const inputs = useRef<HTMLDivElement>(null);
  const messagesBox = useRef<HTMLDivElement>(null);
  const columns = useRef<HTMLDivElement>(null);
  const afterRemove = useRef<number | null>(null);
  const why = useId();

  const { versionOf, refresh } = useVersions(entries.map((e) => baseRef(e.col)));
  const details = entries.map((e) => versionOf(baseRef(e.col)));
  const specs = entries.map((e, i) => specOf(e.col, details[i]));
  const declared = variablesOf(entries.map((e, i) => columnVariables(e.col, specs[i], details[i]?.data?.resolved)));
  const variables: PromptVariable[] = [
    ...declared,
    ...filled.filter((name) => !declared.some((v) => v.name === name)).map((name) => ({ name, required: false })),
  ];
  const first = entries.findIndex((e) => e.col.source !== 'none');
  const examples = (first < 0 ? undefined : specs[first]?.examples) ?? [];
  // A column runs only as it shows: with no problem, and a draft only once its version has loaded. The first
  // column that cannot run says why beside Run; its field says it too, when the reason is one field's.
  const held = entries.flatMap((e, i) => {
    const why = columnProblem(e.col)?.message ?? (e.col.source === 'draft' && !specs[i] ? 'its draft has not loaded' : undefined);
    return why ? [{ why, line: `Column ${i + 1}: ${why}` }] : [];
  })[0];
  const ready = held === undefined;
  // The required variables the server would refuse the run for: the ones never given. A value typed and cleared,
  // or one a call sent as "", is given: the gateway counts a key that holds "" as a value, and so does Run.
  const ungiven = variables.filter((v) => v.required !== false && lookup(values, v.name) === undefined).map((v) => v.name);
  const errors = Object.fromEntries(missing.filter((name) => ungiven.includes(name)).map((name) => [name, NEEDED]));
  // After a press on Run that found a required variable not given, the focus is in the first such field.
  useEffect(() => {
    if (asked) inputs.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [asked]);
  // The outputs of a run come into view as it starts and as its answers arrive: under the settings of three columns,
  // or on a phone, they are below the fold. A run that failed says so over the columns, so that line comes into view
  // instead. Nothing moves when what counts shows already.
  const answered = entries.some((e) => e.result);
  useEffect(() => {
    if (busy || answered) columns.current?.querySelector('.pg-out')?.scrollIntoView?.({ block: 'nearest' });
  }, [busy, answered]);
  const failure = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (runError) failure.current?.scrollIntoView?.({ block: 'nearest' });
  }, [runError]);
  // A removed message takes its Remove with it: the focus goes to the Remove in its place, or to Add message.
  useEffect(() => {
    const to = afterRemove.current;
    afterRemove.current = null;
    if (to === null) return;
    const left = messagesBox.current?.querySelectorAll<HTMLButtonElement>('.pg-msg-x:not(:disabled)') ?? [];
    (left[to] ?? left[left.length - 1] ?? messagesBox.current?.querySelector<HTMLElement>('.pg-msg-add'))?.focus();
  }, [messages.length]);
  const summaryList = summaries.data?.prompts ?? [];
  const modelNames = (models.data ?? []).filter((o) => !o.deleted).map((o) => o.name);

  function fill(v: Record<string, string>) {
    setValues(v);
    setFilled(Object.keys(v));
  }

  const update = (key: number, change: (e: Entry) => Entry) => setEntries((es) => es.map((e) => (e.key === key ? change(e) : e)));

  function addColumn() {
    const last = entries[entries.length - 1];
    setEntries([...entries, { key: nextKey.current++, col: { ...last.col } }]);
  }

  const setMessage = (i: number, m: MessageRow) => setMessages(messages.map((x, j) => (j === i ? m : x)));

  async function runAll() {
    // A required variable that was never given would fail every column that needs it: the form asks for it first.
    if (ungiven.length) {
      setMissing(ungiven);
      setAsked((n) => n + 1);
      return;
    }
    const keys = entries.map((e) => e.key);
    // Only the values of the variables the form lists are sent. A required one has no default, so "" is its
    // value; the empty box of an optional one is left out, and its default fills it as the box's placeholder says.
    const sent = Object.fromEntries(variables.flatMap((v) => {
      const value = lookup(values, v.name);
      return value === undefined || (value === '' && v.required === false) ? [] : [[v.name, value]];
    }));
    const body = runBody(entries.map((e, i) => (e.col.source === 'draft' ? { ...e.col, draft: specs[i] } : e.col)), sent, messages);
    setBusy(true);
    setRunError(undefined);
    setRun(undefined);
    setEntries((es) => es.map((e) => ({ ...e, result: undefined })));
    try {
      const res = await api.send<RunResult>('POST', '/admin/v1/playground/runs', body);
      setRun(res.run);
      setEntries((es) => es.map((e) => ({ ...e, result: res.columns[keys.indexOf(e.key)] })));
    } catch (err) {
      setRunError(err instanceof ApiError ? err.message : 'Something went wrong.');
    } finally {
      setBusy(false);
    }
  }

  // Ctrl+Enter, and Cmd+Enter on a Mac, is a press on Run from any field of the page, a template's editor too: the
  // key is taken before the field sees it, so it writes no line there. It does nothing while Run is off, and a
  // dialog open over the page keeps its own keys.
  const press = useRef<() => void>(() => undefined);
  press.current = () => {
    if (allowed && !busy && ready) void runAll();
  };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Enter' || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.repeat) return;
      if (document.querySelector('[role="dialog"]')) return;
      e.preventDefault();
      e.stopPropagation();
      press.current();
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, []);

  // Why a header button is off, in words beside it: who may not run, the column that cannot, the limit of columns.
  const full = entries.length >= MAX_COLUMNS;
  const runWhy = !allowed ? NO_ROLE : busy ? undefined : held?.line;
  // Run's tooltip says it too, on the button itself; with one column there is no other to tell it from.
  const runTip = allowed && !busy && entries.length === 1 ? held?.why : runWhy;

  return (
    <>
      <PageHeader
        icon="prompt"
        crumbs={opened ? [PROMPTS, { label: opened, href: href('prompts', opened) }] : [PROMPTS]}
        title="Playground"
        actions={(
          <>
            {/* Each reason is its own line of text, so a button is described by its own alone. */}
            {(runWhy || full) && (
              <span className="pg-why">
                {runWhy && <span id={`${why}-run`}>{runWhy}</span>}
                {runWhy && full && '. '}
                {full && <span id={`${why}-add`}>{FULL}</span>}
              </span>
            )}
            <Button size="sm" disabled={full} aria-describedby={full ? `${why}-add` : undefined} onClick={addColumn}>Add column</Button>
            <Button size="sm" variant="primary" disabled={!allowed || busy || !ready} title={runTip} aria-describedby={runWhy ? `${why}-run` : undefined} onClick={() => void runAll()}>
              {busy ? 'Running' : 'Run'}
            </Button>
          </>
        )}
      />
      <div className="scroll">
        {/* A bench of up to four columns: it runs the page's width, as the lists of its sibling tabs do. */}
        <div className="content wide">
          <div className="pg-top" ref={inputs}>
            <Card>
              <CardHeader title="Variables" className="pg-varh">
                {/* It shows no value of its own: a pick fills the form and the select reads "Fill from example" again. */}
                <Select
                  className="pg-pick"
                  aria-label="Fill from example"
                  value=""
                  placeholder={examples.length ? 'Fill from example' : 'No example to fill from'}
                  disabled={!examples.length}
                  options={examples.map((x) => ({ value: x.name, label: x.name }))}
                  onChange={(name) => {
                    const ex = examples.find((x) => x.name === name);
                    if (ex) fill(ex.variables);
                  }}
                />
                <LoadFromCall operation={entries[0].col.operation} onLoad={fill}
                  onSetOperation={() => document.querySelector<HTMLElement>('.pg-col [role="combobox"]')?.focus()} />
              </CardHeader>
              <div className="pg-body">
                {variables.length
                  ? <VariablesForm variables={variables} values={values} onChange={setValues} errors={errors} />
                  : <p className="pg-note">No column declares a variable.</p>}
              </div>
            </Card>
            <Card>
              <CardHeader title="Messages" />
              <div className="pg-body" ref={messagesBox} role="group" aria-label="Messages">
                <p className="pg-note">Sent with every column's call, as the caller's messages.</p>
                {messages.map((m, i) => (
                  <div key={i} className="pg-msg">
                    <Select<Role> className="pg-role" aria-label={`Message ${i + 1} role`} value={m.role} options={ROLES} onChange={(role) => setMessage(i, { ...m, role })} />
                    <TextArea aria-label={`Message ${i + 1}`} rows={2} value={m.text} onChange={(text) => setMessage(i, { ...m, text })} />
                    <IconButton icon="trash" className="pg-msg-x" label={`Remove message ${i + 1}`} disabled={messages.length === 1}
                      onClick={() => {
                        afterRemove.current = i;
                        setMessages(messages.filter((_, j) => j !== i));
                      }} />
                  </div>
                ))}
                <div className="pg-acts">
                  <Button size="sm" variant="ghost" icon="plus" className="pg-msg-add"
                    onClick={() => setMessages([...messages, { role: messages[messages.length - 1]?.role === 'user' ? 'assistant' : 'user', text: '' }])}>
                    Add message
                  </Button>
                </div>
              </div>
            </Card>
          </div>

          {/* What a run has to say: the run it sent, why it failed. */}
          {(run || runError) && (
            <div className="pg-run">
              {run && (
                <p className="pg-note">
                  Run <a className="ent mono" href={'#/calls?' + new URLSearchParams({ q: `run:${run}`, range: 'all' }).toString()}>{run}</a>, counted as test spend
                </p>
              )}
              {runError && <p className="pg-err" role="alert" ref={failure}>{runError}</p>}
            </div>
          )}

          <div className="pg-cols" data-n={entries.length} ref={columns}>
            {entries.map((e, i) => (
              <Column
                key={e.key}
                n={i + 1}
                col={e.col}
                spec={specs[i]}
                detail={details[i]}
                summaries={summaryList}
                models={modelNames}
                opModel={opModelOf(r, e.col.operation)}
                result={e.result}
                busy={busy}
                compact={entries.length >= 3}
                onChange={(col) => update(e.key, (x) => ({ ...x, col }))}
                onRemove={entries.length > 1 ? () => setEntries(entries.filter((x) => x.key !== e.key)) : undefined}
                onSaved={() => {
                  summaries.reload();
                  refresh();
                }}
              />
            ))}
          </div>
        </div>
      </div>
    </>
  );
}
