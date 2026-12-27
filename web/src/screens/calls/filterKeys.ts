// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call filter's keys as the toolbar offers them, and the search field's term. The filter is one text, q, in
// the server's grammar: "Add filter" writes terms into it, the search field writes one prefix term of its own,
// and a term typed by hand is the same text. job_id is the batch job, which the page sends as its own parameter.
//
// A key has a label in sentence case ("Error kind"), and a value is written as the list's column writes it
// (format, through lib/format.ts and ui/status.ts), so a chip reads "Latency ≥ 3.0 s" and "Status is Error" while
// the text keeps latency:>=3000 and status:error.
import { count, duration, money } from '../../lib/format';
import type { FilterField } from '../../ui/FilterBuilder';
import { type Filter, isFilterNumber, parseTerm, splitTerms, withoutTerm, withTerm } from '../../ui/filter';
import { statusOf } from '../../ui/status';

const TEXT: Filter['op'][] = ['eq', 'prefix'];
const NUMBER: Filter['op'][] = ['gt', 'gte', 'lt', 'lte', 'eq'];
// written is a number key's value as write puts it; text that is no number (a term typed by hand) stays as typed.
const written = (write: (n: number) => string) => (value: string) => (isFilterNumber(value) ? write(Number(value)) : value);
// A second exact value of a text key joins the first (vendor:fake-a,fake-b: either), as the server reads it.
const text = (key: string, label: string): FilterField => ({ key, label, ops: TEXT, negatable: true, many: true });
const number = (key: string, label: string, write: (n: number) => string = count): FilterField =>
  ({ key, label, ops: NUMBER, number: true, format: written(write) });

// CALL_FIELDS are the keys "Add filter" offers, the common ones first. The grammar has more (variant, prompt,
// finish_reason, run and others): those are typed by hand, and their chips show the text as typed.
export const CALL_FIELDS: FilterField[] = [
  // The builder starts on the failed ones: that is the filter a person comes for.
  { key: 'status', label: 'Status', values: ['ok', 'error', 'refused'], ops: ['eq'], negatable: true, first: 'error', format: (v) => statusOf(v).word },
  text('operation', 'Operation'), text('model', 'Model'), text('vendor', 'Vendor'), text('caller', 'Caller'), text('group', 'Group'),
  number('tier', 'Tier'), number('attempt', 'Attempt'), text('cache', 'Cache'), text('error', 'Error kind'),
  number('cost', 'Cost', money), number('latency', 'Latency', duration), number('ttft', 'TTFT', duration), number('tokens', 'Tokens'),
  text('tenant', 'Tenant'), { key: 'payer', label: 'Payer', values: ['operator', 'tenant'], ops: ['eq'] },
  text('trace_id', 'Trace id'), text('session_id', 'Session'),
  { key: 'job_id', label: 'Batch job', ops: ['eq'] },
];

// SEARCH_FIELDS are what the search field searches, each by the start of its value.
export const SEARCH_FIELDS = [{ value: 'operation', label: 'Operation' }, { value: 'model', label: 'Model' }, { value: 'caller', label: 'Caller' }];

// isSearchTerm says f has the shape of the search's own term on field: one prefix value on the field's key, not
// left out. The search field shows the first such term of the filter (searchPlace), so the filter chips do not.
export function isSearchTerm(f: Filter | undefined, field: string): boolean {
  return !!f && !f.negate && f.key === field && f.op === 'prefix' && f.values.length === 1;
}

// searchPlace is the place in q of the one term the search field shows for a field: the first of the search's
// shape, -1 when q has none. A second term of that shape is a filter like any other, with a chip of its own.
export function searchPlace(q: string, field: string): number {
  return splitTerms(q).findIndex((t) => isSearchTerm(parseTerm(t), field));
}
// A word that is itself a term: key:value, with an optional leading -. An address (http://shop.example) is not.
const TERM = /^-?[A-Za-z][\w.]*:(?!\/\/)./;
export const isTerm = (word: string): boolean => TERM.test(word) && parseTerm(word) !== undefined;

// searchOf is the text the search field shows for a field: the value of the term it wrote into q.
export function searchOf(q: string, field: string): string {
  const i = searchPlace(q, field);
  return i < 0 ? '' : parseTerm(splitTerms(q)[i])!.values[0];
}

// searchFieldOf is the field the search shows for q: the picked one when q holds its term or no search term at
// all, else the first field whose term q holds. So a saved view or Back that brings model:lar* opens the field
// on Model, and does not leave a chip beside an empty Operation field.
export function searchFieldOf(q: string, picked: string): string {
  if (searchOf(q, picked)) return picked;
  return SEARCH_FIELDS.find((f) => searchOf(q, f.value))?.value ?? picked;
}

// withSearch is q after text was typed in the search field. The words that are terms (status:error) are filters
// typed by hand: they join q as they are. The other words are the search: the field's term is set to them, or
// removed when there are none.
export function withSearch(q: string, field: string, typed: string): string {
  const i = searchPlace(q, field);
  const rest = i < 0 ? splitTerms(q).join(' ') : withoutTerm(q, i);
  const words = splitTerms(typed.trim());
  const terms = words.filter(isTerm);
  const filters = [rest, ...terms].filter(Boolean).join(' ');
  if (terms.length === words.length) return filters;
  // With no term among the words the text is kept as typed, its spaces too.
  const search = terms.length ? words.filter((w) => !isTerm(w)).join(' ') : typed.trim();
  return withTerm(filters, { key: field, op: 'prefix', values: [search] });
}
