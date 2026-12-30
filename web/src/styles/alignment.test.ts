// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';

// Where the kit's parts line up with the text and with each other. jsdom lays nothing out, so these read the
// stylesheets, without their comments, and match a rule's selector against a part drawn by hand where the rule
// is told by what it reaches.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
const phoneOf = (css: string) => css.slice(css.indexOf('@media (max-width:767px)'));

afterEach(() => {
  document.body.innerHTML = '';
});

describe('a mark and a chip in a line of text', () => {
  it('stand on the text\'s baseline: a status mark by its word, a chip that starts with an icon set down by its icon\'s foot', async () => {
    const css = await sheet('chip.css');
    // The word is what the mark is aligned by; the icon is centred beside it.
    expect(css).toContain('.si-w{display:inline-flex;align-items:baseline;gap:6px;font-size:13px;color:var(--text-2);white-space:nowrap}');
    expect(css).toContain('.si-w > .si{align-self:center;vertical-align:0}');
    expect(css).toContain('.chip:has(> svg:first-child){vertical-align:-2.25px}');
    expect(css).toContain('.chip.sm:has(> svg:first-child){vertical-align:-2px}');
    // A chip with no icon stands on its own text, and is set down by nothing.
    expect(css).not.toMatch(/\.chip\{[^}]*vertical-align/);
  });
});

describe('a list in a card', () => {
  it('starts its toolbar and its footer where its cells start, 16px in', async () => {
    expect(await sheet('toolbar.css')).toContain('.card .tb{padding-left:16px}');
    expect(await sheet('listbody.css')).toContain('.card .lbody-foot{padding-left:16px}');
    // The cells: the card's 16px on a wide screen, and every table's on a phone.
    const table = await sheet('datatable.css');
    expect(table).toContain('.card .dtbl th:first-child,.card .dtbl td:first-child{padding-left:16px}');
    expect(phoneOf(table)).toContain('.dtbl th:first-child,.dtbl td:first-child{padding-left:16px}');
  });

  it('centres an empty state in the card\'s table: the empty row\'s own rule outranks the padding of a card\'s first cell', async () => {
    const css = await sheet('datatable.css');
    const EMPTY = '.dtbl tr.dtbl-empty > td:has(> .empty)';
    const FIRST = '.card .dtbl td:first-child';
    expect(css).toContain(`${EMPTY}{padding:0}`);
    expect(css).toContain(`.card .dtbl th:first-child,${FIRST}{padding-left:16px}`);
    // Both reach the one cell of an empty row in a card.
    document.body.innerHTML = '<div class="card"><table class="dtbl"><tbody><tr class="dtbl-empty"><td id="cell"><div class="empty"></div></td></tr></tbody></table></div>';
    expect([document.querySelector(EMPTY)?.id, document.querySelector(FIRST)?.id]).toEqual(['cell', 'cell']);
    // The weight of a rule: its classes and pseudo-classes (:has weighs what it holds), then its tags. With the
    // same weight the card's rule, which comes later, won: the state sat 8px right of the card's middle.
    const weight = (sel: string) => [
      (sel.replace(/:has\(/g, '(').match(/[.:][\w-]+/g) ?? []).length,
      (sel.replace(/[.:][\w-]+/g, '').match(/[a-z]+/g) ?? []).length,
    ];
    expect([weight(EMPTY), weight(FIRST)]).toEqual([[3, 2], [3, 1]]);
    // No screen repeats the fix for its own cards.
    expect(await sheet('../screens/registry/registry.css')).not.toContain('.dtbl-empty');
  });

  it('spaces the dot after the footer\'s count as a dot inside the footer\'s own words is spaced', async () => {
    // Two spaces of the footer's text, kept, and the footer's 12px gap taken back: no width of the kit's own.
    expect(await sheet('listbody.css')).toContain(
      '.lbody-foot > [role="status"]:has(+ .lbody-more)::after{content:"\\20\\b7\\20";content:"\\20\\b7\\20" / "";margin-right:-12px;white-space:pre;color:var(--faint)}',
    );
    expect(await sheet('listbody.css')).toContain('.lbody-foot{display:flex;flex-wrap:wrap;align-items:center;gap:4px 12px;');
  });
});

describe('a note over an editor\'s first section', () => {
  const RULE = '.oe-sheet .oe-fields > :not(.fsec):not(:has(.fsec)):first-child + .fsec,.oe-sheet .oe-fields > :first-child > :not(.fsec):not(:has(.fsec)):first-child + .fsec,.oe-sheet .oe-fields > :first-child > :first-child > :not(.fsec):not(:has(.fsec)):first-child + .fsec';
  const lineless = (form: string): string[] => {
    document.body.innerHTML = `<div class="oe-sheet"><fieldset class="oe-fields">${form}</fieldset></div>`;
    return [...document.querySelectorAll(RULE)].map((el) => el.id);
  };

  it('has no rule under it, in every editor: the section after the note draws no line above', async () => {
    expect(await sheet('object-editor.css')).toContain(`${RULE}{border-top:0}`);
    // The note is the form's first element, in the form's own box or two.
    expect(lineless('<p role="status">Review waits for a model.</p><section class="fsec" id="a"></section><section class="fsec" id="b"></section>')).toEqual(['a']);
    expect(lineless('<div class="form"><p>What this sets up.</p><section class="fsec" id="a"></section><section class="fsec" id="b"></section></div>')).toEqual(['a']);
    expect(lineless('<div class="form"><div><p>What this sets up.</p><section class="fsec" id="a"></section></div><section class="fsec" id="b"></section></div>')).toEqual(['a']);
  });

  it('leaves every other section its line: a form that starts with a section, and a section after a box of sections', () => {
    expect(lineless('<section class="fsec" id="a"></section><section class="fsec" id="b"></section>')).toEqual([]);
    // The operation form: a section, then a fieldset of sections, then more sections.
    expect(lineless('<div class="of"><section class="fsec" id="a"></section><fieldset><section class="fsec" id="b"></section></fieldset><section class="fsec" id="c"></section></div>')).toEqual([]);
    expect(lineless('<div><section class="fsec" id="a"></section></div><section class="fsec" id="b"></section>')).toEqual([]);
  });
});

describe('small parts on a line', () => {
  it('draws a key hint in a filled button in the button\'s own text color', async () => {
    expect(await sheet('kit.css')).toContain('.btn.pri .kbd{border-color:color-mix(in srgb,currentColor 40%,transparent);color:inherit}');
    // The rule is the kit's alone: the label queue's footer, which had it first, repeats nothing.
    const labels = await sheet('../screens/labels/labels.css');
    expect(labels).not.toMatch(/\.pri \.kbd/);
    // Its own spacing of the key stays.
    expect(labels).toContain('.lb-foot .btn .kbd{margin-left:2px}');
  });

  it('wraps a switch inside a sheet where its options are wider than the sheet, keeps one row where they fit, and on a phone scrolls it sideways in one row as a row of tabs does', async () => {
    const css = await sheet('sheet.css');
    // On a wide screen it may shrink to the sheet's width and wrap; nothing runs out of the rim. The corner is a
    // single row's (half its height, 16px for a 32px row), so one row is the pill it is everywhere and two rows
    // are a box with that row's corner.
    expect(css).toContain('.sht .seg{flex:0 1 auto;flex-wrap:wrap;min-width:0;max-width:100%;border-radius:16px;overflow:visible}');
    // On a phone it is one row inside its pill (18px, half a phone's 36px row) at every width: options wider than
    // the sheet scroll sideways there, as the kit's tabs do, and never wrap to a second row inside the pill.
    expect(phoneOf(css)).toContain('.sht .seg{flex-wrap:nowrap;border-radius:18px;overflow-x:auto}');
    // The end with more past it fades, by the mark Segmented sets on any row that scrolls (ui/sideScroll.ts). The
    // mark names no element, so a switch in a sheet fades as a row of tabs does.
    expect(await sheet('kit.css')).toContain('\n[data-more="end"]{-webkit-mask-image:linear-gradient(to right,#000 calc(100% - var(--fade-end,32px)),transparent calc(100% - 8px));');
    // Elsewhere a switch is one row: it never wraps, and on a phone it scrolls sideways inside itself.
    const kit = await sheet('kit.css');
    expect(kit).toMatch(/\.seg\{display:inline-flex;align-items:center;gap:2px;padding:2px;border-radius:999px;[^}]*flex:none\}/);
    expect(phoneOf(kit)).toContain('.tabs,.seg{max-width:100%;overflow-x:auto;scrollbar-width:none}');
    // A sheet's rule reaches the switch in a toolbar's Filters sheet and in a form's field alike.
    document.body.innerHTML = '<div class="panel sht tbs"><div class="tbs-row"><div class="tb-p"><div class="seg" id="scope"></div></div></div><div class="field"><div class="seg" id="field"></div></div></div><div class="tb"><div class="tb-p"><div class="seg" id="row"></div></div></div>';
    expect([...document.querySelectorAll('.sht .seg')].map((el) => el.id)).toEqual(['scope', 'field']);
    // No screen wraps a sheet's switch for itself any more.
    expect(await sheet('../screens/inbox/inbox.css')).not.toMatch(/\.seg\b/);
  });

  it('ends a boxed header button on a phone where the content under the header ends', async () => {
    const phone = phoneOf(await sheet('kit.css'));
    // The bar keeps its 8px for an icon button, whose glyph ends 16px in; actions that end in a filled or an
    // outline button keep 8px more.
    expect(phone).toContain('.hdr-bar,.hdr-crumbs + .hdr-bar{flex-wrap:wrap;height:auto;min-height:48px;row-gap:8px;padding:9px 8px 9px 16px}');
    const rule = '.hdr-bar > .acts:has(> .btn:is(.pri,.out):last-child)';
    expect(phone).toContain(`${rule}{margin-right:8px}`);
    document.body.innerHTML = '<div class="hdr-bar"><div class="acts" id="boxed"><button class="ibtn"></button><button class="btn pri"></button></div></div>'
      + '<div class="hdr-bar"><div class="acts" id="icon"><button class="btn pri"></button><button class="ibtn"></button></div></div>'
      + '<div class="hdr-bar"><div class="acts" id="ghost"><button class="btn gh"></button></div></div>';
    expect([...document.querySelectorAll(rule)].map((el) => el.id)).toEqual(['boxed']);
    expect(phone).toContain('.content{padding:18px 16px 40px}');
  });

  it('wraps a header\'s title to a second line before it cuts it, on a phone', async () => {
    const css = await sheet('kit.css');
    expect(phoneOf(css)).toContain('.hdr-bar[data-lines="2"] > .title{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;white-space:normal;overflow-wrap:anywhere;line-height:1.25}');
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toContain('data-lines');
  });

  it('balances an empty state\'s sentence over its lines', async () => {
    expect(await sheet('kit.css')).toContain('.empty-b{max-width:400px;margin:0;font-size:13.5px;text-wrap:balance}');
  });

  it('wraps a chart card\'s subtitle on a phone, and keeps it one line on a wide screen', async () => {
    const css = await sheet('cards.css');
    expect(css).toContain('.cc-t p{margin:1px 0 0;font-size:12.5px;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}');
    expect(phoneOf(css)).toContain('.cc-t p{white-space:normal;overflow:visible;overflow-wrap:anywhere}');
  });

  it('starts a multi-select\'s placeholder where a single select\'s starts, 10px in', async () => {
    const css = await sheet('combobox.css');
    // The single select: its text's own 10px.
    expect(css).toContain('.combo-in{flex:1;min-width:0;height:100%;border:0;padding:0 4px 0 10px;');
    // The multi-select: the box's 4px and, with no chip before the text, 6px of its own.
    expect(css).toContain('.combo-multi{display:flex;flex-wrap:wrap;align-items:center;gap:4px;min-height:32px;padding:3px 6px 3px 4px;');
    expect(css).toContain('.combo-multi > .combo-multi-in:first-child{padding-left:6px}');
  });
});

describe('an add button under or beside its fields', () => {
  it('starts the editor\'s "Add who this change is for" at the note\'s left edge: the ghost button\'s padding hangs outside', async () => {
    const css = await sheet('object-editor.css');
    // A ghost button is 10px of padding before its icon, and 12px on a phone (kit.css), as a row list's add is.
    expect(css).toContain('.oe-add{align-self:flex-start;margin-left:-10px}');
    expect(phoneOf(css)).toContain('.oe-add{margin-left:-12px}');
    expect(await sheet('form.css')).toContain('.kvr-add,.rowlist-add{align-self:flex-start;margin-left:-10px}');
  });

  it('ends the button beside a picker where the fields end, and starts it where they start when it has a line of its own', async () => {
    const css = await sheet('pickers.css');
    // The row is 10px wider than the fields on each side, and everything but the button keeps the fields' own
    // edges: so the button's padding is what hangs outside, at the end of the picker's line and at the start of
    // its own (a 340px dialog, a narrow phone).
    expect(css).toContain('.secf{display:flex;flex-wrap:wrap;align-items:center;gap:6px 8px;min-width:0;margin:0 -10px}');
    expect(css).toContain('.secf > :not(.secf-add){margin-left:10px;max-width:calc(100% - 20px)}');
    expect(css).toContain('.secf-err{flex-basis:calc(100% - 20px)}');
    const phone = phoneOf(css);
    expect(phone).toContain('.secf{margin:0 -12px}');
    expect(phone).toContain('.secf > :not(.secf-add){margin-left:12px;max-width:calc(100% - 24px)}');
    expect(phone).toContain('.secf-err{flex-basis:calc(100% - 24px)}');
    // What is not the button: the picker and the line that says a name was refused.
    document.body.innerHTML = '<div class="secf"><div class="combo" id="picker"></div><button class="btn gh sm secf-add" id="add"></button><div class="field-err secf-err" id="err"></div></div>';
    expect([...document.querySelectorAll('.secf > :not(.secf-add)')].map((el) => el.id)).toEqual(['picker', 'err']);
  });
});

describe('a name in running text', () => {
  const RULE = ':where(p,.empty-b,.oe-lines,.bulk-lines) .nm-whole';
  it('is one piece with the mark that ends it: it goes to the next line whole, and one longer than the line wraps inside', async () => {
    const css = await sheet('kit.css');
    // The piece breaks its own long word: a paragraph that says nothing about long words let a name wider than
    // the line run out of it, as a block that fits its words does.
    expect(css).toContain(`${RULE}{display:inline-block;max-width:100%;overflow-wrap:break-word}`);
    // A note is no paragraph on every page (a div, a section): its sheet says the same for it.
    const NOTE = '.note .nm-whole';
    expect(await sheet('kit-more.css')).toContain(`${NOTE}{display:inline-block;max-width:100%;overflow-wrap:break-word}`);
    // Running text is a paragraph, a note, an empty state's words and the kit's lists of change lines. A cell, a
    // header or a chip is a line that is cut: there the piece stays inline, so the line keeps its ellipsis.
    document.body.innerHTML = [
      '<p><span class="nm-whole" id="in-p"></span></p>',
      '<div class="note"><span><span class="nm-whole" id="in-note"></span></span></div>',
      '<ul class="oe-lines"><li><span class="nm-whole" id="in-lines"></span></li></ul>',
      '<table><tbody><tr><td><span class="nm-whole" id="in-cell"></span></td></tr></tbody></table>',
      '<div class="empty-b"><span class="nm-whole" id="in-empty"></span></div>',
      '<span class="chip"><span class="nm-whole" id="in-chip"></span></span>',
      '<h1 class="title"><span class="nm-whole" id="in-title"></span></h1>',
    ].join('');
    expect([...document.querySelectorAll(`${RULE},${NOTE}`)].map((el) => el.id)).toEqual(['in-p', 'in-note', 'in-lines', 'in-empty']);
    // The page title may break anywhere (PageHeader's two lines) and holds no piece: this rule is not its.
    expect(css).toContain('.hdr-bar[data-lines="2"] > .title{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;white-space:normal;overflow-wrap:anywhere;line-height:1.25}');
  });

  it('is one piece in the inbox\'s own sentences, which are no paragraphs', async () => {
    expect(await sheet('../screens/inbox/inbox.css')).toContain('.ib .nm-whole{display:inline-block;max-width:100%;overflow-wrap:break-word}');
  });
});
