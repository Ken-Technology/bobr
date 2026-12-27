// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A key's role as people read it. The roles and the one sentence each has are one table, ROLES (NewKey.tsx); this
// file gives the list, its filter and its drawers the word of a role ("Call", "Read", "Change", "Admin": the
// API's name with a capital, as the shell writes the signed-in person's role) and that table as a picker's choices.
import type { Role4Key } from '../../api/types';
import { ROLES } from './NewKey';

// roleWord is a role's word: "change" is "Change". A role this app does not know reads as the server wrote it,
// with a capital.
export function roleWord(role: string): string {
  return role ? role[0].toUpperCase() + role.slice(1) : role;
}

// roleText is the role's one sentence, from ROLES; none for a role this app does not know.
export function roleText(role: string): string | undefined {
  return ROLES.find((r) => r.role === role)?.text;
}

// roleWords is each role's word by its value, for a filter that offers and accepts the word in the value's place.
// It and roleOptions read ROLES when called, not when this file loads: NewKey.tsx and the list import each other.
export function roleWords(): Record<string, string> {
  return Object.fromEntries(ROLES.map((r) => [r.role, roleWord(r.role)]));
}

// roleOptions are the roles as a picker's choices, least to most: the word, and the sentence as its hint.
export function roleOptions(): { value: Role4Key; label: string; hint: string }[] {
  return ROLES.map((r) => ({ value: r.role, label: roleWord(r.role), hint: r.text }));
}
