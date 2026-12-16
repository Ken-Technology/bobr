// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alert rules list's bulk actions: Edit (the fields alerts share: a channel to add, one to remove,
// the severity, a mute until a day with a reason, on or off; each left as it is until changed), Rename
// (one at a time) and Delete. Each write is a merge patch of only the top-level fields that change, pinned
// to the version the list read.
import { type ReactElement, useState } from 'react';
import type { Change, ChangeSetWriteItem } from '../../api/types';
import { howMany, sendWrites } from '../../lib/changeSets';
import { describeChange } from '../../lib/describeChange';
import { dateShort, timeOfDay } from '../../lib/format';
import { patch, specKey, useObjects } from '../../lib/objects';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { DateField } from '../../ui/DateField';
import { Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import { type AlertSpec, type AlertStatus, isMuted, iso } from './alerts';

export interface AlertEdit { add?: string; remove?: string; severity?: 'warning' | 'critical'; mute?: { until: string; reason: string } | 'off'; on?: boolean }

// editAlert is spec with the edit's fields set. A field the edit leaves out, or sets to what the alert
// already has, stays as it is. Unmute touches only an alert that is muted now.
export function editAlert(spec: AlertSpec, e: AlertEdit, now = new Date()): AlertSpec {
  let s = spec;
  const notify = (s.notify ?? []).filter((c) => c !== e.remove);
  if (e.add && !notify.includes(e.add)) notify.push(e.add);
  if (specKey(notify) !== specKey(s.notify ?? [])) s = patch(s, { notify: notify.length ? notify : undefined });
  if (e.severity && e.severity !== (s.severity || 'warning')) s = patch(s, { severity: e.severity });
  if (e.mute === 'off') {
    if (isMuted(s, now)) s = patch(s, { muted_until: null, mute_reason: '' });
  } else if (e.mute) {
    s = patch(s, { muted_until: e.mute.until, mute_reason: e.mute.reason });
  }
  if (e.on !== undefined && e.on === !!s.disabled) s = patch(s, { disabled: !e.on });
  return s;
}

// topPatch is the merge patch that turns before into after, one top-level field at a time: a field after
// drops is null, a field both hold the same is left out.
function topPatch(before: object, after: object): Record<string, unknown> {
  const b = before as Record<string, unknown>;
  const a = after as Record<string, unknown>;
  const out: Record<string, unknown> = {};
  for (const k of new Set([...Object.keys(b), ...Object.keys(a)])) {
    if (specKey(a[k]) !== specKey(b[k])) out[k] = a[k] === undefined ? null : a[k];
  }
  return out;
}

// when is a time as the alert panel says it, in the person's time zone: "Dec 19, 00:00".
const when = (t: string) => `${dateShort(t)}, ${timeOfDay(t).slice(0, 5)}`;

// describeEdit words an alert's change in the review as describeChange does, but says the mute's end in the
// person's time, as they picked the day, rather than as the UTC time the spec stores.
function describeEdit(c: Change): string[] | undefined {
  const b = (c.before ?? {}) as unknown as AlertSpec;
  const a = (c.after ?? {}) as unknown as AlertSpec;
  if ((b.muted_until ?? null) === (a.muted_until ?? null)) return undefined;
  const rest = describeChange(c.kind, { ...b, muted_until: undefined }, { ...a, muted_until: undefined });
  const was = b.muted_until && isMuted(b, new Date()) ? ` (was until ${when(b.muted_until)})` : '';
  return [a.muted_until ? `Muted until ${when(a.muted_until)}${was}.` : 'Unmuted.', ...rest];
}

const LEAVE = 'Leave as is';
// dayOf is a day in the person's time zone as YYYY-MM-DD, as a date input holds it.
const dayOf = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

// dayAfter is the day after now's in the person's time zone: the next date on the calendar, which is not
// always 24 hours away, as a day the clocks change has 23 or 25.
export function dayAfter(now: Date): string {
  return dayOf(new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1));
}

function EditDrawer({ picked, onClose, onApplied }: ActionProps<AlertStatus>): ReactElement {
  const settings = useObjects('settings');
  const [add, setAdd] = useState('');
  const [remove, setRemove] = useState('');
  const [severity, setSeverity] = useState<'' | 'warning' | 'critical'>('');
  const [mute, setMute] = useState<'' | 'until' | 'off'>('');
  const [day, setDay] = useState<string | null>(null);
  const [why, setWhy] = useState('');
  const [on, setOn] = useState<'' | 'on' | 'off'>('');
  const now = new Date();
  const tomorrow = dayAfter(now);
  const project = (settings.data ?? []).find((o) => o.name === 'project')?.spec as { observability?: { channels?: Record<string, unknown> } } | undefined;
  const channels = Object.keys(project?.observability?.channels ?? {}).sort();
  // While the settings are read the field waits; it says there are none only once they are read.
  const channelHint = settings.data === undefined
    ? settings.error ? 'Could not read the channels. Close this and open it again.' : undefined
    : channels.length ? undefined : 'No channels yet. An admin adds them under Settings > Notifications > Channels.';
  const used = [...new Set(picked.flatMap((a) => a.spec.notify ?? []))].sort();
  const edit: AlertEdit = {
    ...(add ? { add } : {}),
    ...(remove ? { remove } : {}),
    ...(severity ? { severity } : {}),
    ...(mute === 'off' ? { mute: 'off' as const } : {}),
    // The mute ends at the start of the day picked, in the person's time zone.
    ...(mute === 'until' && day ? { mute: { until: iso(new Date(`${day}T00:00:00`).getTime()), reason: why.trim() } } : {}),
    ...(on ? { on: on === 'on' } : {}),
  };
  const problem = add && add === remove ? 'Add and remove name the same channel.'
    : mute === 'until' && !day ? 'Pick the day the mute ends.'
    : mute === 'until' && day! < tomorrow ? 'Pick a day after today.'
    : mute === 'until' && !why.trim() ? 'Say why they are muted.'
    : Object.keys(edit).length === 0 ? 'Change at least one field.'
    : undefined;
  const n = howMany(picked.length, 'alert');
  // An alert the edit leaves as it is gets an empty patch, which the server lists as already as asked.
  const writes = picked.map((a): ChangeSetWriteItem => ({
    kind: 'alert', name: a.name, patch: topPatch(a.spec, editAlert(a.spec, edit, now)) as ChangeSetWriteItem['patch'], expected_version: a.version,
  }));
  return (
    <BulkDrawer title="Edit" noun={n} problem={problem} send={sendWrites(writes, `Edit ${n}`)} describe={describeEdit} onClose={onClose}
      onApplied={(res) => onApplied(res, `Edited ${howMany(res.changes.length, 'alert')}.`)}>
      <p className="al-bulk-hint">Each field is left as it is until you change it.</p>
      <Field label="Add a channel" hint={channelHint}>
        <Select value={add} onChange={setAdd} disabled={!channels.length}
          options={[{ value: '', label: LEAVE }, ...channels.map((c) => ({ value: c, label: c }))]} />
      </Field>
      <Field label="Remove a channel" hint={used.length ? undefined : 'None of these alerts sends to a channel.'}>
        <Select value={remove} onChange={setRemove} disabled={!used.length}
          options={[{ value: '', label: LEAVE }, ...used.map((c) => ({ value: c, label: c }))]} />
      </Field>
      <Field label="Severity">
        <Select value={severity} onChange={setSeverity}
          options={[{ value: '', label: LEAVE }, { value: 'warning', label: 'Warning' }, { value: 'critical', label: 'Critical' }]} />
      </Field>
      <Field label="Mute">
        <Select value={mute} onChange={setMute}
          options={[{ value: '', label: LEAVE }, { value: 'until', label: 'Mute until a day' }, { value: 'off', label: 'Unmute' }]} />
      </Field>
      {mute === 'until' && (
        <>
          <Field label="Until" hint="The mute ends at the start of this day, your time.">
            <DateField value={day} onChange={setDay} min={tomorrow} />
          </Field>
          <Field label="Why" hint="Shown on each alert while it is muted.">
            <input className="input" value={why} onChange={(e) => setWhy(e.target.value)} />
          </Field>
        </>
      )}
      <Field label="On or off">
        <Select value={on} onChange={setOn} options={[{ value: '', label: LEAVE }, { value: 'on', label: 'On' }, { value: 'off', label: 'Off' }]} />
      </Field>
    </BulkDrawer>
  );
}

function DeleteDrawer({ picked, onClose, onApplied }: ActionProps<AlertStatus>): ReactElement {
  const n = howMany(picked.length, 'alert');
  const writes = picked.map((a): ChangeSetWriteItem => ({ kind: 'alert', name: a.name, delete: true, expected_version: a.version }));
  return (
    <BulkDrawer title="Delete" noun={n} danger send={sendWrites(writes, `Delete ${n}`)} onClose={onClose}
      applyLabel={(k) => `Delete ${howMany(k, 'alert')}`}
      onApplied={(res) => onApplied(res, `Deleted ${howMany(res.changes.length, 'alert')}.`)}>
      <p className="al-bulk-hint">Each alert stops being checked and sends nothing more as soon as this applies.</p>
      <ul className="al-bulk-names">{picked.map((a) => <li key={a.name} className="mono">{a.name}</li>)}</ul>
    </BulkDrawer>
  );
}

// alertActions are the bar's actions on ticked alerts. onRenamed hears the new name after a rename.
export function alertActions(o: { onRenamed?(to: string): void } = {}): ListAction<AlertStatus>[] {
  return [
    { key: 'edit', label: 'Edit', Drawer: EditDrawer },
    renameAction<AlertStatus>({ target: (a) => ({ kind: 'alert', name: a.name }), onRenamed: o.onRenamed }),
    { key: 'delete', label: 'Delete', icon: 'trash', danger: true, Drawer: DeleteDrawer },
  ];
}
