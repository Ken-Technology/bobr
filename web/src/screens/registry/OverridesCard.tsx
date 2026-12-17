// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The operation page's Overrides card: each tenant or entity override that reaches the operation (its own, its
// group's, and those on every operation), with what it sets in words. New override and each row's Edit open the
// override drawer (OverrideForm.tsx), whose state the page holds; the drawer saves and deletes on its own, and the
// page's registry is read again after.
import type { ReactElement } from 'react';
import type { ApiObject, OverrideSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { Button, Card, CardHeader } from '../../ui/kit';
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
        {may && <Button size="xs" icon="plus" onClick={() => onEditing({})}>New override</Button>}
      </CardHeader>
      {list.length
        ? list.map((o) => <Row key={o.name} o={o} onEdit={may ? () => onEditing({ object: o }) : undefined} />)
        : <p className="rg-note">No overrides.</p>}
      {editing && (
        <OverrideEditor r={r} object={editing.object} preset={editing.object ? undefined : { operation: v.name }}
          onClose={() => onEditing(null)} onSaved={() => r.reload()} onDeleted={() => r.reload()} />
      )}
    </Card>
  );
}

// Row is one override: who it is for, what it applies to when that is not this operation alone, and what it
// sets, in words.
function Row({ o, onEdit }: { o: ApiObject; onEdit?(): void }) {
  const s = specOf<OverrideSpec>(o);
  const sets = settingsWords(s.settings);
  return (
    <div className="rg-tr rg-ov">
      <span>
        {s.tenant && <>Tenant <span className="mono">{s.tenant}</span></>}
        {s.tenant && s.entity && ', '}
        {s.entity && <>entity <span className="mono">{s.entity}</span></>}
        {s.group && <span className="muted">{` for group ${s.group}`}</span>}
        {!s.operation && !s.group && <span className="muted">{' for every operation'}</span>}
      </span>
      <span className="rg-ell" title={sets.join(', ')}>{sets.length ? sets.join(', ') : 'Sets nothing'}</span>
      <span>
        {onEdit && <Button size="xs" aria-label={`Edit override ${o.name}`} onClick={onEdit}>Edit</Button>}
      </span>
    </div>
  );
}
