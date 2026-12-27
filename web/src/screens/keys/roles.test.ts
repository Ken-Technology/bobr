// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ROLES } from './NewKey';
import { roleOptions, roleText, roleWord, roleWords } from './roles';

describe('a role in words', () => {
  it('has one word a role: its name with a capital', () => {
    expect(['call', 'read', 'change', 'admin'].map(roleWord)).toEqual(['Call', 'Read', 'Change', 'Admin']);
    expect(roleWords()).toEqual({ call: 'Call', read: 'Read', change: 'Change', admin: 'Admin' });
    // A role this app does not know reads as the server wrote it.
    expect(roleWord('audit')).toBe('Audit');
    expect(roleWord('')).toBe('');
  });

  it('reads the sentence and the choices off the one ROLES table', () => {
    expect(ROLES.map((r) => roleText(r.role))).toEqual(ROLES.map((r) => r.text));
    expect(roleText('audit')).toBeUndefined();
    expect(roleOptions()).toEqual(ROLES.map((r) => ({ value: r.role, label: roleWord(r.role), hint: r.text })));
    expect(roleOptions().map((o) => o.label)).toEqual(['Call', 'Read', 'Change', 'Admin']);
  });
});
