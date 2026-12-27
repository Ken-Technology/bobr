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

describe('menus.css: a popover holds what is in it', () => {
  it('cuts a row too long for the panel with an ellipsis, and never lets it draw over the page', async () => {
    const css = await sheet('menus.css');
    // The row may shrink to the panel and clips what is left; its text box (.pop-t) ends in an ellipsis.
    expect(css).toContain('.pop .menu-row{height:auto;min-height:34px;min-width:0;max-width:100%;overflow:hidden;white-space:nowrap}');
    expect(css).toContain('.pop-t{flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis}');
  });

  it("wraps a custom range's fields inside the panel: two fields on a row, the button under them when they do not fit", async () => {
    const css = await sheet('menus.css');
    // 336px is two 130px fields, a small button and the gaps; max-width keeps it inside a narrower panel, where it wraps.
    expect(css).toContain('.pop-custom{display:flex;flex-wrap:wrap;align-items:center;justify-content:flex-end;gap:6px;width:336px;max-width:100%;padding:6px 4px 2px}');
    expect(css).toContain('.pop-custom .input{flex:1 1 130px;width:auto;min-width:0}');
    // The panel is never wider than the window.
    expect(css).toMatch(/\.pop\{[^}]*max-width:min\(360px,calc\(100vw - 24px\)\)/);
  });

  it("cuts a picker button's value at 160px, but never a custom range's dates", async () => {
    const css = await sheet('menus.css');
    expect(css).toContain('.btn.pick .pick-v{max-width:160px;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.btn.pick .pick-v.whole{max-width:none}');
  });

  it('opens above its button with a class of its own: up is the upstream screen\'s root', async () => {
    const css = await sheet('menus.css');
    expect(css).toContain('.pop.flip{top:auto;bottom:calc(100% + 6px)}');
    expect(css).not.toMatch(/\.up\b/);
    expect(await sheet('menu.css')).not.toMatch(/\.up\b/);
  });

  it('draws no ring around the panel when it holds the focus itself', async () => {
    expect(await sheet('menus.css')).toContain('.pop:focus{outline:none}');
  });

  it("cuts a long view name in a row, in the question that deletes it and in the save form's hint", async () => {
    const css = await sheet('views.css');
    expect(css).toContain('.views-name{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.views-confirm span,.views-foot span{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.views-save .field-hint{overflow-wrap:anywhere}');
  });
});

describe('kit.css: a button whose popover is open', () => {
  it('looks pressed: it keeps the hover background while its menu or dialog is open', async () => {
    const css = await sheet('kit.css');
    expect(css).toContain('.btn.out:hover,.btn.out[aria-haspopup][aria-expanded="true"]{background:var(--hover)}');
    expect(css).toContain('.btn.gh:hover,.btn.gh[aria-haspopup][aria-expanded="true"]{background:var(--hover);color:var(--text)}');
    expect(css).toContain('.ibtn:hover,.ibtn[aria-haspopup][aria-expanded="true"]{background:var(--hover);color:var(--text)}');
  });
});
