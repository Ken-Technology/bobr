// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/review.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('review stylesheet', () => {
  it('sizes the buttons column to the longest accept button beside Reject, the same on every row', () => {
    expect(css).toMatch(/\.rv \.rv-row\{display:grid;grid-template-columns:128px minmax\(0,1fr\) 72px 200px;/);
    expect(css).toMatch(/\.rv \.rv-btns\{display:flex;flex-wrap:wrap;gap:6px;justify-content:flex-end\}/);
  });

  it('draws failing test calls red, on the kit\'s neutral pill', () => {
    expect(css).toMatch(/\.rv \.rv-kind\.rv-red\{background:var\(--red-bg\);color:var\(--red\)\}/);
  });

  it('sets sentences and labels in proportional figures, so a hyphen takes its own width', () => {
    expect(css).toMatch(/\.rv \.rv-sentence,\.rv \.rv-subject\{font-variant-numeric:normal;font-feature-settings:"cv11" 1\}/);
  });

  it('puts the shared-catalog mark on the id line', () => {
    expect(css).toMatch(/\.rv \.rv-idline\{display:flex;flex-wrap:wrap;align-items:baseline;gap:6px;min-width:0\}/);
  });

  it('keeps the queue one card with hairline rows on a phone', () => {
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).not.toMatch(/\.rv \.rv-list\{/);
    expect(phone).not.toMatch(/\.rv \.rv-item\{/);
    expect(css).toMatch(/\.rv \.rv-item\{border-top:1px solid var\(--line\)\}/);
  });

  it('pushes Reject to the right end of its row on a phone', () => {
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.rv \.rv-btns > \.btn\.gh:not\(:first-child\)\{margin-left:auto\}/);
  });

  it('draws a quiet button with no side padding on a phone, as the inbox draws Dismiss', () => {
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.rv \.rv-btns \.btn\.gh\{padding-left:0;padding-right:0\}/);
  });
});
