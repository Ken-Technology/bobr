// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The roles as a filter and a picker take them. The roles, the word of each ("Call", "Read", "Change", "Admin")
// and its one sentence are one table, ROLES (NewKey.tsx), and roleLabel there is a role's word. Both functions
// here read ROLES when called, not when this file loads: NewKey.tsx and the list import each other.
import type { Role4Key } from '../../api/types';
import { ROLES } from './NewKey';

// roleWords is each role's word by its value, for a filter that offers and accepts the word in the value's place.
export function roleWords(): Record<string, string> {
  return Object.fromEntries(ROLES.map((r) => [r.role, r.label]));
}

// roleOptions are the roles as a picker's choices, least to most: the word, and the sentence as its hint.
export function roleOptions(): { value: Role4Key; label: string; hint: string }[] {
  return ROLES.map((r) => ({ value: r.role, label: r.label, hint: r.text }));
}
