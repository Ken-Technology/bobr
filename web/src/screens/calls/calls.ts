// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call list's pure parts: grouping ledger rows into calls, the filter facets, the list
// request's query, and the words for an error kind and a finish reason.
import type { Query } from '../../api/client';
import type { CallRow } from '../../api/types';
import type { Facet, Filters } from '../../ui/filter';

// CallGroup is one call in the list. latest is the call's first row in the list, which is its
// latest attempt since the ledger answers newest first, and first its last row, the earliest attempt
// loaded; cost is the sum over its loaded rows, since a failed attempt the vendor billed carries a
// cost too.
export interface CallGroup { latest: CallRow; first: CallRow; cost: number }

// groupCalls is one group per call_id, in the order of each call's first row.
export function groupCalls(rows: CallRow[]): CallGroup[] {
  const by = new Map<string, CallGroup>();
  rows.forEach((r, i) => {
    const key = r.call_id || r.id || `row-${i}`;
    const g = by.get(key);
    if (g) {
      g.cost += r.cost_usd ?? 0;
      g.first = r;
    } else {
      by.set(key, { latest: r, first: r, cost: r.cost_usd ?? 0 });
    }
  });
  return [...by.values()];
}

const at = (iso?: string) => (iso ? Date.parse(iso) : NaN);

// span is a call's latency: from its first attempt's start to the end of its last one.
export function span(first: CallRow, last: CallRow): number {
  const ms = at(last.started_at) + (last.latency_ms ?? 0) - at(first.started_at);
  return Number.isNaN(ms) ? (last.latency_ms ?? 0) : ms;
}

const OUTCOMES: Record<string, string> = { ok: 'ok', error: 'failed', refused: 'refused' };

// outcomeOf is how a call ended, from its last attempt: ok, failed or refused.
export function outcomeOf(last: CallRow): string {
  return OUTCOMES[last.status ?? ''] ?? '';
}

const DATE = /^\d{4}-\d{2}-\d{2}$/;
const TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;

// isDate is a calendar date as 2026-11-20 that exists.
function isDate(v: string): boolean {
  if (!DATE.test(v)) return false;
  const t = Date.parse(`${v}T00:00:00Z`);
  return !Number.isNaN(t) && new Date(t).toISOString().startsWith(v);
}

function isTime(v: string): boolean {
  return TIME.test(v) && isDate(v.slice(0, 10)) && !Number.isNaN(Date.parse(v));
}

const when = (key: string) => (v: string) => (isDate(v) || isTime(v) ? undefined : `${key} takes a date (2026-11-20) or a time.`);

// CALL_FACETS are the filters of the call list. tier counts from 1, as the app shows tiers. status,
// like the API's, is an attempt's: status:error is every failed attempt, also one a later vendor
// recovered. outcome is the call's, from its last attempt: outcome:failed is the failed calls.
export const CALL_FACETS: Facet[] = [
  { key: 'operation', label: 'operation' },
  { key: 'group', label: 'group' },
  { key: 'model', label: 'model' },
  { key: 'vendor', label: 'vendor' },
  { key: 'status', label: 'status', values: ['ok', 'error', 'refused'] },
  { key: 'outcome', label: 'outcome', values: ['ok', 'failed', 'refused'] },
  { key: 'tier', label: 'tier', check: (v) => (/^[1-9]\d*$/.test(v) ? undefined : 'tier takes a whole number from 1.') },
  { key: 'tenant', label: 'tenant' },
  { key: 'job_id', label: 'batch job' },
  { key: 'payer', label: 'payer', values: ['operator', 'tenant'] },
  { key: 'since', label: 'since', check: when('since') },
  { key: 'until', label: 'until', check: when('until') },
];

// callQuery is the list request's filters: the API counts tiers from 0, and a date is its UTC midnight.
// outcome is left out: the API filters rows, so the list asks for every row of a call and keeps the
// calls whose last attempt ended that way.
export function callQuery(filters: Filters): Query {
  const q: Query = {};
  for (const f of CALL_FACETS) {
    const v = filters[f.key];
    if (!v || f.key === 'outcome') continue;
    if (f.key === 'tier' && /^\d+$/.test(v)) q.tier = Number(v) - 1;
    else if ((f.key === 'since' || f.key === 'until') && isDate(v)) q[f.key] = `${v}T00:00:00Z`;
    else q[f.key] = v;
  }
  return q;
}

const ERROR_WORDS: Record<string, string> = {
  rate_limit: 'Rate limit',
  server_error: 'Server error',
  timeout: 'Timeout',
  empty_output: 'Empty answer',
  bad_output: 'Bad answer',
  billing: 'Billing',
  refused: 'Refused by the vendor',
  auth: 'Key refused',
  bad_request: 'Bad request',
  canceled: 'Canceled',
  circuit_open: 'Vendor paused',
  limited: "Over bobr's limit",
  context_length: 'Too long for this model',
  unavailable: 'Not served here',
  privacy: 'No vendor meets the privacy need',
};

// errorWords is an error kind in words; a kind it does not know stays as it is.
export function errorWords(kind: string): string {
  return Object.hasOwn(ERROR_WORDS, kind) ? ERROR_WORDS[kind] : kind;
}

// statusOf is how a row's status shows: its tone and its words.
export function statusOf(r: CallRow): { tone: 'ok' | 'fail' | 'warn'; text: string } {
  if (r.status === 'ok') return { tone: 'ok', text: 'Success' };
  if (r.status === 'refused') return { tone: 'warn', text: 'Refused' };
  return { tone: 'fail', text: r.error_kind ? errorWords(r.error_kind) : 'Failed' };
}

// pickOf says what a row's pick did: undefined for none, stale when the model that ran is not the pick.
export function pickOf(r: CallRow): { picked: string; stale: boolean } | undefined {
  return r.picked ? { picked: r.picked, stale: r.picked !== r.model } : undefined;
}

// finishNote is the note under an answer that did not end on its own, or undefined.
export function finishNote(reason?: string): string | undefined {
  if (reason === 'length') return 'Cut off at the token limit.';
  if (reason === 'content_filter') return "Stopped by the vendor's content filter.";
  return undefined;
}
