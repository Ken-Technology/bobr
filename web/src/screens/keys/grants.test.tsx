// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { grantText, grantWords } from './grants';

// shown is what a grant reads as: its text, the parts in mono, and the records it names as links to their pages.
function shown(grant: string) {
  const el = render(<p>{grantWords(grant)}</p>).container.firstElementChild as HTMLElement;
  return {
    text: el.textContent, mono: [...el.querySelectorAll('.mono')].map((e) => e.textContent),
    links: [...el.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')]),
  };
}

describe('a key\'s grants', () => {
  afterEach(cleanup);

  it('says what each grant lets the key do, and names a budget and a prompt as the app does: a link, in the text face', () => {
    expect(shown('tenant_keys')).toEqual({ text: 'sets tenant keys', mono: [], links: [] });
    expect(shown('tenant_data')).toEqual({ text: 'deletes tenant data', mono: [], links: [] });
    expect(shown('budget-limits:support')).toEqual({ text: 'sets bucket limits of budget support', mono: [], links: [['support', '#/budget/support']] });
    expect(shown('prompts:support/reply')).toEqual({ text: 'writes prompt support/reply', mono: [], links: [['support/reply', '#/prompts/support%2Freply']] });
    // A rate limit has no page to link to: its name is text, as a name is.
    expect(shown('rate-limits:per-tenant')).toEqual({ text: 'sets bucket limits of rate limit per-tenant', mono: [], links: [] });
    // A prefix is not a record: it is a pattern, written as code.
    expect(shown('prompts:support/')).toEqual({ text: 'writes prompts under support/', mono: ['support/'], links: [] });
  });

  it('says a grant in the same words as plain text, for a tooltip', () => {
    for (const g of ['tenant_keys', 'tenant_data', 'budget-limits:support', 'rate-limits:per-tenant', 'prompts:support/reply', 'prompts:support/', 'made_up', 'prompts:']) {
      expect(grantText(g)).toBe(render(<p>{grantWords(g)}</p>).container.textContent);
    }
  });

  it("words a grant as a role's line is where it is a line of its own: what the key may do", () => {
    const line = (grant: string) => render(<p>{grantWords(grant, true)}</p>).container.textContent;
    expect(['tenant_keys', 'tenant_data', 'budget-limits:support', 'rate-limits:per-tenant', 'prompts:support/reply', 'prompts:support/'].map(line)).toEqual([
      'Set tenant keys', 'Delete tenant data', 'Set bucket limits of budget support', 'Set bucket limits of rate limit per-tenant',
      'Write prompt support/reply', 'Write prompts under support/',
    ]);
    // A grant bobr does not know is still as written, never given a capital.
    expect(line('reports:all')).toBe('reports:all');
  });

  it('shows a grant it does not know, or one with no name, as written', () => {
    expect(shown('reports:all')).toEqual({ text: 'reports:all', mono: ['reports:all'], links: [] });
    expect(shown('budget-limits:')).toEqual({ text: 'budget-limits:', mono: ['budget-limits:'], links: [] });
  });

  it('has no pill of its own left: the sheet carries no rule for one', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    expect(fs.readFileSync(`${dir}/keys.css`, 'utf8')).not.toContain('ky-grant');
  });
});
