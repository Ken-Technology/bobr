// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The filter grammar the spend, registry and calls screens share. The text is tokens separated by
// spaces. key:value, where key is a facet's key, is a filter; a value in double quotes may hold
// spaces. A word before a colon that is no facet's key is an error. Any other token is free text, and so is
// every token when there is no facet: a list filtered by text alone finds a name with a colon in it.

export interface Facet {
  key: string; // the word before the colon, and the hash query parameter: "model"
  label: string; // a lowercase noun for messages: "model"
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
  if (f.values?.length && !f.values.includes(value)) return `"${value}" is not a ${f.label}. Try: ${f.values.map((v) => f.words?.[v] ?? v).join(', ')}.`;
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
