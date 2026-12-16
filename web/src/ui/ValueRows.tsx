// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ValueRows draws a value a person reads in full, never as JSON: an object as rows of its keys (in mono) and
// values, a list as numbered rows, text as text, and a number, yes or no, or none in the words of valueLine. A
// nested object or list sits under its key, indented. Past MAX_DEPTH levels a value is one line of words.
import type { ReactElement } from 'react';
import { valueLine } from '../lib/valueWords';
import '../styles/valuerows.css';

const MAX_DEPTH = 4;

// rows says v at depth draws as rows: a list or object with something in it, no deeper than MAX_DEPTH.
const rows = (v: unknown, depth: number): boolean =>
  v !== null && typeof v === 'object' && depth < MAX_DEPTH && Object.keys(v as object).length > 0;

function Value({ v, depth }: { v: unknown; depth: number }): ReactElement {
  if (rows(v, depth)) {
    const list = Array.isArray(v);
    const entries: [string, unknown][] = list ? v.map((x, i) => [String(i + 1), x]) : Object.entries(v as object);
    return (
      <dl className={list ? 'vr vr-list' : 'vr'}>
        {entries.map(([k, x]) => (
          <div key={k} className={rows(x, depth + 1) ? 'vr-row vr-nest' : 'vr-row'}>
            <dt className={list ? undefined : 'mono'}>{k}</dt>
            <dd><Value v={x} depth={depth + 1} /></dd>
          </div>
        ))}
      </dl>
    );
  }
  return <span className="vr-text">{valueLine(v, Infinity)}</span>;
}

export function ValueRows({ value }: { value: unknown }): ReactElement {
  return <div className="vrows"><Value v={value} depth={0} /></div>;
}
