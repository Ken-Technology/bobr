// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { can, type Session } from './session';

const as = (role: 'call' | 'read' | 'change' | 'admin', roleKnown = true): Session => ({
  status: 'signed-in', mode: 'oidc', roleKnown, principal: { project: 'demo', name: 'ana@example.com', kind: 'user', role },
});

describe('can', () => {
  it('orders the roles call < read < change < admin', () => {
    expect(can(as('read'), 'read')).toBe(true);
    expect(can(as('read'), 'change')).toBe(false);
    expect(can(as('change'), 'read')).toBe(true);
    expect(can(as('admin'), 'admin')).toBe(true);
    expect(can(as('call'), 'read')).toBe(false);
  });

  it('allows everything while the role is unknown', () => {
    expect(can(as('read', false), 'admin')).toBe(true);
  });
});
