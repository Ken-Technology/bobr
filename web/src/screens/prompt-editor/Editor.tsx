// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt editor: a draft of a prompt's newest version, with the variables it uses, what it does
// wrong, the prefix a vendor prompt cache can keep, its examples, and a Save that writes it as the
// next version. With no name it starts a new prompt.
import { type FormEvent, type ReactNode, useEffect, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { paths } from '../../api/schema';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, PageHeader, Pill, Segmented } from '../../ui/kit';
import { SaveVersion } from '../prompts/shared/SaveVersion';
import type { PromptSpec, PromptVersion, Summaries } from '../prompts/shared/types';
import { ChatRows, TemplateEditor } from './ChatRows';
import { warningsFor } from './checks';
import { Examples, shownExamples } from './Examples';
import { VariablesTable } from './VariablesTable';

type RenderResult = paths['/admin/v1/prompts/render']['post']['responses'][200]['content']['application/json'];
type PromptType = PromptSpec['type'];

const NO_ROLE = 'Saving needs a key with role change or admin';
const BAD_NAME = 'Use segments of a-z, 0-9, ., _ and - joined by /';
const SEGMENT = /^[a-z0-9][a-z0-9._-]{0,127}$/;
const TYPES: { value: PromptType; label: string }[] = [{ value: 'text', label: 'Text' }, { value: 'chat', label: 'Chat' }];
const DEBOUNCE_MS = 500;

// validName is the server's prompt name rule: 1 to 256 characters, no "..", segments joined by "/".
const validName = (s: string) => s.length <= 256 && !s.includes('..') && s.split('/').every((seg) => SEGMENT.test(seg));

const emptyDraft = (type: PromptType): PromptSpec =>
  type === 'chat' ? { type, messages: [{ role: 'system', content: '' }, { placeholder: 'messages' }] } : { type, text: '' };

// canonical is v as JSON with each object's keys sorted, so two specs that differ only in the order
// of their keys compare equal, as the server compares a write with the stored spec.
const canonical = (v: unknown): string =>
  JSON.stringify(v, (_k, x: unknown) => (x && typeof x === 'object' && !Array.isArray(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : 1))) : x));

// started holds the draft the new-prompt form starts, until the editor its address opens takes it.
const started = new Map<string, PromptSpec>();

export function Editor({ name }: { name?: string }) {
  return name ? <Draft name={name} /> : <NewPrompt />;
}

// header draws a page's header: the crumb back to Prompts (the shell writes the project and the section before it),
// the name as plain text, what the page holds as a chip, and the page's actions at the right.
const header = (title: string, o: { status?: ReactNode; actions?: ReactNode } = {}) => (
  <PageHeader icon="prompt" crumbs={[{ label: 'Prompts', href: href('prompts') }]} title={title} status={o.status} actions={o.actions} />
);

function NewPrompt() {
  const [name, setName] = useState('');
  const [type, setType] = useState<PromptType>('text');
  const [problem, setProblem] = useState<string>();
  const summaries = useApi<Summaries>('/admin/v1/prompts');

  function start(e: FormEvent) {
    e.preventDefault();
    const n = name.trim();
    if (!validName(n)) return setProblem(BAD_NAME);
    if (summaries.data?.prompts.some((p) => p.name === n)) return setProblem(`${n} exists already: open it from Prompts to edit it.`);
    started.set(n, emptyDraft(type));
    location.replace(href('prompt-edit', n));
  }

  return (
    <>
      {header('New prompt', {
        // Until the list of prompts answers, a name that exists already would open as a new prompt.
        actions: <Button variant="primary" size="sm" type="submit" form="pe-new" disabled={summaries.loading}>Continue</Button>,
      })}
      <div className="scroll">
        <div className="content">
          <Card>
            <CardHeader title="Start a prompt" />
            <form id="pe-new" className="pe-form pe-start" onSubmit={start}>
              <Field label="Name" hint="Segments joined by /, such as support/reply-system" error={problem}>
                <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
              </Field>
              <div className="pe-field">
                <span className="pe-label">Type</span>
                <Segmented<PromptType> label="Type" value={type} options={TYPES} onChange={setType} />
              </div>
            </form>
          </Card>
        </div>
      </div>
    </>
  );
}

// usePrefix asks the render route for the draft's cacheable prefix, DEBOUNCE_MS after its last
// change. An answer for a draft that is no longer current is dropped. The route counts the prefix in
// UTF-8 bytes, so the line says bytes: a prompt in another script has fewer characters than that.
function usePrefix(name: string, draft?: PromptSpec): string | undefined {
  const [shown, setShown] = useState<string>();
  useEffect(() => {
    if (!draft) return;
    let live = true;
    const timer = setTimeout(() => {
      api.send<RenderResult>('POST', '/admin/v1/prompts/render', { name, spec: draft, variables: {} }).then(
        (a) => {
          if (!live) return;
          const total = totalOf(a);
          setShown(`${a.cacheable_prefix} bytes can be cached before the first variable` + (total > a.cacheable_prefix ? `, of ${total}` : ''));
        },
        (e: unknown) => {
          if (!live) return;
          if (e instanceof ApiError && e.status === 400) setShown(`The draft is not valid yet: ${e.message}`);
          else setShown(e instanceof ApiError ? e.message : 'Something went wrong.');
        },
      );
    }, DEBOUNCE_MS);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [name, draft]);
  return shown;
}

// totalOf is the length of the rendered prompt, in the UTF-8 bytes the prefix is counted in.
function totalOf(a: RenderResult): number {
  const parts = a.type === 'text' ? [a.text ?? ''] : [...(a.system ?? []), ...(a.messages ?? []).flatMap((m) => m.content ?? [])].map((p) => p.text ?? '');
  return new TextEncoder().encode(parts.join('\n')).length;
}

function Draft({ name }: { name: string }) {
  const allowed = can(useSession(), 'change');
  // A draft the new-prompt form started is taken once; a reload of the page loads the prompt.
  const [opened, setOpened] = useState<{ spec: PromptSpec; version: number } | undefined>(() => {
    const spec = started.get(name);
    return spec && { spec, version: 0 };
  });
  useEffect(() => {
    started.delete(name);
  }, [name]);
  const loaded = useApi<PromptVersion>(opened ? null : '/admin/v1/prompts/' + encodeURIComponent(name));
  const summaries = useApi<Summaries>('/admin/v1/prompts');
  const [edited, setEdited] = useState<PromptSpec>();
  const [newType, setNewType] = useState<PromptType>('text');
  const [saving, setSaving] = useState(false);

  const base = opened ?? (loaded.data && { spec: loaded.data.spec, version: loaded.data.version });
  const draft = edited ?? base?.spec;
  const expectedVersion = base?.version ?? 0;
  const prefix = usePrefix(name, draft);
  const warnings = useMemo(() => {
    if (!draft) return [];
    // Until the list of prompts answers, no include is known to be missing.
    const all = warningsFor(draft, summaries.data?.prompts ?? []);
    return summaries.data ? all : all.filter((w) => w.kind !== 'include');
  }, [draft, summaries.data]);

  // What this page holds, beside the name: a draft of a stored version, or a prompt not stored yet. There is
  // none until the draft is known.
  const status = base && <Chip>{base.version ? `draft of v${base.version}` : 'new'}</Chip>;

  if (!draft) {
    let body = null;
    if (loaded.error instanceof ApiError && loaded.error.status === 404) {
      body = (
        <EmptyState
          icon="prompt"
          title={`${name} does not exist yet.`}
          action={(
            <div className="pe-acts">
              <Segmented<PromptType> label="Type" value={newType} options={TYPES} onChange={setNewType} />
              <Button variant="primary" onClick={() => setOpened({ spec: emptyDraft(newType), version: 0 })}>Start {name} as a new prompt</Button>
            </div>
          )}
        >
          Pick its type and start it as a new prompt.
        </EmptyState>
      );
    } else if (loaded.error) {
      body = <ErrorState error={loaded.error} onRetry={loaded.reload} />;
    }
    return <>{header(name)}{body}</>;
  }

  const update = (patch: Partial<PromptSpec>) => setEdited((prev) => ({ ...(prev ?? draft), ...patch }));
  // The server stores no version equal to the one it has, so Save waits for a change to a saved
  // prompt. A new prompt has nothing stored yet.
  const unchanged = !!base?.version && canonical(shownExamples(draft)) === canonical(base.spec);
  const save = (
    <Button variant="primary" size="sm" disabled={!allowed || unchanged} title={!allowed ? NO_ROLE : undefined} onClick={() => setSaving(true)}>Save</Button>
  );

  return (
    <>
      {header(name, { status, actions: save })}
      <div className="scroll">
        <div className="content">
          {!allowed && <p className="pe-note">{NO_ROLE}. You can read this draft but not change it.</p>}
          <fieldset className="pe-fs" disabled={!allowed}>
            {warnings.length > 0 && (
              <ul className="pe-warns" aria-label="Warnings">
                {warnings.map((w) => <li key={w.kind + w.text} className={w.kind === 'unused' ? undefined : 'am'}>{w.text}</li>)}
              </ul>
            )}
            <div className="pe-split">
              <Card>
                <CardHeader title="Template">
                  <Pill tone="neutral">{draft.type}</Pill>
                </CardHeader>
                <div className="pe-body">
                  {draft.type === 'chat' ? (
                    <ChatRows messages={draft.messages ?? []} onChange={allowed ? (messages) => update({ messages }) : undefined} />
                  ) : (
                    <TemplateEditor label="Template" value={draft.text ?? ''} minLines={8} onChange={allowed ? (text) => update({ text }) : undefined} />
                  )}
                  {prefix && <p className="pe-prefix" aria-live="polite">{prefix}</p>}
                </div>
              </Card>
              <Card>
                <CardHeader title="Variables" />
                <VariablesTable spec={draft} onChange={(variables) => update({ variables })} />
              </Card>
            </div>
            <Card>
              <CardHeader title="Examples" />
              <Examples spec={draft} onChange={(examples) => update({ examples })} />
            </Card>
            <Card>
              <CardHeader title="About" />
              <div className="pe-form">
                <Field label="Description">
                  <textarea className="input" rows={2} value={draft.description ?? ''} onChange={(e) => update({ description: e.target.value || undefined })} />
                </Field>
                <TagsField tags={draft.tags} onChange={(tags) => update({ tags })} />
                {draft.config !== undefined && draft.config !== null && <p className="pe-note">This version carries config, kept as it is.</p>}
              </div>
            </Card>
          </fieldset>
        </div>
      </div>
      {saving && (
        <SaveVersion
          name={name}
          spec={shownExamples(draft)}
          expectedVersion={expectedVersion}
          onSaved={() => navigate(href('prompts', name))}
          onClose={() => setSaving(false)}
        />
      )}
    </>
  );
}

// TagsField keeps the text as typed, so a comma can be typed, and gives the tags trimmed with the
// empty ones dropped.
function TagsField({ tags, onChange }: { tags?: string[]; onChange: (tags: string[] | undefined) => void }) {
  const [text, setText] = useState((tags ?? []).join(', '));
  return (
    <Field label="Tags" hint="Separate tags with commas">
      <input
        className="input"
        value={text}
        autoComplete="off"
        onChange={(e) => {
          setText(e.target.value);
          const next = e.target.value.split(',').map((t) => t.trim()).filter(Boolean);
          onChange(next.length ? next : undefined);
        }}
      />
    </Field>
  );
}
