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

// phoneRules are kit.css's rules inside the phone block.
async function phoneRules(): Promise<string> {
  const css = await sheet('kit.css');
  return css.slice(css.indexOf('@media (max-width:767px)'));
}

describe('kit.css on a phone', () => {
  it("wraps a header's buttons inside the screen", async () => {
    // A model's header holds Rename, Duplicate, Edit and Replace everywhere: about 415 px of buttons on a 390 px
    // phone. The row of actions may shrink to the header's width, and its buttons wrap, right-aligned.
    expect(await phoneRules()).toContain(
      '.hdr .acts{margin-left:auto;flex:0 1 auto;min-width:0;max-width:100%;flex-wrap:wrap;justify-content:flex-end;row-gap:8px}',
    );
  });

  it('scrolls a row of tabs or chips sideways, with no scrollbar', async () => {
    // At 390 px the inbox's chips cut "Quality" to "Q", and a budget list's chips wrapped one chip onto a line of its own.
    const rules = await phoneRules();
    expect(rules).toContain('.tabs,.seg{max-width:100%;overflow-x:auto;scrollbar-width:none}');
    expect(rules).toContain('.tabs::-webkit-scrollbar,.seg::-webkit-scrollbar{display:none}');
  });
});

describe('kit.css: one look on every screen', () => {
  it('draws a linked name plain, in the color of its text, with a thin underline on hover, on focus and while its preview is open', async () => {
    const css = await sheet('kit.css');
    expect(css).toContain('.ent{color:inherit}');
    expect(css).toContain(
      'a.ent:hover,a.ent:focus-visible,a.ent[aria-describedby]{text-decoration:underline;text-decoration-thickness:1px;text-underline-offset:3px}',
    );
    // Calm rows: no dotted underline at rest, and violet is not a hover color.
    expect(css).not.toMatch(/\.ent\{[^}]*dotted/);
    expect(css).not.toMatch(/a\.ent:hover[^{]*\{[^}]*var\(--violet\)/);
    // One place for the look: entity.css draws only the preview card.
    expect(await sheet('entity.css')).not.toMatch(/\.ent\b/);
  });

  it('keeps the header bar on a phone as it wrapped before, under a crumb line that stays', async () => {
    const rules = await phoneRules();
    // shell/sections.css hangs the section tabs 9px below the bar: the bar keeps that padding.
    expect(rules).toContain('.hdr-bar,.hdr-crumbs + .hdr-bar{flex-wrap:wrap;height:auto;min-height:48px;row-gap:8px;padding:9px 8px 9px 16px}');
    expect(rules).toContain('.hdr-crumbs{height:34px;padding:8px 8px 0 16px}');
    expect(rules).not.toContain('.crumb.back');
    const css = await sheet('kit.css');
    expect(css).toContain('.crumb-here::after{content:attr(data-label)}');
    // The name is in the title below, so a line too long for its box cuts the name before it cuts a crumb.
    expect(css).toContain('.crumb-here{flex-shrink:999;font-weight:500;color:var(--text-2)}');
    expect(css).toContain('.hdr-crumbs a,.crumb-here{min-width:0;overflow:hidden;text-overflow:ellipsis}');
  });

  it("keeps a disabled button's fill and ring and fades its label, grey for a red one too", async () => {
    const css = await sheet('kit.css');
    expect(css).toContain('.btn:disabled,.btn[aria-disabled="true"]{cursor:default}');
    expect(css).toContain('.btn.pri:disabled,.btn.pri[aria-disabled="true"]{opacity:.5}');
    expect(css).toContain(
      '.btn.out:disabled,.btn.out[aria-disabled="true"],.btn.gh:disabled,.btn.gh[aria-disabled="true"]{color:color-mix(in srgb,var(--text) 40%,transparent)}',
    );
    expect(css).toContain('.btn.out:disabled:hover,.btn.out[aria-disabled="true"]:hover{background:var(--surface)}');
    // An outline button at half opacity let the selection bar's violet through its fill and lost its ring.
    expect(css).not.toContain('.btn:disabled,.btn[aria-disabled="true"]{opacity');
    // A disabled danger action is grey, not a faded red that reads as pink.
    expect(await sheet('bulk.css')).toContain('.bulk-bar .btn.bulk-danger:not(:disabled){color:var(--red)}');
  });

  it('fades a row that scrolls sideways at the edge with more of it past it', async () => {
    const css = await sheet('kit.css');
    expect(css).toContain('[data-more="end"]{-webkit-mask-image:linear-gradient(to right,#000 calc(100% - 32px),transparent calc(100% - 8px));mask-image:linear-gradient(to right,#000 calc(100% - 32px),transparent calc(100% - 8px))}');
    expect(css).toContain('[data-more="start"]{-webkit-mask-image:linear-gradient(to left,#000 calc(100% - 32px),transparent calc(100% - 8px));mask-image:linear-gradient(to left,#000 calc(100% - 32px),transparent calc(100% - 8px))}');
    expect(css).toContain('[data-more="both"]{-webkit-mask-image:linear-gradient(to right,transparent 8px,#000 32px,#000 calc(100% - 32px),transparent calc(100% - 8px));mask-image:linear-gradient(to right,transparent 8px,#000 32px,#000 calc(100% - 32px),transparent calc(100% - 8px))}');
  });
});
