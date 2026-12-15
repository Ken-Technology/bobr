// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sidebar's number on Inbox: the open items, read once for every caller on the page, every minute,
// and again after the page dismisses or applies something.
import { useEffect } from 'react';
import { useSharedGet } from '../../lib/objects';
import type { InboxList } from './types';

export const INBOX = '/admin/v1/inbox';
const ONE = { limit: 1 };
const EVERY_MS = 60_000;

export function useInboxCount(): number | undefined {
  const { data, reload } = useSharedGet<InboxList>(INBOX, ONE);
  useEffect(() => {
    const t = window.setInterval(reload, EVERY_MS);
    return () => window.clearInterval(t);
  }, [reload]);
  return data?.counts.open;
}

// useReloadInbox reads the count again, for the page after a change.
export function useReloadInbox(): () => void {
  return useSharedGet<InboxList>(INBOX, ONE).reload;
}
