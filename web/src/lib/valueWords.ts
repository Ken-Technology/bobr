// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A value a person reads, in words on one line: never as JSON. ValueRows (ui/ValueRows.tsx) draws one in full.
import { count } from './format';

function words(v: unknown, top: boolean): string {
  if (v === null || v === undefined) return 'none';
  if (typeof v === 'string') return v;
  if (typeof v === 'number') return Number.isInteger(v) ? count(v) : String(v);
  if (typeof v === 'boolean') return v ? 'yes' : 'no';
  if (typeof v !== 'object') return String(v);
  const parts = Array.isArray(v)
    ? v.map((x) => words(x, false))
    : Object.entries(v as Record<string, unknown>).map(([k, x]) => `${k}: ${words(x, false)}`);
  if (!parts.length) return 'none';
  const s = parts.join(Array.isArray(v) ? ', ' : '; ');
  return top ? s : `(${s})`;
}

// valueLine is v on one line: a string as it is, a number through count (a fraction as it is), yes or no, none
// for null and for an empty list or object, a list joined by ", ", an object as "key: value" pairs joined by
// "; ", a nested list or object in parentheses; cut at max characters, the last three of them "...".
export function valueLine(v: unknown, max = 200): string {
  const s = words(v, true);
  if (s.length <= max) return s;
  let end = Math.max(0, max - 3);
  if (end > 0 && /[\uD800-\uDBFF]/.test(s.charAt(end - 1))) end--; // never half of an emoji
  return s.slice(0, end) + '...';
}
