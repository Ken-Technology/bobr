// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/changes.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('change rows stylesheet', () => {
  it('draws Route after this change as a link on the meta line', () => {
    expect(css).toMatch(/\.rg \.chg \.rg-route-link\{padding:0;border:0;background:none;font-family:inherit;font-size:12\.5px;cursor:pointer\}/);
  });

  it('rings every actor badge, its glyph in the secondary text color, never violet', () => {
    expect(css).toMatch(/\.rg \.chg \.avatar\.who\{background:transparent;box-shadow:inset 0 0 0 1px var\(--line\);color:var\(--muted\)\}/);
    expect(css).not.toMatch(/violet/);
  });

  it('keeps a name in a change sentence whole unless it is longer than the line', () => {
    expect(css).toMatch(/\.rg \.chg \.what \.mono\{display:inline-block;max-width:100%\}/);
  });

  it('draws a badge glyph 14px wide with a 1.5px stroke, and a person as initials on the account badge fill', () => {
    expect(css).toMatch(/\.rg \.chg \.avatar\.who svg\.i\{width:21px;height:21px;stroke-width:1\.5\}/);
    expect(css).toMatch(/\.rg \.chg \.avatar\.who svg\.i > \*\{vector-effect:non-scaling-stroke\}/);
    expect(css).toMatch(/\.rg \.chg \.avatar\.who\.ini\{background:var\(--sel\);box-shadow:none;color:var\(--text\)\}/);
  });

  it("ends every note box on an object's card at the row's right edge, with or without buttons", () => {
    expect(css).toMatch(/\.rg \.rg-changes \.chg\{row-gap:0\}/);
    expect(css).toMatch(/\.rg \.rg-changes \.chg > \.why,\.rg \.rg-changes \.chg > \.rg-route-after,\.rg \.rg-changes \.chg > \.rg-revert\{grid-column:2 \/ -1\}/);
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.rg \.rg-changes \.chg > \.rg-chg-acts\{order:1;margin-top:12px\}/);
    expect(phone).toMatch(/\.rg \.rg-changes \.rg-chg-acts > \.btn\.gh:first-child\{margin-left:-9px\}/);
  });

  it("sets the link to a change's set in the meta line's size", () => {
    expect(css).toMatch(/\.rg \.chg \.meta \.link\{font-size:inherit\}/);
  });

  it("turns a quiet button's word to the text color on focus, as on hover", () => {
    expect(css).toMatch(/\.rg \.chg \.btn\.gh:focus-visible\{color:var\(--text\)\}/);
  });

  // Violet is for selection, focus and the active tab. A name that opens a page is the kit's entity link (.ent), with
  // no underline at rest: the catalog's name on a change row (Changes.tsx). Words in a sentence that open one are the
  // kit's .link, the text's color with an underline (styles/kit.test.ts holds that): "Open in the catalog" under a
  // model's facts (ModelCards.tsx). No sheet of this screen colors either.
  it('draws the catalog of a change row as the kit entity link and the words under the catalog facts as the kit link, and gives violet to nothing but a selection or the focus', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string; readdirSync(path: string): string[] };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const read = (name: string) => fs.readFileSync(`${dir}/${name}`, 'utf8');
    expect(read('Changes.tsx')).toContain('<a className="ent" href={href(\'upstream\')}>catalog</a>');
    expect(read('ModelCards.tsx')).toContain('<a className="link" href={identityHref(id)}>Open in the catalog</a>');
    for (const source of ['Changes.tsx', 'ModelCards.tsx']) expect(read(source)).not.toMatch(/violet|"vi"|qlink vi/);
    // Every rule of the screen's sheets that names a violet token is a picked row or card, or a focus ring.
    const violet = fs.readdirSync(dir).filter((f) => f.endsWith('.css')).flatMap((f) => (
      [...read(f).replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*var\(--(?:violet|on-violet|focus)[^{}]*)\}/g)].map((m) => `${f}: ${m[1].trim()}`)
    ));
    expect(violet.filter((rule) => !/\.sel\b|\.on\b|:focus/.test(rule))).toEqual([]);
  });
});
