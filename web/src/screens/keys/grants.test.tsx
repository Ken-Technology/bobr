// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { grantWords } from './grants';

// shown is what a grant reads as: its text and the parts in mono.
function shown(grant: string) {
  const el = render(<p>{grantWords(grant)}</p>).container.firstElementChild as HTMLElement;
  return { text: el.textContent, mono: [...el.querySelectorAll('.mono')].map((e) => e.textContent) };
}

describe('a key\'s grants', () => {
  afterEach(cleanup);

  it('says what each grant lets the key do, its names in mono', () => {
    expect(shown('tenant_keys')).toEqual({ text: 'sets tenant keys', mono: [] });
    expect(shown('tenant_data')).toEqual({ text: 'deletes tenant data', mono: [] });
    expect(shown('budget-limits:support')).toEqual({ text: 'sets bucket limits of budget support', mono: ['support'] });
    expect(shown('rate-limits:per-tenant')).toEqual({ text: 'sets bucket limits of rate limit per-tenant', mono: ['per-tenant'] });
    expect(shown('prompts:support/')).toEqual({ text: 'writes prompts under support/', mono: ['support/'] });
    expect(shown('prompts:support/reply')).toEqual({ text: 'writes prompt support/reply', mono: ['support/reply'] });
  });

  it('shows a grant it does not know, or one with no name, as written', () => {
    expect(shown('reports:all')).toEqual({ text: 'reports:all', mono: ['reports:all'] });
    expect(shown('budget-limits:')).toEqual({ text: 'budget-limits:', mono: ['budget-limits:'] });
  });

  it('has no pill of its own left: the sheet carries no rule for one', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    expect(fs.readFileSync(`${dir}/keys.css`, 'utf8')).not.toContain('ky-grant');
  });
});
