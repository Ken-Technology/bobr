// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Suites tab's bulk actions: set how many times each case runs and the spend cap on many suites at once, rename
// one, delete many.
// Each drawer reviews the server's dry run of the change set before one button applies it.
import { type ReactElement, useState } from 'react';
import type { ApiObject, Change } from '../../api/types';
import { deleteWrite, howMany, patchWrite, sendWrites } from '../../lib/changeSets';
import { andList, code, describeChange } from '../../lib/describeChange';
import { count, money } from '../../lib/format';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { NumberField, Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import type { SuiteSpec } from './evals';
import './suites-bulk.css';

export type CapMode = 'leave' | 'project' | 'set';
export interface SuiteEdit { repeats: number | null; capMode: CapMode; capUsd: number | null }

const NO_EDIT: SuiteEdit = { repeats: null, capMode: 'leave', capUsd: null };
const MAX_REPEATS = 10;
const MAX_CAP = 1_000_000; // core.MaxCapUSD
const SHOWN = 12; // the drawers name this many suites, then "and N more"

// suitePatch is the merge patch each suite gets: only the fields set. cap_usd null removes the suite's own cap,
// so its runs take the project's tests.run_cap_usd again.
export function suitePatch(e: SuiteEdit): Record<string, unknown> {
  const p: Record<string, unknown> = {};
  if (e.repeats !== null) p.repeats = e.repeats;
  if (e.capMode === 'project') p.cap_usd = null;
  if (e.capMode === 'set' && e.capUsd !== null) p.cap_usd = e.capUsd;
  return p;
}

// suiteProblem is why Review changes waits, in the bounds the server checks (repeats 0 to 10, where 0 means 1;
// cap_usd 0 to 1,000,000, where 0 means the project's cap).
export function suiteProblem(e: SuiteEdit): string | undefined {
  if (e.repeats !== null && (!Number.isInteger(e.repeats) || e.repeats < 1 || e.repeats > MAX_REPEATS)) return 'Runs each case takes a whole number from 1 to 10.';
  if (e.capMode === 'set' && (e.capUsd === null || e.capUsd <= 0 || e.capUsd > MAX_CAP)) return `A spend cap is more than $0 and at most ${money(MAX_CAP)}.`;
  if (Object.keys(suitePatch(e)).length === 0) return 'Change at least one field.';
  return undefined;
}

// suiteEditWords says what the edit sets, for the change set's title and the banner.
export function suiteEditWords(e: SuiteEdit): string[] {
  const w: string[] = [];
  if (e.repeats !== null) w.push(`${howMany(e.repeats, 'run')} of each case`);
  if (e.capMode === 'set' && e.capUsd !== null) w.push(`a spend cap of ${money(e.capUsd)}`);
  if (e.capMode === 'project') w.push("the project's spend cap");
  return w;
}

type Spec = Partial<SuiteSpec>;
const isSpec = (v: unknown): v is Spec => typeof v === 'object' && v !== null && !Array.isArray(v);
// repeatsOf and capOf read a suite as a run does: absent or 0 repeats is 1, absent or 0 cap the project's (0).
const repeatsOf = (s: Spec) => (s.repeats && s.repeats > 0 ? s.repeats : 1);
const capOf = (s: Spec) => (s.cap_usd && s.cap_usd > 0 ? s.cap_usd : 0);

// describeSuite says a suite's change in the review: repeats and the spend cap as a run reads them, then any other
// field as the history says it. A field written to what a run already read (repeats 1 over none) is still a change
// the server stores, so it gets its sentence too. A delete or a new suite is the kit's to say.
export function describeSuite(c: Change): string[] | undefined {
  if (!isSpec(c.before) || !isSpec(c.after)) return undefined;
  const b = c.before as Spec;
  const a = c.after as Spec;
  const lines: string[] = [];
  const [rb, ra] = [repeatsOf(b), repeatsOf(a)];
  if (rb !== ra) lines.push(`${ra > rb ? 'Raised' : 'Lowered'} how many times each case runs to ${count(ra)} (was ${count(rb)}).`);
  else if (b.repeats !== a.repeats) lines.push(`Set how many times each case runs to ${count(ra)}, as runs already read it.`);
  const [cb, ca] = [capOf(b), capOf(a)];
  if (cb !== ca) {
    if (!cb) lines.push(`Set a spend cap of ${money(ca)} (was the project's cap).`);
    else if (!ca) lines.push(`Took the project's spend cap again (was ${money(cb)}).`);
    else lines.push(`${ca > cb ? 'Raised' : 'Lowered'} the spend cap to ${money(ca)} (was ${money(cb)}).`);
  } else if (b.cap_usd !== a.cap_usd) {
    lines.push("Took the project's spend cap, as runs already read it."); // a cap of 0 removed, or 0 written over none
  }
  const rest = (s: Spec) => Object.fromEntries(Object.entries(s).filter(([k]) => k !== 'repeats' && k !== 'cap_usd'));
  return [...lines, ...describeChange('suite', rest(b), rest(a))];
}

// nowText is a suite's runs of each case and cap as a run reads them: "1 run of each case, the project's cap",
// "3 runs of each case, a cap of $5.00".
function nowText(o: ApiObject): string {
  const s = isSpec(o.spec) ? (o.spec as Spec) : {};
  const cap = capOf(s);
  return `${howMany(repeatsOf(s), 'run')} of each case, ${cap ? `a cap of ${money(cap)}` : "the project's cap"}`;
}

// namesText is names in mono for a sentence: "`a` and `b`", or "`a`, `b`, ... and 4 more" past SHOWN.
function namesText(names: string[]): string {
  const shown = names.slice(0, SHOWN).map(code);
  return names.length > SHOWN ? `${shown.join(', ')} and ${count(names.length - SHOWN)} more` : andList(shown);
}

export function EditSuitesDrawer({ picked, onClose, onApplied }: ActionProps<ApiObject>): ReactElement {
  const [e, setE] = useState<SuiteEdit>(NO_EDIT);
  const set = (p: Partial<SuiteEdit>) => setE({ ...e, ...p });
  const noun = howMany(picked.length, 'suite');
  const words = suiteEditWords(e);
  return (
    <BulkDrawer title="Edit settings" noun={noun} problem={suiteProblem(e)} describe={describeSuite}
      send={sendWrites(picked.map((o) => patchWrite(o, suitePatch(e))), words.length ? `Set ${andList(words)} on ${noun}` : undefined)}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Set ${andList(words)} on ${howMany(res.changes.length, 'suite')}.`)}>
      <div className="sb-now">
        <div className="sb-lbl">Now</div>
        <ul>
          {picked.slice(0, SHOWN).map((o) => (
            <li key={o.name}><span className="mono">{o.name}</span> <span className="muted">{nowText(o)}</span></li>
          ))}
        </ul>
        {picked.length > SHOWN && <p className="muted">and {count(picked.length - SHOWN)} more</p>}
      </div>
      <Field label="Runs each case" hint="How many times a run answers each case, per candidate. Empty leaves each suite's own.">
        <NumberField value={e.repeats} onChange={(v) => set({ repeats: v })} integer min={1} max={MAX_REPEATS} unit="times" placeholder="Leave as is" />
      </Field>
      <Field label="Spend cap" hint="The most one run of the suite may spend.">
        <Select<CapMode> value={e.capMode} onChange={(v) => set({ capMode: v })} options={[
          { value: 'leave', label: 'Leave as is' },
          { value: 'project', label: "The project's cap" },
          { value: 'set', label: 'Set a cap' },
        ]} />
      </Field>
      {e.capMode === 'set' && (
        <Field label="Cap per run">
          <NumberField value={e.capUsd} onChange={(v) => set({ capUsd: v })} above={0} max={MAX_CAP} unit="USD" />
        </Field>
      )}
    </BulkDrawer>
  );
}

export function DeleteSuitesDrawer({ picked, onClose, onApplied }: ActionProps<ApiObject>): ReactElement {
  const noun = howMany(picked.length, 'suite');
  return (
    <BulkDrawer title="Delete" noun={noun} danger
      send={sendWrites(picked.map(deleteWrite), `Delete ${noun}`)}
      applyLabel={(n) => `Delete ${howMany(n, 'suite')}`}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Deleted ${howMany(res.changes.length, 'suite')}.`)}>
      <p className="sb-p"><ChangeLine text={`Deletes ${namesText(picked.map((o) => o.name))}. Runs already made stay in the runs list.`} /></p>
    </BulkDrawer>
  );
}

// suiteActions is the Suites tab's bar, in this order. Rename is the shared rename drawer: one suite or many.
export function suiteActions(): ListAction<ApiObject>[] {
  return [
    { key: 'edit', label: 'Edit settings', Drawer: EditSuitesDrawer },
    renameAction<ApiObject>({ target: (o) => ({ kind: 'suite', name: o.name }) }),
    { key: 'delete', label: 'Delete', icon: 'trash', danger: true, Drawer: DeleteSuitesDrawer },
  ];
}
