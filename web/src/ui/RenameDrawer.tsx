// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RenameDrawer renames one object. Its review is the rename's own dry run: the object under its new name,
// then every object that named it, rewritten. One button applies it, as one change set when more than
// one object changes. renameAction puts the same drawer in a list's bulk bar for one picked row, and
// RenameManyDrawer for more.
import { type ReactElement, useState } from 'react';
import type { ObjectKind } from '../api/types';
import { type BulkResult, howMany } from '../lib/changeSets';
import { code } from '../lib/describeChange';
import { NAME } from '../lib/objects';
import { describeRename, KEEPS_ANSWERING, type RenameTarget, sendRename } from '../lib/rename';
import type { ListAction } from './BulkBar';
import { BulkDrawer } from './BulkDrawer';
import { ChangeLine } from './ChangeLine';
import { Field } from './kit';
import { RenameManyDrawer } from './RenameManyDrawer';
import '../styles/rename.css';

// The kinds Analytics groups calls by: past calls stay under the old name until their window passes.
const IN_ANALYTICS = new Set(['operation', 'model', 'group', 'vendor', 'key']);
// The kinds held to the name rule here, as the server holds them. A prompt's name may hold '/', and a
// dataset's rule is its own, so for those the dry run is the check.
const NAME_RULE = new Set(['operation', 'model', 'group', 'vendor', 'budget', 'alert', 'rate_limit', 'suite', 'judge', 'key']);
// A key's and a dataset's rename is undone by renaming it back: a change set's undo does not revert them.
const BACK_BY_HAND = new Set(['key', 'dataset']);

const word = (kind: string) => kind.replace(/_/g, ' ');

function problem(t: RenameTarget, to: string): string | undefined {
  if (!to) return 'Type the new name.';
  if (to === t.name) return 'Type a name other than the one it has.';
  if (NAME_RULE.has(t.kind) && !NAME.test(to)) return 'A name is 1 to 128 characters of a-z, 0-9, dots, dashes and underscores, starting with a letter or a digit.';
  return undefined;
}

// notes say what a rename of t does, and what keeps working after it.
function notes(t: RenameTarget): string[] {
  const old = code(t.name);
  const out = [`Everything that names ${old} changes to the new name in the same step; the review lists each one.`];
  if (KEEPS_ANSWERING.has(t.kind)) out.push(`Callers that still use ${old} keep working: bobr sends them to the new name.`);
  if (t.kind === 'key') out.push('The key keeps its secret, so apps that use it keep working.');
  if (IN_ANALYTICS.has(t.kind)) out.push(`Past calls stay under ${old} in Analytics until the window passes.`);
  return out;
}

export function RenameDrawer({ target, onClose, onRenamed }: {
  target: RenameTarget; onClose(): void; onRenamed(to: string, res: BulkResult): void;
}): ReactElement {
  const [value, setValue] = useState(target.name);
  const to = value.trim();
  return (
    <BulkDrawer
      title="Rename"
      noun={`${word(target.kind)} ${target.name}`}
      problem={problem(target, to)}
      send={sendRename(target, to)}
      describe={describeRename}
      footnote={BACK_BY_HAND.has(target.kind) ? 'One entry in history. Rename it back to undo it.' : undefined}
      onClose={onClose}
      onApplied={(res) => onRenamed(to, res)}
    >
      <Field label="New name">
        <input className="input mono" value={value} autoFocus autoComplete="off" autoCapitalize="off" spellCheck={false}
          onChange={(e) => setValue(e.target.value)} />
      </Field>
      <ul className="rn-notes" aria-label="What renaming does">
        {notes(target).map((n) => <li key={n}><ChangeLine text={n} /></li>)}
      </ul>
    </BulkDrawer>
  );
}

// renameAction is a list's Rename: the drawer on one picked row, and with more, RenameManyDrawer on all of them, as one
// change set. oneAtATime keeps it to one row: a key and a dataset rename on routes of their own, and are undone by
// renaming back. The bar's banner says what was renamed; onRenamed lets the list follow one row's new name.
export function renameAction<T>(o: { target(t: T): RenameTarget; onRenamed?(to: string): void; oneAtATime?: boolean }): ListAction<T> {
  return {
    key: 'rename',
    label: 'Rename',
    why: (picked) => (picked.length === 1 || (picked.length > 1 && !o.oneAtATime) ? undefined : 'Rename one at a time'),
    Drawer: ({ picked, onClose, onApplied }) => {
      if (picked.length === 0 || (picked.length > 1 && o.oneAtATime)) return null;
      if (picked.length > 1) {
        // Only registry objects rename many at once: a key's and a dataset's list passes oneAtATime.
        const targets = picked.map((t) => o.target(t)) as { kind: ObjectKind; name: string }[];
        const kind = targets[0].kind;
        return (
          <RenameManyDrawer kind={kind} names={targets.map((t) => t.name)} onClose={onClose}
            onRenamed={(res) => onApplied(res, `Renamed ${howMany(targets.length, word(kind))}.`)} />
        );
      }
      const t = o.target(picked[0]);
      return (
        <RenameDrawer target={t} onClose={onClose}
          onRenamed={(to, res) => {
            onApplied(res, `Renamed ${word(t.kind)} ${code(t.name)} to ${code(to)}.`);
            o.onRenamed?.(to);
          }} />
      );
    },
  };
}
