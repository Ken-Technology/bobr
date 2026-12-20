// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// LimitsFields edits a route entry's three limits for many models at once. Each is left as is, cleared to no
// limit, or set to a whole number. It holds no state of its own: value says everything.
import type { ReactElement } from 'react';
import { NumberField, Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import type { LimitsEdit } from './routeBulk';
import './route-bulk.css';

type Mode = 'leave' | 'clear' | 'set';

const MODES: { value: Mode; label: string }[] = [
  { value: 'leave', label: 'Leave as is' },
  { value: 'clear', label: 'No limit' },
  { value: 'set', label: 'Set to' },
];

const LIMITS = [
  { key: 'concurrency', label: 'Calls at once', unit: 'at once' },
  { key: 'rpm', label: 'Requests a minute', unit: 'a minute' },
  { key: 'tpm', label: 'Tokens a minute', unit: 'tokens a minute' },
] as const;

// "Set to" with nothing typed yet is NaN, so the drawer can hold the review until a number is there. "Leave as
// is" takes the limit's key out of value.
export function LimitsFields({ value, onChange }: { value: LimitsEdit; onChange(v: LimitsEdit): void }): ReactElement {
  return (
    <div className="lf">
      {LIMITS.map(({ key, label, unit }) => {
        const v = value[key];
        const mode: Mode = v === undefined ? 'leave' : v === null ? 'clear' : 'set';
        const put = (n: number | null | undefined) => {
          const { [key]: _was, ...rest } = value;
          onChange(n === undefined ? rest : { ...rest, [key]: n });
        };
        return (
          <div key={key} className="lf-row">
            <Field label={label}>
              <Select value={mode} options={MODES} onChange={(m) => put(m === 'leave' ? undefined : m === 'clear' ? null : NaN)} />
            </Field>
            {mode === 'set' && (
              <NumberField aria-label={`${label}, the limit`} value={typeof v === 'number' && !Number.isNaN(v) ? v : null}
                unit={unit} integer above={0} onChange={(n) => put(n ?? NaN)} />
            )}
          </div>
        );
      })}
    </div>
  );
}
