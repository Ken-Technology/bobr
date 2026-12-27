// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// NewDataset is the sheet that creates a cases dataset: its name, what one case is, the operation for a dataset
// of calls, and a description. It sends PUT /admin/v1/eval/datasets/{name}, opens the new dataset's page and
// then says so in a toast. The server never writes over a live dataset, and the sheet refuses a name the list
// already holds before it asks. A labels dataset is not created here: the label queue and label import write
// those.
import { type ReactElement, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { headerProblem, NAME } from '../../lib/objects';
import { href, navigate } from '../../shell/route';
import { Section, Select } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { useBehalf } from '../../ui/ObjectEditor';
import { OperationPicker } from '../../ui/pickers';
import { Sheet } from '../../ui/Sheet';
import { toast } from '../../ui/Toast';
import { type EvalSubject, SUBJECTS } from '../evals/suite';

type S = components['schemas'];

// nameProblem is why a name cannot be a new dataset's, or undefined. taken is every name the list holds.
export function nameProblem(name: string, taken: readonly string[]): string | undefined {
  if (!name) return undefined;
  if (!NAME.test(name)) return 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';
  if (name.startsWith('labels.')) return 'Names that start with labels. are kept for the labelled examples of a rubric.';
  if (taken.includes(name)) return `A dataset named ${name} exists already. Pick another name.`;
  return undefined;
}

export function NewDataset({ taken, onClose }: { taken: readonly string[]; onClose(): void }): ReactElement {
  const [typed, setTyped] = useState('');
  const [subject, setSubject] = useState<EvalSubject>('call');
  const [operation, setOperation] = useState<string | null>(null);
  const [description, setDescription] = useState('');
  const [note, setNote] = useState('');
  const [noteError, setNoteError] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const behalf = useBehalf();
  const name = typed.trim();
  const problem = nameProblem(name, taken);
  const calls = subject === 'call';
  const ready = !!name && !problem && (!calls || !!operation);

  const create = async () => {
    if (busy || !ready) return;
    const bad = note.trim() ? headerProblem(note) : undefined;
    setNoteError(bad);
    if (bad || !behalf.check()) return;
    setBusy(true);
    setError(undefined);
    const about = description.trim();
    const body: S['PutDatasetRequest'] = {
      kind: 'cases',
      ...(calls ? { operation: operation ?? undefined } : { subject }),
      ...(about ? { description: about } : {}),
    };
    try {
      await api.send<S['DatasetWrite']>('PUT', `/admin/v1/eval/datasets/${encodeURIComponent(name)}`, body, { reason: note.trim() || undefined, onBehalfOf: behalf.value });
      // The address first, then the toast: a toast belongs to the page the address names when it is called.
      // The list, and this sheet with it, leaves the page there.
      navigate(href('datasets', name));
      toast(`Created the dataset ${name}.`);
    } catch (e) {
      if (!behalf.failed(e)) setError(e instanceof ApiError ? e.message : 'The dataset was not created. Try again.');
      setBusy(false);
    }
  };

  return (
    <Sheet title="New dataset" onClose={onClose} aria-busy={busy || undefined}
      primary={<Button variant="primary" disabled={!busy && !ready} aria-disabled={busy || undefined} onClick={() => void create()}>Create dataset</Button>}
      footer={error && <p className="ds-say ds-bad" role="alert">{error}</p>}>
      <Section title="Dataset" hint="Suites, runs and the CLI name the dataset by it.">
        <Field label="Name" error={problem}>
          <input className="input mono" value={typed} placeholder="my-dataset" autoComplete="off" autoCapitalize="off" spellCheck={false}
            onChange={(e) => {
              setTyped(e.target.value);
              setError(undefined);
            }} />
        </Field>
        <Field label="Description (optional)">
          <input className="input" value={description} autoComplete="off" onChange={(e) => setDescription(e.target.value)} />
        </Field>
      </Section>
      <Section title="Cases" hint="What one case holds. A dataset of calls belongs to one operation.">
        <Field label="A case is" hint={SUBJECTS.find((s) => s.value === subject)?.hint}>
          <Select<EvalSubject> value={subject} options={SUBJECTS.map((s) => ({ value: s.value, label: s.label }))} onChange={setSubject} />
        </Field>
        {calls && (
          <Field label="Operation" hint="Its calls can be added as cases.">
            <OperationPicker value={operation} onChange={setOperation} />
          </Field>
        )}
      </Section>
      <Section title="Note" hint="Kept with the change in the history.">
        <NoteField value={note} onChange={(v) => {
          setNote(v);
          setNoteError(undefined);
        }} error={noteError} />
        {behalf.field}
      </Section>
    </Sheet>
  );
}
