// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type InputHTMLAttributes, useId } from 'react';
import { Icon } from './kit';
import '../styles/toolbar.css';

// SearchField is a list's search box: a magnifier, an optional picker of what the text searches (fields, field,
// onField) and the field, named by its placeholder. It is controlled: each change goes to onChange. error
// turns the box red and reads under it; in a Toolbar the message takes a line of its own. Beside a peek the
// picker is hidden. Extra props go to the input (onKeyDown to apply on Enter): an id replaces the field's own,
// and an aria-describedby is read before the error.
export function SearchField({ value, onChange, placeholder, fields, field, onField, error, id: given, 'aria-describedby': described, ...rest }: {
  value: string;
  onChange(text: string): void;
  placeholder: string;
  fields?: { value: string; label: string }[];
  field?: string;
  onField?(v: string): void;
  error?: string;
} & Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange' | 'placeholder'>) {
  const own = useId();
  const id = given ?? own;
  const errId = `${id}-err`;
  return (
    <>
      {/* htmlFor points at the input, so a click on the magnifier focuses it and not the picker. */}
      <label className={error ? 'srch err' : 'srch'} htmlFor={id}>
        <Icon name="search" size={14} />
        {fields && fields.length > 0 && (
          <span className="srch-field pk-hide">
            <select aria-label="Search in" value={field ?? fields[0].value} onChange={(e) => onField?.(e.target.value)}>
              {fields.map((f) => <option key={f.value} value={f.value}>{f.label}</option>)}
            </select>
            <Icon name="chev" size={12} />
          </span>
        )}
        <input type="text" autoComplete="off" spellCheck={false} aria-label={placeholder} {...rest} id={id} value={value}
          placeholder={placeholder} aria-invalid={error ? true : undefined}
          aria-describedby={[described, error ? errId : undefined].filter(Boolean).join(' ') || undefined}
          onChange={(e) => onChange(e.target.value)} />
      </label>
      {error && <div id={errId} className="field-err srch-err" role="alert">{error}</div>}
    </>
  );
}
