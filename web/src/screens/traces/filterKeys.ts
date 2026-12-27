// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace filter's keys as the toolbar offers them, and the search field's term. The filter is one
// text, q, in the server's grammar (internal/core/traces.go): "Add filter" writes terms into it, the
// search field writes one term of its own, and a term typed by hand is the same text.
//
// This is how a list names its filter for a person. A key has a label in sentence case ("Failed step"),
// and a value is written as the list's column writes it (format, through lib/format.ts and ui/status.ts),
// so a chip reads "Duration ≥ 3.0 s" and "Status is Error" while the text keeps duration:>=3000 and
// status:error. A key that is only typed has an entry marked typed: it names its chips and the builder
// does not offer it.
import { count, duration, money } from '../../lib/format';
import type { FilterField } from '../../ui/FilterBuilder';
import { type Filter, isFilterNumber, parseTerm, splitTerms, withoutTerm, withTerm } from '../../ui/filter';
import { needsValue } from '../../ui/listTools';
import { statusOf } from '../../ui/status';

const TEXT: Filter['op'][] = ['eq', 'prefix'];
const NUMBER: Filter['op'][] = ['gt', 'gte', 'lt', 'lte', 'eq'];
// written is a number key's value as write puts it; text that is no number (a term typed by hand) stays as typed.
const written = (write: (n: number) => string) => (value: string) => (isFilterNumber(value) ? write(Number(value)) : value);
// A second exact value of a text key joins the first (tag:beta,refunds: any of them), as the server reads it.
const text = (key: string, label: string): FilterField => ({ key, label, ops: TEXT, negatable: true, many: true });
const number = (key: string, label: string, write: (n: number) => string = count): FilterField =>
  ({ key, label, ops: NUMBER, number: true, format: written(write) });
const typed = (key: string, label: string): FilterField => ({ key, label, typed: true });

// TEXT_SEARCH are the keys that search a trace's text: they need the project's full-text search.
export const TEXT_SEARCH = ['text', 'input', 'output'];

// TRACE_FIELDS are the keys "Add filter" offers, the common ones first, then the keys that are only typed
// or written by the search field: a trace's text, and a step's type (type:tool). A metadata key
// (meta.<key>:) is typed too and has no entry, as its name is the person's own.
export const TRACE_FIELDS: FilterField[] = [
  // The builder starts on the failed ones: that is the filter a person comes for.
  { key: 'status', label: 'Status', values: ['ok', 'error'], ops: ['eq'], negatable: true, first: 'error', format: (v) => statusOf(v).word },
  number('cost', 'Cost', money), number('duration', 'Duration', duration), number('tokens', 'Tokens'),
  text('tool', 'Tool'), text('user', 'User'), text('session', 'Session'), text('tag', 'Tag'), text('environment', 'Environment'),
  text('name', 'Name'), text('operation', 'Operation'), text('model', 'Model'), text('agent', 'Agent'), text('step', 'Step'),
  text('failed', 'Failed step'),
  number('steps', 'Steps'), number('calls', 'Calls'),
  text('tenant', 'Tenant'), text('release', 'Release'), text('trace_id', 'Trace id'),
  { key: 'sensitive', label: 'Sensitive', values: ['true', 'false'], words: { true: 'Yes', false: 'No' }, ops: ['eq'] },
  typed('text', 'Text'), typed('input', 'Input'), typed('output', 'Output'), typed('type', 'Step type'),
];

// TRACE_KEY_MENU is the search field's key menu (the kit's keyMenu): the keys "Add filter" offers, in its order.
// A pick writes the key and its colon into the field, and the person types the value. The keys that are only
// typed are named in the field's help.
export const TRACE_KEY_MENU: readonly { key: string; label: string }[] = TRACE_FIELDS.filter((f) => !f.typed).map(({ key, label }) => ({ key, label }));

// SESSION_FIELDS are the keys the sessions list's "Add filter" offers: all the server reads there
// (internal/traces/sessions.go). User and Cost are the session's own; Environment and Tag hold when one of
// its traces has them.
export const SESSION_FIELDS: FilterField[] = [text('user', 'User'), text('environment', 'Environment'), text('tag', 'Tag'), number('cost', 'Cost', money)];

// TEXT_KEY_MENU are the keys that search a trace's text, as the key menu lists them after TRACE_KEY_MENU where the
// project keeps text search on. Add filter does not offer them: a text is typed, not picked from values. They took
// the place of the search field's "Search in" picker, which was the one way to a text search that was not typed.
export const TEXT_KEY_MENU: readonly { key: string; label: string }[] =
  TEXT_SEARCH.map((key) => ({ key, label: TRACE_FIELDS.find((f) => f.key === key)!.label }));

// SEARCH_FIELD is what the search field's plain words search: a trace's name, by its start.
export const SEARCH_FIELD = 'name';

// SEARCH_FIELDS are the fields a search term's shape is read for (searchFieldOf): a trace's name by prefix, and
// its text. The list had a "Search in" picker of them once; it reads SEARCH_FIELD alone now, and a text term is
// a chip.
export const SEARCH_FIELDS = [
  { value: SEARCH_FIELD, label: 'Name' }, { value: 'text', label: 'Text' }, { value: 'input', label: 'Input' }, { value: 'output', label: 'Output' },
];

const opOf = (field: string): Filter['op'] => (field === 'name' ? 'prefix' : 'eq');

// isSearchTerm says f has the shape of the search's own term on field: one value on the field's key, with the
// field's operator, not left out. The search field shows the first such term of the filter (searchPlace), so
// the filter chips do not.
export function isSearchTerm(f: Filter | undefined, field: string): boolean {
  return !!f && !f.negate && f.key === field && f.op === opOf(field) && f.values.length === 1;
}

// searchPlace is the place in q of the one term the search field shows for a field: the first of the search's
// shape, -1 when q has none. A second term of that shape is a filter like any other, with a chip of its own.
export function searchPlace(q: string, field: string): number {
  return splitTerms(q).findIndex((t) => isSearchTerm(parseTerm(t), field));
}

// The keys a typed word may start with: the ones the page names, the server's short key for the environment
// (internal/core/traces.go, TraceFilterAliases), and a metadata key, meta.<key>.
const ALIASES = ['env'];
const META = 'meta.';
const knownKey = (key: string) =>
  TRACE_FIELDS.some((f) => f.key === key) || ALIASES.includes(key) || (key.startsWith(META) && key.length > META.length);

// isTerm says a typed word is itself a term: key:value on a key the trace filter has, with an optional leading -.
// Any other word with a colon in it is text to search for: a trace named chat:completion, an address
// (http://shop.example).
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

// keyLabel is a key of the filter in words, as its chip says it: the field's label, the environment for its short
// key, and a metadata key as it is written (meta.plan). undefined for a word that is no key.
const keyLabel = (key: string): string | undefined =>
  TRACE_FIELDS.find((f) => f.key === key)?.label ?? (ALIASES.includes(key) ? 'Environment' : knownKey(key) ? key : undefined);

// keyNeedsValue says a typed text holds a key of the filter with its colon and no value, which is what the key
// menu writes before the value is typed: "Status needs a value." (the kit's needsValue). Such a word is half a
// term. The search field says the sentence on a commit and applies nothing: it is neither a filter nor a value
// to search the name for. undefined when every key has its value.
export function keyNeedsValue(typed: string): string | undefined {
  return needsValue(typed, keyLabel);
}

// searchOf is the text the search field shows for a field: the value of the term it wrote into q.
export function searchOf(q: string, field: string): string {
  const i = searchPlace(q, field);
  return i < 0 ? '' : parseTerm(splitTerms(q)[i])!.values[0];
}

// searchFieldOf is the field a search of SEARCH_FIELDS shows for q: the picked one when q holds its term or no
// search term at all, else the first field whose term q holds. The trace list no longer asks: its field is
// SEARCH_FIELD, and text:refund is a chip that reads "Text is refund".
export function searchFieldOf(q: string, picked: string): string {
  if (searchOf(q, picked)) return picked;
  return SEARCH_FIELDS.find((f) => searchOf(q, f.value))?.value ?? picked;
}

// hasTextSearch says q holds a term on a text key, which the server refuses while full-text search is off.
export function hasTextSearch(q: string): boolean {
  return splitTerms(q).some((t) => TEXT_SEARCH.includes(parseTerm(t)?.key ?? ''));
}

// withSearch is q after text was typed in the search field. The words that are terms (status:error, isTerm)
// are filters typed by hand: they join q as they are. The other words are the search: the field's term is set
// to them, or removed when there are none.
export function withSearch(q: string, field: string, typed: string): string {
  const i = searchPlace(q, field);
  const rest = i < 0 ? splitTerms(q).join(' ') : withoutTerm(q, i);
  const words = splitTerms(typed.trim());
  const terms = words.filter(isTerm);
  const filters = [rest, ...terms].filter(Boolean).join(' ');
  if (terms.length === words.length) return filters;
  // With no term among the words the text is kept as typed, its spaces too.
  const search = terms.length ? words.filter((w) => !isTerm(w)).join(' ') : typed.trim();
  return withTerm(filters, { key: field, op: opOf(field), values: [search] });
}
