// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a change of an object's settings changed, as a diff: each field that differs at its own place
// ("route › fake-b › weight") with its old line and its new one, and everything the change left alone in one
// closed fold. It is the kit's diff of settings: the history's peek draws a change with it, and any screen that
// shows what a save changed can. (screens/prompts/Diff.tsx is another thing: two texts side by side in an editor.)
// Styled by styles/changediff.css.
import type { ReactElement } from 'react';
import { howMany } from '../lib/changeSets';
import { specKey } from '../lib/objects';
import { valueLine } from '../lib/valueWords';
import { Section } from './form';
import { ValueRows } from './ValueRows';
import '../styles/changediff.css';

type Obj = Record<string, unknown>;

// FieldDiff is one field that differs. A side it does not have is left out: the change added the field, or
// removed it. Of a list of plain words, and of a text of several lines, each side holds only what differs.
export interface FieldDiff { path: string[]; before?: unknown; after?: unknown }

// Diff is the fields that differ, what is the same on both sides (undefined for nothing) and how many fields that is.
export interface Diff { fields: FieldDiff[]; same: unknown; unchanged: number }

const isObj = (v: unknown): v is Obj => v !== null && typeof v === 'object' && !Array.isArray(v);
const plain = (v: unknown) => v === null || typeof v !== 'object';
const equal = (a: unknown, b: unknown) => specKey(a) === specKey(b);

// NAMED are the keys that name an item of a list, the surest first: a variant's name, a vendor of a route.
const NAMED = ['name', 'id', 'key', 'vendor', 'model'];

// nameKey is the key whose value tells the items of both lists apart, if one does.
function nameKey(a: unknown[], b: unknown[]): string | undefined {
  return NAMED.find((k) => [a, b].every((l) => l.every((x) => isObj(x) && typeof x[k] === 'string') && new Set(l.map((x) => (x as Obj)[k])).size === l.length));
}

// ends is how many items two lists start with alike, and how many more they end with alike.
function ends(a: unknown[], b: unknown[]): [head: number, tail: number] {
  const short = Math.min(a.length, b.length);
  let head = 0;
  while (head < short && equal(a[head], b[head])) head += 1;
  let tail = 0;
  while (tail < short - head && equal(a[a.length - 1 - tail], b[b.length - 1 - tail])) tail += 1;
  return [head, tail];
}

// side is a field's one side, left out when it holds nothing.
const sides = (before: unknown, after: unknown) => ({ ...(before === undefined ? {} : { before }), ...(after === undefined ? {} : { after }) });
const some = <T,>(l: T[]): T[] | undefined => (l.length ? l : undefined);
const kept = (o: Obj): Obj | undefined => (Object.keys(o).length ? o : undefined);

// pairs compares two sides that hold parts by name: each part on both sides is compared, one on a single side is
// a field of its own. It answers the parts that are the same.
function pairs(a: Map<string, unknown>, b: Map<string, unknown>, path: string[], out: FieldDiff[]): Obj | undefined {
  const same: Obj = {};
  for (const k of new Set([...a.keys(), ...b.keys()])) {
    if (a.has(k) && b.has(k)) {
      const s = walk(a.get(k), b.get(k), [...path, k], out);
      if (s !== undefined) same[k] = s;
    } else out.push({ path: [...path, k], ...sides(a.get(k), b.get(k)) });
  }
  return kept(same);
}

function lists(a: unknown[], b: unknown[], path: string[], out: FieldDiff[]): unknown {
  if ([...a, ...b].every(plain)) {
    const [inA, inB] = [new Set(a), new Set(b)];
    const [stayA, stayB] = [a.filter((x) => inB.has(x)), b.filter((x) => inA.has(x))];
    // An order that changed, or a word that is there twice, needs the whole list to be read.
    if (!equal(stayA, stayB)) out.push({ path, before: a, after: b });
    else {
      out.push({ path, ...sides(some(a.filter((x) => !inB.has(x))), some(b.filter((x) => !inA.has(x)))) });
      return some(stayB);
    }
    return undefined;
  }
  const key = nameKey(a, b);
  if (key) {
    const named = (l: unknown[]) => new Map(l.map((x): [string, unknown] => [String((x as Obj)[key]), x]));
    const [ma, mb] = [named(a), named(b)];
    const same = pairs(ma, mb, path, out);
    const [orderA, orderB] = [[...ma.keys()].filter((k) => mb.has(k)), [...mb.keys()].filter((k) => ma.has(k))];
    if (!equal(orderA, orderB)) out.push({ path: [...path, 'order'], before: orderA, after: orderB });
    // What stayed is a list again, each part with its name as a value: a name is not a key of the settings.
    return same && Object.values(same);
  }
  const [head, tail] = ends(a, b);
  const middle = (l: unknown[]) => new Map(l.slice(head, l.length - tail).map((x, i): [string, unknown] => [String(head + i + 1), x]));
  const same = pairs(middle(a), middle(b), path, out);
  const alike = [...b.slice(0, head).map((x, i) => [i + 1, x]), ...Object.entries(same ?? {}), ...b.slice(b.length - tail).map((x, i) => [b.length - tail + i + 1, x])];
  return kept(Object.fromEntries(alike) as Obj);
}

function texts(a: string, b: string, path: string[], out: FieldDiff[]): unknown {
  const [la, lb] = [a.split('\n'), b.split('\n')];
  const [head, tail] = ends(la, lb);
  const middle = (l: string[]) => some(l.slice(head, l.length - tail))?.join('\n');
  out.push({ path, ...sides(middle(la), middle(lb)) });
  return some([...lb.slice(0, head), ...lb.slice(lb.length - tail)])?.join('\n');
}

// walk adds to out the fields that differ under path, and answers what is the same there.
function walk(a: unknown, b: unknown, path: string[], out: FieldDiff[]): unknown {
  if (equal(a, b)) return b;
  if (isObj(a) && isObj(b)) return pairs(new Map(Object.entries(a)), new Map(Object.entries(b)), path, out);
  if (Array.isArray(a) && Array.isArray(b)) return lists(a, b, path, out);
  if (typeof a === 'string' && typeof b === 'string' && a.includes('\n') && b.includes('\n')) return texts(a, b, path, out);
  out.push({ path, ...sides(a, b) });
  return undefined;
}

// leaves is how many fields a value holds: a list of plain words is one.
function leaves(v: unknown): number {
  if (v === undefined) return 0;
  const parts = Array.isArray(v) ? (v.every(plain) ? [] : v) : isObj(v) ? Object.values(v) : [];
  return parts.length ? parts.reduce((n: number, x) => n + leaves(x), 0) : 1;
}

export function diffOf(before: unknown, after: unknown): Diff {
  const fields: FieldDiff[] = [];
  const same = walk(before, after, [], fields);
  return { fields, same, unchanged: leaves(same) };
}

// Line is one side of a field: its mark, the side in a word for a screen reader, then the value as a person reads it.
function Line({ side, value }: { side: 'Before' | 'After'; value: unknown }): ReactElement {
  const Tag = side === 'Before' ? 'del' : 'ins';
  return (
    <Tag>
      <span className="cdiff-sign" aria-hidden="true">{side === 'Before' ? '−' : '+'}</span>
      <span className="sr">{side}: </span>
      {plain(value) || (Array.isArray(value) && value.every(plain)) ? <span className="cdiff-v">{valueLine(value, Infinity)}</span> : <ValueRows value={value} />}
    </Tag>
  );
}

// ChangeDiff draws the fields a change changed, and a closed fold of the ones it left alone.
export function ChangeDiff({ before, after }: { before: unknown; after: unknown }): ReactElement {
  const d = diffOf(before, after);
  return (
    <>
      <Section title="Changed fields">
        {d.fields.length === 0 ? <p className="cdiff-none">No field changed.</p> : (
          <dl className="cdiff">
            {d.fields.map((f) => (
              <div key={f.path.join('\n')} className="cdiff-f">
                <dt>{f.path.join(' › ')}</dt>
                <dd>
                  {'before' in f && <Line side="Before" value={f.before} />}
                  {'after' in f && <Line side="After" value={f.after} />}
                </dd>
              </div>
            ))}
          </dl>
        )}
      </Section>
      {d.unchanged > 0 && (
        <Section title="Unchanged" fold defaultOpen={false} foldNote={howMany(d.unchanged, 'field')}>
          <ValueRows value={d.same} />
        </Section>
      )}
    </>
  );
}
