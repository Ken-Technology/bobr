// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace filter's keys as the toolbar offers them, and the search field's term. The filter is one
// text, q, in the server's grammar (internal/core/traces.go): "Add filter" writes terms into it, the
// search field writes one term of its own, and a term typed by hand is the same text.
import type { FilterField } from '../../ui/FilterBuilder';
import { type Filter, parseTerm, splitTerms, withoutTerm, withTerm } from '../../ui/filter';

const TEXT: Filter['op'][] = ['eq', 'prefix'];
const NUMBER: Filter['op'][] = ['gt', 'gte', 'lt', 'lte', 'eq'];
// A second exact value of a text key joins the first (tag:beta,refunds: any of them), as the server reads it.
const text = (key: string, label = key): FilterField => ({ key, label, ops: TEXT, negatable: true, many: true });
const number = (key: string, label: string): FilterField => ({ key, label, ops: NUMBER, number: true });

// TRACE_FIELDS are the keys "Add filter" offers, the common ones first. A step's type (type:) and a
// metadata key (meta.<key>:) are typed by hand.
export const TRACE_FIELDS: FilterField[] = [
  { key: 'status', label: 'status', values: ['ok', 'error'], ops: ['eq'], negatable: true },
  number('cost', 'cost (USD)'), number('duration', 'duration (ms)'), number('tokens', 'tokens'),
  text('tool'), text('user'), text('session'), text('tag'), text('environment'),
  text('name'), text('operation'), text('model'), text('agent'), text('step'), text('failed', 'failed step'),
  number('steps', 'steps'), number('calls', 'calls'),
  text('tenant'), text('release'), text('trace_id', 'trace id'),
  { key: 'sensitive', label: 'sensitive', values: ['true', 'false'], ops: ['eq'] },
];

// SEARCH_FIELDS are what the search field searches: a trace's name by prefix, or its text where the
// project keeps text search on (the server says so when it is off).
export const SEARCH_FIELDS = [
  { value: 'name', label: 'Name' }, { value: 'text', label: 'Text' }, { value: 'input', label: 'Input' }, { value: 'output', label: 'Output' },
];

const opOf = (field: string): Filter['op'] => (field === 'name' ? 'prefix' : 'eq');
// The search's own term: one value on the field's key, with the field's operator, not left out.
const isSearch = (f: Filter | undefined, field: string) => !!f && !f.negate && f.key === field && f.op === opOf(field) && f.values.length === 1;
const placeOf = (q: string, field: string) => splitTerms(q).findIndex((t) => isSearch(parseTerm(t), field));
// A word that is itself a term: key:value, with an optional leading -.
const TERM = /^-?[A-Za-z][\w.]*:./;

// searchOf is the text the search field shows for a field: the value of the term it wrote into q.
export function searchOf(q: string, field: string): string {
  const i = placeOf(q, field);
  return i < 0 ? '' : parseTerm(splitTerms(q)[i])!.values[0];
}

// withSearch is q after text was typed in the search field: the field's term set to the text, or removed
// for no text. Text whose every word is a term is a filter typed by hand: its terms are added as they are.
export function withSearch(q: string, field: string, typed: string): string {
  const i = placeOf(q, field);
  const rest = i < 0 ? splitTerms(q).join(' ') : withoutTerm(q, i);
  const words = splitTerms(typed.trim());
  if (!words.length) return rest;
  if (words.every((w) => TERM.test(w) && parseTerm(w))) return [rest, ...words].filter(Boolean).join(' ');
  return withTerm(rest, { key: field, op: opOf(field), values: [typed.trim()] });
}
