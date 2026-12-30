// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer that creates, edits and deletes a group: its settings, which every operation in it starts
// from (the model and thinking open, the other blocks folded), and its owners. The editor checks the change
// with a dry run, says it in words, and saves it with an optional note and the version it opened at. A group
// operations still use cannot be deleted: the server's refusal names them.
import { type ReactElement, useMemo } from 'react';
import type { ApiObject, GroupSpec, SettingsSpec } from '../../api/types';
import { patch, unlessDefault } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { MultiSelect, type Option } from '../../ui/Combobox';
import { Section } from '../../ui/form';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { type Registry, specOf } from './registry';
import { inheritedFor, SettingsForm } from './SettingsForm';

const NAME_HINT = 'Like support: lowercase letters, digits, dots, dashes and underscores.';
const INITIAL: GroupSpec = {};

// GroupEditor edits object, or creates a group: called name when name is set (a group operations name that
// has no object yet), else named in the form. With onDeleted, a stored group shows Delete.
export function GroupEditor(p: {
  r: Registry;
  object?: ApiObject;
  name?: string;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const admin = can(useSession(), 'admin');
  const { r } = p;
  const inherited = useMemo(() => inheritedFor(r, { level: 'group' }), [r]);
  // Owners already named on a group, and the project's members, to pick from; any other name is taken too.
  const owners = useMemo<Option[]>(() => {
    const members = Object.keys(specOf<SettingsSpec>(r.settings).members ?? {}).filter((m) => !m.startsWith('@'));
    const named = r.groups.flatMap((g) => specOf<GroupSpec>(g).owners ?? []);
    return [...new Set([...named, ...members])].sort().map((value) => ({ value }));
  }, [r.groups, r.settings]);
  return (
    <ObjectEditor<GroupSpec> kind="group" noun="group" object={p.object} name={p.name} nameHint={NAME_HINT} initial={INITIAL}
      onClose={p.onClose}
      onSaved={(saved) => {
        p.onSaved(saved);
        p.onClose();
      }}
      onDeleted={p.onDeleted && (() => {
        p.onDeleted!();
        p.onClose();
      })}>
      {(draft, set, ctx) => (
        <>
          <SettingsForm fold about="Every operation in the group starts from these, unless it sets its own."
            value={draft.settings} level="group" inherited={inherited} admin={admin} disabled={ctx.readOnly}
            path="settings" errorFor={ctx.errorFor} stored={ctx.stored?.settings ?? {}} onChange={(s) => set(patch(draft, { settings: s }))} />
          <Section title="Owners" hint="Who looks after these operations, as emails or team names. Shown only; it grants nothing.">
            <div data-field="owners">
              <MultiSelect aria-label="Owners" value={draft.owners ?? []} options={owners} allowCustom placeholder="Type an email or a team name"
                disabled={ctx.readOnly} emptyText="Type an email or a team name."
                onChange={(v) => set(patch(draft, { owners: unlessDefault(ctx.stored, 'owners', v, [] as string[]) }))} />
            </div>
          </Section>
        </>
      )}
    </ObjectEditor>
  );
}
