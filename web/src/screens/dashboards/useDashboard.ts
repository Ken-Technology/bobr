// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The requests of a dashboard, sent. The query API runs four queries at once per project and answers 429 past
// that, and another tab or the alert preview may hold some of the four: so a dashboard sends two at a time,
// in the plan's order, and asks once more when it is told to wait.
import { useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { QueryResult, QuerySpec } from '../analytics/analytics';
import type { Request } from './plan';

export interface Answer { data?: QueryResult; error?: unknown; loading: boolean }

// IN_FLIGHT is how many requests of one dashboard are out at once. RETRY_MS is how long a 429 waits: the
// server's Retry-After is one second.
export const IN_FLIGHT = 2;
export const RETRY_MS = 1000;

// post sends one query. A 429 waits and asks once more; what that answers, a second 429 too, is the answer.
// When nobody wants the answer any more after the wait (wanted), it does not ask again.
async function post(spec: QuerySpec, retryMs: number, wanted: () => boolean): Promise<QueryResult> {
  try {
    return await api.send<QueryResult>('POST', '/admin/v1/query', spec);
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 429) throw e;
    await new Promise((r) => setTimeout(r, retryMs));
    if (!wanted()) throw e;
    return api.send<QueryResult>('POST', '/admin/v1/query', spec);
  }
}

// inTurn runs the jobs in order, at most limit at once. A job never rejects.
function inTurn(jobs: (() => Promise<void>)[], limit: number): void {
  let next = 0;
  const pull = (): void => {
    const job = jobs[next++];
    if (job) void job().then(pull);
  };
  for (let i = 0; i < Math.min(limit, jobs.length); i++) pull();
}

interface Got { data?: QueryResult; error?: unknown }

// useDashboard sends the requests and answers each by its id. A new set of requests (compared as JSON) asks
// again and drops what an older set still answers; the same set drawn again sends nothing. A request with no
// answer yet is loading, as is an id the set does not hold. reload asks every request again.
export function useDashboard(requests: Request[], retryMs = RETRY_MS): { answerOf(id: string): Answer; reload(): void } {
  const key = JSON.stringify(requests);
  const [state, setState] = useState<{ key: string; got: Record<string, Got> }>({ key, got: {} });
  const [tick, setTick] = useState(0);

  useEffect(() => {
    let live = true;
    // A set with no answer yet is kept as it is: the first draw needs no second one.
    setState((s) => (s.key === key && !Object.keys(s.got).length ? s : { key, got: {} }));
    const put = (id: string, got: Got): void => {
      if (live) setState((s) => (s.key === key ? { key, got: { ...s.got, [id]: got } } : s));
    };
    inTurn(requests.map((r) => async () => {
      // Gone, or replaced by a newer set: what is still queued is not sent.
      if (!live) return;
      try {
        put(r.id, { data: await post(r.spec, retryMs, () => live) });
      } catch (error) {
        put(r.id, { error });
      }
    }), IN_FLIGHT);
    return () => {
      live = false;
    };
    // key holds the requests, so the effect runs again only when they change or on reload.
  }, [key, tick]);

  const reload = useCallback(() => setTick((t) => t + 1), []);
  const got = state.key === key ? state.got : {};
  return { answerOf: (id) => ({ ...got[id], loading: !(id in got) }), reload };
}

// useClock is now, held while key is the same, so a re-render does not move the dashboard's window and send
// its requests again. A new key (another range) or refresh moves it.
export function useClock(key: string): { now: Date; refresh(): void } {
  const [fresh, setFresh] = useState(0);
  const held = useRef<{ key: string; fresh: number; now: Date } | null>(null);
  if (held.current?.key !== key || held.current.fresh !== fresh) held.current = { key, fresh, now: new Date() };
  return { now: held.current.now, refresh: useCallback(() => setFresh((f) => f + 1), []) };
}
