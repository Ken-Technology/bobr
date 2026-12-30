// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one status of a session and of a user, for their lists, their pages and their cards: the worst of the
// record's traces, by the mapping the trace list gives a row (worstStatus, list.ts). A session whose failing
// trace went on after its failed step is amber "Recovered" here, as that trace is in the trace list; one with a
// trace that failed itself, or with a failed call outside any trace, is a red error.
// A list's rows hold a count of errors and no trace, so useFailing reads the failing traces of the rows that have
// errors: the traces the server calls an error, by the rows' ids, 200 a page, only while a row is not accounted
// for. Until its traces are read a row's mark is an empty ring, not a red cross that turns amber a moment later;
// when the read fails, the count stands and the mark is the error the server counted.
import { type ReactElement, useEffect, useMemo, useRef, useState } from 'react';
import { api, type Query } from '../../api/client';
import { termOf } from '../../ui/filter';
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

// Scoped is what useFailing reads of a row: its id and its count of errors.
export interface Scoped { id: string; errors: number }
// Failing answers a row's failing traces and whether they are still being read.
export type Failing = (row: Scoped) => { traces?: FailedTrace[]; pending: boolean };

const TRACES = '/admin/v1/traces';
const FAILING_PAGE = 200; // the most the trace list answers in one page

// Q_MAX is how long one read's list of ids may be: the filter text is 2048 characters at most, and it also holds
// the status.
const Q_MAX = 1500;
const KEY = { session_id: 'session', user_id: 'user' } as const;
const termFor = (by: keyof typeof KEY, ids: string[]) => termOf({ key: KEY[by], op: 'eq', values: ids });

// partOf is the first of ids that one read holds, one at least.
function partOf(by: keyof typeof KEY, ids: string[]): string[] {
  const over = ids.findIndex((_, i) => i > 0 && termFor(by, ids.slice(0, i + 1)).length > Q_MAX);
  return over < 0 ? ids : ids.slice(0, over);
}

// Read is what has been read for one window: the failing traces so far, the rows that need no more (settled), and
// the rows of the read that goes on, with the cursor of its next page.
interface Read { key: string; traces: TraceSummary[]; settled: ReadonlySet<string>; part: string[]; cursor?: string }

// more adds a page's traces to those read, each trace once: a later page may repeat a trace, and one counted
// twice would account for an error that is not its own, a failed call outside any trace.
function more(read: TraceSummary[], page: TraceSummary[]): TraceSummary[] {
  const held = new Set(read.map((t) => t.trace_id));
  return [...read, ...page.filter((t) => !held.has(t.trace_id) && held.add(t.trace_id))];
}

// useFailing reads the failing traces of rows, grouped by the field of a trace that names a row (its session
// or its user). window is the time the server summed the rows over (since, until). It asks only for the rows that
// have errors, by their ids, as many in one read as the filter's text holds, and for a next page only while a row
// of the read is not accounted for. It asks nothing while no row has an error.
export function useFailing(by: keyof typeof KEY, window: Query, rows: Scoped[]): Failing {
  const key = JSON.stringify([by, window]);
  const [read, setRead] = useState<Read>({ key, traces: [], settled: new Set(), part: [] });
  const now: Read = read.key === key ? read : { key, traces: [], settled: new Set(), part: [] };
  const groups = useMemo(() => {
    const out = new Map<string, TraceSummary[]>();
    for (const t of now.traces) {
      const id = t[by];
      if (id) out.set(id, [...(out.get(id) ?? []), t]);
    }
    return out;
  }, [now.traces, by]);
  const of: Failing = (row) => {
    const traces = groups.get(row.id);
    return { traces, pending: !now.settled.has(row.id) && worstStatus(row.errors, traces) === undefined };
  };
  const open = rows.filter((r) => of(r).pending).map((r) => r.id);
  // The read under way goes on while it has a next page and a row that waits for it; else the next rows are read.
  const goesOn = now.cursor !== undefined && now.part.some((id) => open.includes(id));
  const part = goesOn ? now.part : partOf(by, open);
  const cursor = goesOn ? now.cursor : undefined;
  const ask = part.length ? JSON.stringify([key, part, cursor]) : '';
  const asked = useRef('');
  useEffect(() => {
    if (!ask || asked.current === ask) return;
    asked.current = ask;
    const settled = new Set([...now.settled, ...part]);
    api.get<{ traces: TraceSummary[]; next_cursor?: string }>(TRACES, {
      q: `${termFor(by, part)} status:error`, ...window, order: NEWEST, limit: FAILING_PAGE, cursor,
    }).then(
      (a) => asked.current === ask && setRead({
        key, traces: more(now.traces, a.traces), part, cursor: a.next_cursor || undefined, settled: a.next_cursor ? now.settled : settled,
      }),
      // A read that failed leaves the count to speak: its rows are errors, as the server counts them.
      () => asked.current === ask && setRead({ ...now, part: [], cursor: undefined, settled }),
    );
    // ask names all that the read is made of.
  }, [ask]);
  return of;
}
