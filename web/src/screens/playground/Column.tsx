// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One column of the playground: what it runs (a saved version, a label, a draft, or the
// operation's own prompt) and its overrides, then its output, which has its place from the start: beside the
// settings of a single column, under them when several stand side by side (playground.css). Three or four
// columns are narrow and their fields stack, so there the overrides (model, thinking, max tokens, temperature)
// fold into one line, closed while none is set: the output's place is then in view without a scroll.
// An override nobody set says what the call takes instead, the same way in all four: in the placeholder's tone,
// the operation's with an operation picked and the model's default with none (the model itself is then to pick).
// An output with nothing in it yet is the kit's small empty state in the middle of its place.
import { useState } from 'react';
import { Button, Card, CardHeader, EmptyState, Field, IconButton, Kbd, Segmented } from '../../ui/kit';
import { NumberField, Section, Select } from '../../ui/form';
import { ObjectPicker } from '../../ui/pickers';
import { StatusMark } from '../../ui/StatusIcon';
import { ThinkingSelect } from '../../ui/ThinkingSelect';
import { ChatRows } from '../prompt-editor/ChatRows';
import { CodeEditor } from '../prompts/shared/CodeEditor';
import { SaveVersion } from '../prompts/shared/SaveVersion';
import type { PromptSpec, PromptSummary, PromptVersion } from '../prompts/shared/types';
import { Result } from './Result';
import { type ColumnProblem, type ColumnResult, columnProblem, type ColumnState, type ThinkingLevel } from './run';

const SOURCES: { value: ColumnState['source']; label: string }[] = [
  { value: 'version', label: 'Version' },
  { value: 'label', label: 'Label' },
  { value: 'draft', label: 'Draft' },
  { value: 'none', label: 'None' },
];

// DraftEditor is a CodeEditor that keeps the text it mounts with as its value: the echo of what was
// typed can reach CodeEditor a key behind, and CodeEditor writes a value that differs from its text
// over it. A new text comes with a new key.
function DraftEditor(props: Parameters<typeof CodeEditor>[0]) {
  const [first] = useState(props.value);
  return <CodeEditor {...props} value={first} />;
}

// MOD is the key that runs with Enter, as the keyboard names it: Cmd on a Mac, else Ctrl (Playground.tsx hears both).
const MOD = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform) ? '\u2318' : 'Ctrl';

const defaultLabel = (s?: PromptSummary) => (s && 'production' in s.labels ? 'production' : (Object.keys(s?.labels ?? {})[0] ?? 'latest'));

export function Column({ n, col, spec, detail, summaries, models, opModel, result, busy, compact, onChange, onRemove, onSaved }: {
  n: number; // its place, from 1
  col: ColumnState;
  spec?: PromptSpec; // the spec the column fills: the loaded version, or the draft
  detail?: { data?: PromptVersion; error?: unknown }; // the version it shows, or its draft started from
  summaries: PromptSummary[];
  models: string[];
  opModel?: string; // the model the column's operation runs, when known
  result?: ColumnResult;
  busy?: boolean; // its run is on the way
  compact?: boolean; // three or four columns stand side by side: the overrides fold
  onChange: (col: ColumnState) => void;
  onRemove?: () => void; // absent for the last column
  onSaved: () => void; // a draft became a version: the summaries are stale
}) {
  const [saving, setSaving] = useState(false);
  const summary = summaries.find((s) => s.name === col.prompt);
  const newest = summary?.newest_version;
  const problem = columnProblem(col);
  const errorOf = (field: ColumnProblem['field']) => (problem?.field === field ? problem.message : undefined);
  // The draft's editors start over when the draft's prompt or base changes.
  const editorKey = `${col.prompt}@${col.baseVersion ?? ''}`;
  const set = onChange;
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

  const names = summaries.map((s) => s.name);
  if (col.prompt && !names.includes(col.prompt)) names.unshift(col.prompt);
  const versions = newest ? Array.from({ length: newest }, (_, i) => newest - i) : col.baseVersion ? [col.baseVersion] : [];
  const labelOptions = [...new Set([...Object.keys(summary?.labels ?? {}), 'latest', ...(col.label ? [col.label] : [])])];
  const labelsAt = (v: number) => Object.entries(summary?.labels ?? {}).filter(([, at]) => at === v).map(([l]) => l);

  // What the column's call overrides of its operation. With three or four columns side by side these four fold
  // into one line (compact), so the output's place is in view under what the column runs.
  const overridden = [col.model, col.thinking, col.maxTokens, col.temperature].filter((v) => v !== undefined && v !== '').length;
  // What a field nobody set takes. With no operation there is no model to take: the call needs one picked.
  const inherits = col.operation ? "The operation's" : "Model's default";
  const noModel = col.operation ? inherits : 'Pick a model';
  const operation = (
    <Field label="Operation" className="pg-wide" hint={col.source === 'none' ? "The operation's own prompt fills the call, if it binds one." : undefined}>
      <ObjectPicker kind="operation" value={col.operation || null} allowCustom clearable placeholder="No operation" onChange={(v) => set({ ...col, operation: (v ?? '').trim() })} />
    </Field>
  );
  const model = (
    <Field label="Model" className="pg-wide">
      {/* Unset is the field with nothing picked: the placeholder's tone (.sel-ph), as the thinking select beside it. */}
      <Select value={col.model} className={col.model ? undefined : 'sel-ph'} onChange={(m) => set({ ...col, model: m })}
        options={[{ value: '', label: noModel },
          ...(col.model && !models.includes(col.model) ? [col.model, ...models] : models).map((m) => ({ value: m, label: m }))]} />
    </Field>
  );
  const limits = (
    <div className="pg-row">
      <Field label="Thinking">
        <ThinkingSelect model={col.model || opModel} value={col.thinking || undefined} unsetLabel={inherits}
          onChange={(t) => set({ ...col, thinking: (t ?? '') as ThinkingLevel | '' })} />
      </Field>
      <Field label="Max tokens" error={errorOf('maxTokens')}>
        <NumberField integer min={1} value={col.maxTokens ?? null} placeholder={inherits} onChange={(v) => set({ ...col, maxTokens: v ?? undefined })} />
      </Field>
      <Field label="Temperature">
        <NumberField min={0} step={0.1} value={col.temperature ?? null} placeholder={inherits} onChange={(v) => set({ ...col, temperature: v ?? undefined })} />
      </Field>
    </div>
  );

  return (
    <Card className="pg-col" role="region" aria-label={`Column ${n}`}>
      <div className="pg-set">
        <CardHeader title={`Column ${n}`}>
          <div className="pg-src">
            <Segmented label="Source" value={col.source} options={SOURCES} onChange={setSource} />
          </div>
          {onRemove && <IconButton icon="x" label={`Remove column ${n}`} onClick={onRemove} />}
        </CardHeader>
        <div className="pg-body">
          {/* The prompt and which of its versions, on one line. */}
          {col.source !== 'none' && (
            <div className="pg-row">
              <Field label="Prompt" className="pg-wide" error={errorOf('prompt')}>
                <Select value={col.prompt} placeholder="Pick a prompt" options={names.map((p) => ({ value: p, label: p }))} onChange={setPrompt} />
              </Field>
              {col.source === 'version' && col.prompt && (
                <Field label="Version" className="pg-ver" hint={newest ? `Newest v${newest}` : undefined} error={errorOf('version')}>
                  <NumberField integer min={1} max={newest} value={col.version ?? null} onChange={(v) => set({ ...col, version: v ?? undefined })} />
                </Field>
              )}
              {col.source === 'label' && col.prompt && (
                <Field label="Label">
                  <Select value={col.label ?? ''} onChange={(label) => set({ ...col, label })}
                    options={labelOptions.map((l) => ({ value: l, label: summary && Object.hasOwn(summary.labels, l) ? `${l} (v${summary.labels[l]})` : l }))} />
                </Field>
              )}
              {col.source === 'draft' && col.prompt && (
                <Field label="Start from">
                  <Select value={col.baseVersion === undefined ? '' : String(col.baseVersion)}
                    onChange={(v) => set({ ...col, baseVersion: Number(v), draft: undefined })}
                    options={[
                      ...(col.baseVersion === undefined ? [{ value: '', label: 'the newest version' }] : []),
                      ...versions.map((v) => {
                        const labels = labelsAt(v);
                        return { value: String(v), label: `v${v}` + (labels.length ? ` (${labels.join(', ')})` : '') };
                      }),
                    ]} />
                </Field>
              )}
            </div>
          )}
          {col.source === 'draft' && col.prompt && (
            <>
              {spec?.type === 'chat' && (
                <ChatRows key={editorKey} messages={spec.messages ?? []} onChange={(messages) => set({ ...col, draft: { ...spec, messages } })} />
              )}
              {spec && spec.type !== 'chat' && (
                <DraftEditor key={editorKey} label={`Column ${n} draft`} value={spec.text ?? ''} minLines={4} onChange={(text) => set({ ...col, draft: { ...spec, text } })} />
              )}
              {/* Until the version the draft starts from has loaded there is no draft to save, and no button. */}
              {spec && (
                <div className="pg-acts">
                  <Button size="sm" onClick={() => setSaving(true)}>Save as version</Button>
                </div>
              )}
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
          {detail?.error !== undefined && <p className="pg-err" role="alert">{detail.error instanceof Error ? detail.error.message : 'This version did not load.'}</p>}

          {/* A name the list does not hold is taken as typed: the run answers for an operation that does not exist. */}
          {compact ? (
            <>
              <div className="pg-row">{operation}</div>
              {/* What a closed fold holds stays drawn, so a column keeps and sends what was set under it. A wrong
                  value under it holds Run off, so the fold stays open over it (problem). */}
              <Section fold title="Overrides" className="pg-over" defaultOpen={overridden > 0} foldNote={overridden ? `${overridden} set` : 'None set'}
                problem={errorOf('maxTokens') !== undefined}>
                <div className="pg-row">{model}</div>
                {limits}
              </Section>
            </>
          ) : (
            <>
              <div className="pg-row">
                {operation}
                {model}
              </div>
              {limits}
            </>
          )}
        </div>
      </div>
      <div className="pg-out" role="group" aria-label={`Output of column ${n}`}>
        <h3 className="pg-out-h">Output</h3>
        {result ? <Result result={result} />
          : busy ? <StatusMark value="running" word="Running" className="pg-out-w" />
            : (
              <EmptyState className="sm" icon="play" title="No output yet">
                Press Run<span className="hide-phone"> or <Kbd>{MOD}</Kbd> <Kbd>Enter</Kbd></span> to send the variables and messages to this column.
              </EmptyState>
            )}
      </div>
    </Card>
  );
}
