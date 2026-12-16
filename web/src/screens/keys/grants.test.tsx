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

  it('wraps a long grant inside its pill at every width, so the table keeps Last used in its card', async () => {
    // "sets bucket limits of budget support" is wider than the Role column needs, and a pill keeps to one line.
    // jsdom lays nothing out, so this reads the pill's class and the stylesheet's rule for it outside the phone block.
    const pill = render(<GrantPill grant="budget-limits:support" />).container.firstElementChild as HTMLElement;
    expect(pill.classList.contains('ky-grant')).toBe(true);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/keys.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.indexOf('@media (max-width:767px)');
    const all = [...css.matchAll(/\.ky \.pill\.ky-grant\{([^}]*)\}/g)].filter((m) => m.index < phone).map((m) => m[1]).join(';');
    expect(all).toMatch(/white-space:normal/);
    expect(all).toMatch(/height:auto/);
    expect(all).toMatch(/max-width:180px/);
    expect(all).toMatch(/display:inline-block/); // as a flex box the words and the name wrapped apart
  });

  it('shows a grant it does not know, or one with no name, as written', () => {
    expect(shown('reports:all')).toMatchObject({ text: 'reports:all', mono: ['reports:all'] });
    expect(shown('budget-limits:')).toMatchObject({ text: 'budget-limits:', mono: ['budget-limits:'] });
  });
});
