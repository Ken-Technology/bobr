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

  it('draws the toasts of a page that shows them in no layer of their own, so they never lie over a sheet', async () => {
    expect(await sheet('toast.css')).toContain('.toasts.static{position:static;z-index:auto;align-items:flex-start;pointer-events:auto}');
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
    expect(phone(css)).toContain('.cmdk-f{display:none}');
  });

  it('marks the lit row as a list marks its open row: the same violet tint and the same 2px violet bar at its left', async () => {
    const css = await sheet('palette.css');
    const table = await sheet('datatable.css');
    // What a table's open row is drawn with today: the tint on the row, the bar on its first cell.
    const tint = /\.dtbl \.dtbl-row\.on,\.dtbl \.dtbl-row\.on\.click:hover\{background:([^;}]+)\}/.exec(table)![1];
    const bar = /\.dtbl \.dtbl-row\.on > :first-child\{box-shadow:([^;}]+)\}/.exec(table)![1];
    expect([tint, bar]).toEqual(['var(--violet-row)', 'inset 2px 0 0 var(--violet)']);
    // The palette's lit row has both, from the same tokens. Its left corners are the bar's own 2px, so the bar is
    // straight; the right ones keep the row's 8px.
    expect(css).toContain(`.cmdk-row.on{border-radius:2px 8px 8px 2px;background:${tint};box-shadow:${bar};color:var(--text)}`);
    // The gray of a pointer's hover is not the mark of the row Enter opens.
    expect(css).not.toMatch(/\.cmdk-row[^{]*\{[^}]*var\(--hover\)/);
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
  it('lays every step out in one grid, three to a row, 8px apart', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.cl-steps{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px;margin:0;padding:0;list-style:none}');
    expect(css).not.toContain('.cl-done');
  });

  it('draws a card as the mock does: two lines, 10px of padding, a 16px number, the arrow centred', async () => {
    const css = await sheet('checklist.css');
    expect(css).toMatch(/\.stepc\{[^}]*row-gap:1px;[^}]*padding:10px 38px 10px 12px;border:0;border-radius:10px;background:var\(--surface\);box-shadow:var\(--sh-card\)/);
    // A number of two digits widens its ring.
    expect(css).toMatch(/\.stepc-n \.num\{[^}]*min-width:16px;height:16px;padding:0 3px;[^}]*font-size:10\.5px/);
    expect(css).toContain('.stepc .go{position:absolute;right:12px;top:50%;margin-top:-8px;color:var(--faint)}');
    expect(css).toMatch(/\.cl-h h2\{[^}]*font-size:14px;font-weight:600/);
    expect(css).toContain('.cl-h > svg{flex:none;color:var(--muted)}');
  });

  it('keeps a done step quiet: the well, a hairline, its name in the second ink', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.stepc.done{padding-right:12px;background:var(--well);box-shadow:inset 0 0 0 1px var(--line)}');
    expect(css).toContain('.stepc.done b{font-weight:500;color:var(--text-2)}');
  });

  it('folds a done step to a 28px chip of its fact on a phone, and gives the others the width', async () => {
    const rules = phone(await sheet('checklist.css'));
    expect(rules).toContain('.cl-steps{display:flex;flex-wrap:wrap;gap:6px}');
    expect(rules).toContain('.cl-steps > li{flex:1 1 100%}');
    expect(rules).toContain('.cl-steps > li:has(> .stepc.done){flex:0 0 auto}');
    expect(rules).toContain('.stepc.done{display:inline-flex;align-items:center;gap:6px;height:28px;padding:0 10px 0 6px;border-radius:8px}');
    // The name stays for a screen reader, and on screen when the step has no fact to show: its sentence is no chip.
    expect(rules).toContain('.stepc.done:has(> .stepc-p:not([data-hint])) b{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}');
    expect(rules).toContain('.stepc.done .stepc-p[data-hint]{display:none}');
    expect(rules).not.toMatch(/\.stepc-p\{[^}]*display:none/);
  });

  it('folds the block of a project that has calls to one row of chips, the next step a filled 32px button at the right', async () => {
    const css = await sheet('checklist.css');
    expect(css).toContain('.cl.fold .cl-steps{display:flex;flex-wrap:wrap;align-items:center;gap:6px}');
    expect(css).toContain('.cl.fold .stepc{display:inline-flex;align-items:center;gap:6px;height:28px;padding:0 10px 0 6px;border-radius:8px}');
    expect(css).toContain('.cl.fold .cl-steps > li:has(> .stepc.next){order:1;flex:0 1 auto;margin-left:auto}');
    expect(css).toContain('.cl.fold .stepc.next{gap:10px;height:32px;padding:0;background:none;box-shadow:none;color:inherit}');
    expect(css).toMatch(/\.cl\.fold \.stepc\.next b\{[^}]*height:32px;padding:0 12px;border-radius:8px;background:var\(--fill\);color:var\(--on-fill\);font-size:13px/);
    // Its sentence is drawn before the button, and a later step shows its number and its name only.
    expect(css).toMatch(/\.cl\.fold \.stepc\.next \.stepc-p\{order:-1;/);
    expect(css).toContain('.cl.fold .stepc:not(.done):not(.next) .stepc-p,.cl.fold .stepc:not(.done):not(.next) .go,.cl.fold .stepc-a{display:none}');
  });

  it('gives the folded next step a row of its own on a phone, its button 36px tall', async () => {
    const rules = phone(await sheet('checklist.css'));
    expect(rules).toContain('.cl.fold .cl-steps > li:has(> .stepc.next){flex:1 1 100%;margin-top:2px}');
    expect(rules).toContain('.cl.fold .stepc.next b{height:36px;line-height:36px}');
  });

  it('wraps its head, so Dismiss stays on the screen however many steps there are', async () => {
    const css = await sheet('checklist.css');
    // With 12 steps Dismiss ran to x=402 on a 390px phone.
    expect(css).toContain('.cl-h{display:flex;flex-wrap:wrap;align-items:center;gap:6px 8px;min-height:28px;min-width:0}');
    expect(css).toContain('.cl-h .btn{margin-left:auto}');
    expect(css).toMatch(/\.cl-segs\{[^}]*flex-wrap:wrap/);
  });

  it("cuts a step's name that has no break point inside its card, and wraps the block's title", async () => {
    const css = await sheet('checklist.css');
    expect(css).toMatch(/\.stepc b\{[^}]*min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap/);
    expect(css).toMatch(/\.cl-h h2\{[^}]*min-width:0;overflow-wrap:anywhere/);
    expect(css).toContain('.cl-steps > li{display:flex;min-width:0;max-width:100%}');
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
