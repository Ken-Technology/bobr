// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Duplicate on a model's page: a dialog that asks for the new model's name and an optional note, copies
// the model through POST /admin/v1/models/{name}/duplicate, says so in a toast and opens the copy's page.
import { type ReactElement, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ModelSpec, WriteResult } from '../../api/types';
import { andList } from '../../lib/describeChange';
import { headerProblem, NAME } from '../../lib/objects';
import { href, navigate } from '../../shell/route';
import { ChangeLine } from '../../ui/ChangeLine';
import { Dialog } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { useBehalf } from '../../ui/ObjectEditor';
import { toast } from '../../ui/Toast';
import { byName, type Registry, specOf } from './registry';

const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';

// duplicateModel copies from as a new model named to. An empty note sends no note; onBehalfOf is the person or issue
// a change key copies it for.
export function duplicateModel(from: string, to: string, note: string, onBehalfOf?: string): Promise<WriteResult> {
  return api.send<WriteResult>('POST', `/admin/v1/models/${encodeURIComponent(from)}/duplicate`, { to }, { reason: note || undefined, onBehalfOf });
}

// nameProblem says why to cannot name the copy of from, or undefined when it can.
export function nameProblem(r: Registry, from: string, to: string): string | undefined {
  if (!NAME.test(to)) return BAD_NAME;
  if (to === from) return `Pick a name other than ${from}.`;
  if (byName(r.models, to)) return `A model named ${to} already exists.`;
  return undefined;
}

// renamedVendors are the vendors whose id for from is from's own name, once each in route order: a copy asks them
// for its own name, as the server's Duplicate does.
export function renamedVendors(spec: ModelSpec, from: string): string[] {
  return [...new Set((spec.route ?? []).flatMap((t) => (t.vendors ?? []).filter((v) => v.vendor_model === from).map((v) => v.vendor)))];
}

// duplicateText is the dialog's sentence: what the copy takes from from, and which vendors it asks for name (""
// before a valid name is typed) in place of from. vendors is how many vendors from's route has.
export function duplicateText(from: string, name: string, renamed: string[], vendors: number): string {
  const head = `The new model gets the route, limits, prices and capabilities of \`${from}\``;
  if (!renamed.length) return `${head}, and asks each vendor for the same model ids: change them on its page. Aliases are not copied.`;
  const one = renamed.length === 1;
  const asked = name ? `\`${name}\`, its new name,` : 'its new name';
  const others = renamed.length < vendors ? ', and the other vendors for the same ids' : '';
  const alone = one && !others;
  return `${head}. ${andList(renamed.map((v) => `\`${v}\``))} ${one ? 'is' : 'are'} asked for ${asked} in place of \`${from}\`${others}: ` +
    `change ${alone ? 'it' : 'them'} on the new model's page if ${alone ? 'the vendor calls' : 'a vendor calls'} it something else. Aliases are not copied.`;
}

export function DuplicateModelDialog({ r, from, onClose }: { r: Registry; from: string; onClose(): void }): ReactElement {
  const [to, setTo] = useState('');
  const [note, setNote] = useState('');
  const [noteError, setNoteError] = useState<string>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [opening, setOpening] = useState<string>();
  const behalf = useBehalf();
  const name = to.trim();
  const problem = name ? nameProblem(r, from, name) : undefined;
  const source = byName(r.models, from);
  const spec = source ? specOf<ModelSpec>(source) : undefined;
  const renamed = spec ? renamedVendors(spec, from) : [];
  const vendors = new Set((spec?.route ?? []).flatMap((t) => (t.vendors ?? []).map((v) => v.vendor))).size;

  // The copy's page opens once the registry lists it, so it never says there is no such model. A failed
  // reload opens it too: that page offers Try again.
  useEffect(() => {
    if (opening && (byName(r.models, opening) || r.error)) navigate(href('models', opening));
  }, [opening, r.models, r.error]);

  const submit = async () => {
    if (busy || !name || problem) return;
    const bad = note.trim() ? headerProblem(note) : undefined;
    setNoteError(bad);
    if (bad || !behalf.check()) return;
    setBusy(true);
    setError(undefined);
    try {
      await duplicateModel(from, name, note.trim(), behalf.value);
      toast({ message: <ChangeLine text={`Duplicated the model \`${from}\` as \`${name}\`.`} /> });
      setOpening(name);
      r.reload();
    } catch (e) {
      if (!behalf.failed(e)) setError(e instanceof ApiError ? e.message : 'The model was not duplicated. Try again.');
      setBusy(false);
    }
  };

  return (
    <Dialog
      size="sm"
      title={<>Duplicate <span className="mono">{from}</span></>}
      onClose={onClose}
      aria-busy={busy || undefined}
      actions={
        <>
          <Button held={busy} onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!busy && (!name || !!problem)} aria-disabled={busy || undefined} onClick={submit}>Duplicate</Button>
        </>
      }
    >
      <div className="dlg-text">
        <ChangeLine text={duplicateText(from, name && !problem ? name : '', renamed, vendors)} />
      </div>
      <Field label="New name" error={problem}>
        <input className="input mono" value={to} placeholder={`${from}-copy`} autoComplete="off" autoCapitalize="off" spellCheck={false}
          onChange={(e) => {
            setTo(e.target.value);
            setError(undefined);
          }}
          onKeyDown={(e) => {
            if (e.key !== 'Enter') return;
            e.preventDefault();
            void submit();
          }} />
      </Field>
      <NoteField value={note} onChange={(v) => {
        setNote(v);
        setNoteError(undefined);
      }} error={noteError} onEnter={() => void submit()} />
      {behalf.field}
      {error && <div className="dlg-err" role="alert">{error}</div>}
    </Dialog>
  );
}
