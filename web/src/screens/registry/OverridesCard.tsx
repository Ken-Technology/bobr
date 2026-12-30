// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operation page's Overrides card: each tenant or entity override that reaches the operation (its own, its
// group's, and those on every operation), with what it sets in words. New override and each row's Edit open the
// override drawer (OverrideForm.tsx), whose state the page holds; the drawer saves and deletes on its own, and the
// page's registry is read again after. With no override the card says what one is, and New override stands under
// that sentence in place of the header: the card has one.
import type { ReactElement } from 'react';
import type { ApiObject, OverrideSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Button, Card, CardHeader, EmptyState } from '../../ui/kit';
import { OverrideEditor, settingsWords } from './OverrideForm';
import { editRole, type OpView, type Registry, specOf } from './registry';

// editing is the open drawer, which the page holds so its privacy check can open it too: { object } edits that
// override, {} creates one on this operation.
export function OverridesCard({ r, v, editing, onEditing }: {
  r: Registry; v: OpView; editing: { object?: ApiObject } | null; onEditing(e: { object?: ApiObject } | null): void;
}): ReactElement {
  const may = can(useSession(), editRole('override'));
  const list = r.overrides.filter((o) => {
    const s = specOf<OverrideSpec>(o);
    return s.operation === v.name || (!!s.group && s.group === v.spec.group) || (!s.operation && !s.group);
  });
  return (
    <Card className="rg-gap">
      <CardHeader title="Overrides">
        {may && list.length > 0 && <Button size="xs" icon="plus" onClick={() => onEditing({})}>New override</Button>}
      </CardHeader>
      {list.length ? <OverrideTable rows={list} onEdit={may ? (o) => onEditing({ object: o }) : undefined} /> : (
        <EmptyState className="sm" icon="layers" title="No overrides"
          action={may && <Button size="sm" icon="plus" onClick={() => onEditing({})}>New override</Button>}>
          An override changes this operation's settings for one tenant or entity.
        </EmptyState>
      )}
      {editing && (
        <OverrideEditor r={r} object={editing.object} preset={editing.object ? undefined : { operation: v.name }}
          onClose={() => onEditing(null)} onSaved={() => r.reload()} onDeleted={() => r.reload()} />
      )}
    </Card>
  );
}

// overrideColumns are the table's: who an override is for and what it applies to when that is not this operation
// alone, what it sets, in words, and Edit for who may. Its tenant and group link to their pages; an entity has none.
function overrideColumns(onEdit?: (o: ApiObject) => void): Column<ApiObject>[] {
  return [
    { key: 'for', header: 'For', phone: 'title', cut: false, cell: (o) => {
      const s = specOf<OverrideSpec>(o);
      return (
        <span>
          {s.tenant && <>Tenant <EntityLink kind="tenant" name={s.tenant} preview={false} /></>}
          {s.tenant && s.entity && ', '}
          {s.entity && <>entity <span className="mono">{s.entity}</span></>}
          {s.group && <span className="muted">{' for group '}<EntityLink kind="group" name={s.group} preview={false} /></span>}
          {!s.operation && !s.group && <span className="muted">{' for every operation'}</span>}
        </span>
      );
    } },
    { key: 'sets', header: 'Sets', phone: 'line', phoneLabel: false, cut: true, maxWidth: '520px', cell: (o) => {
      const sets = settingsWords(specOf<OverrideSpec>(o).settings);
      return sets.length ? sets.join(', ') : 'Sets nothing';
    } },
    ...(onEdit ? [{
      key: 'edit', header: '', label: 'Edit', align: 'right', phone: 'end',
      cell: (o) => <Button size="xs" aria-label={`Edit override ${o.name}`} onClick={() => onEdit(o)}>Edit</Button>,
    } satisfies Column<ApiObject>] : []),
  ];
}

// OverrideTable is the kit's short table of overrides, one a row.
function OverrideTable({ rows, onEdit }: { rows: ApiObject[]; onEdit?(o: ApiObject): void }) {
  return <DataTable brief label="Overrides" rows={rows} columns={overrideColumns(onEdit)} rowKey={(o) => o.name} rowClass={() => 'ov-row'} />;
}

// OverrideRow is one override, as a row of that table.
export function OverrideRow({ o, onEdit }: { o: ApiObject; onEdit?(): void }) {
  return <OverrideTable rows={[o]} onEdit={onEdit && (() => onEdit())} />;
}
