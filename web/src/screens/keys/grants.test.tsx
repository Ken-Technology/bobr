// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { GrantPill } from './grants';

// shown is the pill a grant draws: its text, its hover and the parts in mono.
function shown(grant: string) {
  const pill = render(<GrantPill grant={grant} />).container.firstElementChild as HTMLElement;
  return { text: pill.textContent, title: pill.getAttribute('title'), mono: [...pill.querySelectorAll('.mono')].map((e) => e.textContent) };
}

describe('a key\'s grants', () => {
  afterEach(cleanup);

  it('says what each grant lets the key do, its names in mono, the grant as written on hover', () => {
    expect(shown('tenant_keys')).toEqual({ text: 'sets tenant keys', title: "A grant beyond the key's role: tenant_keys", mono: [] });
    expect(shown('budget-limits:support')).toEqual({
      text: 'sets bucket limits of budget support', title: "A grant beyond the key's role: budget-limits:support", mono: ['support'],
    });
    expect(shown('rate-limits:per-tenant')).toMatchObject({ text: 'sets bucket limits of rate limit per-tenant', mono: ['per-tenant'] });
    expect(shown('prompts:support/')).toMatchObject({ text: 'writes prompts under support/', mono: ['support/'] });
    expect(shown('prompts:support/reply')).toMatchObject({ text: 'writes prompt support/reply', mono: ['support/reply'] });
  });

  it('shows a grant it does not know, or one with no name, as written', () => {
    expect(shown('reports:all')).toMatchObject({ text: 'reports:all', mono: ['reports:all'] });
    expect(shown('budget-limits:')).toMatchObject({ text: 'budget-limits:', mono: ['budget-limits:'] });
  });
});
