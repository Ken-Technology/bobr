// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// New key: a sheet with a name, an optional note, a role and, in a section of its own, a tenant for a call key.
// The key is made by the app's one key step (screens/quickstart/KeyStep.tsx), shown once, then gone with the
// sheet. The sheet is in the address (?new on its list), so a reload keeps it and Back closes it. This file also
// holds the roles a key can have, with the one word and the one sentence the app says for each, and the picker
// every sheet that makes a key draws them with.
import { type ReactElement, useId, useState } from 'react';
import type { Role4Key } from '../../api/types';
import { can, useSession } from '../../session/session';
import { closeSheet, navigate } from '../../shell/route';
import { Section } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { RadioCards } from '../../ui/RadioCards';
import { Sheet } from '../../ui/Sheet';
import { StatusMark } from '../../ui/StatusIcon';
import { CreateKeyButton, KeyStep, type KeyStepState, type MadeKey, toastKeyCreated } from '../quickstart/KeyStep';
import './newkey.css';

// ROLES are the roles a key can have, least to most: role is what the API calls it, label the word a person
// reads, text what it may do. may is the one thing the role adds to the roles before it, as a line of a checklist:
// a key may do its own role's line and every line above it. Every list, page and sheet that names a role reads it
// here.
export const ROLES: { role: Role4Key; label: string; text: string; may: string }[] = [
  { role: 'call', label: 'Call', text: 'Make AI calls only. For an app that calls models through bobr.', may: 'Make AI calls' },
  { role: 'read', label: 'Read', text: 'Also read everything: the registry, spend, calls and the audit trail.', may: 'Read the registry, spend, calls and the audit trail' },
  {
    role: 'change', label: 'Change', text: 'Also change the registry: models, operations, prompts, experiments, evals and alerts.',
    may: 'Change models, operations, prompts, experiments, evals and alerts',
  },
  { role: 'admin', label: 'Admin', text: 'Everything, including vendors, keys, secrets, project settings and members.', may: 'Manage vendors, keys, secrets, project settings and members' },
];

// roleLabel is a role's word: "Change" for change. A role this app does not know reads as the server wrote it.
export function roleLabel(role: string): string {
  return ROLES.find((r) => r.role === role)?.label ?? role;
}

const ROLE_CARDS = ROLES.map((r) => ({ value: r.role, title: r.label, hint: r.text }));

// The same cards while a key is being made: each is off and keeps its sentence, where the kit's cards say why a
// card cannot be picked.
const ROLE_CARDS_OFF = ROLE_CARDS.map((c) => ({ ...c, disabled: c.hint }));

// RolePicker is the one way a new key's role is picked: the four roles as stacked cards, each its word over its
// sentence. made is the role of the key once it exists: a key's role is set when it is made, so the cards give
// way to a card that says what was made: the passing mark, the role in a line of its own and under it what the
// role may do. The role is said once, so no tag repeats its word. Its caller passes the role the server answered
// for the key, never the picked card: the two differ when a card is pressed after the request left. off turns the
// cards off, the picked one still picked: the caller sets it while the create runs, so no press changes what the
// form says was asked for.
export function RolePicker({ value, onChange, made, off }: { value: Role4Key; onChange(role: Role4Key): void; made?: Role4Key; off?: boolean }): ReactElement {
  const set = ROLES.find((r) => r.role === made);
  if (set) {
    return (
      <div className="rp-made">
        <StatusMark value="ok" label="Role set" />
        <div className="rp-made-t">
          <p>This key's role is {set.label}.</p>
          <p>{set.text}</p>
        </div>
      </div>
    );
  }
  return <RadioCards<Role4Key> label="Role" value={value} onChange={onChange} options={off ? ROLE_CARDS_OFF : ROLE_CARDS} />;
}

// NEW is the address's word for the open sheet: "#/keys?new", beside whatever filter the list holds.
const NEW = 'new';

// withNew is an address with the sheet open or closed; the rest of it stays as written.
function withNew(hash: string, open: boolean): string {
  const at = hash.indexOf('?');
  const path = (at < 0 ? hash : hash.slice(0, at)) || '#/';
  const rest = (at < 0 ? '' : hash.slice(at + 1)).split('&').filter((p) => p && p !== NEW && !p.startsWith(`${NEW}=`));
  const query = [...rest, ...(open ? [NEW] : [])].join('&');
  return query ? `${path}?${query}` : path;
}

// useNewKey keeps the New key sheet in the address of the list it opens over, as Connect an agent keeps
// ?connect=: query is the list's, and the sheet is open while it holds ?new. Opening is a step of the history,
// so Back closes the sheet; closing is the router's closeSheet: back to the list when New key opened the sheet from
// it, in place of the sheet's entry when the address alone did, so Back never reopens it. It is open for an admin only.
export function useNewKey(query: URLSearchParams): [open: boolean, setOpen: (open: boolean) => void] {
  // Making a key is an admin's: the address opens the sheet for nobody else.
  const open = can(useSession(), 'admin') && query.has(NEW);
  return [open, (next) => {
    if (next === open) return;
    (next ? navigate : closeSheet)(withNew(window.location.hash, next));
  }];
}

// NewKeyDialog makes a key of any role, in a sheet. onCreated runs when the server made the key, also when the
// sheet closed while the request ran, so the list can read again; the key itself lives only in this component's
// state. A key made here is for no client: the request never names one.
export function NewKeyDialog({ onClose, onCreated }: { onClose(): void; onCreated(): void }) {
  const form = useId();
  const [role, setRole] = useState<Role4Key>('call');
  const [tenant, setTenant] = useState('');
  // The key with the role it was made with: the server's answer, else the role the request was sent with.
  const [made, setMade] = useState<MadeKey & { role: Role4Key }>();
  const [state, setState] = useState<KeyStepState>({ busy: false, named: false });
  const close = () => {
    onClose();
    // After the address changed: a toast belongs to the page the address names.
    if (made) toastKeyCreated(made.name);
  };
  return (
    // Nothing is made yet, so the outline button cancels; once the key exists there is nothing to cancel, and
    // it closes. The one filled button is Create a key until then, and Done after.
    <Sheet title="New key" onClose={close} cancelLabel={made ? 'Close' : 'Cancel'}
      primary={made ? <Button variant="primary" onClick={close}>Done</Button> : <CreateKeyButton form={form} state={state} />}>
      <Section title="Key" hint={made ? 'bobr keeps only its hash.' : 'Its name shows in the lists and on its calls. The note says why it exists.'}>
        <KeyStep form={form} onState={setState} made={made} onMade={(key) => setMade({ ...key, role: key.role ?? role })} defaultName="" note
          role={role} tenant={tenant} ownKeyLine={null} onCreated={onCreated} />
      </Section>
      <Section title="Role" hint="What the key may do.">
        {/* The line names the made key's own role. While the create runs, what was sent stays what is shown: the
            cards are off and the tenant is read-only. */}
        <RolePicker value={role} onChange={setRole} made={made?.role} off={state.busy} />
      </Section>
      {/* Only a call key is bound to a tenant. It is a choice of its own, so it is a section of its own and does
          not hang under the role cards; its sentence is the section's. */}
      {role === 'call' && !made && (
        <Section title="Tenant" hint="Binds the key to one tenant: it then calls for that tenant only.">
          <Field label="Tenant (optional)">
            <input className="input mono" value={tenant} placeholder="tenant-a" autoComplete="off" spellCheck={false} readOnly={state.busy}
              onChange={(e) => setTenant(e.target.value)} />
          </Field>
        </Section>
      )}
    </Sheet>
  );
}
