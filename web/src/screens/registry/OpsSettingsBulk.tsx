// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Edit settings for many operations: max tokens, temperature and the eval gate, each left as is, set to one value,
// or cleared (null in the merge patch, so the operation takes its group's or the project's value).
import { type ReactElement, type ReactNode, useId, useState } from 'react';
import { howMany, patchWrite, sendWrites } from '../../lib/changeSets';
import type { ActionProps } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { NumberField, Select } from '../../ui/form';
import { Segmented } from '../../ui/kit';
import type { OpView } from './registry';
import './ops-settings.css';

export type Mode = 'leave' | 'set' | 'clear';
export type Gate = 'required' | 'advisory' | 'off';

export interface SettingsEdit {
  max_tokens: { mode: Mode; value: number | null };
  temperature: { mode: Mode; value: number | null };
  eval_gate: { mode: Mode; value: Gate | '' };
}

export const LEAVE_ALL: SettingsEdit = {
  max_tokens: { mode: 'leave', value: null },
  temperature: { mode: 'leave', value: null },
  eval_gate: { mode: 'leave', value: '' },
};

const MODES: { value: Mode; label: string }[] = [
  { value: 'leave', label: 'Leave as is' }, { value: 'set', label: 'Set to' }, { value: 'clear', label: 'Clear' },
];
// The eval gate's choices and each field's hint, in the words the settings form uses (SettingsForm.tsx).
const GATES: { value: Gate; label: string }[] = [
  { value: 'required', label: 'Required' }, { value: 'advisory', label: 'Advisory' }, { value: 'off', label: 'Off' },
];

// settingsPatch is the settings part of each write: a set field's value, null for a cleared one, nothing for the rest.
export function settingsPatch(e: SettingsEdit): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const key of ['max_tokens', 'temperature', 'eval_gate'] as const) {
    const f = e[key];
    if (f.mode === 'set') out[key] = f.value;
    else if (f.mode === 'clear') out[key] = null;
  }
  return out;
}

// settingsProblem is why the edit cannot be reviewed yet. Max tokens of 0 is the server's "not set": Clear unsets it.
export function settingsProblem(e: SettingsEdit): string | undefined {
  if (Object.keys(settingsPatch(e)).length === 0) return 'Pick a field to set or clear.';
  const max = e.max_tokens;
  if (max.mode === 'set' && (max.value === null || !Number.isInteger(max.value) || max.value < 1)) return 'Max tokens is a whole number above 0.';
  const t = e.temperature;
  if (t.mode === 'set' && (t.value === null || t.value < 0)) return 'Temperature is 0 or more.';
  if (e.eval_gate.mode === 'set' && !e.eval_gate.value) return 'Pick an eval gate.';
  return undefined;
}

// Row is one field: its name, the three choices, the input when set, and a hint, which a clear replaces with
// cleared, what a cleared field reads.
function Row({ label, hint, cleared, mode, onMode, children }: {
  label: string; hint: string; cleared: string; mode: Mode; onMode(m: Mode): void; children: ReactNode;
}) {
  const id = useId();
  return (
    <div className="os-row">
      <div className="os-head">
        <span className="os-k">{label}</span>
        <Segmented label={label} value={mode} options={MODES} onChange={onMode} aria-describedby={id} />
      </div>
      {mode === 'set' && <div className="os-in">{children}</div>}
      <p className="os-hint muted" id={id}>{mode === 'clear' ? cleared : hint}</p>
    </div>
  );
}

export function EditSettingsDrawer({ picked, onClose, onApplied }: ActionProps<OpView>): ReactElement {
  const [e, setE] = useState<SettingsEdit>(LEAVE_ALL);
  const noun = howMany(picked.length, 'operation');
  const put = <K extends keyof SettingsEdit>(key: K, f: Partial<SettingsEdit[K]>) => setE((x) => ({ ...x, [key]: { ...x[key], ...f } }));
  // cleared is what a cleared field reads: the group's or the project's value, else what the server runs with when no
  // level sets it (SettingsForm.tsx, NOT_SET).
  const cleared = (field: string, none: string) =>
    `${picked.length === 1 ? 'The operation' : 'Each operation'} then takes its group's or the project's ${field}, or ${none} when neither sets one.`;
  return (
    <BulkDrawer title="Edit settings" noun={noun} problem={settingsProblem(e)} onClose={onClose}
      send={sendWrites(picked.map((v) => patchWrite(v.object, { settings: settingsPatch(e) })), `Edit the settings of ${noun}`)}
      onApplied={(res) => onApplied(res, `Changed the settings of ${howMany(res.changes.length, 'operation')}.`)}>
      <p className="os-hint muted">Only the fields you set or clear change. Everything else stays as each operation has it.</p>
      <Row label="Max tokens" hint="The most tokens one answer may have." cleared={cleared('max tokens', "the model's default")}
        mode={e.max_tokens.mode} onMode={(mode) => put('max_tokens', { mode })}>
        <NumberField aria-label="Max tokens" value={e.max_tokens.value} onChange={(value) => put('max_tokens', { value })} unit="tokens" integer above={0} />
      </Row>
      <Row label="Temperature" hint="How varied the answers are. 0 gives the same answer to the same request."
        cleared={cleared('temperature', "the model's default")} mode={e.temperature.mode} onMode={(mode) => put('temperature', { mode })}>
        <NumberField aria-label="Temperature" value={e.temperature.value} onChange={(value) => put('temperature', { value })} min={0} step={0.1} />
      </Row>
      <Row label="Eval gate" cleared={cleared('eval gate', 'off')} mode={e.eval_gate.mode} onMode={(mode) => put('eval_gate', { mode })}
        hint="Whether evals must pass before a production move: off, advisory (shows the answer, never refuses) or required (refuses anything but a pass). Lowering it needs the admin role.">
        <Select aria-label="Eval gate" value={e.eval_gate.value} options={GATES} placeholder="Pick an eval gate" onChange={(value) => put('eval_gate', { value })} />
      </Row>
    </BulkDrawer>
  );
}
