// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fields the registry's bulk drawers share: one pick among a few choices, each a card that says what it
// does, and the names a drawer was opened on.
import { type ReactElement } from 'react';
import { count } from '../../lib/format';
import { Pill } from '../../ui/kit';
import { RadioCards } from '../../ui/RadioCards';
import './models-bulk.css';

export interface ChoiceOption<T extends string> { value: T; label: string; hint?: string }

// Choice is one pick among a few: the kit's radio cards under the label a drawer's fields have. Each radio is named
// by its label alone; the line under it describes it.
export function Choice<T extends string>({ label, value, options, onChange }: {
  label: string; value: T; options: ChoiceOption<T>[]; onChange(v: T): void;
}): ReactElement {
  return (
    <div className="mb-picked">
      <span className="mb-label" aria-hidden="true">{label}</span>
      <RadioCards<T> label={label} value={value} onChange={onChange} options={options.map((o) => ({ value: o.value, title: o.label, hint: o.hint }))} />
    </div>
  );
}

const SHOWN = 12;

// PickedNames names what a drawer was opened on, each in mono: the first 12, then how many more.
export function PickedNames({ label, names }: { label: string; names: string[] }): ReactElement {
  return (
    <div className="mb-picked">
      <span className="mb-label">{label}</span>
      <span className="mb-who">
        {names.slice(0, SHOWN).map((n) => <Pill key={n} tone="neutral" className="mono">{n}</Pill>)}
        {names.length > SHOWN && <span className="muted">and {count(names.length - SHOWN)} more</span>}
      </span>
    </div>
  );
}
