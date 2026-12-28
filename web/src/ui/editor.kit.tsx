// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's entries for the object editor on a sheet and for the bulk toast. The editor is drawn once in
// each state a person meets: a new record, whose filled button waits for a name; a stored one with a change;
// the review step; and a new one beside its preview, on the wider split sheet, with a line beside its title that
// says which template it came from. An entry waits for its button;
// `?open=<key>` at the end of the address opens one by itself, so a screenshot shows it:
// #/kit/editor?open=editor, ?open=editor-edit, ?open=editor-review, ?open=editor-preview, ?open=editor-place,
// ?open=bulk-toast.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { ApiError } from '../api/client';
import type { ApiObject } from '../api/types';
import type { BulkResult } from '../lib/changeSets';
import { money } from '../lib/format';
import { patch } from '../lib/objects';
import { NumberField, Section, Select } from './form';
import { Button, Card, Field } from './kit';
import { EditorPlace, type FormContext, ObjectEditor } from './ObjectEditor';
import { SetApplied } from './SetApplied';

type Window = 'day' | 'week' | 'month';
interface Spec { limit: number | null; window?: Window; alert_at?: number | null }

const WINDOWS: { value: Window; label: string }[] = [
  { value: 'day', label: 'Every day' }, { value: 'week', label: 'Every week' }, { value: 'month', label: 'Every month' },
];
const EVERY: Record<Window, string> = { day: 'a day', week: 'a week', month: 'a month' };

// The stored budget the edit and the review start from: one the demo's fixtures hold at this version.
const STORED: ApiObject = {
  project: 'demo', kind: 'budget', name: 'new-one', version: 1,
  spec: { limit: 100, window: 'week' } as unknown as ApiObject['spec'],
  updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
};

// opened says the address asks for this entry: "#/kit/editor?open=editor".
const opened = (key: string) => new URLSearchParams(location.hash.split('?')[1] ?? '').get('open') === key;

// Fields is a budget's form as a sheet draws one: sections, each with its title and help in the left column and
// its fields, with their own help under them, in the right one. A select with nothing picked says Not set.
function Fields({ draft, set, ctx }: { draft: Spec; set(next: Spec): void; ctx: FormContext<Spec> }) {
  return (
    <>
      <Section title="Limit" hint="Calls stop when the spend of the window reaches it.">
        <Field label="Limit" data-field="limit" error={ctx.errorFor('limit')}>
          <NumberField value={draft.limit} unit="USD" min={0} onChange={(v) => set(patch(draft, { limit: v }))} />
        </Field>
        <Field label="Starts over" hint="When the spend counts from zero again." data-field="window" error={ctx.errorFor('window')}>
          <Select<Window> value={draft.window ?? ''} options={WINDOWS} onChange={(v) => set(patch(draft, { window: v }))} />
        </Field>
      </Section>
      <Section title="Alerts" hint="A notice before the limit is reached.">
        <Field label="Alert at" hint="A share of the limit. Empty sends no notice." data-field="alert_at" error={ctx.errorFor('alert_at')}>
          <NumberField value={draft.alert_at ?? null} unit="%" min={1} max={100} integer onChange={(v) => set(patch(draft, { alert_at: v }))} />
        </Field>
      </Section>
    </>
  );
}

// Change makes the entry's one change once the editor lets its reader edit (the session is read by then), a
// limit of 250, and with review presses the filled button once that change is in, so the entry opens on the
// review step.
function Change({ draft, set, ctx, review }: { draft: Spec; set(next: Spec): void; ctx: FormContext<Spec>; review?: boolean }) {
  const at = useRef<HTMLSpanElement>(null);
  const [changed, setChanged] = useState(false);
  useEffect(() => {
    if (ctx.readOnly) return;
    if (!changed) {
      setChanged(true);
      set(patch(draft, { limit: 250 }));
    } else if (review) {
      at.current?.closest('[role="dialog"]')?.querySelector<HTMLButtonElement>('.oe-go')?.click();
    }
    // Once for the change, once more for the press.
  }, [changed, ctx.readOnly]);
  return <span ref={at} hidden />;
}

// words is the preview's sentence for a draft: what the budget does as it stands.
const words = (d: Spec) => `Calls stop at ${money(d.limit ?? 0)} ${d.window ? EVERY[d.window] : 'a month'}.`;

type State = 'new' | 'edit' | 'review' | 'preview' | 'note';
const KEYS: Record<State, string> = { new: 'editor', edit: 'editor-edit', review: 'editor-review', preview: 'editor-preview', note: 'editor-note' };
const BUTTONS: Record<State, string> = { new: 'New budget', edit: 'Edit a budget', review: 'Review a change', preview: 'New budget with a preview', note: 'New budget, a note first' };

function EditorDemo({ state }: { state: State }) {
  const [open, setOpen] = useState(() => opened(KEYS[state]));
  const stored = state === 'edit' || state === 'review';
  return (
    <>
      <Button onClick={() => setOpen(true)}>{BUTTONS[state]}</Button>
      {open && (
        <ObjectEditor<Spec> kind="budget" noun="budget" object={stored ? STORED : undefined} initial={{ limit: state === 'preview' ? 100 : null }}
          suggestedName={state === 'preview' ? 'support-cap' : undefined} nameHint="Lowercase letters, digits and dashes. It shows in every list."
          // The Name row's left column takes a line of its own in place of the help, which then goes under the field.
          nameRowHint={state === 'preview' ? 'What the CLI, the API and alerts call the budget.' : undefined}
          // A new record that came from a template says so beside its title.
          sub={state === 'preview' ? 'From the template Support cap' : undefined}
          // Nothing to preview until there is a limit: the sheet stays whole, and splits when one is typed.
          preview={state === 'preview' ? (d) => d.limit !== null && (
            <>
              <h3>Preview</h3>
              <p>What the budget does as it stands.</p>
              <Card style={{ padding: '14px 16px', fontSize: 13 }}>{words(d)}</Card>
            </>
          ) : undefined}
          onClose={() => setOpen(false)} onSaved={() => setOpen(false)}>
          {(draft, set, ctx) => (
            <>
              {/* A form that opens with a note: the section after it draws no line above. */}
              {state === 'note' && <p role="status" style={{ margin: 0, fontSize: 13, color: 'var(--muted)' }}>Review and create waits for a limit. The budget counts every call of the project until you narrow it.</p>}
              <Fields draft={draft} set={set} ctx={ctx} />
              {stored && <Change draft={draft} set={set} ctx={ctx} review={state === 'review'} />}
            </>
          )}
        </ObjectEditor>
      )}
    </>
  );
}

// A made-up answer of a bulk write: a stored set of two changes.
const APPLIED = {
  change_set: { id: 7, title: 'Move 2 operations to search', size: 2 },
  changes: [{ id: 1, kind: 'operation', name: 'support.reply' }, { id: 2, kind: 'operation', name: 'support.classify' }],
} as unknown as BulkResult;

// PlaceDemo is the editor's place while a form reads its object, and when the read failed.
function PlaceDemo() {
  const [open, setOpen] = useState<'wait' | 'fail' | undefined>(() => (opened('editor-place') ? 'wait' : undefined));
  return (
    <>
      <span className="chips">
        <Button onClick={() => setOpen('wait')}>While it is read</Button>
        <Button onClick={() => setOpen('fail')}>The read failed</Button>
      </span>
      {open && (
        <EditorPlace noun="budget" name="support-cap" onClose={() => setOpen(undefined)}
          error={open === 'fail' ? new ApiError(404, 'not_found', 'budget support-cap was not found') : undefined}
          onRetry={open === 'fail' ? () => setOpen('wait') : undefined} />
      )}
    </>
  );
}

function AppliedDemo() {
  const [result, setResult] = useState<BulkResult | undefined>(() => (opened('bulk-toast') ? { ...APPLIED } : undefined));
  return (
    <>
      <Button onClick={() => setResult({ ...APPLIED })}>Apply to 2 operations</Button>
      {result && <SetApplied message="Moved 2 operations to `search`." result={result} onClose={() => setResult(undefined)} />}
    </>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  { title: 'Editor: a new record. Review and create waits for its name', render: () => <EditorDemo state="new" /> },
  { title: 'Editor: an edit with a change. Review changes waits for the first one', render: () => <EditorDemo state="edit" /> },
  { title: 'Editor: the review step. The chevron, Back and the filled Save', render: () => <EditorDemo state="review" /> },
  { title: 'Editor with a preview: the split sheet', render: () => <EditorDemo state="preview" /> },
  { title: 'Editor whose form opens with a note: no rule between the note and the first section', render: () => <EditorDemo state="note" /> },
  { title: "Editor: a stored object's place while it is read, and when the read failed", render: () => <PlaceDemo /> },
  { title: 'Bulk apply toast', render: () => <AppliedDemo /> },
];
