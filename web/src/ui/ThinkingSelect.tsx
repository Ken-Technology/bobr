// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ThinkingSelect is where a form picks a thinking level: Not set, then the six levels lowest first, in
// words. Not set is undefined: the setting is left to the level above it (the group, the project). A
// stored level it does not list shows as itself, so the select never claims another. model is the model
// the level is for; this version offers the same six levels for every model and does not read it.
import type { ReactElement } from 'react';
import type { ThinkingLevel } from '../api/types';
import { Select } from './form';

// LEVEL_WORDS are the thinking levels as forms and sentences name them.
export const LEVEL_WORDS: Record<string, string> = { none: 'None', minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', max: 'Max' };

const LEVELS: ThinkingLevel[] = ['none', 'minimal', 'low', 'medium', 'high', 'max'];
const OPTIONS: { value: string; label: string }[] = [{ value: '', label: 'Not set' }, ...LEVELS.map((l) => ({ value: l, label: LEVEL_WORDS[l] }))];

export interface ThinkingSelectProps {
  model?: string;
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  id?: string;
  disabled?: boolean;
}

export function ThinkingSelect({ value, onChange, id, disabled }: ThinkingSelectProps): ReactElement {
  return <Select id={id} value={value ?? ''} options={OPTIONS} disabled={disabled} onChange={(v) => onChange(v === '' ? undefined : v)} />;
}
