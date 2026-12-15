// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CodeField is a labelled text area for exact JSON, in the code font. It is only for the three values that
// are JSON by nature: a mapped vendor's sample request and response, the JSON Schema of a schema check, and
// a privacy rule's request body. Every other value has a field of its own. It checks its text: text that is
// not JSON shows why under the field, marks it, and holds the object editor's review back (useFormProblem);
// error, the caller's own problem, shows in place of that. Its wrapper carries data-code-field, which the
// form-first check (test/formFirst.ts) lets through.
import type { ReactElement } from 'react';
import { TextArea } from './form';
import { useFormProblem } from './formContext';
import { Field } from './kit';

// jsonProblem says why text is not JSON, or undefined when it is. Empty text is undefined: whether a value
// may be empty is the form's rule.
export function jsonProblem(text: string): string | undefined {
  if (text.trim() === '') return undefined;
  try {
    JSON.parse(text);
    return undefined;
  } catch (err) {
    return `This is not valid JSON: ${err instanceof Error ? err.message : String(err)}`;
  }
}

export function CodeField({ label, hint, value, onChange, rows = 8, error, disabled, id }: {
  label: string;
  hint?: string;
  value: string;
  onChange(v: string): void;
  rows?: number;
  error?: string;
  disabled?: boolean;
  id?: string;
}): ReactElement {
  const bad = jsonProblem(value);
  useFormProblem(bad ? `${label}: ${bad}` : undefined);
  return (
    <Field label={label} hint={hint} error={error ?? bad} data-code-field="">
      <TextArea id={id} value={value} onChange={onChange} rows={rows} mono disabled={disabled} />
    </Field>
  );
}
