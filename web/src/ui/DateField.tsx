// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// DateField picks one day, such as the day a budget starts counting from: the browser's own date input,
// styled as an input. Its value is the day as YYYY-MM-DD, null when empty. Inside Field, the label names it.
import type { InputHTMLAttributes, ReactElement } from 'react';

export function DateField({ value, onChange, min, max, disabled, className, ...rest }: {
  value: string | null;
  onChange(v: string | null): void;
  min?: string;
  max?: string;
  disabled?: boolean;
} & Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'defaultValue' | 'onChange' | 'type' | 'min' | 'max'>): ReactElement {
  return (
    <input {...rest} type="date" className={className ? `input ${className}` : 'input'} value={value ?? ''} min={min} max={max} disabled={disabled}
      onChange={(e) => onChange(e.target.value || null)} />
  );
}
