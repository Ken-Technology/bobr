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
    expect(phone).toContain('.cgrid{grid-template-columns:minmax(0,1fr)}');
    expect(phone).toContain('.tpl{grid-template-columns:minmax(0,1fr);gap:24px}');
    expect(phone).toContain('.tgrid{grid-template-columns:minmax(0,1fr)}');
  });

  it('never cuts a number in a tile: two across under 1024px, a long value two sizes smaller, then wrapped or with an ellipsis', async () => {
    const css = await sheet('cards.css');
    // Four across cut "$512.40" at 768px; two across holds down to a phone, with the same 12px between tiles.
    expect(css).toContain('@media (max-width:1023px){\n  .tiles{grid-template-columns:repeat(2,minmax(0,1fr))}\n}');
    expect(css.match(/\.tiles\{[^}]*\}/g)).toEqual([
      '.tiles{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px}',
      '.tiles{grid-template-columns:repeat(2,minmax(0,1fr))}',
    ]);
    // The tile is what the value's size is measured against.
    expect(css).toMatch(/\.tile\{[^}]*container-type:inline-size/);
    const value = /\.tile-v\{([^}]*)\}/.exec(css)![1];
    expect(value).toContain('overflow:hidden;text-overflow:ellipsis');
    expect(value).not.toContain('nowrap');
    // 22px, then 18px, then 15px: the first that holds --ch digits in the tile's width.
    expect(value).toContain('--top:22px;--fit:calc(100cqi / var(--ch,1) / .65);font-size:var(--top);');
    expect(css).toContain('@supports (width:1cqi){\n  .tile-v{font-size:calc(15px + clamp(0px,(var(--fit) - 18px)*999,3px) + clamp(0px,(var(--fit) - var(--top))*999,var(--top) - 18px))}\n}');
    // The line under the value wraps: the change, then what it is against.
    const under = /\.tile-d\{([^}]*)\}/.exec(css)![1];
    expect(under).toContain('flex-wrap:wrap');
    expect(under).toContain('overflow-wrap:anywhere');
    expect(under).not.toContain('nowrap');
  });

  it('shows a link tile\'s chevron at every width, and darker under the pointer and on keyboard focus', async () => {
    const css = await sheet('cards.css');
    // It says the tile is a link before a pointer rests on it: a tile that hid it until hover read as a plain number.
    expect(css).toContain('.tile-l .go{margin-left:auto;color:var(--faint);transition:color 150ms var(--ease)}');
    expect(css).toContain('a.tile:hover .go,a.tile:focus-visible .go{color:var(--muted)}');
    expect(css).not.toMatch(/\.tile-l \.go\{[^}]*opacity/);
  });

  it('breaks a long word in a radio card or a template card inside the card', async () => {
    const css = await sheet('cards.css');
    // An address in a hint made a 390px page 612px wide, and an unbroken title drew over the next column.
    expect(css).toContain('.rcard-t{display:flex;flex-direction:column;gap:1px;min-width:0;line-height:1.4;overflow-wrap:anywhere}');
    expect(css).toContain('.tcard-t{display:flex;flex-direction:column;gap:2px;min-width:0;line-height:1.4;overflow-wrap:anywhere}');
  });

  it('centers a chart card\'s actions on its expand control, in a box as tall and lifted as far', async () => {
    const css = await sheet('cards.css');
    expect(css).toContain('.cc-h > .ibtn{width:26px;height:26px;border-radius:6px;margin:-5px -8px 0 0}');
    expect(css).toContain('.cc-a{display:inline-flex;align-items:center;gap:4px;flex:none;height:26px;margin-top:-5px;font-size:12.5px;white-space:nowrap}');
    expect(css).toContain('.cc-h > .cc-a + .ibtn{margin-left:2px}');
  });

  it('gives a snippet\'s file name a line of its own under the tabs on a phone when both do not fit', async () => {
    const phone = (await sheet('cards.css')).slice((await sheet('cards.css')).indexOf('@media (max-width:767px)'));
    // The header wraps, and the copy button is held at its corner so only the file name moves down.
    expect(phone).toContain('.snip-h{position:relative;flex-wrap:wrap;gap:0 14px;height:auto;min-height:38px;padding-right:40px}');
    expect(phone).toContain('.snip-h .tabs.btabs,.snip-file{max-width:100%}');
    expect(phone).toContain('.snip-h .tabs.btabs{margin-bottom:-1px}');
    expect(phone).toContain('.snip-h .ibtn{position:absolute;top:6px;right:6px}');
    expect(phone).toContain('.snip-sp{display:none}');
  });

  it('takes a tap on a small copy or expand button 5px around it on a phone', async () => {
    const phone = (await sheet('cards.css')).slice((await sheet('cards.css')).indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.snip-h .ibtn::after,.cc-h .ibtn::after{inset:-5px}');
  });

  it('takes every color from a token', async () => {
    const css = await sheet('cards.css');
    expect(css.match(/#[0-9a-fA-F]{3,8}\b|rgba?\(/g) ?? []).toEqual([]);
  });
  it('lays radio cards asked for in a row side by side, equal in width and height, and stacks them on a phone', async () => {
    const css = await sheet('cards.css');
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(wide).toContain('.rcards-row{flex-direction:row;align-items:stretch}');
    expect(wide).toContain('.rcards-row > .rcard{display:flex;flex:1 1 0;flex-direction:column;min-width:0}');
    // The whole card takes the press, down to the foot of a taller card beside it.
    expect(wide).toContain('.rcards-row .rcard-h{flex:1}');
    expect(phone).toContain('.rcards-row{flex-direction:column}');
  });

  it('draws a snippet\'s shown-once value in amber, and keeps its chip beside the copy button on a phone', async () => {
    const css = await sheet('cards.css');
    expect(css).toContain('.snip-code mark.once{background:var(--amber-bg);color:var(--amber)}');
    expect(css).toContain('.snip-once{flex:none}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.snip-once{position:absolute;top:9px;right:40px}');
    expect(phone).toContain('.snip-h:has(> .snip-once){padding-right:130px}');
  });
});
