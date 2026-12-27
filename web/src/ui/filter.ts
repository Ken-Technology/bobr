// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Two filter grammars. The first is the client's, which the spend, registry and calls screens share: the
// text is tokens separated by spaces. key:value, where key is a facet's key, is a filter; a value in double
// quotes may hold spaces. A word before a colon that is no facet's key is an error. Any other token is free
// text, and so is every token when there is no facet: a list filtered by text alone finds a name with a colon
// in it. The second, at the end of the file, is the server's term form (internal/analytics/where.go), which
// the filter builder reads and writes: key:value, key:a,b, -key:value, key:prefix*, key:>=n.
import type { components } from '../api/schema';
import { lookup } from '../lib/lookup';

export interface Facet {
  key: string; // the word before the colon, and the hash query parameter: "model"
  label: string; // a noun, shown as given: lowercase in the client grammar's messages ("model"), sentence case for the filter builder ("Model")
  values?: string[]; // when set, the only values accepted, offered under the field
  words?: Record<string, string>; // each value's word, as a column shows it: offered and accepted in its place
  check?: (value: string) => string | undefined; // a message when the value is refused
}
export type Filters = Record<string, string>; // facet key to value, one value per key
export interface ParsedFilter { filters: Filters; free: string; errors: string[] }

const FILTER = /^([A-Za-z][A-Za-z0-9_]*):(.*)$/s;

// filterTokens splits text on spaces outside double quotes; the quotes stay in the token.
export function filterTokens(text: string): string[] {
  const out: string[] = [];
  let cur = '';
  let quoted = false;
  for (const ch of text) {
    if (ch === '"') quoted = !quoted;
    if (!quoted && /\s/.test(ch)) {
      if (cur) out.push(cur);
      cur = '';
    } else {
      cur += ch;
    }
  }
  if (cur) out.push(cur);
  return out;
}

function unquote(v: string): string {
  if (!v.startsWith('"')) return v;
  return v.length > 1 && v.endsWith('"') ? v.slice(1, -1) : v.slice(1);
}

// valueOf is the value a typed word stands for: a value as it is, or a word of facet f (any case, spaces or
// underscores; a word "A or B" takes either), else the text as typed.
function valueOf(f: Facet, typed: string): string {
  const norm = (s: string) => s.toLowerCase().replace(/_/g, ' ').trim();
  if (!f.words || f.values?.includes(typed)) return typed;
  const hit = Object.entries(f.words).find(([, w]) => norm(w) === norm(typed) || norm(w).split(' or ').includes(norm(typed)));
  return hit ? hit[0] : typed;
}

// refusal is why value cannot be facet's value, or undefined when it can. It names each value by its word.
function refusal(f: Facet, value: string): string | undefined {
  if (value === '') return `${f.label} needs a value.`;
  if (f.values?.length && !f.values.includes(value)) return `"${value}" is not a ${f.label}. Try: ${f.values.map((v) => lookup(f.words, v) ?? v).join(', ')}.`;
  return f.check?.(value);
}

export function parseFilter(text: string, facets: Facet[]): ParsedFilter {
  const filters: Filters = {};
  const free: string[] = [];
  const errors: string[] = [];
  for (const t of filterTokens(text)) {
    const m = facets.length ? FILTER.exec(t) : null;
    if (!m) {
      free.push(t);
      continue;
    }
    const f = facets.find((x) => x.key === m[1]);
    if (!f) {
      errors.push(`Unknown filter "${m[1]}".` + (facets.length ? ` Filters: ${facets.map((x) => x.key).join(', ')}.` : ''));
      continue;
    }
    const value = valueOf(f, unquote(m[2]));
    const why = refusal(f, value);
    if (why) errors.push(why);
    else filters[f.key] = value;
  }
  return { filters, free: free.join(' '), errors };
}

// formatFilter writes filters back as text, quoting a value with a space, then the free text.
export function formatFilter(filters: Filters, free = ''): string {
  const parts = Object.entries(filters)
    .filter(([, v]) => v !== '')
    .map(([k, v]) => (/\s/.test(v) ? `${k}:"${v}"` : `${k}:${v}`));
  if (free.trim()) parts.push(free.trim());
  return parts.join(' ');
}

// filtersFrom reads the facets' keys from a hash query, leaving out empty values.
export function filtersFrom(query: URLSearchParams, facets: Facet[]): Filters {
  const out: Filters = {};
  for (const f of facets) {
    const v = query.get(f.key);
    if (v) out[f.key] = v;
  }
  return out;
}

// filterHref is the link to path with filters in its hash query: "#/calls?model=small-1".
export function filterHref(path: string, filters: Filters): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(filters)) {
    if (v !== '') q.set(k, v);
  }
  const s = q.toString();
  return `#/${path}` + (s ? `?${s}` : '');
}

// The server's term form.

export type Filter = components['schemas']['Filter'];

const OP: Record<Filter['op'], string> = { eq: '', prefix: '', gt: '>', gte: '>=', lt: '<', lte: '<=' };
// The signs a comparison starts with, the two-character ones first, as where.go tests them.
const SIGNS: [string, Filter['op']][] = [['>=', 'gte'], ['<=', 'lte'], ['>', 'gt'], ['<', 'lt']];
const NUMBER = /^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)$/;

// quote writes a value as the parser (internal/analytics/where.go) reads it back: in double quotes when
// it is empty or holds a space, a comma or a quote, ends in * or starts with > or <, with \ and " escaped
// by a backslash inside them. Outside quotes a backslash is a plain character.
export function quote(v: string): string {
  return v === '' || /[\s,"]|^[<>]|\*$/.test(v) ? `"${v.replace(/[\\"]/g, '\\$&')}"` : v;
}

// termOf writes a filter as one term: "-status:ok", "cost:>0.01", "operation:support.*".
export function termOf(f: Filter): string {
  const star = f.op === 'prefix' ? '*' : '';
  return (f.negate ? '-' : '') + f.key + ':' + OP[f.op] + f.values.map((v) => quote(v) + star).join(',');
}

// isFilterNumber is the server's check of a number a filter compares with: 40 characters at most.
export function isFilterNumber(v: string): boolean {
  return v.length <= 40 && NUMBER.test(v);
}

// splitTerms cuts filter text into its terms as the server does: at spaces and tabs outside double quotes,
// where a backslash inside quotes takes the next character with it. Quotes and backslashes stay in the term.
// The server refuses a text with a quote left open; here the rest of the text is the last term, so a chip
// can show it as typed.
export function splitTerms(text: string): string[] {
  const out: string[] = [];
  let cur = '';
  let quoted = false;
  let escaped = false;
  for (const ch of text) {
    if (escaped) escaped = false;
    else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') quoted = !quoted;
    else if (!quoted && (ch === ' ' || ch === '\t')) {
      if (cur) out.push(cur);
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (cur) out.push(cur);
  return out;
}

interface Item { text: string; prefix: boolean; empty: boolean }

// splitItems cuts a term's value at its unquoted commas, as where.go's splitItems does. Inside quotes only
// \" and \\ are escapes; any other backslash is kept as written. An item that ends in an unquoted * is a
// prefix, without the star. undefined when a quote stays open.
function splitItems(value: string): Item[] | undefined {
  const out: Item[] = [];
  let cur = '';
  let quoted = false;
  let escaped = false;
  let written = false;
  let star = false;
  const flush = () => {
    out.push({ text: star ? cur.slice(0, -1) : cur, prefix: star, empty: !written });
    cur = '';
    written = false;
    star = false;
  };
  for (const ch of value) {
    if (escaped) {
      escaped = false;
      cur += ch === '"' || ch === '\\' ? ch : '\\' + ch;
      star = false;
    } else if (quoted && ch === '\\') {
      escaped = true;
    } else if (ch === '"') {
      quoted = !quoted;
      written = true;
      star = false;
    } else if (!quoted && ch === ',') {
      flush();
    } else {
      cur += ch;
      written = true;
      star = !quoted && ch === '*';
    }
  }
  if (quoted) return undefined;
  flush();
  return out;
}

// parseTerm reads one term as the server does, or answers undefined when it is no term. It resolves no alias
// and knows no key list: which keys exist, which are numbers and which take true or false is the server's.
export function parseTerm(token: string): Filter | undefined {
  const negate = token.startsWith('-');
  const body = negate ? token.slice(1) : token;
  const colon = body.indexOf(':');
  if (colon < 1) return undefined;
  const key = body.slice(0, colon);
  const value = body.slice(colon + 1);
  if (key.includes('"') || value === '') return undefined;
  const made = (op: Filter['op'], values: string[]): Filter => (negate ? { key, op, values, negate } : { key, op, values });
  for (const [sign, op] of SIGNS) {
    if (!value.startsWith(sign)) continue;
    const n = value.slice(sign.length);
    return isFilterNumber(n) ? made(op, [n]) : undefined;
  }
  const items = splitItems(value);
  if (!items || items.some((it) => it.empty)) return undefined;
  const prefixes = items.filter((it) => it.prefix).length;
  if (prefixes > 0 && prefixes < items.length) return undefined;
  return made(prefixes ? 'prefix' : 'eq', items.map((it) => it.text));
}

// closed is a term with the quote it left open closed. A backslash at its end would take the closing quote
// with it, so it is written as the backslash it is.
function closed(term: string): string {
  let quoted = false;
  let escaped = false;
  for (const ch of term) {
    if (escaped) escaped = false;
    else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') quoted = !quoted;
  }
  return quoted ? term + (escaped ? '\\"' : '"') : term;
}

// withTerm writes f into text: in place of the term at index at, else at the end. The other terms stay as
// typed, one space apart, but for a last term with a quote left open: it is closed before f goes after it,
// or f would be read as part of its value.
export function withTerm(text: string, f: Filter, at?: number): string {
  const terms = splitTerms(text);
  if (at !== undefined && at >= 0 && at < terms.length) {
    terms[at] = termOf(f);
  } else {
    if (terms.length) terms[terms.length - 1] = closed(terms[terms.length - 1]);
    terms.push(termOf(f));
  }
  return terms.join(' ');
}

// withoutTerm drops the term at index at.
export function withoutTerm(text: string, at: number): string {
  return splitTerms(text).filter((_, i) => i !== at).join(' ');
}
