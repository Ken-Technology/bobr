// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call filter's keys as the toolbar offers them, and the search field's term. The filter is one text, q, in
// the server's grammar: "Add filter" writes terms into it, the search field writes one prefix term of its own,
// and a term typed by hand is the same text. job_id is the batch job, which the page sends as its own parameter.
//
// A key has a label in sentence case ("Error kind"), and a value is written as the list's column writes it
// (format, through lib/format.ts and ui/status.ts), so a chip reads "Duration ≥ 3.0 s" and "Status is Error" while
// the text keeps latency:>=3000 and status:error.
import { count, duration, money } from '../../lib/format';
import type { FilterField } from '../../ui/FilterBuilder';
import { type Filter, isFilterNumber, parseTerm, splitTerms, withoutTerm, withTerm } from '../../ui/filter';
import { needsValue } from '../../ui/listTools';
import { statusOf } from '../../ui/status';

const TEXT: Filter['op'][] = ['eq', 'prefix'];
const NUMBER: Filter['op'][] = ['gt', 'gte', 'lt', 'lte', 'eq'];
// written is a number key's value as write puts it; text that is no number (a term typed by hand) stays as typed.
const written = (write: (n: number) => string) => (value: string) => (isFilterNumber(value) ? write(Number(value)) : value);
// A second exact value of a text key joins the first (vendor:fake-a,fake-b: either), as the server reads it.
const text = (key: string, label: string): FilterField => ({ key, label, ops: TEXT, negatable: true, many: true });
const number = (key: string, label: string, write: (n: number) => string = count): FilterField =>
  ({ key, label, ops: NUMBER, number: true, format: written(write) });

// typed is a key that is only typed: it names its chips and the builder does not offer it.
const typed = (key: string, label: string, more: Partial<FilterField> = {}): FilterField => ({ key, label, typed: true, ...more });
const YES_NO = { values: ['true', 'false'], words: { true: 'Yes', false: 'No' } };

// CALL_FIELDS are the keys "Add filter" offers, the common ones first, then every other key the server's grammar
// reads (internal/core/observability.go: Dimensions and FilterAliases), which are typed by hand: each has a name,
// so its chip reads in words like any other ("Finish reason is length", not finish_reason:length). One measure
// has one word: the list's column is Duration, so the latency key is Duration here too.
export const CALL_FIELDS: FilterField[] = [
  // The builder starts on the failed ones: that is the filter a person comes for.
  { key: 'status', label: 'Status', values: ['ok', 'error', 'refused'], ops: ['eq'], negatable: true, first: 'error', format: (v) => statusOf(v).word },
  text('operation', 'Operation'), text('model', 'Model'), text('vendor', 'Vendor'), text('caller', 'Caller'), text('group', 'Group'),
  number('tier', 'Tier'), number('attempt', 'Attempt'), text('cache', 'Cache'), text('error', 'Error kind'),
  number('cost', 'Cost', money), number('latency', 'Duration', duration), number('ttft', 'TTFT', duration), number('tokens', 'Tokens'),
  text('tenant', 'Tenant'), { key: 'payer', label: 'Payer', values: ['operator', 'tenant'], ops: ['eq'] },
  text('trace_id', 'Trace id'), text('session_id', 'Session'),
  { key: 'job_id', label: 'Batch job', ops: ['eq'] },
  // The short keys' long forms and the server's own short key for the operation, then the rest of the grammar.
  typed('op', 'Operation'), typed('error_kind', 'Error kind'), typed('cache_status', 'Cache'),
  typed('variant', 'Variant'), typed('vendor_model', 'Vendor model'), typed('thinking_sent', 'Thinking sent'), typed('prompt', 'Prompt'),
  typed('finish_reason', 'Finish reason'), typed('stream', 'Streamed', YES_NO), typed('entity', 'Entity'), typed('source', 'Source'),
  typed('trusted', 'Trusted', YES_NO), typed('run', 'Run'), typed('experiment', 'Experiment'), typed('lane', 'Lane'), typed('family', 'Family'),
  typed('call_id', 'Call id'), typed('model_version', 'Model version', { number: true, format: written(count) }), typed('tagged', 'Tagged', YES_NO),
];

// CALL_KEY_MENU is the search field's key menu (the kit's keyMenu): the keys "Add filter" offers, in its order.
// A pick writes the key and its colon into the field, and the person types the value. The keys that are only
// typed are named in the field's help.
export const CALL_KEY_MENU: readonly { key: string; label: string }[] = CALL_FIELDS.filter((f) => !f.typed).map(({ key, label }) => ({ key, label }));

// SEARCH_FIELD is what the search field's plain words search: the operation, by the start of its name. The start
// of another field is a term (model:lar*), which the key menu starts.
export const SEARCH_FIELD = 'operation';

// SEARCH_FIELDS are the fields a search term's shape is read for (searchFieldOf), each by the start of its value.
// The list had a "Search in" picker of them once; the key menu took its place, so the list reads SEARCH_FIELD alone.
export const SEARCH_FIELDS = [{ value: SEARCH_FIELD, label: 'Operation' }, { value: 'model', label: 'Model' }, { value: 'caller', label: 'Caller' }];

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
// The keys the page reads itself, from the text and the address (calls.ts, OWN), beside the server's.
const OWN_KEYS = ['since', 'until', 'outcome'];
const knownKey = (key: string) => OWN_KEYS.includes(key) || CALL_FIELDS.some((f) => f.key === key);

// isTerm says a typed word is itself a term: key:value on a key the call filter has, with an optional leading -.
// Any other word with a colon in it is text to search for, as on the trace list: a model named llama3:8b, an
// operation named chat:completion, an address (http://shop.example).
export function isTerm(word: string): boolean {
  const f = parseTerm(word);
  return f !== undefined && knownKey(f.key);
}

// startsTerm says a typed word is a term or the start of one: a key of the filter and its colon, with a value
// or none yet (status:). The search field waits on such a word, as it may be half typed.
export function startsTerm(word: string): boolean {
  const body = word.startsWith('-') ? word.slice(1) : word;
  const colon = body.indexOf(':');
  return colon > 0 && knownKey(body.slice(0, colon));
}

// keyLabel is a key of the filter in words, as its chip says it; the page's own keys are said by their name
// ("Since"). undefined for a word that is no key.
const keyLabel = (key: string): string | undefined =>
  CALL_FIELDS.find((f) => f.key === key)?.label ?? (OWN_KEYS.includes(key) ? key[0].toUpperCase() + key.slice(1) : undefined);

// keyNeedsValue says a typed text holds a key of the filter with its colon and no value, which is what the key
// menu writes before the value is typed: "Status needs a value." (the kit's needsValue). Such a word is half a
// term. The search field says the sentence on a commit and applies nothing: it is neither a filter nor a value
// to search the operation for. undefined when every key has its value.
export function keyNeedsValue(typed: string): string | undefined {
  return needsValue(typed, keyLabel);
}

// refusedLine is the server's answer to a filter it refuses, as one line under the search field. For a key it
// does not know the server lists every key it has, three lines of them: the line says the key, and the search
// field's help and "Add filter" say the keys.
export function refusedLine(message: string | undefined): string | undefined {
  const unknown = message === undefined ? null : /^unknown key (\S+?); the keys are /.exec(message);
  return unknown ? `${unknown[1]} is not a filter key.` : message;
}

// searchOf is the text the search field shows for a field: the value of the term it wrote into q.
export function searchOf(q: string, field: string): string {
  const i = searchPlace(q, field);
  return i < 0 ? '' : parseTerm(splitTerms(q)[i])!.values[0];
}

// searchFieldOf is the field a search of SEARCH_FIELDS shows for q: the picked one when q holds its term or no
// search term at all, else the first field whose term q holds. The call list no longer asks: its field is
// SEARCH_FIELD, and model:lar* is a chip.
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
