// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheets, without their comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
const phone = (css: string) => css.slice(css.indexOf('@media (max-width:767px)'));

describe('toast.css', () => {
  it('puts toasts at the bottom right, over a sheet and under a dialog, dark', async () => {
    const css = await sheet('toast.css');
    expect(css).toContain('.toasts{position:fixed;right:20px;bottom:20px;z-index:70;display:flex;flex-direction:column;gap:8px;align-items:flex-end;pointer-events:none}');
    expect(css).toMatch(/\.toast\{[^}]*background:var\(--fill\);color:var\(--on-fill\)/);
  });

  it('lifts them over the bottom bar on a phone, as wide as the screen', async () => {
    expect(phone(await sheet('toast.css'))).toContain('.toasts{left:12px;right:12px;bottom:calc(72px + env(safe-area-inset-bottom));align-items:stretch}');
  });
});

describe('palette.css', () => {
  it('hangs the palette near the top of the dialog scrim, and drops the key hints on a phone', async () => {
    const css = await sheet('palette.css');
    expect(css).toContain('.dlg-scrim.cmdk-scrim{align-items:flex-start;padding:14vh 16px 16px}');
    expect(css).toContain('.cmdk-row.on{background:var(--hover);color:var(--text)}');
    expect(phone(css)).toContain('.cmdk-f{display:none}');
  });
});

describe('checklist.css', () => {
  it('lays the steps still to do out in columns, and in one column on a phone', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.cl-steps{display:grid;grid-template-columns:repeat(auto-fit,minmax(260px,1fr));gap:12px;margin:0;padding:0;list-style:none}');
    expect(phone(css)).toContain('.cl-steps{grid-template-columns:minmax(0,1fr);gap:8px}');
  });

  it('puts the done steps in a row of their own, one line each, two to a row on a phone', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.cl-done{display:flex;flex-wrap:wrap;gap:8px;margin:0;padding:0;list-style:none}');
    expect(css).toContain('.stepc.done{display:flex;align-items:center;gap:8px;padding:9px 12px;background:var(--well);box-shadow:inset 0 0 0 1px var(--line)}');
    expect(phone(css)).toContain('.cl-done{display:grid;grid-template-columns:repeat(2,minmax(0,1fr))}');
  });

  it('fills only the next step', async () => {
    expect(await sheet('checklist.css')).toContain('.stepc.next{background:var(--fill);box-shadow:none;color:var(--on-fill)}');
  });

  it('keeps the words "Step N" and "Next" for a screen reader only', async () => {
    expect(await sheet('checklist.css')).toContain('.stepc-n > span:not(.num):not(.si){position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
  });
});

describe('the three sheets', () => {
  it('take every color from a token', async () => {
    for (const name of ['toast.css', 'palette.css', 'checklist.css']) {
      expect((await sheet(name)).match(/#[0-9a-fA-F]{3,8}\b|rgba?\(/g) ?? [], name).toEqual([]);
    }
  });
});
