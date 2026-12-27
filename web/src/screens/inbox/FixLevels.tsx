// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fix levels: an inbox item about a setting whose model does not take its thinking level. The dialog reads
// the mismatches, lists each with the nearest level the model takes, and writes that level where it lives; for a
// model with no thinking control it writes none.
// Which level is nearest is the mismatches route's to say: the dialog writes nearest as it is. This file takes
// only types from ./actions, which imports it: a value import would make the two a load cycle.
import { type ReactNode, useState } from 'react';
import type { components } from '../../api/schema';
import { getObject, headerProblem, writeObject } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { Dialog } from '../../ui/form';
import { Button, ErrorState } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { useBehalf } from '../../ui/ObjectEditor';
import type { ActionProps } from './actions';
import { andList, type InboxItem } from './types';

export type ThinkingMismatch = components['schemas']['ThinkingMismatch'];
type Settings = Record<string, unknown>;

// rowsFor is the mismatches an item is about: its subject's kind and name, its model, and the level its id
// ends with (thinking_level:<operation>:<model>:<level>, thinking_level:override/<override>:<model>:<level>).
export function rowsFor(item: InboxItem, all: ThinkingMismatch[]): ThinkingMismatch[] {
  const level = item.id.split(':').pop();
  return all.filter((m) => m.kind === item.subject.kind && m.name === item.subject.name && m.model === item.model && m.level === level);
}

// withLevel is a copy of spec with level as the thinking of its settings, or of the named variant's.
export function withLevel(spec: unknown, kind: 'operation' | 'override', variant: string, level: string): unknown {
  const out = structuredClone(spec ?? {}) as { settings?: Settings; variants?: { name: string; settings?: Settings }[] };
  if (kind === 'operation' && variant) {
    const v = out.variants?.find((x) => x.name === variant);
    if (!v) throw new Error(`no variant ${variant}`);
    v.settings = { ...v.settings, thinking: level };
  } else {
    out.settings = { ...out.settings, thinking: level };
  }
  return out;
}

// failed.error is what the write threw, for a dialog that reads it (the server asking on whose behalf).
export interface Written { written: string[]; failed?: { name: string; message: string; error?: unknown } }

// levelFor is the level Fix levels writes for a row: the nearest level the model takes, else none, which is what
// calls get on a model with no thinking control (the server takes it there: thinking.Mismatches skips it) or with
// none as its only level (no level rounds to none).
export const levelFor = (m: ThinkingMismatch): string => m.nearest || (m.levels.every((l) => l === 'none') ? 'none' : '');

// writeLevels writes each row's level (levelFor), one write per object (an operation's own row and its variants'
// together), in turn, each on the object as it is now. A write the server answers "no change" counts as
// written. It stops at the first error: the objects written before it stay written. onBehalfOf is the person or issue
// a change key writes for.
export async function writeLevels(rows: ThinkingMismatch[], note: string, onBehalfOf?: string): Promise<Written> {
  const objects = new Map<string, ThinkingMismatch[]>();
  for (const m of rows.filter((r) => levelFor(r))) {
    const key = `${m.kind}/${m.name}`;
    objects.set(key, [...(objects.get(key) ?? []), m]);
  }
  const written: string[] = [];
  for (const [first, ...rest] of objects.values()) {
    const { kind, name } = first;
    try {
      const o = await getObject(kind, name);
      const spec = [first, ...rest].reduce<unknown>((s, m) => withLevel(s, kind, m.variant, levelFor(m)), o.spec);
      await writeObject(kind, name, spec, { expectedVersion: o.version, reason: note || undefined, onBehalfOf });
    } catch (e) {
      return { written, failed: { name, message: e instanceof Error ? e.message : 'Something went wrong.', error: e } };
    }
    written.push(name);
  }
  return { written };
}

// A sentence is words and names; a name is drawn in mono.
type Part = string | { name: string };

export const plain = (parts: Part[]): string => parts.map((p) => (typeof p === 'string' ? p : p.name)).join('');

function Words({ parts }: { parts: Part[] }) {
  return <>{parts.map((p, i) => (typeof p === 'string' ? p : <span key={i} className="mono">{p.name}</span>))}</>;
}

const names = (list: string[]): Part[] => list.flatMap((n, i) => [...(i ? [i === list.length - 1 ? ' and ' : ', '] : []), { name: n }]);

// rowParts is one row's line: "support.reply, variant b: thinking max -> high", with where the level goes when
// the setting takes it from elsewhere now, and, for a model with no thinking control, that its calls get none anyway.
export function rowParts(m: ThinkingMismatch): Part[] {
  const who: Part[] = m.variant ? [{ name: m.name }, ', variant ', { name: m.variant }] : [{ name: m.name }];
  const place = m.variant ? 'variant' : m.kind;
  const elsewhere = !m.own_level || (m.variant !== '' && m.level_from !== `variant ${m.variant}`);
  const none: Part[] = m.levels.length === 0 ? ['. ', { name: m.model }, ' has no thinking control, so its calls get no thinking either way.'] : [];
  return [...who, `: thinking ${m.level} -> ${levelFor(m)}`,
    elsewhere ? ` (set on the ${place}, in place of the level it takes from ${m.level_from})` : '', ...none];
}

// problemParts says what a write that failed left: the message alone, or which objects were written first.
export function problemParts({ written, failed }: Written): Part[] {
  if (!failed) return [];
  if (!written.length) return [failed.message];
  return ['Fixed ', ...names(written), '. ', { name: failed.name }, ` was not changed: ${failed.message}`];
}

function FixDialog({ item, notify, done, onClose }: ActionProps & { onClose(): void }) {
  const read = useApi<{ mismatches: ThinkingMismatch[] }>('/admin/v1/thinking/mismatches');
  const [note, setNote] = useState('');
  const [noteError, setNoteError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Written>();
  const behalf = useBehalf();
  const rows = read.data ? rowsFor(item, read.data.mismatches) : [];
  const writable = rows.filter((m) => levelFor(m));
  const close = () => {
    onClose();
    if (problem?.written.length) done();
  };

  const fix = async () => {
    if (busy || !writable.length) return;
    const reason = note.trim();
    const bad = reason ? headerProblem(reason) : undefined;
    setNoteError(bad);
    if (bad || !behalf.check()) return;
    setBusy(true);
    setProblem(undefined);
    const res = await writeLevels(writable, reason, behalf.value);
    setBusy(false);
    // The dialog stays open on an error: done would hide the row, and the dialog with it. When it closes after
    // some objects were written, the list reads again (close).
    if (res.failed) {
      if (!behalf.failed(res.failed.error)) setProblem(res);
      return;
    }
    onClose();
    const levels = writable.length > 1 ? 'levels' : 'level';
    notify(`Fixed the thinking ${levels} of ${andList(res.written)}.`);
    done();
  };

  let body: ReactNode;
  if (read.error && !read.data) body = <ErrorState error={read.error} onRetry={read.reload} />;
  else if (!read.data) body = <p className="dlg-text" aria-busy="true">Reading the thinking levels...</p>;
  else if (!rows.length) body = <p className="dlg-text">Nothing to fix: this setting and its model match now.</p>;
  else {
    body = (
      <>
        <ul className="dlg-text ib-fix-rows">{rows.map((m) => <li key={m.variant}><Words parts={rowParts(m)} /></li>)}</ul>
        <NoteField value={note} onChange={setNote} error={noteError} onEnter={() => void fix()} />
        {behalf.field}
        {problem && <div className="dlg-err" role="alert"><Words parts={problemParts(problem)} /></div>}
      </>
    );
  }
  const actions = read.data && !rows.length
    ? <Button onClick={close}>Close</Button>
    : (
      <>
        <Button onClick={close}>Cancel</Button>
        <Button variant="primary" disabled={!writable.length} held={busy} onClick={() => void fix()}>Fix levels</Button>
      </>
    );
  return (
    <Dialog title="Fix thinking levels" className="ib-fix" onClose={close} aria-busy={busy || undefined} actions={actions}>
      {body}
    </Dialog>
  );
}

// FixLevelsAction is the Fix levels button and its dialog, for a person with the change role.
export function FixLevelsAction(p: ActionProps): ReactNode {
  const [open, setOpen] = useState(false);
  if (!p.canChange) return null;
  return (
    <>
      <Button size="sm" variant={p.item.actions[0] === 'fix_levels' && !p.outline ? 'primary' : 'outline'} onClick={() => setOpen(true)}>Fix levels</Button>
      {open && <FixDialog {...p} onClose={() => setOpen(false)} />}
    </>
  );
}
