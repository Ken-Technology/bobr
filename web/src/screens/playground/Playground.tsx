// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The playground: one run of up to four columns side by side, each a real call through the
// gateway with the same variables and messages, as test spend. Values, messages and answers live
// in this screen's state only: nothing is kept in the browser's storage.
import { useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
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
const ROLES: Role[] = ['user', 'assistant', 'system'];

interface Entry { key: number; col: ColumnState; result?: ColumnResult }
interface Ref { name: string; version?: number; label?: string }
interface Loaded { data?: PromptVersion; error?: unknown }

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
  const [entries, setEntries] = useState<Entry[]>(() => [{ key: 0, col: startColumn(query) }]);
  const [values, setValues] = useState<Record<string, string>>({});
  const [filled, setFilled] = useState<string[]>([]); // names from an example or a call, listed even when no column declares them
  const [messages, setMessages] = useState<MessageRow[]>([{ role: 'user', text: '' }]);
  const [busy, setBusy] = useState(false);
  const [run, setRun] = useState<string>();
  const [runError, setRunError] = useState<string>();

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
  // A column runs only as it shows: with no problem, and a draft only once its version has loaded.
  const ready = entries.every((e, i) => !columnProblem(e.col) && !(e.col.source === 'draft' && !specs[i]));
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
    const keys = entries.map((e) => e.key);
    // Only the values of the variables the form lists are sent.
    const sent = Object.fromEntries(variables.flatMap((v) => (lookup(values, v.name) === undefined ? [] : [[v.name, values[v.name]]])));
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

  return (
    <>
      <PageHeader
        icon="prompt"
        crumbs={[{ label: 'Prompts', href: href('prompts') }]}
        title="Playground"
        actions={(
          <>
            <Button size="sm" disabled={entries.length >= MAX_COLUMNS} onClick={addColumn}>Add column</Button>
            <Button size="sm" variant="primary" disabled={!allowed || busy || !ready} title={allowed ? undefined : NO_ROLE} onClick={() => void runAll()}>
              {busy ? 'Running' : 'Run'}
            </Button>
          </>
        )}
      />
      <div className="scroll">
        {/* A bench of up to four columns: it runs the page's width, as the lists of its sibling tabs do. */}
        <div className="content wide">
          <div className="pg-top">
            <Card>
              <CardHeader title="Variables" className="pg-varh">
                <select
                  className="input pg-pick"
                  aria-label="Fill from example"
                  value=""
                  disabled={!examples.length}
                  onChange={(e) => {
                    const ex = examples.find((x) => x.name === e.target.value);
                    if (ex) fill(ex.variables);
                  }}
                >
                  <option value="">Fill from example</option>
                  {examples.map((x) => <option key={x.name} value={x.name}>{x.name}</option>)}
                </select>
                <LoadFromCall operation={entries[0].col.operation} onLoad={fill} />
              </CardHeader>
              <div className="pg-body">
                {variables.length
                  ? <VariablesForm variables={variables} values={values} onChange={setValues} />
                  : <p className="pg-note">No column declares a variable.</p>}
              </div>
            </Card>
            <Card>
              <CardHeader title="Messages" />
              <div className="pg-body">
                {messages.map((m, i) => (
                  <div key={i} className="pg-msg">
                    <select className="input pg-role" aria-label={`Message ${i + 1} role`} value={m.role} onChange={(e) => setMessage(i, { ...m, role: e.target.value as Role })}>
                      {ROLES.map((r) => <option key={r} value={r}>{r}</option>)}
                    </select>
                    <textarea className="input" aria-label={`Message ${i + 1}`} rows={2} value={m.text} onChange={(e) => setMessage(i, { ...m, text: e.target.value })} />
                    <IconButton icon="x" label={`Remove message ${i + 1}`} disabled={messages.length === 1} onClick={() => setMessages(messages.filter((_, j) => j !== i))} />
                  </div>
                ))}
                <div className="pg-acts">
                  <Button size="sm" onClick={() => setMessages([...messages, { role: messages[messages.length - 1]?.role === 'user' ? 'assistant' : 'user', text: '' }])}>
                    Add message
                  </Button>
                </div>
              </div>
            </Card>
          </div>

          {/* What the header's Run has to say: who may not run, the run it sent, why it failed. */}
          {(!allowed || run || runError) && (
            <div className="pg-run">
              {!allowed && <p className="pg-note">{NO_ROLE}</p>}
              {run && (
                <p className="pg-note">
                  Run <a className="ent mono" href={'#/calls?' + new URLSearchParams({ q: `run:${run}` }).toString()}>{run}</a>, counted as test spend
                </p>
              )}
              {runError && <p className="pg-err" role="alert">{runError}</p>}
            </div>
          )}

          <div className="pg-cols" data-n={entries.length}>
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
