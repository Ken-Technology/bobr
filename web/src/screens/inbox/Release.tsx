// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Release is a held catalog source's main action: it runs the source once without its guards and accepts every open
// guard item of it (POST /admin/v1/inbox/act, action release_source). Only an admin is drawn it: the server takes it
// from an admin of the catalog admin project only, and the item lists it only there. Its dialog's review step is the
// item's lines, which the server words. This file takes only types from ./actions, which imports it.
import { useState } from 'react';
import { api, ApiError } from '../../api/client';
import { headerProblem } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { ConfirmDialog } from '../../ui/form';
import { Button } from '../../ui/kit';
import type { ActionProps } from './actions';
import type { InboxItem } from './types';

export const RELEASE_STAYS = 'If that run fails or is stopped, nothing is accepted and this item stays open.';
export const releaseTitle = (it: InboxItem): string => `Release the ${it.subject.name} source`;
export const releasedText = (it: InboxItem): string =>
  `Released the ${it.subject.name} source. Its guard items are accepted, and any held price that could not be written is closed.`;

export function ReleaseAction({ item, notify, done, outline }: ActionProps) {
  const admin = can(useSession(), 'admin');
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  if (!admin) return null;
  const close = () => {
    setOpen(false);
    setError(undefined);
  };
  const confirm = async (note: string) => {
    const bad = note ? headerProblem(note) : undefined;
    if (bad) {
      setError(bad);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await api.send('POST', '/admin/v1/inbox/act', { id: item.id, action: 'release_source' }, { reason: note || undefined });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Something went wrong. Nothing changed.');
      return;
    } finally {
      setBusy(false);
    }
    close();
    notify(releasedText(item));
    done();
  };
  const show = () => {
    setError(undefined);
    setOpen(true);
  };
  return (
    <>
      <Button size="sm" variant={item.actions[0] === 'release_source' && !outline ? 'primary' : 'outline'} onClick={show}>Release</Button>
      {open && (
        <ConfirmDialog title={releaseTitle(item)} confirmLabel="Release" note busy={busy} error={error}
          onConfirm={(note) => void confirm(note)} onClose={close}>
          {(item.lines ?? []).map((line) => <p key={line}>{line}</p>)}
          <p>{RELEASE_STAYS}</p>
        </ConfirmDialog>
      )}
    </>
  );
}
