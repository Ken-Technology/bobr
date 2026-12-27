// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's entries for the object editor on a sheet and for the bulk toast. An entry waits for its
// button; `?open=<key>` at the end of the address opens one by itself, so a screenshot shows it:
// #/kit/editor?open=editor, ?open=editor-preview, ?open=bulk-toast.
import { type ReactNode, useState } from 'react';
import type { BulkResult } from '../lib/changeSets';
import { money } from '../lib/format';
import { patch } from '../lib/objects';
import { NumberField } from './form';
import { Button, Field } from './kit';
import { ObjectEditor } from './ObjectEditor';
import { SetApplied } from './SetApplied';

interface Spec { limit: number | null }

// opened says the address asks for this entry: "#/kit/editor?open=editor".
const opened = (key: string) => new URLSearchParams(location.hash.split('?')[1] ?? '').get('open') === key;

function EditorDemo({ split }: { split?: boolean }) {
  const [open, setOpen] = useState(() => opened(split ? 'editor-preview' : 'editor'));
  return (
    <>
      <Button onClick={() => setOpen(true)}>New budget</Button>
      {open && (
        <ObjectEditor<Spec> kind="budget" noun="budget" initial={{ limit: 100 }} suggestedName="support-cap"
          preview={split ? (d) => <p>{d.limit === null ? 'No limit yet.' : `Calls stop at ${money(d.limit)} a month.`}</p> : undefined}
          onClose={() => setOpen(false)} onSaved={() => setOpen(false)}>
          {(draft, set, ctx) => (
            <Field label="Limit" data-field="limit" error={ctx.errorFor('limit')}>
              <NumberField value={draft.limit} unit="USD" min={0} onChange={(v) => set(patch(draft, { limit: v }))} />
            </Field>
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
  { title: 'Editor on a sheet', render: () => <EditorDemo /> },
  { title: 'Editor with a preview', render: () => <EditorDemo split /> },
  { title: 'Bulk apply toast', render: () => <AppliedDemo /> },
];
