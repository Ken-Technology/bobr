// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Diff tab: two versions side by side in a read-only MergeView, the variables the newer one
// adds and removes, and both versions' measured stats next to it. @codemirror/merge loads on first
// use, as the rest of CodeMirror does. The two pickers are the kit's select, the stats the kit's table, and a
// value there is none of is the table's dash.
import { useEffect, useRef, useState } from 'react';
import { count, duration, money, NONE, percent } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { findScreen } from '../../shell/screens';
import { type Column, DataTable } from '../../ui/DataTable';
import { Select } from '../../ui/form';
import { Button, Card, EmptyState, ErrorState, Field } from '../../ui/kit';
import { detailHref, perCall } from './Detail';
import { loadCodeMirror, NOT_LOADED, shadowParent } from './shared/CodeEditor';
import type { PromptDiff, PromptSpec, PromptStats, PromptVersion, PromptVersionStats } from './shared/types';

const ROLE_WORDS: Record<string, string> = { system: 'System', user: 'User', assistant: 'Assistant' };

// diffDocument is what the side-by-side diff compares: a text prompt's text; a chat prompt's messages as
// blocks split by a blank line, each its role ("System:", "User:", "Assistant:") on a line and its template
// under it, or "Placeholder: <name>".
export function diffDocument(spec: PromptSpec): string {
  if (spec.type !== 'chat') return spec.text ?? '';
  return (spec.messages ?? [])
    .map((m) => (m.placeholder !== undefined ? `Placeholder: ${m.placeholder}` : `${lookup(ROLE_WORDS, m.role ?? 'user') ?? m.role}:\n${m.content ?? ''}`))
    .join('\n\n');
}

// MergeDiff is a read-only MergeView of a and b, mounted in a shadow root as every editor is.
function MergeDiff({ a, b, labelA, labelB }: { a: string; b: string; labelA: string; labelB: string }) {
  const host = useRef<HTMLDivElement>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    let made: { view: { destroy(): void }; parent: HTMLElement } | undefined;
    void Promise.all([loadCodeMirror(), import('@codemirror/merge')]).then(([cm, merge]) => {
      if (!live || !host.current) return;
      const { root, parent } = shadowParent(host.current);
      const side = (label: string) => [
        cm.state.EditorState.readOnly.of(true),
        cm.view.EditorView.lineWrapping,
        cm.view.EditorView.contentAttributes.of({ 'aria-label': label }),
        cm.templateMarks,
        cm.editorTheme,
      ];
      const view = new merge.MergeView({ a: { doc: a, extensions: side(labelA) }, b: { doc: b, extensions: side(labelB) }, parent, root, gutter: true });
      made = { view, parent };
      setFailed(false); // an earlier pair of versions may have failed to load
    }, () => live && setFailed(true));
    return () => {
      live = false;
      made?.view.destroy();
      made?.parent.remove();
    };
  }, [a, b, labelA, labelB]);
  return <div ref={host} className="pr-merge">{failed && <p className="pr-err" role="alert">{NOT_LOADED}</p>}</div>;
}

type Measure = [label: string, of: (s: PromptVersionStats) => string];
const MEASURES: Measure[] = [
  ['Calls, 7 days', (s) => count(s.calls)],
  ['Errors per call', (s) => percent(s.errors / s.calls)],
  ['Cost per call', (s) => money(s.cost_usd / s.calls)],
  ['p50 latency', (s) => duration(s.p50_ms)],
  ['p95 latency', (s) => duration(s.p95_ms)],
];

function Stats({ from, to, stats }: { from: number; to: number; stats?: PromptStats }) {
  const [a, b] = [from, to].map((v) => stats?.versions.find((s) => s.version === v));
  // A version with no calls has no value: the table draws its dash for it.
  const cell = (s: PromptVersionStats | undefined) => ([, of]: Measure) => {
    const v = perCall(s, of);
    return v === NONE ? null : v;
  };
  const columns: Column<Measure>[] = [
    { key: 'measure', header: 'Measured', cell: ([label]) => label },
    { key: 'from', header: <span className="mono">v{from}</span>, label: `v${from}`, align: 'right', phoneLabel: true, cell: cell(a) },
    { key: 'to', header: <span className="mono">v{to}</span>, label: `v${to}`, align: 'right', phoneLabel: true, cell: cell(b) },
  ];
  return (
    <Card className="pr-dstats">
      <DataTable label="Stats of both versions" rows={MEASURES} columns={columns} rowKey={([label]) => label} />
    </Card>
  );
}

export function DiffTab({ name, newest, query, stats }: { name: string; newest: number; query: URLSearchParams; stats?: PromptStats }) {
  const path = `/admin/v1/prompts/${encodeURIComponent(name)}`;
  const to = Number(query.get('to')) || newest;
  const from = Number(query.get('from')) || Math.max(1, to - 1);
  const one = newest < 2;
  const a = useApi<PromptVersion>(one ? null : path, { version: from });
  const b = useApi<PromptVersion>(one ? null : path, { version: to });
  const d = useApi<PromptDiff>(one ? null : `${path}/diff`, { from, to });
  if (one) {
    return (
      <EmptyState icon="prompt" title="Nothing to compare yet"
        action={findScreen('prompt-edit') && <Button href={href('prompt-edit', name)}>Edit the prompt</Button>}>
        This prompt has one version. Save another and its changes show here.
      </EmptyState>
    );
  }

  const versions = Array.from({ length: newest }, (_, i) => newest - i);
  const pick = (label: string, value: number, set: (v: number) => string) => (
    <Field label={label}>
      <Select className="mono" value={String(value)} onChange={(v) => navigate(set(Number(v)))}
        options={versions.map((v) => ({ value: String(v), label: `v${v}` }))} />
    </Field>
  );
  const error = a.error ?? b.error;
  return (
    <div className="pr-stack">
      <div className="pr-picks">
        {pick('From', from, (v) => detailHref(name, { tab: 'diff', from: v, to }))}
        {pick('To', to, (v) => detailHref(name, { tab: 'diff', from, to: v }))}
        {d.data && (
          <dl className="pr-vardiff">
            <div><dt>Variables added</dt><dd className={d.data.variables_added.length ? 'mono' : 'none'}>{d.data.variables_added.join(', ') || NONE}</dd></div>
            <div><dt>Variables removed</dt><dd className={d.data.variables_removed.length ? 'mono' : 'none'}>{d.data.variables_removed.join(', ') || NONE}</dd></div>
          </dl>
        )}
        {d.error !== undefined && <span className="pr-err">{d.error instanceof Error ? d.error.message : 'The diff did not load.'}</span>}
      </div>
      <div className="pr-diff">
        {error ? (
          <ErrorState error={error} onRetry={() => { a.reload(); b.reload(); }} />
        ) : a.data && b.data ? (
          <Card className="pr-dcard">
            <div className="pr-dhead"><span className="mono">v{from}</span><span className="mono">v{to}</span></div>
            <MergeDiff a={diffDocument(a.data.spec)} b={diffDocument(b.data.spec)} labelA={`Version ${from}`} labelB={`Version ${to}`} />
          </Card>
        ) : <div />}
        <Stats from={from} to={to} stats={stats} />
      </div>
    </div>
  );
}
