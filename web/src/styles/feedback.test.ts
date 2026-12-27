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

  it('lifts them 76px over the bottom of a phone, clear of the bottom bar, as wide as the screen', async () => {
    expect(phone(await sheet('toast.css'))).toContain('.toasts{left:12px;right:12px;bottom:calc(76px + env(safe-area-inset-bottom));align-items:stretch}');
  });

  it('gives Dismiss a 36px target on a phone, in a toast no taller for it', async () => {
    const rules = phone(await sheet('toast.css'));
    expect(rules).toContain('.toast .ibtn{width:36px;height:36px}');
    // 4 + 36 + 4 is the toast's 44px.
    expect(rules).toContain('.toast{max-width:none;padding:4px 4px 4px 14px}');
  });

  it("draws the failed toast's icon as a bare red mark in the dark theme, not a disc", async () => {
    const css = await sheet('toast.css');
    expect(css).toContain('.dark .toast.err > svg{color:var(--red-dot);background:none}');
    expect(css).not.toContain('var(--red-bg)');
  });
});

describe('palette.css', () => {
  it('hangs the palette near the top of the dialog scrim, and drops the key hints on a phone', async () => {
    const css = await sheet('palette.css');
    expect(css).toContain('.dlg-scrim.cmdk-scrim{align-items:flex-start;padding:14vh 16px 16px}');
    expect(css).toContain('.cmdk-row.on{background:var(--hover);color:var(--text)}');
    expect(phone(css)).toContain('.cmdk-f{display:none}');
  });

  it('keeps half of a row for its name and cuts a long hint with an ellipsis', async () => {
    const css = await sheet('palette.css');
    // A 449px hint left the name 0px wide on a phone. The name's half counts the row's 10px of padding a side.
    expect(css).toContain('.cmdk-row > span{flex:1 0 calc(50% + 10px);min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.cmdk-row small{flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;');
  });

  it('never scrolls the list sideways', async () => {
    expect(await sheet('palette.css')).toContain('.cmdk-list{flex:1;min-height:0;overflow-x:hidden;overflow-y:auto;padding:6px}');
  });

  it('keeps the words for a screen reader off the screen', async () => {
    expect(await sheet('palette.css')).toContain('.cmdk-say{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
  });
});

describe('checklist.css', () => {
  it('lays the steps still to do out in columns, and in one column on a phone', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.cl-steps{display:grid;grid-template-columns:repeat(auto-fit,minmax(260px,1fr));gap:12px;margin:0;padding:0;list-style:none}');
    expect(phone(css)).toContain('.cl-steps{grid-template-columns:minmax(0,1fr);gap:8px}');
  });

  it('puts the done steps in a row of equal pills, the fact under the name, two to a row on a phone', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.cl-done{display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:8px;margin:0;padding:0;list-style:none}');
    expect(css).toContain('.stepc.done{display:flex;flex-wrap:wrap;align-items:center;gap:1px 8px;padding:8px 12px;background:var(--well);box-shadow:inset 0 0 0 1px var(--line)}');
    // The fact is a line of its own, in from the left by the check and its gap.
    expect(css).toContain('.stepc.done .stepc-p{flex-basis:100%;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;padding-left:24px;font-size:12px;color:var(--muted)}');
    expect(phone(css)).toContain('.cl-done{grid-template-columns:repeat(2,minmax(0,1fr))}');
  });

  it("keeps a done step's fact on a phone", async () => {
    expect(phone(await sheet('checklist.css'))).not.toMatch(/\.stepc-p\{[^}]*display:none/);
  });

  it('wraps its head, so Dismiss stays on the screen however many steps there are', async () => {
    const css = await sheet('checklist.css');
    // With 12 steps Dismiss ran to x=402 on a 390px phone.
    expect(css).toContain('.cl-h{display:flex;flex-wrap:wrap;align-items:center;gap:6px 12px;min-width:0}');
    expect(css).toContain('.cl-h .btn{margin-left:auto}');
    expect(css).toMatch(/\.cl-segs\{[^}]*flex-wrap:wrap/);
  });

  it("wraps a step's title that has no break point inside its card", async () => {
    const css = await sheet('checklist.css');
    expect(css).toMatch(/\.stepc b\{[^}]*min-width:0;overflow-wrap:anywhere/);
    expect(css).toMatch(/\.cl-h h2\{[^}]*min-width:0;overflow-wrap:anywhere/);
  });

  it('gives a last step still to do half the row, and the whole row on a phone', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.cl-steps:has(> li:only-child){grid-template-columns:minmax(0,1fr) minmax(0,1fr)}');
    expect(phone(css)).toContain('.cl-steps:has(> li:only-child){grid-template-columns:minmax(0,1fr)}');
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
