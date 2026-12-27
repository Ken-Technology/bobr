// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ROLES, roleLabel } from './NewKey';
import { roleOptions, roleWords } from './roles';

describe('a role in words', () => {
  it('has one word a role, the table\'s', () => {
    expect(['call', 'read', 'change', 'admin'].map(roleLabel)).toEqual(['Call', 'Read', 'Change', 'Admin']);
    expect(roleWords()).toEqual({ call: 'Call', read: 'Read', change: 'Change', admin: 'Admin' });
  });

  it('reads the choices off the one ROLES table', () => {
    expect(roleOptions()).toEqual(ROLES.map((r) => ({ value: r.role, label: r.label, hint: r.text })));
    expect(roleOptions().map((o) => o.label)).toEqual(['Call', 'Read', 'Change', 'Admin']);
  });
});
