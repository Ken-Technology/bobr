// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useFirstCall waits for the next call to land in the ledger, for the quickstart, the connect flow and Home. It
// asks GET /admin/v1/calls every POLL_MS and never reads the browser's clock, which may be minutes off the
// server's: the only time it holds is a row's started_at, handed back to the server as it came.
import { useEffect, useState } from 'react';
import { api } from '../../api/client';
import type { CallList, CallRow } from '../../api/types';
import { quote } from '../../ui/filter';

export type { CallRow };

export const POLL_MS = 3000;

// FirstCallWait is one wait as it stands. call is the call that arrived. The asking stops at one that went through;
// after one that was refused or failed it goes on, and the next call takes its place. error is why the last poll
// failed: the asking goes on.
export interface FirstCallWait { call?: CallRow; error?: Error }

const CALLS = '/admin/v1/calls';
const EMPTY: FirstCallWait = {};

// With a caller, the name of a key just made, it asks for that caller's newest call: a new name has no earlier
// rows, so the first row is the call. With none it reads the ledger's newest row once, then asks for the rows
// since that one's start and leaves that row out; in a project with no call yet, any row is the call. A row is one
// attempt: of a call with several the last one is taken, which says how the call ended. off asks nothing. A new
// caller, or off and on again, is a new wait.
export function useFirstCall(opts: { caller?: string; off?: boolean } = {}): FirstCallWait {
  const { caller, off = false } = opts;
  // key names one wait, so an answer is shown only for the wait that asked.
  const key = off ? '' : `on:${caller ?? ''}`;
  const [held, setHeld] = useState<{ key: string; wait: FirstCallWait }>({ key: '', wait: EMPTY });

  useEffect(() => {
    if (off) return;
    let live = true;
    let timer: number | undefined;
    // The ledger's newest row when a wait with no caller began: undefined until it is read.
    let before: { since?: string; id?: string } | undefined;
    // What shows while the asking goes on: nothing yet, or the call that did not go through.
    let shown = EMPTY;
    const set = (wait: FirstCallWait) => {
      if (live) setHeld((h) => (h.key === key && h.wait === wait ? h : { key, wait }));
    };
    const read = async (): Promise<CallRow | undefined> => {
      if (caller) return (await api.get<CallList>(CALLS, { q: `caller:${quote(caller)}`, limit: 1 })).calls[0];
      if (!before) {
        const newest = (await api.get<CallList>(CALLS, { limit: 1 })).calls[0];
        before = { since: newest?.started_at, id: newest?.id };
        return undefined;
      }
      if (!before.since) return (await api.get<CallList>(CALLS, { limit: 1 })).calls[0];
      const rows = (await api.get<CallList>(CALLS, { since: before.since, limit: 5 })).calls;
      const old = before.id;
      const next = rows.filter((r) => r.id !== old).at(-1);
      return next && rows.find((r) => r.call_id === next.call_id);
    };
    const poll = () => {
      read().then(
        (call) => {
          if (!live) return;
          if (call?.status === 'ok') {
            set({ call });
            return;
          }
          if (call && call.id !== shown.call?.id) {
            shown = { call };
            before = { since: call.started_at, id: call.id };
          }
          set(shown);
          timer = window.setTimeout(poll, POLL_MS);
        },
        (error: unknown) => {
          if (!live) return;
          set({ ...shown, error: error instanceof Error ? error : new Error(String(error)) });
          timer = window.setTimeout(poll, POLL_MS);
        },
      );
    };
    poll();
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [caller, off, key]);

  return held.key === key ? held.wait : EMPTY;
}
