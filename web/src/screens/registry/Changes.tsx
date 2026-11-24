// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An object's change history, newest first, twenty at a time.
import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import type { Change, ChangeList, ObjectKind } from '../../api/types';
import { ago } from '../../lib/format';
import { Button, Card, CardHeader, ErrorState, Icon, Mark, Pill } from '../../ui/kit';
import { changeLines, initials } from './registry';

const PAGE = 20;

function Avatar({ c }: { c: Change }) {
  switch (c.actor_kind) {
    case 'user':
      return <span className="avatar" aria-hidden="true">{initials(c.actor)}</span>;
    case 'key':
      return <span className="avatar" title="API key"><Icon name="key" size={14} /></span>;
    case 'bootstrap':
      return <span className="avatar sys" title="The project's first admin key"><Mark size={14} /></span>;
    default:
      return <span className="avatar sys" title="Written by bobr itself"><Icon name="bot" size={14} /></span>;
  }
}

function Entry({ c }: { c: Change }) {
  const lines = changeLines(c.before, c.after, c.revert_of);
  return (
    <div className="chg">
      <Avatar c={c} />
      <div>
        {lines.length ? lines.map((l, i) => <div key={i} className="what">{l}</div>) : <div className="what">No change to the spec</div>}
        <div className="meta">
          <span>{c.actor}</span>
          {c.on_behalf_of && <Pill title={`On behalf of ${c.on_behalf_of}`}>{c.on_behalf_of}</Pill>}
          <span>{ago(c.created_at)}</span>
          <span>v{c.version}</span>
        </div>
        {c.reason && <div className="why"><span>Reason: </span>{c.reason}</div>}
      </div>
    </div>
  );
}

interface Pages { key: string; changes: Change[]; next: string; error?: unknown; more?: unknown }

// Changes lists GET /admin/v1/changes for one object, with Load more while there is a next page.
export function Changes({ kind, name, title }: { kind: ObjectKind; name: string; title?: string; onReverted?: () => void }) {
  const key = `${kind}/${name}`;
  const [pages, setPages] = useState<Pages | null>(null);
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let live = true;
    api.get<ChangeList>('/admin/v1/changes', { kind, name, limit: PAGE }).then(
      (l) => live && setPages({ key, changes: l.changes ?? [], next: l.next_cursor ?? '' }),
      (error: unknown) => live && setPages({ key, changes: [], next: '', error }),
    );
    return () => {
      live = false;
    };
  }, [key, tick]);

  const current = pages?.key === key ? pages : null;
  const more = async () => {
    if (!current) return;
    setBusy(true);
    try {
      const l = await api.get<ChangeList>('/admin/v1/changes', { kind, name, limit: PAGE, cursor: current.next });
      setPages((p) => (p && p.key === key ? { ...p, changes: [...p.changes, ...(l.changes ?? [])], next: l.next_cursor ?? '', more: undefined } : p));
    } catch (e) {
      setPages((p) => (p && p.key === key ? { ...p, more: e } : p));
    } finally {
      setBusy(false);
    }
  };

  let body;
  if (!current) body = null;
  else if (current.error) body = <ErrorState error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  else if (!current.changes.length) body = <p className="rg-note">No changes yet.</p>;
  else {
    body = (
      <>
        {current.changes.map((c) => <Entry key={c.id} c={c} />)}
        {current.next && (
          <div className="rg-more">
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void more()}>Load more</Button>
            {current.more !== undefined && <span className="rg-err">Could not load more changes.</span>}
          </div>
        )}
      </>
    );
  }
  return (
    <Card className="rg-changes">
      {title && <CardHeader title={title} />}
      {body}
    </Card>
  );
}
