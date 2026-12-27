// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Add a catalog model to the project, in a sheet: a name, which of the project's vendors that list it serve it
// first and which are fallbacks, and an optional note. The server builds the model from the catalog
// (POST /admin/v1/catalog/models/<lab>/<model>/import), and the app opens the new model's page and says so in a toast.
import { type FormEvent, useId, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { WriteResult } from '../../api/types';
import { headerProblem, NAME } from '../../lib/objects';
import { formerNameProblem } from '../../lib/renames';
import { href, navigate } from '../../shell/route';
import { Section, Select } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Sheet } from '../../ui/Sheet';
import { toast } from '../../ui/Toast';
import type { Listing } from './types';

export type Choice = 'first' | 'fallback' | 'none';

const CHOICES: { value: Choice; label: string }[] = [
  { value: 'first', label: 'First choice' },
  { value: 'fallback', label: 'Fallback' },
  { value: 'none', label: 'Not used' },
];

const BAD_NAME = 'Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.';
const NO_FIRST = 'Pick at least one vendor as first choice.';

// tiersOf is the import's tiers: the first-choice vendors, then the fallbacks when there are any, each
// in order. A vendor marked Not used, or not in choices, is left out.
export function tiersOf(choices: Record<string, Choice>, order: string[]): string[][] {
  const first = order.filter((v) => choices[v] === 'first');
  const fallback = order.filter((v) => choices[v] === 'fallback');
  return fallback.length ? [first, fallback] : [first];
}

interface Problems { name?: string; vendors?: string; note?: string; form?: string }

// rowsOf is one row a vendor, in the order of its first listing, with each id it lists the model at, sorted.
// A vendor may list one model at more than one id (an alias and a dated id): a route names a vendor once,
// and the server picks which of its ids to send.
function rowsOf(vendors: Listing[]): { vendor: string; ids: string[] }[] {
  const ids = new Map<string, string[]>();
  for (const l of vendors) ids.set(l.vendor, [...(ids.get(l.vendor) ?? []), l.vendor_model]);
  return [...ids].map(([vendor, list]) => ({ vendor, ids: list.sort() }));
}

// AddModelSheet adds the catalog identity id as a model routed to vendors, the listings of it the
// project's vendors have now. The first vendor starts as first choice and the rest as fallbacks.
export function AddModelSheet({ id, vendors, onClose }: { id: string; vendors: Listing[]; onClose(): void }) {
  const formId = useId();
  const slash = id.indexOf('/');
  const [rows] = useState(() => rowsOf(vendors));
  const order = rows.map((r) => r.vendor);
  const [name, setName] = useState(() => id.slice(slash + 1));
  const [choices, setChoices] = useState<Record<string, Choice>>(
    () => Object.fromEntries(order.map((v, i) => [v, i === 0 ? 'first' : 'fallback'])),
  );
  const [note, setNote] = useState('');
  const [problems, setProblems] = useState<Problems>({});
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const n = name.trim();
    const reason = note.trim();
    const tiers = tiersOf(choices, order);
    const found: Problems = {
      name: NAME.test(n) ? undefined : BAD_NAME,
      vendors: tiers[0].length ? undefined : NO_FIRST,
      note: reason ? headerProblem(reason) : undefined,
    };
    setProblems(found);
    if (found.name || found.vendors || found.note) return;
    setBusy(true);
    try {
      const path = `/admin/v1/catalog/models/${encodeURIComponent(id.slice(0, slash))}/${encodeURIComponent(id.slice(slash + 1))}/import`;
      await api.send<WriteResult>('POST', path, { name: n, tiers }, { reason: reason || undefined });
    } catch (err) {
      setBusy(false);
      // A name is taken by a model, or by a family: a model and a family may not share one. The server's
      // message for a family starts "a family is named"; a model's starts with "model", and its name may
      // hold the word family too.
      if (err instanceof ApiError && err.code === 'conflict') {
        setProblems({ name: formerNameProblem(err) ?? `${/^a family is named /.test(err.message) ? 'A family' : 'A model'} named ${n} already exists. Choose another name.` });
      } else {
        // No answer does not mean no write: the model may exist, and a second try then says its name is taken.
        setProblems({ form: err instanceof ApiError ? err.message : 'bobr did not answer. Try again.' });
      }
      return;
    }
    onClose();
    // The address first: a toast belongs to the page the address names when it is said.
    navigate(href('models', n));
    toast(`Added the model ${n}.`);
  };

  return (
    <Sheet
      title={<>Add <span className="mono">{id}</span> to the project</>}
      // Closing while the request runs would leave the person on this page with the model being made.
      onClose={() => { if (!busy) onClose(); }}
      aria-busy={busy || undefined}
      // The filled button waits for the one field that can be empty; the other checks answer a press.
      primary={<Button variant="primary" type="submit" form={formId} held={busy} disabled={name.trim() === ''}>Add model</Button>}
    >
      <form id={formId} className="ct-am" noValidate onSubmit={(e) => void submit(e)}>
        <Section title="Model" hint="The name operations and calls use for it in this project. It may differ from the catalog's.">
          <Field label="Name" error={problems.name}>
            <input className="input mono" value={name} autoComplete="off" spellCheck={false}
              onChange={(e) => { setName(e.target.value); setProblems({ ...problems, name: undefined }); }} />
          </Field>
        </Section>
        <Section title="Route" hint="The project's vendors that list this model. First choices are tried first, fallbacks after them.">
          <fieldset className="ct-am-vendors" aria-describedby={problems.vendors ? `${formId}-vendors` : undefined}>
            <legend className="ct-sr">Vendors</legend>
            {rows.map(({ vendor, ids }) => (
              <div key={vendor} className="ct-am-vendor">
                <span className="ct-am-who">
                  <span className="mono">{vendor}</span>
                  <span className="mono muted ct-am-id">{ids.join(', ')}</span>
                </span>
                <Select<Choice> aria-label={`Use of ${vendor}`} value={choices[vendor]} options={CHOICES}
                  onChange={(c) => { setChoices({ ...choices, [vendor]: c }); setProblems({ ...problems, vendors: undefined }); }} />
              </div>
            ))}
            {problems.vendors && <div id={`${formId}-vendors`} className="field-err">{problems.vendors}</div>}
          </fieldset>
        </Section>
        <Section title="Note">
          <NoteField value={note} error={problems.note} onChange={(v) => { setNote(v); setProblems({ ...problems, note: undefined }); }} />
        </Section>
        {problems.form && <div className="dlg-err" role="alert">{problems.form}</div>}
      </form>
    </Sheet>
  );
}
