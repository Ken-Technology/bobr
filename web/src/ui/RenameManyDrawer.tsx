// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RenameManyDrawer renames many objects of one kind at once: one find and replace over their names, and a prefix
// and a suffix to add, with a table of each name now and its new one, and why a new name cannot be used beside its
// row. Review changes waits until every new name can be used; its review is the server's dry run of every rename
// (POST /admin/v1/renames), and Apply writes them all as one change set, undone in one step.
import { type ReactElement, useState } from 'react';
import type { ObjectKind } from '../api/types';
import { type BulkResult, howMany } from '../lib/changeSets';
import { useObjects } from '../lib/objects';
import { describeRename, KEEPS_ANSWERING, sendRenames } from '../lib/rename';
import { INVALID_NAME, type NameEdit, renameRows } from '../lib/renameMany';
import { BulkDrawer } from './BulkDrawer';
import { ChangeLine } from './ChangeLine';
import { Field } from './kit';
import '../styles/rename.css';

// The kinds Analytics groups calls by: past calls stay under the old names until their window passes.
const IN_ANALYTICS = new Set(['operation', 'model', 'group', 'vendor']);
const RULE = 'A name is 1 to 128 characters of a-z, 0-9, dots, dashes and underscores, starting with a letter or a digit.';
const NO_EDIT: NameEdit = { find: '', replace: '', prefix: '', suffix: '' };

// notes say what renaming many of kind does, and what keeps working after it.
function notes(kind: string): string[] {
  const out = ['Everything that names them changes to the new names in the same step; the review lists each one.'];
  if (KEEPS_ANSWERING.has(kind)) out.push('Callers that still use an old name keep working: bobr sends them to the new one.');
  if (IN_ANALYTICS.has(kind)) out.push('Past calls stay under the old names in Analytics until the window passes.');
  return out;
}

export function RenameManyDrawer({ kind, names, onClose, onRenamed }: {
  kind: ObjectKind; names: string[]; onClose(): void; onRenamed(res: BulkResult): void;
}): ReactElement {
  const [edit, setEdit] = useState<NameEdit>(NO_EDIT);
  const live = useObjects(kind);
  // Until something is typed, each row shows its name as it is, with nothing marked.
  const blank = !edit.find && !edit.prefix && !edit.suffix;
  const rows = blank ? names.map((from) => ({ from, to: from, problem: undefined })) : renameRows(kind, names, edit, live.data ?? []);
  const bad = rows.filter((r) => r.problem).length;
  const problem = blank ? 'Type what to find, or a prefix or a suffix.' : bad ? `${howMany(bad, 'new name')} cannot be used: see the list.` : undefined;
  const field = (k: keyof NameEdit, label: string, autoFocus = false) => (
    <Field label={label}>
      <input className="input mono" value={edit[k]} autoFocus={autoFocus} autoComplete="off" autoCapitalize="off" spellCheck={false}
        onChange={(e) => setEdit({ ...edit, [k]: e.target.value })} />
    </Field>
  );
  return (
    <BulkDrawer
      title="Rename"
      noun={howMany(names.length, kind.replace(/_/g, ' '))}
      problem={problem}
      send={sendRenames(kind, rows.map(({ from, to }) => ({ from, to })))}
      describe={describeRename}
      onClose={onClose}
      onApplied={onRenamed}
    >
      <div className="rn-pair">{field('find', 'Find', true)}{field('replace', 'Replace with')}</div>
      <div className="rn-pair">{field('prefix', 'Add a prefix')}{field('suffix', 'Add a suffix')}</div>
      <table className="rn-many" aria-label="New names">
        <thead><tr><th scope="col">Now</th><th scope="col">New name</th><th scope="col" aria-label="Problem" /></tr></thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.from} className={r.problem ? 'bad' : undefined}>
              <td className="mono">{r.from}</td>
              <td className="mono">{r.to}</td>
              <td>{r.problem && <ChangeLine text={r.problem} />}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {rows.some((r) => r.problem === INVALID_NAME) && <p className="rn-rule">{RULE}</p>}
      <ul className="rn-notes" aria-label="What renaming does">
        {notes(kind).map((n) => <li key={n}><ChangeLine text={n} /></li>)}
      </ul>
    </BulkDrawer>
  );
}
