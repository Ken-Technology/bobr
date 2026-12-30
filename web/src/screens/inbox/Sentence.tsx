// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Sentence draws an inbox sentence (an item's title, or one of its lines) the way the app draws names: each name
// the item carries (its subject, what it touches, its model, new model, vendor and vendor id) is a link where its
// kind has a page, in the text face as a name is (a model's too); only an id is in the code font, a run's and a
// vendor's own id for a model; and each date the server writes (YYYY-MM-DD) reads "Jan 16, 2027". The sentence
// comes from the server, so only the item's own fields say what is a name: any other word stays a word.
import { Fragment, type ReactElement } from 'react';
import { dateShort } from '../../lib/format';
import { endOf, whole } from '../../ui/ChangeLine';
import { type EntityKind, EntityLink } from '../../ui/EntityLink';
import type { InboxItem } from './types';

// LINKS are the kinds an item names that have a page of their own.
export const LINKS: Partial<Record<string, EntityKind>> = {
  operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', budget: 'budget', alert: 'alert', judge: 'judge', eval_run: 'run',
};

// TOKEN is a run that may be a name or a date: it starts and ends with a letter or a digit and holds the marks a
// name holds inside (support.reply, fake-a/nimbus-2, small-1-1214, 2027-01-16).
const TOKEN = /[A-Za-z0-9](?:[\w.:/@+-]*[A-Za-z0-9])?/g;
const DATE = /^\d{4}-\d{2}-\d{2}$/;

// dayWords is a YYYY-MM-DD date as a person reads it: "Jan 16, 2027". Noon keeps it on its day in every zone.
export const dayWords = (ymd: string): string => `${dateShort(`${ymd}T12:00:00`)}, ${ymd.slice(0, 4)}`;

// sentenceParts splits a sentence into its words and the runs that may be names or dates, in order.
export function sentenceParts(text: string): { text: string; token: boolean }[] {
  const out: { text: string; token: boolean }[] = [];
  let at = 0;
  for (const m of text.matchAll(TOKEN)) {
    const start = m.index ?? 0;
    if (start > at) out.push({ text: text.slice(at, start), token: false });
    out.push({ text: m[0], token: true });
    at = start + m[0].length;
  }
  if (at < text.length) out.push({ text: text.slice(at), token: false });
  return out;
}

// sentenceText is a sentence's words as Sentence draws them: the same words, each date written out.
export const sentenceText = (text: string): string =>
  sentenceParts(text).map((p) => (p.token && DATE.test(p.text) ? dayWords(p.text) : p.text)).join('');

// namesOf is each name an item carries, with its kind. The project's settings are no name: "this project" stays
// a word.
export function namesOf(item: InboxItem): Map<string, string> {
  const names = new Map<string, string>();
  const put = (name: string | null | undefined, kind: string) => {
    if (name && kind !== 'settings' && !names.has(name)) names.set(name, kind);
  };
  put(item.subject?.name, item.subject?.kind ?? '');
  for (const t of item.touches ?? []) put(t.name, t.kind);
  put(item.model, 'model');
  put(item.new_model, 'model');
  // An eval gate's id ends with its candidate, "eval_gate:<run>:model:<model>": the model its sentence names.
  const gate = `eval_gate:${item.subject?.name ?? ''}:model:`;
  if (item.kind === 'eval_gate' && item.id.startsWith(gate)) put(item.id.slice(gate.length), 'model');
  put(item.vendor, 'vendor');
  put(item.vendor_model, 'vendor_model');
  return names;
}

// A link or an id is one piece with the mark that ends it (the kit's nm-whole): a hyphen is a place a line may break,
// and a phone read "large-" over "1". The piece goes to the next line whole, and the words after it give the mark up.
export function Sentence({ text, item }: { text: string; item: InboxItem }): ReactElement {
  const names = namesOf(item);
  const parts = sentenceParts(text);
  // piece is what a part draws as one piece: a link, an id in the code font, or nothing for a word or a date.
  const piece = (p: { text: string; token: boolean } | undefined): ReactElement | undefined => {
    const kind = p?.token && !DATE.test(p.text) ? names.get(p.text) : undefined;
    if (!p || kind === undefined) return undefined;
    const to = LINKS[kind];
    // A name is a plain link where its kind has a page, and plain words where it has none. A model's name is a
    // name, in the text face. Only an id is in the code font: a run's (EntityLink sets it) and a vendor's own id
    // for a model.
    if (to) return <EntityLink kind={to} name={p.text} preview={false} />;
    return kind === 'vendor_model' ? <span className="mono">{p.text}</span> : undefined;
  };
  return (
    <>
      {parts.map((p, i) => {
        if (p.token && DATE.test(p.text)) return <Fragment key={i}>{dayWords(p.text)}</Fragment>;
        const name = piece(p);
        const after = parts[i + 1];
        if (name) return whole(name, after && !after.token ? endOf(after.text) : '', i);
        // The words after a piece start after the mark the piece took.
        return <Fragment key={i}>{!p.token && piece(parts[i - 1]) ? p.text.slice(endOf(p.text).length) : p.text}</Fragment>;
      })}
    </>
  );
}
