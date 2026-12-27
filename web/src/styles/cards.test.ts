// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheet, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('cards.css', () => {
  it('rings the picked radio card in violet and fades only the name of one that is off', async () => {
    const css = await sheet('cards.css');
    expect(css).toContain('.rcard.on{background:var(--surface);box-shadow:inset 0 0 0 1.5px var(--violet)}');
    expect(css).toContain('.rcard.off .rcard-t b,.rcard.off input,.rcard.off .rcard-h > svg{opacity:.45}');
  });

  it('puts a chart card on the well, two to a row, and one that spans takes the row', async () => {
    const css = await sheet('cards.css');
    expect(css).toContain('.cgrid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:14px}');
    expect(css).toContain('.cgrid > .span2{grid-column:1 / -1}');
    expect(css).toMatch(/\.cc\{[^}]*background:var\(--well\)/);
  });

  it('lays tiles out four across, and on a phone two across with chart cards and templates in one column', async () => {
    const css = await sheet('cards.css');
    expect(css).toContain('.tpl{display:grid;grid-template-columns:minmax(0,2fr) minmax(0,1fr);gap:32px;align-items:start}');
    expect(css).toContain('.tiles{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.tiles{grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}');
    expect(phone).toContain('.cgrid{grid-template-columns:minmax(0,1fr)}');
    expect(phone).toContain('.tpl{grid-template-columns:minmax(0,1fr);gap:24px}');
    expect(phone).toContain('.tgrid{grid-template-columns:minmax(0,1fr)}');
  });

  it('takes every color from a token', async () => {
    const css = await sheet('cards.css');
    expect(css.match(/#[0-9a-fA-F]{3,8}\b|rgba?\(/g) ?? []).toEqual([]);
  });
});
