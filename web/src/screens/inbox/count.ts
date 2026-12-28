// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sidebar's number on Inbox: the open items, read once for every caller on the page, every minute,
// and again after the page dismisses or applies something.
import { useEffect } from 'react';
import { useSharedGet } from '../../lib/objects';
import type { InboxList } from './types';

export const INBOX = '/admin/v1/inbox';
// FIRST is the sidebar's read: the counts, and the three newest open items, which Home's "Needs you" starts from.
const FIRST = { limit: 3 };
const EVERY_MS = 60_000;

// One timer serves every caller: the sidebar link, the phone bar's More and the More sheet's row each draw the
// number, and a timer each would read it once a minute for each of them.
let callers = 0;
let timer: number | undefined;

export function useInboxCount(): number | undefined {
  const { data, reload } = useSharedGet<InboxList>(INBOX, FIRST);
  useEffect(() => {
    // reload reads the one shared answer again, so the first caller's serves them all.
    if (callers++ === 0) timer = window.setInterval(reload, EVERY_MS);
    return () => {
      if (--callers === 0) window.clearInterval(timer);
    };
  }, [reload]);
  return data?.counts.open;
}

// useReloadInbox reads the count again, for the page after a change.
export function useReloadInbox(): () => void {
  return useSharedGet<InboxList>(INBOX, FIRST).reload;
}

// useInboxFirst is the same read for Home: the counts and the first three open items, with no request of its own.
export function useInboxFirst(): { data?: InboxList; error?: unknown; loading: boolean; reload(): void } {
  return useSharedGet<InboxList>(INBOX, FIRST);
}
