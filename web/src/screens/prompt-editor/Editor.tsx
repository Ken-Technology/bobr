// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt editor: a draft of a prompt's newest version, with the variables it uses, what it does
// wrong, the prefix a vendor prompt cache can keep, its examples, and a Save that writes it as the
// next version. With no name it starts a new prompt, in a sheet over the list of prompts.
import { type FormEvent, type ReactNode, useCallback, useContext, useEffect, useId, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { paths } from '../../api/schema';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { guardNavigation, href, navigate } from '../../shell/route';
import { findScreen } from '../../shell/screens';
import { Chip } from '../../ui/Chip';
import { MultiSelect } from '../../ui/Combobox';
import { ConfirmDialog, Section, TextArea } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, HeaderRoot, PageHeader, Segmented } from '../../ui/kit';
import { Sheet } from '../../ui/Sheet';
import { StatusIcon } from '../../ui/StatusIcon';
import { List } from '../prompts/List';
import { SaveVersion } from '../prompts/shared/SaveVersion';
import type { PromptSpec, PromptVersion, Summaries } from '../prompts/shared/types';
import { ChatRows, TemplateEditor } from './ChatRows';
import { warningsFor } from './checks';
import { Examples, shownExamples } from './Examples';
import { VariablesTable } from './VariablesTable';

type RenderResult = paths['/admin/v1/prompts/render']['post']['responses'][200]['content']['application/json'];
type PromptType = PromptSpec['type'];

const NO_ROLE = 'Saving needs a key with role change or admin';
const NO_CHANGES = 'No changes yet';
const READ_ONLY = 'Read only';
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

// Header draws a page's header: the crumb back to Prompts (the shell writes the project and the section before it),
// a title that says what the page does with the prompt (it edits it; the prompt's own page carries the bare name),
// what the draft is of as a chip, and the page's actions at the right. With of, the stored prompt it edits, the
// line goes on through that prompt's page and ends in Edit, so it does not write the name twice. The list of
// recently viewed pages still hears the whole title: "Edit" alone would not say of what.
function Header({ title, of, status, actions }: { title: string; of?: string; status?: ReactNode; actions?: ReactNode }) {
  const shell = useContext(HeaderRoot);
  const hear = shell?.viewed;
  const viewed = useCallback((v: { href: string; label: string }) => hear?.({ ...v, label: title }), [hear, title]);
  const root = useMemo(() => ({ ...shell, viewed }), [shell, viewed]);
  return (
    <HeaderRoot.Provider value={root}>
      <PageHeader icon="prompt" title={title} label={of ? 'Edit' : undefined} status={status} actions={actions}
        crumbs={[{ label: 'Prompts', href: href('prompts') }, ...(of ? [{ label: of, href: href('prompts', of) }] : [])]} />
    </HeaderRoot.Provider>
  );
}

// TypeField is the choice between a text and a chat prompt, named as a kit field is.
function TypeField({ value, onChange }: { value: PromptType; onChange(v: PromptType): void }) {
  const id = useId();
  return (
    <div className="field">
      <label id={id}>Type</label>
      <Segmented<PromptType> label="Type" value={value} options={TYPES} onChange={onChange} aria-describedby={`${id}-hint`} />
      <div className="field-hint" id={`${id}-hint`}>Text is one template. Chat is a list of messages, each with a role.</div>
    </div>
  );
}

// NewPrompt asks for the name and the type of a prompt in a sheet over the list of prompts, as every other
// create does. Its address stays #/prompt-edit; closing it shows the list at its own address.
function NewPrompt() {
  const [name, setName] = useState('');
  const [type, setType] = useState<PromptType>('text');
  const [problem, setProblem] = useState<string>();
  const summaries = useApi<Summaries>('/admin/v1/prompts');
  const form = useId();

  function start(e: FormEvent) {
    e.preventDefault();
    const n = name.trim();
    if (!validName(n)) return setProblem(BAD_NAME);
    if (summaries.data?.prompts.some((p) => p.name === n)) return setProblem(`${n} exists already: open it from Prompts to edit it.`);
    started.set(n, emptyDraft(type));
    location.replace(href('prompt-edit', n));
  }

  return (
    <div className="pr">
      <List />
      <Sheet title="New prompt" onClose={() => location.replace(href('prompts'))}
        // Until the list of prompts answers, a name that exists already would open as a new prompt.
        primary={<Button variant="primary" type="submit" form={form} disabled={summaries.loading}>Continue</Button>}>
        <form id={form} onSubmit={start}>
          <Section title="Prompt" hint="What the prompt is called and what it holds. Continue opens its first draft, which nothing stores until you save it.">
            <Field label="Name" hint="Segments joined by /, such as support/reply-system" error={problem}>
              <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => {
                setName(e.target.value);
                setProblem(undefined);
              }} />
            </Field>
            <TypeField value={type} onChange={setType} />
          </Section>
        </form>
      </Sheet>
    </div>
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
  const why = useId();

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
  // Every tag a prompt of the project carries: what the Tags field offers before a new one is typed.
  const knownTags = useMemo(() => [...new Set((summaries.data?.prompts ?? []).flatMap((p) => p.tags ?? []))].sort().map((t) => ({ value: t, label: t })), [summaries.data]);

  // The draft differs from what it opened: an edit of a stored version, or anything typed into a new prompt.
  const differs = !!draft && !!base && canonical(shownExamples(draft)) !== canonical(base.spec);
  const unsaved = allowed && differs;
  const [away, setAway] = useState<string>();
  const pass = useRef<string | null>(null);
  const saved = useRef(false);
  // Leaving the page with unsaved edits asks first, as kit's object editor does: a reload or a closed tab
  // through the browser's own question, a link, the sidebar or Back through the router's guard, which puts the
  // address back and lets this ask. "Leave the page" lets that one address through. A save leaves with no
  // question: nothing is unsaved then.
  useEffect(() => {
    if (!unsaved) return;
    const lift = guardNavigation((to) => {
      if (saved.current) return false;
      if (pass.current === to) {
        pass.current = null;
        return false;
      }
      setAway(to);
      return true;
    });
    const onUnload = (e: BeforeUnloadEvent) => {
      if (saved.current) return;
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onUnload);
    return () => {
      lift();
      window.removeEventListener('beforeunload', onUnload);
    };
  }, [unsaved]);

  // What this page holds, beside the title: a draft of a stored version, or a prompt not stored yet. There is
  // none until the draft is known.
  const status = base && <Chip>{base.version ? `draft of v${base.version}` : 'not saved yet'}</Chip>;

  if (!draft) {
    let body = null;
    if (loaded.error instanceof ApiError && loaded.error.status === 404) {
      body = (
        <EmptyState
          icon="prompt"
          title={`${name} does not exist yet`}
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
    return <><Header title={name} />{body}</>;
  }

  const update = (patch: Partial<PromptSpec>) => setEdited((prev) => ({ ...(prev ?? draft), ...patch }));
  // The server stores no version equal to the one it has, so Save waits for a change to a saved
  // prompt. A new prompt has nothing stored yet. A Save that is off says why beside it, in words.
  const unchanged = !!base?.version && !differs;
  const held = !allowed ? READ_ONLY : unchanged ? NO_CHANGES : undefined;
  const actions = (
    <>
      {held && <span className="pe-why" id={why}>{held}</span>}
      {/* The playground runs the version this draft starts from: a stored one. */}
      {!!base?.version && findScreen('playground') && (
        <Button size="sm" href={`#/playground?${new URLSearchParams({ prompt: name, version: String(base.version) })}`}>Try in the playground</Button>
      )}
      <Button size="sm" href={base?.version ? href('prompts', name) : href('prompts')}>Cancel</Button>
      <Button variant="primary" size="sm" disabled={!!held} aria-describedby={held ? why : undefined} onClick={() => setSaving(true)}>Save</Button>
    </>
  );

  return (
    <>
      <Header title={base?.version ? `Edit ${name}` : `New prompt ${name}`} of={base?.version ? name : undefined} status={status} actions={actions} />
      <div className="scroll">
        <div className="content">
          {!allowed && <p className="pe-note">{NO_ROLE}. You can read this draft but not change it.</p>}
          <fieldset className="pe-fs" disabled={!allowed}>
            {warnings.length > 0 && (
              <ul className="pe-warns" aria-label="Warnings">
                {warnings.map((w) => (
                  // A variable or an include the template cannot fill is a warning; a declared variable nothing uses is a note.
                  <li key={w.kind + w.text} className={w.kind === 'unused' ? undefined : 'am'}>
                    <StatusIcon tone={w.kind === 'unused' ? 'off' : 'warn'} label={w.kind === 'unused' ? 'Note' : 'Warning'} size={14} />
                    <span>{w.text}</span>
                  </li>
                ))}
              </ul>
            )}
            {/* The template, then its variables, each as wide as the page: a variable's row has room for its
                description on one line, as an example's row under it has for a value per variable. */}
            <Card>
              <CardHeader title="Template">
                <span className="pe-muted">{draft.type === 'chat' ? 'Chat' : 'Text'}</span>
              </CardHeader>
              <div className="pe-body">
                {draft.type === 'chat' ? (
                  <ChatRows messages={draft.messages ?? []} onChange={allowed ? (messages) => update({ messages }) : undefined} />
                ) : (
                  <TemplateEditor label="Template" value={draft.text ?? ''} minLines={6} onChange={allowed ? (text) => update({ text }) : undefined} />
                )}
                {prefix && <p className="pe-prefix" aria-live="polite">{prefix}</p>}
              </div>
            </Card>
            <Card>
              <CardHeader title="Variables" />
              <VariablesTable spec={draft} onChange={(variables) => update({ variables })} />
            </Card>
            <Card>
              <CardHeader title="Examples" />
              <Examples spec={draft} onChange={(examples) => update({ examples })} />
            </Card>
            <Card>
              <CardHeader title="About" />
              <div className="pe-form">
                <Field label="Description" hint="What the prompt is for. The search on Prompts finds it by these words.">
                  <TextArea rows={2} value={draft.description ?? ''} onChange={(text) => update({ description: text || undefined })} />
                </Field>
                <Field label="Tags" hint="Pick a tag the project uses, or type a new one and press Enter.">
                  <MultiSelect allowCustom value={draft.tags ?? []} options={knownTags} disabled={!allowed}
                    onChange={(tags) => update({ tags: tags.length ? tags : undefined })} />
                </Field>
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
          onSaved={() => {
            saved.current = true;
            navigate(href('prompts', name));
          }}
          onClose={() => setSaving(false)}
        />
      )}
      {away !== undefined && (
        <ConfirmDialog title="Leave without saving?" confirmLabel="Leave the page" danger onClose={() => setAway(undefined)}
          onConfirm={() => {
            const to = away;
            setAway(undefined);
            pass.current = to;
            location.replace(to);
          }}>
          <p>Nothing you changed in {name} is saved yet. Stay to save it as a version.</p>
        </ConfirmDialog>
      )}
    </>
  );
}
