// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fields the registry's bulk drawers share: one pick among a few choices, each a card that says what it
// does, and the names a drawer was opened on.
import { type ReactElement, useId } from 'react';
import { count } from '../../lib/format';
import { Pill } from '../../ui/kit';
import './models-bulk.css';

export interface ChoiceOption<T extends string> { value: T; label: string; hint?: string }

// Choice is one pick among a few: radio buttons drawn as cards, the label and a line on what it does. Each
// radio is named by its label alone; the line describes it.
export function Choice<T extends string>({ label, value, options, onChange }: {
  label: string; value: T; options: ChoiceOption<T>[]; onChange(v: T): void;
}): ReactElement {
  const id = useId();
  return (
    <fieldset className="mb-choice">
      <legend>{label}</legend>
      {options.map((o) => (
        <label key={o.value} className={o.value === value ? 'mb-opt on' : 'mb-opt'}>
          <input type="radio" name={id} aria-label={o.label} aria-describedby={o.hint ? `${id}-${o.value}` : undefined}
            checked={o.value === value} onChange={() => onChange(o.value)} />
          <span>
            <b>{o.label}</b>
            {o.hint && <small id={`${id}-${o.value}`}>{o.hint}</small>}
          </span>
        </label>
      ))}
    </fieldset>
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
