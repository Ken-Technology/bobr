// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The fields a change changed, as the history's peek draws them: each field at its own place
// ("route › fake-b › weight"), then what happened to it, a line a value. A value that changed is one line, its old
// value first and quiet, then its new one ("0.64 → 0.8"). A field the change added is marked "+" and one it removed
// "−", and a field that holds fields is a line for each of them, every line with its own mark: one mark over a box
// of lines says nothing about the second line. Which fields differ, and what stayed, is the kit's to say (diffOf in
// ui/ChangeDiff.tsx); this file only draws them. Everything the change left alone is one closed fold under it.
import type { ReactElement } from 'react';
import { howMany } from '../../lib/changeSets';
import { valueLine } from '../../lib/valueWords';
import { diffOf, type FieldDiff } from '../../ui/ChangeDiff';
import { Section } from '../../ui/form';
import { ValueRows } from '../../ui/ValueRows';

// DiffLine is one line of a field. With no mark it holds both sides: the value changed. "+" holds what was added
// (after) and "−" what was removed (before). key is the line's place under the field, empty for the field itself.
export interface DiffLine { mark: '' | '+' | '−'; key: string[]; before?: unknown; after?: unknown }

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => v !== null && typeof v === 'object' && !Array.isArray(v);
const plain = (v: unknown) => v === null || typeof v !== 'object';
const words = (v: unknown): v is unknown[] => Array.isArray(v) && v.every(plain);
// short is a value one line holds beside another: a word, a number, a list of plain words. Not a text of several
// lines, and not a value that holds fields.
const short = (v: unknown) => (plain(v) && !(typeof v === 'string' && v.includes('\n'))) || words(v);
// apart: two lists of plain words that share none. The kit hands a list's two sides as the words it lost and the
// ones it gained, which are not an old value and a new one.
const apart = (a: unknown, b: unknown) => words(a) && words(b) && !a.some((x) => b.includes(x));

// leaves is a value as the lines it takes: a field for each field it holds, down to plain values and lists of plain
// words. A part of a list is named by its place in it, counted from 1.
function leaves(v: unknown, key: string[]): { key: string[]; value: unknown }[] {
  if (isObj(v) && Object.keys(v).length) return Object.entries(v).flatMap(([k, x]) => leaves(x, [...key, k]));
  if (Array.isArray(v) && v.length && !words(v)) return v.flatMap((x, i) => leaves(x, [...key, String(i + 1)]));
  return [{ key, value: v }];
}

// fieldLines are the lines of one field that differs.
export function fieldLines(f: FieldDiff): DiffLine[] {
  const had = 'before' in f;
  const has = 'after' in f;
  if (had && has && short(f.before) && short(f.after) && !apart(f.before, f.after)) return [{ mark: '', key: [], before: f.before, after: f.after }];
  return [
    ...(had ? leaves(f.before, []).map(({ key, value }): DiffLine => ({ mark: '−', key, before: value })) : []),
    ...(has ? leaves(f.after, []).map(({ key, value }): DiffLine => ({ mark: '+', key, after: value })) : []),
  ];
}

const text = (v: unknown) => valueLine(v, Infinity);

// Line draws one line. The sides are named in a word for a screen reader; the mark and the arrow are for the eye.
function Line({ l }: { l: DiffLine }): ReactElement {
  if (l.mark === '') {
    return (
      <div className="hs-diff-l">
        <span className="hs-diff-v hs-diff-both">
          <del><span className="sr">Before: </span>{text(l.before)}</del>
          <span className="hs-diff-to" aria-hidden="true"> → </span>
          <ins><span className="sr">After: </span>{text(l.after)}</ins>
        </span>
      </div>
    );
  }
  const added = l.mark === '+';
  const Tag = added ? 'ins' : 'del';
  const said = <span className="sr">{added ? 'Added: ' : 'Removed: '}</span>;
  const keyed = l.key.length > 0;
  return (
    <Tag className="hs-diff-l">
      <span className="hs-diff-m" aria-hidden="true">{l.mark}</span>
      {keyed && <span className="hs-diff-k">{said}{l.key.join(' › ')}</span>}
      <span className={keyed ? 'hs-diff-v' : 'hs-diff-v hs-diff-wide'}>{!keyed && said}{text(added ? l.after : l.before)}</span>
    </Tag>
  );
}

// ChangedFields draws the fields a change changed, and a closed fold of the ones it left alone.
export function ChangedFields({ before, after }: { before: unknown; after: unknown }): ReactElement {
  const d = diffOf(before, after);
  return (
    <>
      <Section title="Changed fields">
        {d.fields.length === 0 ? <p className="hs-muted">No field changed.</p> : (
          <dl className="hs-diff">
            {d.fields.map((f) => (
              <div key={f.path.join('\n')} className="hs-diff-f">
                <dt>{f.path.join(' › ')}</dt>
                <dd>{fieldLines(f).map((l, i) => <Line key={i} l={l} />)}</dd>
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
