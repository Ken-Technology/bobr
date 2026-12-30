// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useListTools is the one bridge between a list the browser filters itself (every row is loaded: operations,
// models, vendors, prompts, experiments, suites, judges, datasets, budgets) and the shared toolbar. A page gives
// it the rows, the fields a person can filter by, each with the way to read it off a row, and what the plain
// words search. It gives back the rows the filter leaves, the props to spread on SearchField, FilterBuilder and
// ListBody, and the count in words.
//
// It is not for a list the server pages (traces, calls, the catalog, eval runs: a limit and a cursor): filtering
// the loaded page here would pass over the rows not loaded yet. Such a list sends its filter to the server, keeps
// it in the address with ui/listFilter.ts, and may use the pure parts of this file (readListText, toAddress,
// fromAddress, countText).
//
//   const tools = useListTools({ path: 'operations', rows, fields: FIELDS, text: (o) => [o.name], noun: ['operation', 'operations'] });
//   <Toolbar label="Operations">
//     <SearchField {...tools.search} placeholder="Search operations" help />
//     <FilterBuilder {...tools.builder} />
//   </Toolbar>
//   <ListBody label="Operations" loading={!rows} {...tools.body}>
//     <DataTable label="Operations" rows={tools.rows} columns={columns} rowKey={(o) => o.name} />
//   </ListBody>
//
// The filter is one text in the grammar the Traces toolbar writes and the server reads (ui/filter.ts):
// key:value, key:a,b for either, -key:value to leave rows out, key:val* for a prefix, key:>n, key:>=n, key:<n
// and key:<=n for a number, key:"" for rows with no value, and plain words, which every row's text must hold
// (case aside; a phrase in double quotes is looked for whole). A word before a colon that is no field of the
// list is a plain word, so a name with a colon in it is found.
//
// The address is the one these lists have always had (ui/listFilter.ts), so a link from another page still
// opens the list filtered: one exact value per field under its key (#/operations?group=support) and the rest
// under q: the terms that form cannot hold, then the plain words (q=-type:embedding calls:>=100 reply).
//
// The plain words look in one text of a row (text), whatever the list. A person who wants one field writes its
// key, which the search field's key menu offers (SearchField's keyMenu, given the list's fields). The address
// parameter "in", which once named the one field the words looked in, is read by nothing: an old link that holds
// it just searches, and the next change of the filter leaves it out.
//
// The search field holds the plain words. Each keystroke narrows the rows at once and replaces the address in
// place; a commit (Enter, or the focus leaving the field) makes the typed text one step of the history, so Back
// shows the list as it was before the search; a commit that changes nothing is no step. A key:value typed in the
// field is not read while it is typed ("group:s" would empty the list before "group:support" is written): on a
// commit it joins the filter, where the builder shows it as a chip, and leaves the field; a term its field
// refuses is said under the field and nothing changes. A key left with its colon and no value, which is what the
// search field's key menu writes before the person types the value, is refused so: "Group needs a value."
// (needsValue, for a list that reads its own text). A chip added, changed or removed in the builder, and
// Clear filters, are each a step of the history.
// A value in the address that its field does not list (a link to rows since deleted) still filters: the list is
// empty and filtered, with the value's chip to remove.
import { useMemo, useRef, useState } from 'react';
import { count as n } from '../lib/format';
import { lookup } from '../lib/lookup';
import { replaceHash } from '../shell/route';
import { type Filter, type Filters, isFilterNumber, parseTerm, splitTerms, termOf } from './filter';
import type { FilterField } from './FilterBuilder';
import { oneOf as oneRow } from './ListBody';
import { useListFilter } from './listFilter';

// ListValue is what a field reads off a row: one value, several (an operation's models), or none.
export type ListValue = string | number | boolean | null | undefined | readonly (string | number | null | undefined)[];

// ListField is a field of the filter builder with get, the way to read it off a row. A number field (number)
// compares as a number; every other value is compared as text, the case counting, as the server compares.
export type ListField<T> = FilterField & { get(row: T): ListValue };

// ListText is a filter text as the list reads it.
export interface ListText {
  terms: Filter[]; // the terms its fields take, a value's word read as the value
  words: string[]; // the plain words, without their quotes
  search: string; // what the search field shows: every part that is no term, as typed
  errors: string[]; // why a field refuses a term, one sentence each
}

// A token that names a key: an optional minus, the key, a colon.
const KEYED = /^(-?)([A-Za-z][\w.]*):/;

// plain is a token without its double quotes; inside them a backslash takes the next character with it.
function plain(token: string): string {
  let out = '';
  let quoted = false;
  let escaped = false;
  for (const ch of token) {
    if (escaped) {
      out += ch;
      escaped = false;
    } else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') quoted = !quoted;
    else out += ch;
  }
  return out;
}

// valueOf is the value a typed word stands for: a value of the field as it is, else the value whose word (as a
// column writes it) or whose own text it is, case aside, else the text as typed.
function valueOf(field: FilterField, typed: string): string {
  if (!field.values || field.values.includes(typed)) return typed;
  const norm = (s: string) => s.toLowerCase().replace(/_/g, ' ').trim();
  const want = norm(typed);
  return field.values.find((v) => norm(v) === want || norm(lookup(field.words, v) ?? v) === want) ?? typed;
}

// needs is what a field says of a key written with no value.
const needs = (label: string) => `${label} needs a value.`;

// BARE is a key and its colon with nothing after them, with an optional minus before: "status:", "-status:".
const BARE = /^-?([^\s:"]+):$/;

// needsValue reads typed text for a key left with its colon and no value: what the search field's key menu
// writes before the person types the value, and what a person leaves the field with when they stop there.
// label says a key in words for a key the list's filter has, and nothing for any other word: "tools:" is then
// text to search for. The answer is the sentence the field says under itself, "Status needs a value.", for the
// first such word, and undefined when the text has none. readListText says the same of such a word, so a list on
// useListTools refuses it on a commit already. A list that reads its own filter text (calls, traces) asks here
// on a commit, and on a sentence applies nothing and writes nothing to its address: the word is half a term,
// not a value to search for.
export function needsValue(text: string, label: (key: string) => string | undefined): string | undefined {
  for (const token of splitTerms(text)) {
    const key = BARE.exec(token)?.[1];
    const name = key === undefined ? undefined : label(key);
    if (name !== undefined) return needs(name);
  }
  return undefined;
}

// oneOf writes a list of choices: "a", "a or b", "a, b or c".
function oneOf(items: string[]): string {
  return items.length < 2 ? items.join('') : `${items.slice(0, -1).join(', ')} or ${items[items.length - 1]}`;
}

// termFor reads a token of field's key: the term, or the sentence that says why the field refuses it. A value
// the field does not list is refused only when listed is true: text a person typed. In an address it is a term
// like any other, which no row passes. A free field's values are suggestions (FilterBuilder), so a typed value
// that is not among them is taken here as Add filter takes it.
function termFor(token: string, field: FilterField, listed: boolean): Filter | string {
  const f = parseTerm(token);
  if (!f) {
    const value = token.slice(token.indexOf(':') + 1);
    if (value === '') return needs(field.label);
    if (/^[<>]/.test(value)) return `${field.label} takes a number.`;
    return `${token} is not a filter this list can read.`;
  }
  const compares = f.op !== 'eq' && f.op !== 'prefix';
  if (compares && !field.number) return `${field.label} is not a number, so it takes no < or >.`;
  if (field.number && (f.op === 'prefix' || f.values.some((v) => v !== '' && !isFilterNumber(v)))) return `${field.label} takes a number.`;
  const values = f.values.map((v) => valueOf(field, v));
  if (listed && !field.free && f.op === 'eq' && field.values?.length && values.some((v) => v !== '' && !field.values!.includes(v))) {
    return `${field.label} takes ${oneOf(field.values.map((v) => lookup(field.words, v) ?? v))}.`;
  }
  for (const v of values) {
    const why = v === '' ? undefined : field.check?.(v);
    if (why) return why;
  }
  return { ...f, values };
}

// readListText reads a filter text over the fields of a list. A term a field refuses filters nothing: it stays
// in search, where the person can mend it, with its reason in errors. from 'address' is for the text of an
// address (fromAddress): there a value its field does not list is no mistake to mend. The rows with it are gone
// (a list whose values come from its own rows, after a bulk delete) or the link is an old one, so the term
// filters, and the list is the empty filtered one, not every row. Typed text is read without it.
export function readListText(text: string, fields: FilterField[], from?: 'address'): ListText {
  const terms: Filter[] = [];
  const words: string[] = [];
  const search: string[] = [];
  const errors: string[] = [];
  for (const token of splitTerms(text)) {
    const key = KEYED.exec(token)?.[2];
    const field = key === undefined ? undefined : fields.find((f) => f.key === key);
    if (!field) {
      const word = plain(token);
      if (word !== '') words.push(word);
      search.push(token);
      continue;
    }
    const term = termFor(token, field, from !== 'address');
    if (typeof term === 'string') {
      errors.push(term);
      search.push(token);
    } else terms.push(term);
  }
  return { terms, words, search: search.join(' '), errors };
}

// textsOf is what a field read off a row, as texts: none for no value.
function textsOf(value: ListValue): string[] {
  const list = Array.isArray(value) ? value as readonly (string | number | boolean | null | undefined)[] : [value as string | number | boolean | null | undefined];
  return list.filter((v) => v !== null && v !== undefined && v !== '' && !(typeof v === 'number' && Number.isNaN(v))).map(String);
}

const COMPARE: Record<'gt' | 'gte' | 'lt' | 'lte', (a: number, b: number) => boolean> = {
  gt: (a, b) => a > b, gte: (a, b) => a >= b, lt: (a, b) => a < b, lte: (a, b) => a <= b,
};

// holds says whether a row passes a term. A term with several values passes on any of them, and so does a row
// with several values. A row with no value passes only key:"" and what a term leaves out.
function holds<T>(row: T, term: Filter, field: ListField<T>): boolean {
  const have = textsOf(field.get(row));
  let hit: boolean;
  if (term.op === 'eq') {
    hit = term.values.some((want) => (want === '' ? have.length === 0
      : field.number ? have.some((h) => Number(h) === Number(want)) : have.includes(want)));
  } else if (term.op === 'prefix') {
    hit = have.some((h) => term.values.some((p) => h.startsWith(p)));
  } else {
    const want = Number(term.values[0]);
    const compare = COMPARE[term.op];
    hit = have.some((h) => !Number.isNaN(Number(h)) && compare(Number(h), want));
  }
  return term.negate ? !hit : hit;
}

// filterRows is the rows that pass every term and hold every word, in the order given. text is what the words
// search: a row's name, and whatever else a person would look it up by.
export function filterRows<T>(rows: readonly T[], read: Pick<ListText, 'terms' | 'words'>, fields: ListField<T>[],
  text: (row: T) => string | readonly (string | null | undefined)[]): T[] {
  if (!read.terms.length && !read.words.length) return [...rows];
  const terms = read.terms.flatMap((term) => {
    const field = fields.find((f) => f.key === term.key);
    return field ? [{ term, field }] : [];
  });
  const words = read.words.map((w) => w.toLowerCase());
  return rows.filter((row) => {
    if (!terms.every(({ term, field }) => holds(row, term, field))) return false;
    if (!words.length) return true;
    const given = text(row);
    const texts = (typeof given === 'string' ? [given] : given).filter((s): s is string => !!s).map((s) => s.toLowerCase());
    return words.every((w) => texts.some((s) => s.includes(w)));
  });
}

// toAddress splits a filter into what the address holds: one exact value per field under its key, the way a
// link from another page writes it, and q, the terms that form cannot hold followed by the search text. terms
// is terms only, as FilterBuilder holds them.
export function toAddress(terms: string, search: string, fields: FilterField[]): { filters: Filters; q: string } {
  const filters: Filters = {};
  const rest: string[] = [];
  for (const token of splitTerms(terms)) {
    const f = parseTerm(token);
    const exact = f && !f.negate && f.op === 'eq' && f.values.length === 1 && f.values[0] !== '';
    if (f && exact && f.key !== 'q' && !(f.key in filters) && fields.some((x) => x.key === f.key)) filters[f.key] = f.values[0];
    else rest.push(token);
  }
  return { filters, q: [...rest, search.trim()].filter(Boolean).join(' ') };
}

// fromAddress is the address read back as one text: each field's own value as a term, in the fields' order, then q.
export function fromAddress(filters: Filters, q: string, fields: FilterField[]): string {
  const own = fields.filter((f) => filters[f.key]).map((f) => termOf({ key: f.key, op: 'eq', values: [filters[f.key]] }));
  return [...own, q.trim()].filter(Boolean).join(' ');
}

// countText is a list's count in words: "40 operations", or "12 of 40 operations" when a filter hides some.
// noun is the list's word, as [one, many] or as one string, the word for many, whose word for one is read from it
// as ListBody reads it ("operations" is "1 operation"); with a filter it follows the total, as ListBody's does.
export function countText(shown: number, total: number, noun: string | readonly [one: string, many: string]): string {
  const [one, many] = typeof noun === 'string' ? [oneRow(noun), noun] : noun;
  const word = total === 1 ? one : many;
  return shown >= total ? `${n(total)} ${word}` : `${n(shown)} of ${n(total)} ${word}`;
}

// merged is the filter's terms after more were typed: a typed term takes the place of the one with its key,
// operator and sign, as one added in the builder does, and any other goes to the end.
function merged(have: Filter[], typed: Filter[]): Filter[] {
  const out = [...have];
  for (const t of typed) {
    const at = out.findIndex((x) => x.key === t.key && x.op === t.op && !!x.negate === !!t.negate);
    if (at < 0) out.push(t);
    else out[at] = t;
  }
  return out;
}

// live is the part of a typed text that is applied with every keystroke: the tokens that do not name a field
// of the list. A token that does is a term being typed, and waits for the commit.
function live(typed: string, fields: FilterField[]): string {
  return splitTerms(typed).filter((token) => {
    const key = KEYED.exec(token)?.[2];
    return key === undefined || !fields.some((f) => f.key === key);
  }).join(' ');
}

export interface ListToolsOptions<T> {
  path: string; // the list's address, without "#/": "operations", "evals/runs"
  rows: readonly T[] | undefined; // every row, or undefined while they load
  // What a person can filter by. A field's key is also its parameter in the address, so it is neither "q" nor a
  // name in keep. With fields and text both constants (or kept with useMemo and useCallback), rows is the same
  // array from one draw to the next until the rows or the filter change.
  fields: ListField<T>[];
  text(row: T): string | readonly (string | null | undefined)[]; // what the plain words search: the name, and what else a row is looked up by
  noun: string | readonly [one: string, many: string]; // the rows' word, for the count: ['operation', 'operations']
  keep?: string[]; // address parameters that are no part of the filter and stay through a change of it: a sort order, a tab
}

export interface ListTools<T> {
  rows: T[]; // the rows the filter leaves, in the order given
  count: number; // how many that is
  total: number; // how many rows there are
  counts: string; // "12 of 40 operations", or "40 operations" with no filter
  filtered: boolean; // a term or a word is applied
  scope: string; // the filter as text, for useSelection: a new filter starts the ticks over
  // spread on SearchField; the page adds placeholder, help for the grammar, and keyMenu (its fields) for the
  // menu that writes a key
  search: {
    value: string; onChange(text: string): void; onCommit(text: string): void; error?: string;
    keys: readonly string[]; // the fields' keys, which the field's help names
  };
  // spread on FilterBuilder: the terms are its chips; the plain words stay in the search field
  builder: { fields: FilterField[]; value: string; onChange(text: string): void };
  // spread on ListBody; the page adds label, loading, error and empty
  body: { count: number; total: number; noun: string | [one: string, many: string]; filtered: boolean; onClear(): void };
  clear(): void; // takes the whole filter away, as one step of the history
  clearHref: string; // the list's address with no filter, for a link
}

const NONE: readonly never[] = [];

export function useListTools<T>({ path, rows: given, fields, text, noun, keep }: ListToolsOptions<T>): ListTools<T> {
  const address = useListFilter(path, fields, keep ? { keep } : undefined);
  const whole = fromAddress(address.filters, address.q, fields);
  const read = useMemo(() => readListText(whole, fields, 'address'), [whole, fields]);
  const terms = read.terms.map(termOf).join(' ');

  // The text in the search field. It follows the address when that changes under it (Back, a link, a cleared
  // filter); text that reads the same stays as typed: a space at its end is the start of the next word.
  const [typed, setTyped] = useState(read.search);
  const [seen, setSeen] = useState(read.search);
  const [refused, setRefused] = useState<string>();
  if (seen !== read.search) {
    setSeen(read.search);
    if (live(typed, fields) !== read.search) {
      setTyped(read.search);
      setRefused(undefined);
    }
  }

  // Typing replaces the address in place. rest is the address the list was on before the typing began, was the
  // filter it held there, and wrote the address typing left last: an address that is neither was reached another
  // way, and is the new rest.
  const scope = [terms, read.search].filter(Boolean).join(' ');
  const trail = useRef<{ rest: string; was: string; wrote: string } | undefined>(undefined);
  const write = (nextTerms: string, search: string, how: 'replace' | 'push' | 'commit') => {
    const next = toAddress(nextTerms, search, fields);
    const now = window.location.hash;
    const typing = trail.current?.wrote === now ? trail.current : undefined;
    const rest = typing?.rest ?? now;
    const was = typing?.was ?? scope;
    if (how === 'replace') {
      address.onChange(next.filters, next.q, 'replace');
      trail.current = { rest, was, wrote: window.location.hash };
      return;
    }
    // A step of the history: the entry the typing replaced gets its address back, and the new one follows it.
    trail.current = undefined;
    if (rest !== now) replaceHash(rest || '#/');
    // A commit of the filter that entry already holds (Enter in a field nobody changed, or changed and put
    // back) is no step: writing it again in this hook's order of the parameters would add an entry with the
    // same rows, and the next Back would seem to do nothing.
    if (how === 'commit' && [nextTerms, search].filter(Boolean).join(' ') === was) return;
    address.onChange(next.filters, next.q);
  };

  const keys = useMemo(() => fields.map((f) => f.key), [fields]);
  const all = given ?? (NONE as readonly T[]);
  const rows = useMemo(() => filterRows(all, read, fields, text), [all, read, fields, text]);
  const filtered = read.terms.length > 0 || read.words.length > 0;
  const clear = () => {
    setTyped('');
    setRefused(undefined);
    write('', '', 'push');
  };
  const count = rows.length;
  const total = all.length;
  const nouns: string | [string, string] = typeof noun === 'string' ? noun : [noun[0], noun[1]];

  return {
    rows,
    count,
    total,
    counts: countText(count, total, noun),
    filtered,
    scope,
    search: {
      keys,
      value: typed,
      // A term of the address its field refuses (a link written by hand) is said until the person types.
      error: refused ?? (typed.trim() === read.search && read.errors.length ? read.errors.join(' ') : undefined),
      onChange: (value) => {
        setTyped(value);
        setRefused(undefined);
        const words = live(value, fields);
        if (words !== read.search) write(terms, words, 'replace');
      },
      onCommit: (value) => {
        const typedNow = readListText(value, fields);
        if (typedNow.errors.length) {
          setRefused(typedNow.errors.join(' '));
          return;
        }
        // The typed terms are chips from here on; the plain words stay in the field.
        if (typedNow.terms.length) setTyped(typedNow.search);
        write(merged(read.terms, typedNow.terms).map(termOf).join(' '), typedNow.search, 'commit');
      },
    },
    builder: { fields, value: terms, onChange: (value) => write(value, read.search, 'push') },
    body: { count, total, noun: nouns, filtered, onClear: clear },
    clear,
    clearHref: address.clear,
  };
}
