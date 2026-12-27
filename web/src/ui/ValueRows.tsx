// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ValueRows draws a value a person reads in full, never as JSON: an object as rows of its keys (in mono) and
// values, a list as numbered rows, text as text, and a number, yes or no, or none in the words of valueLine. A
// nested object or list sits under its key, indented. Past MAX_DEPTH levels (or maxDepth) a value is one line of words. The key
// column is as wide as its longest key and never wider than 220px: a longer key wraps, and so does a long value, so
// neither pushes the other out of view. KeyValues is the flat table of a step's attributes, ruled between rows.
import { Fragment, type HTMLAttributes, type ReactElement, type ReactNode } from 'react';
import { valueLine } from '../lib/valueWords';
import '../styles/valuerows.css';

const MAX_DEPTH = 4;

// rows says v at depth draws as rows: a list or object with something in it, no deeper than max.
const rows = (v: unknown, depth: number, max: number): boolean =>
  v !== null && typeof v === 'object' && depth < max && Object.keys(v as object).length > 0;

function Value({ v, depth, max }: { v: unknown; depth: number; max: number }): ReactElement {
  if (rows(v, depth, max)) {
    const list = Array.isArray(v);
    const entries: [string, unknown][] = list ? v.map((x, i) => [String(i + 1), x]) : Object.entries(v as object);
    return (
      <dl className={list ? 'vr vr-list' : 'vr'}>
        {entries.map(([k, x]) => (
          <div key={k} className={rows(x, depth + 1, max) ? 'vr-row vr-nest' : 'vr-row'}>
            <dt className={list ? undefined : 'mono'}>{k}</dt>
            <dd><Value v={x} depth={depth + 1} max={max} /></dd>
          </div>
        ))}
      </dl>
    );
  }
  return <span className="vr-text">{valueLine(v, Infinity)}</span>;
}

// maxDepth is how many levels draw as rows (4 by default); a message's tool calls ask for more, since their
// arguments sit four levels down.
export function ValueRows({ value, maxDepth = MAX_DEPTH }: { value: unknown; maxDepth?: number }): ReactElement {
  return <div className="vrows"><Value v={value} depth={0} max={maxDepth} /></div>;
}

// KeyValues is a flat table of keys and values a screen already has as pairs (a span's attributes, a step's
// facts): each key in the code font at the left, at most 220px wide, its value beside it, a hairline between
// rows. A long key and a long value both wrap. A value is a node, so a link or a chip may stand in it; an object
// goes to ValueRows. plain sets the keys in the text font, for labels a person wrote ("Started", "Model"). Two
// rows may have the same key (a tag sent twice): each is drawn, as a row is told by its place and its key.
export function KeyValues({ rows, plain, className, ...rest }: { rows: [key: string, value: ReactNode][]; plain?: boolean } & HTMLAttributes<HTMLDListElement>): ReactElement {
  return (
    <dl {...rest} className={['kv', plain && 'plain', className].filter(Boolean).join(' ')}>
      {rows.map(([k, v], i) => <Fragment key={`${i} ${k}`}><dt>{k}</dt><dd>{v}</dd></Fragment>)}
    </dl>
  );
}
