// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Keys and agents list's bulk actions: set a quota on many keys, agents and people (QuotaDrawer.tsx),
// change the role of many keys, rename one, revoke many. Only keys have a role, a name to change and a
// secret to revoke, so a person among the rows ticked greys those three; a person takes a quota, as a
// quota is by caller name. Key writes have no undo: each drawer says what undoing takes, and the banner
// offers no Undo, as the server never reverts a key change (SetApplied leaves Undo out for a set that
// holds one). A set of quotas is budgets, which the banner undoes in one step.
import { useState } from 'react';
import { api } from '../../api/client';
import type { Change, KeyBatchResult, Role4Key } from '../../api/types';
import { type BulkResult, howMany, type SendOptions } from '../../lib/changeSets';
import { useSession } from '../../session/session';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import type { Quota } from './quota';
import { quotaAction, removeQuotaAction } from './QuotaDrawer';
import type { Spender } from './spenders';

// ROLES are the roles a key can be given, least to most, each with what it adds.
const ROLES: { value: Role4Key; label: string; hint: string }[] = [
  { value: 'call', label: 'call', hint: 'Gateway calls, and what an app and its SDK need.' },
  { value: 'read', label: 'read', hint: 'Also every admin read: the registry, the ledger, spend and the audit trail.' },
  { value: 'change', label: 'change', hint: 'Also writes to models, groups, operations and overrides, prompts, experiments, suites and alerts.' },
  { value: 'admin', label: 'admin', hint: 'Everything: vendors, vendor keys, API keys, secrets and project settings.' },
];

type KeyFields = { name?: string; role?: string };

// describeKey says a key change in sentences: a revoke, or a new role. Anything else (a rename's
// fields) is left to describeChange.
export function describeKey(c: Change): string[] | undefined {
  if (c.kind !== 'key') return undefined;
  if (c.after === null || c.after === undefined) return ['Revoked.'];
  const b = (c.before ?? {}) as KeyFields;
  const a = c.after as KeyFields;
  return b.role !== undefined && a.role !== undefined && b.role !== a.role ? [`Role \`${b.role}\` → \`${a.role}\`.`] : undefined;
}

// sendKeys is a key drawer's send: the batch route, read as a bulk result. A key named that did not change
// (already revoked, already at the role) is "already as asked".
export function sendKeys(path: '/admin/v1/keys/revoke' | '/admin/v1/keys/update', body: { ids: string[]; role?: Role4Key }): (o: SendOptions) => Promise<BulkResult> {
  return async (o) => {
    const r = await api.send<KeyBatchResult>('POST', path, body, { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
    const changed = new Set(r.changes.map((c) => c.name));
    return {
      change_set: r.change_set, changes: r.changes, warnings: r.warnings,
      unchanged: r.keys.filter((k) => !changed.has(k.name)).map((k) => `key ${k.name}`),
    };
  };
}

// keysNoun is the keys a drawer acts on, for its title and its button: one key by its name ("Revoke support-bot", "Set quota · support-bot"),
// more by their count ("Revoke · 3 keys").
const keysNoun = (names: string[]): string => (names.length === 1 ? names[0] : howMany(names.length, 'key'));
// changedKeys is the keys a write changed, for the toast: one by its name in the code font (after lead, "the key "
// where the sentence wants it), more by their count.
const changedKeys = (res: BulkResult, lead = ''): string =>
  (res.changes.length === 1 ? `${lead}\`${res.changes[0].name}\`` : howMany(res.changes.length, 'key'));

// onlyKeys greys an action with why while a person is among the rows ticked.
const onlyKeys = (why: string) => (picked: Spender[]) => (picked.some((s) => !s.key) ? why : undefined);
const idsOf = (picked: Spender[]) => picked.map((s) => s.key!.id);

function RoleDrawer({ picked, onClose, onApplied }: ActionProps<Spender>) {
  const [role, setRole] = useState<Role4Key | ''>('');
  return (
    <BulkDrawer
      title="Change role" noun={keysNoun(picked.map((s) => s.name))}
      problem={role ? undefined : 'Pick a role.'}
      send={sendKeys('/admin/v1/keys/update', { ids: idsOf(picked), role: role || undefined })}
      describe={describeKey}
      footnote="Role changes are one entry in history; change them back by hand."
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Changed the role of ${changedKeys(res)} to \`${role}\`.`)}
    >
      <Field label="New role" hint={ROLES.find((r) => r.value === role)?.hint}>
        <Select<Role4Key> value={role} options={ROLES} onChange={setRole} placeholder="Pick a role" />
      </Field>
    </BulkDrawer>
  );
}

function RevokeDrawer({ picked, onClose, onApplied }: ActionProps<Spender>) {
  const me = useSession().principal;
  const mine = me?.kind === 'key' ? picked.find((s) => s.key && s.name === me.name) : undefined;
  return (
    <BulkDrawer
      title="Revoke" noun={keysNoun(picked.map((s) => s.name))} danger
      send={sendKeys('/admin/v1/keys/revoke', { ids: idsOf(picked) })}
      describe={describeKey}
      footnote="Revoking cannot be undone."
      // The button counts what the review found to revoke; one key picked, and that one to revoke, is named.
      applyLabel={(n) => `Revoke ${picked.length === 1 && n === 1 ? picked[0].name : howMany(n, 'key')}`}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Revoked ${changedKeys(res, 'the key ')}.`)}
    >
      <p className="ky-plain">
        Revoking stops each key at once: its next request gets 401. A revoked key is never used again, and its name is never
        given to another key.
      </p>
      {mine && <p className="ky-warn">You are signed in with <span className="mono">{mine.name}</span>. Revoking it signs you out.</p>}
    </BulkDrawer>
  );
}

// keyRename is the rename drawer for one key; a person's row has no key to rename. A key renames on a route of its
// own, so one at a time.
function keyRename(): ListAction<Spender> {
  const base = renameAction<Spender>({ target: (s) => ({ kind: 'key', id: s.key!.id, name: s.name }), oneAtATime: true });
  return { ...base, why: (picked) => base.why?.(picked) ?? onlyKeys('Only keys can be renamed')(picked) };
}

// keyActions are the bar's actions on Keys and agents, for an admin: every key route and the quota write
// need admin. quotas are the quotas the list read, so Set quota starts from the one every row has.
export function keyActions(o: { admin: boolean; quotas?: Quota[] }): ListAction<Spender>[] {
  if (!o.admin) return [];
  return [
    quotaAction<Spender>({ field: 'caller', nameOf: (s) => s.name, quotas: o.quotas ?? [] }),
    removeQuotaAction<Spender>({ field: 'caller', nameOf: (s) => s.name, quotas: o.quotas ?? [] }),
    { key: 'role', label: 'Change role', why: onlyKeys('Only keys have a role'), Drawer: RoleDrawer },
    keyRename(),
    { key: 'revoke', label: 'Revoke', danger: true, why: onlyKeys('Only keys can be revoked'), Drawer: RevokeDrawer },
  ];
}
