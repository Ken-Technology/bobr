// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useEffect, useState } from 'react';
import { api, type Query } from '../api/client';

interface Answer<T> { key: string; data?: T; error?: unknown; done: boolean }

// useApi reads path with GET. A null path skips the request; a new path or query (compared as
// JSON) refetches; an answer to an older request is dropped. reload asks again and keeps the data
// it has until the answer comes.
export function useApi<T>(path: string | null, query?: Query): { data?: T; error?: unknown; loading: boolean; reload(): void } {
  const key = path === null ? null : JSON.stringify([path, query ?? {}]);
  const [answer, setAnswer] = useState<Answer<T> | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    if (path === null || key === null) return;
    let live = true;
    setAnswer((a) => (a && a.key === key ? { ...a, error: undefined, done: false } : { key, done: false }));
    api.get<T>(path, query).then(
      (data) => live && setAnswer({ key, data, done: true }),
      (error: unknown) => live && setAnswer({ key, error, done: true }),
    );
    return () => {
      live = false;
    };
    // key holds path and query, so the effect runs again only when one of them changes.
  }, [key, tick]);

  const reload = useCallback(() => setTick((t) => t + 1), []);
  const current = answer && answer.key === key ? answer : undefined;
  return { data: current?.data, error: current?.error, loading: key !== null && !current?.done, reload };
}
