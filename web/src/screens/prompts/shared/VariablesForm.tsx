// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One input per variable of a prompt, labelled as the prompt's page writes a variable: its name in the code font
// (prompts.css), and "required" in the quiet tone beside it for one a call must give. Its description is the hint
// and its default the placeholder. errors names what is wrong with a variable's value, under its field.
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
        <Field key={v.name} label={v.name} beside={v.required === false ? undefined : <span className="pr-need">required</span>} hint={v.description} error={lookup(errors, v.name)}>
          <input
            className="input"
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
