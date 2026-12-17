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
    expect(shown('tenant_data')).toEqual({ text: 'deletes tenant data', title: "A grant beyond the key's role: tenant_data", mono: [] });
    expect(shown('budget-limits:support')).toEqual({
      text: 'sets bucket limits of budget support', title: "A grant beyond the key's role: budget-limits:support", mono: ['support'],
    });
    expect(shown('rate-limits:per-tenant')).toMatchObject({ text: 'sets bucket limits of rate limit per-tenant', mono: ['per-tenant'] });
    expect(shown('prompts:support/')).toMatchObject({ text: 'writes prompts under support/', mono: ['support/'] });
    expect(shown('prompts:support/reply')).toMatchObject({ text: 'writes prompt support/reply', mono: ['support/reply'] });
  });

  it('keeps a grant on one line inside its pill, and wraps it inside the pill only on a phone', async () => {
    const pill = render(<GrantPill grant="budget-limits:support" />).container.firstElementChild as HTMLElement;
    expect(pill.classList.contains('ky-grant')).toBe(true);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/keys.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.indexOf('@media (max-width:767px)');
    const rules = [...css.matchAll(/\.ky \.pill\.ky-grant\{([^}]*)\}/g)];
    const wide = rules.filter((m) => m.index < phone).map((m) => m[1]).join(';');
    const narrow = rules.filter((m) => m.index > phone).map((m) => m[1]).join(';');
    expect(wide).toBe('flex:none');
    expect(narrow).toMatch(/white-space:normal/);
    expect(narrow).toMatch(/max-width:100%/);
    expect(narrow).toMatch(/display:inline-block/);
  });

  it('shows a grant it does not know, or one with no name, as written', () => {
    expect(shown('reports:all')).toMatchObject({ text: 'reports:all', mono: ['reports:all'] });
    expect(shown('budget-limits:')).toMatchObject({ text: 'budget-limits:', mono: ['budget-limits:'] });
  });
});
