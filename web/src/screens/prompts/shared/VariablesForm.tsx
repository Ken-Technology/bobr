// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One input per variable of a prompt: a required one is marked, its description is the hint and
// its default the placeholder. errors names what is wrong with a variable's value, under its field.
import { lookup } from '../../../lib/lookup';
import { Field } from '../../../ui/kit';
import type { PromptVariable } from './types';

export function VariablesForm({ variables, values, onChange, errors }: {
  variables: PromptVariable[];
  values: Record<string, string>;
  onChange: (values: Record<string, string>) => void;
  errors?: Record<string, string>;
}) {
  return (
    <div className="pr-varform">
      {variables.map((v) => (
        <Field key={v.name} label={v.required === false ? v.name : `${v.name} (required)`} hint={v.description} error={lookup(errors, v.name)}>
          <input
            className="input mono"
            aria-label={v.name}
            value={lookup(values, v.name) ?? ''}
            placeholder={v.default}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => onChange({ ...values, [v.name]: e.target.value })}
          />
        </Field>
      ))}
    </div>
  );
}
