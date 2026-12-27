// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one status of a session and of a user, for their lists, their pages and their cards: the worst of the
// record's traces, by the mapping the trace list gives a row (worstStatus, list.ts). A session whose failing
// trace went on after its failed step is amber "Recovered" here, as that trace is in the trace list; one with a
// trace that failed itself, or with a failed call outside any trace, is a red error.
// A list's rows hold a count of errors and no trace, so useFailing reads the failing traces the rows need: the
// traces the server calls an error, newest first, 200 a page, only while a row with errors is not accounted for,
// and no further back than that row's first trace. Until its traces are read a row's mark is an empty ring, not
// a red cross that turns amber a moment later; when the read fails, the count stands and the mark is the error
// the server counted.
import { type ReactElement, useEffect, useMemo, useRef, useState } from 'react';
import { api, type Query } from '../../api/client';
import { countText } from '../../ui/listTools';
import { StatusMark } from '../../ui/StatusIcon';
import { type FailedTrace, NEWEST, type TraceSummary, worstStatus } from './list';

// ErrorsMark is a session's or a user's status. errors is its count of errors; traces are its failing traces,
// when they are at hand: without them a record with errors is an error, as the server counts it. pending says
// they are being read. A row shows the mark alone; a page's header shows it with its words (word).
export function ErrorsMark({ errors, word, traces, pending }: { errors: number; word?: boolean; traces?: FailedTrace[]; pending?: boolean }): ReactElement {
  if (errors > 0 && pending) return <StatusMark tone="none" word={word ? 'Reading its traces' : undefined} label="Reading its traces" />;
  const status = worstStatus(errors, traces) ?? 'error';
  const label = status === 'ok' ? 'No errors' : status === 'recovered' ? 'Recovered' : countText(errors, errors, 'errors');
  return <StatusMark value={status} label={label} word={word} />;
}

// Scoped is what useFailing reads of a row: its id, its count of errors and when its first trace started.
export interface Scoped { id: string; errors: number; first_at: string }
// Failing answers a row's failing traces and whether they are still being read.
export type Failing = (row: Scoped) => { traces?: FailedTrace[]; pending: boolean };

const TRACES = '/admin/v1/traces';
const FAILING_PAGE = 200; // the most the trace list answers in one page

interface Read { key: string; traces: TraceSummary[]; cursor?: string; done: boolean }

// useFailing reads the failing traces of rows, grouped by the field of a trace that names a row (its session
// or its user). window is the rows' own range (since, until), and q narrows the read to one record's traces
// (a user's page). It asks nothing while no row has an error, and stops when every row is accounted for.
export function useFailing(by: 'session_id' | 'user_id', window: Query, rows: Scoped[], q = ''): Failing {
  const key = JSON.stringify([by, window, q]);
  const [read, setRead] = useState<Read>({ key, traces: [], done: false });
  const now: Read = read.key === key ? read : { key, traces: [], done: false };
  const groups = useMemo(() => {
    const out = new Map<string, TraceSummary[]>();
    for (const t of now.traces) {
      const id = t[by];
      if (id) out.set(id, [...(out.get(id) ?? []), t]);
    }
    return out;
  }, [now.traces, by]);
  // The read is newest first: once it is past a row's first trace, every failing trace of that row is here.
  const oldest = now.traces.at(-1)?.started_at;
  const of: Failing = (row) => {
    const traces = groups.get(row.id);
    const known = worstStatus(row.errors, traces) !== undefined;
    const more = !now.done && (oldest === undefined || Date.parse(oldest) >= Date.parse(row.first_at));
    return { traces, pending: !known && more };
  };
  const pending = rows.some((r) => of(r).pending);
  const asked = useRef('');
  useEffect(() => {
    if (!pending) return;
    const id = `${key} ${now.cursor ?? ''}`;
    if (asked.current === id) return;
    asked.current = id;
    const base: Read = { key, traces: now.traces, done: false };
    api.get<{ traces: TraceSummary[]; next_cursor?: string }>(TRACES, { q: `${q} status:error`.trim(), ...window, order: NEWEST, limit: FAILING_PAGE, cursor: now.cursor }).then(
      (a) => asked.current === id && setRead({ key, traces: [...base.traces, ...a.traces], cursor: a.next_cursor || undefined, done: !a.next_cursor }),
      // A read that failed leaves the count to speak: the rows it did not reach are errors, as the server counts them.
      () => asked.current === id && setRead({ ...base, done: true }),
    );
    // now.traces is the page before this one: it changes only with the cursor.
  }, [pending, key, now.cursor]);
  return of;
}
