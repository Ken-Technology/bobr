// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One column of the playground: what it runs (a saved version, a label, a draft, or the
// operation's own prompt), its overrides, and its answer.
import { useState } from 'react';
import { Button, Card, CardHeader, Field, IconButton, Segmented } from '../../ui/kit';
import { CodeEditor } from '../prompts/shared/CodeEditor';
import { SaveVersion } from '../prompts/shared/SaveVersion';
import type { PromptMessage, PromptSpec, PromptSummary, PromptVersion } from '../prompts/shared/types';
import { Result } from './Result';
import { type ColumnProblem, type ColumnResult, columnProblem, type ColumnState, type ThinkingLevel } from './run';

// Every thinking level of the schema: a Record, so a new level fails the typecheck until it is here.
const LEVELS: Record<ThinkingLevel, true> = { none: true, minimal: true, low: true, medium: true, high: true, max: true };
const SOURCES: { value: ColumnState['source']; label: string }[] = [
  { value: 'version', label: 'Version' },
  { value: 'label', label: 'Label' },
  { value: 'draft', label: 'Draft' },
  { value: 'none', label: 'None' },
];
const BAD_JSON = 'The messages are not valid JSON';

// DraftEditor is a CodeEditor that keeps the text it mounts with as its value: the echo of what was
// typed can reach CodeEditor a key behind, and CodeEditor writes a value that differs from its text
// over it. A new text comes with a new key.
function DraftEditor(props: Parameters<typeof CodeEditor>[0]) {
  const [first] = useState(props.value);
  return <CodeEditor {...props} value={first} />;
}

const num = (s: string) => (s.trim() === '' || !Number.isFinite(Number(s)) ? undefined : Number(s));
const defaultLabel = (s?: PromptSummary) => (s && 'production' in s.labels ? 'production' : (Object.keys(s?.labels ?? {})[0] ?? 'latest'));

export function Column({ n, col, invalid, spec, detail, summaries, models, result, onChange, onRemove, onSaved }: {
  n: number; // its place, from 1
  col: ColumnState;
  invalid: boolean; // a chat draft's messages do not parse
  spec?: PromptSpec; // the spec the column fills: the loaded version, or the draft
  detail?: { data?: PromptVersion; error?: unknown }; // the version it shows, or its draft started from
  summaries: PromptSummary[];
  models: string[];
  result?: ColumnResult;
  onChange: (col: ColumnState, invalid: boolean) => void;
  onRemove?: () => void; // absent for the last column
  onSaved: () => void; // a draft became a version: the summaries are stale
}) {
  const [saving, setSaving] = useState(false);
  const summary = summaries.find((s) => s.name === col.prompt);
  const newest = summary?.newest_version;
  const problem = columnProblem(col);
  const errorOf = (field: ColumnProblem['field']) => (problem?.field === field ? problem.message : undefined);
  // The draft editor starts over when the draft's prompt or base changes.
  const editorKey = `${col.prompt}@${col.baseVersion ?? ''}`;
  const set = (next: ColumnState) => onChange(next, next.source === 'draft' && `${next.prompt}@${next.baseVersion ?? ''}` === editorKey && invalid);
  const cleared = { version: undefined, label: undefined, draft: undefined, baseVersion: undefined };

  function setSource(source: ColumnState['source']) {
    if (source === col.source) return;
    const current = detail?.data?.version ?? col.version ?? col.baseVersion ?? newest;
    if (source === 'none') set({ ...col, ...cleared, source, prompt: '' });
    if (source === 'version') set({ ...col, ...cleared, source, version: current });
    if (source === 'label') set({ ...col, ...cleared, source, label: col.label ?? defaultLabel(summary) });
    if (source === 'draft') set({ ...col, ...cleared, source, baseVersion: current });
  }

  function setPrompt(prompt: string) {
    const s = summaries.find((x) => x.name === prompt);
    if (col.source === 'version') set({ ...col, prompt, version: s?.newest_version });
    if (col.source === 'label') set({ ...col, prompt, label: defaultLabel(s) });
    if (col.source === 'draft') set({ ...col, prompt, baseVersion: s?.newest_version, draft: undefined });
  }

  function setChat(text: string) {
    let messages: unknown;
    try {
      messages = JSON.parse(text);
    } catch {
      return onChange(col, true);
    }
    if (!Array.isArray(messages)) return onChange(col, true);
    onChange({ ...col, draft: { ...spec!, messages: messages as PromptMessage[] } }, false);
  }

  const names = summaries.map((s) => s.name);
  if (col.prompt && !names.includes(col.prompt)) names.unshift(col.prompt);
  const versions = newest ? Array.from({ length: newest }, (_, i) => newest - i) : col.baseVersion ? [col.baseVersion] : [];
  const labelOptions = [...new Set([...Object.keys(summary?.labels ?? {}), 'latest', ...(col.label ? [col.label] : [])])];
  const labelsAt = (v: number) => Object.entries(summary?.labels ?? {}).filter(([, at]) => at === v).map(([l]) => l);

  return (
    <Card className="pg-col" role="region" aria-label={`Column ${n}`}>
      <CardHeader title={`Column ${n}`}>
        {onRemove && <IconButton icon="x" label={`Remove column ${n}`} onClick={onRemove} />}
      </CardHeader>
      <div className="pg-body">
        <Segmented label="Source" value={col.source} options={SOURCES} onChange={setSource} />

        {col.source !== 'none' && (
          <Field label="Prompt" error={errorOf('prompt')}>
            <select className="input" value={col.prompt} onChange={(e) => setPrompt(e.target.value)}>
              {!col.prompt && <option value="">Pick a prompt</option>}
              {names.map((p) => <option key={p} value={p}>{p}</option>)}
            </select>
          </Field>
        )}
        {col.source === 'version' && col.prompt && (
          <Field label="Version" hint={newest ? `The newest is v${newest}` : undefined} error={errorOf('version')}>
            <input className="input" type="number" min={1} step={1} max={newest} value={col.version ?? ''} onChange={(e) => set({ ...col, version: num(e.target.value) })} />
          </Field>
        )}
        {col.source === 'label' && col.prompt && (
          <Field label="Label">
            <select className="input" value={col.label ?? ''} onChange={(e) => set({ ...col, label: e.target.value })}>
              {labelOptions.map((l) => (
                <option key={l} value={l}>{summary && l in summary.labels ? `${l} (v${summary.labels[l]})` : l}</option>
              ))}
            </select>
          </Field>
        )}
        {col.source === 'draft' && col.prompt && (
          <>
            <Field label="Start from">
              <select className="input" value={col.baseVersion ?? ''} onChange={(e) => set({ ...col, baseVersion: Number(e.target.value), draft: undefined })}>
                {col.baseVersion === undefined && <option value="">the newest version</option>}
                {versions.map((v) => {
                  const labels = labelsAt(v);
                  return <option key={v} value={v}>{`v${v}` + (labels.length ? ` (${labels.join(', ')})` : '')}</option>;
                })}
              </select>
            </Field>
            {spec?.type === 'chat' && (
              <DraftEditor key={editorKey} label={`Column ${n} draft messages`} value={JSON.stringify(spec.messages ?? [], null, 2)} minLines={6} onChange={setChat} />
            )}
            {spec && spec.type !== 'chat' && (
              <DraftEditor key={editorKey} label={`Column ${n} draft`} value={spec.text ?? ''} minLines={4} onChange={(text) => onChange({ ...col, draft: { ...spec, text } }, false)} />
            )}
            {invalid && <p className="pg-err">{BAD_JSON}</p>}
            <div className="pg-acts">
              <Button size="sm" disabled={!spec || invalid} onClick={() => setSaving(true)}>Save as version</Button>
            </div>
            {saving && spec && (
              <SaveVersion
                name={col.prompt}
                spec={spec}
                // Before the summaries load, the version read names the newest version.
                expectedVersion={newest ?? detail?.data?.newest_version ?? col.baseVersion ?? 0}
                onSaved={(version) => {
                  setSaving(false);
                  onSaved();
                  set({ ...col, ...cleared, source: 'version', version });
                }}
                onClose={() => setSaving(false)}
              />
            )}
          </>
        )}
        {detail?.error !== undefined && <p className="pg-err">{detail.error instanceof Error ? detail.error.message : 'This version did not load.'}</p>}

        <Field label="Operation" hint={col.source === 'none' ? "The operation's own prompt fills the call, if it binds one." : undefined}>
          <input className="input mono" value={col.operation} autoComplete="off" spellCheck={false} placeholder="none" onChange={(e) => set({ ...col, operation: e.target.value.trim() })} />
        </Field>
        <div className="pg-pair">
          <Field label="Model">
            <select className="input" value={col.model} onChange={(e) => set({ ...col, model: e.target.value })}>
              <option value="">the operation's model</option>
              {(col.model && !models.includes(col.model) ? [col.model, ...models] : models).map((m) => <option key={m} value={m}>{m}</option>)}
            </select>
          </Field>
          <Field label="Thinking">
            <select className="input" value={col.thinking} onChange={(e) => set({ ...col, thinking: e.target.value as ThinkingLevel | '' })}>
              <option value="">the operation's</option>
              {Object.keys(LEVELS).map((l) => <option key={l} value={l}>{l}</option>)}
            </select>
          </Field>
        </div>
        <div className="pg-pair">
          <Field label="Max tokens" error={errorOf('maxTokens')}>
            <input className="input" type="number" min={1} step={1} value={col.maxTokens ?? ''} placeholder="the operation's" onChange={(e) => set({ ...col, maxTokens: num(e.target.value) })} />
          </Field>
          <Field label="Temperature">
            <input className="input" type="number" min={0} step={0.1} value={col.temperature ?? ''} placeholder="the operation's" onChange={(e) => set({ ...col, temperature: num(e.target.value) })} />
          </Field>
        </div>
      </div>
      {result && <Result result={result} />}
    </Card>
  );
}
