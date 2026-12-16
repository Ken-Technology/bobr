// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operations list's bulk actions: each is a button on the bar and the drawer it opens. opsActions lists them
// in the bar's order; a later action adds one line here and its drawer in a file of its own.
import { type ReactElement, useState } from 'react';
import { deleteWrite, howMany, patchWrite, sendWrites } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { count } from '../../lib/format';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import { ChangeModelDrawer, SetThinkingDrawer } from './OpsModelBulk';
import { EditSettingsDrawer } from './OpsSettingsBulk';
import type { OpView, Registry } from './registry';

// UNSORTED is the group of an operation with no group: it needs no group object and gives no settings.
const UNSORTED = 'unsorted';

// namesText is names in mono for a sentence: "`a`, `b` and `c`", or "`a`, `b`, `c` and 4 more" past max.
export function namesText(names: string[], max = 3): string {
  const shown = names.slice(0, max).map(code);
  return names.length > max ? `${shown.join(', ')} and ${count(names.length - max)} more` : andList(shown);
}

export function opsActions(r: Registry): ListAction<OpView>[] {
  return [
    { key: 'model', label: 'Change model', Drawer: (p) => <ChangeModelDrawer {...p} r={r} /> },
    { key: 'thinking', label: 'Set thinking', Drawer: SetThinkingDrawer },
    { key: 'settings', label: 'Edit settings', Drawer: EditSettingsDrawer },
    { key: 'move', label: 'Move to group', Drawer: (p) => <MoveDrawer {...p} r={r} /> },
    renameAction<OpView>({ target: (v) => ({ kind: 'operation', name: v.name }) }),
    { key: 'delete', label: 'Delete', icon: 'trash', danger: true, Drawer: DeleteDrawer },
  ];
}

// MoveDrawer moves the operations to one group, or to none (unsorted). The server refuses a group with no group
// object, so only groups that have one are offered.
export function MoveDrawer({ picked, onClose, onApplied, r }: ActionProps<OpView> & { r: Registry }): ReactElement {
  const [group, setGroup] = useState('');
  const noun = howMany(picked.length, 'operation');
  const names = [...new Set(r.groups.map((g) => g.name))].filter((g) => g !== UNSORTED).sort();
  const options = [...names.map((g) => ({ value: g, label: g })), { value: UNSORTED, label: 'No group' }];
  // where names the group in the set's title; the banner draws the name in mono.
  const where = group === UNSORTED ? 'no group' : group;
  const named = group === UNSORTED ? where : code(group);
  return (
    <BulkDrawer title="Move to group" noun={noun} problem={group ? undefined : 'Pick a group.'} onClose={onClose}
      send={sendWrites(picked.map((v) => patchWrite(v.object, { group })), `Move ${noun} to ${where}`)}
      onApplied={(res) => onApplied(res, `Moved ${howMany(res.changes.length, 'operation')} to ${named}.`)}>
      <Field label="Group" hint="Each one takes the group's settings where it sets none of its own. No group puts them in unsorted.">
        <Select value={group} options={options} placeholder="Pick a group" onChange={setGroup} />
      </Field>
    </BulkDrawer>
  );
}

// DeleteDrawer deletes the operations. The server refuses one an override or an experiment still uses, and names
// what uses it; the kit shows that refusal as it is.
export function DeleteDrawer({ picked, onClose, onApplied }: ActionProps<OpView>): ReactElement {
  const noun = howMany(picked.length, 'operation');
  const kept = picked.length === 1 ? 'its settings and variants. Its history stays.' : 'their settings and variants. Their history stays.';
  return (
    <BulkDrawer title="Delete" noun={noun} danger onClose={onClose}
      send={sendWrites(picked.map((v) => deleteWrite(v.object)), `Delete ${noun}`)}
      applyLabel={(n) => `Delete ${howMany(n, 'operation')}`}
      onApplied={(res) => onApplied(res, `Deleted ${howMany(res.changes.length, 'operation')}.`)}>
      <p className="rg-say"><ChangeLine text={`Deletes ${namesText(picked.map((v) => v.name))} with ${kept}`} /></p>
      <p className="rg-say muted">bobr refuses to delete an operation an override or an experiment still uses, and names what uses it.</p>
    </BulkDrawer>
  );
}
