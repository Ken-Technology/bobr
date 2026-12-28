// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The registry screens' layout rules jsdom cannot draw. Each test reads a stylesheet of this folder as text, its
// comments left out, and looks for the rule.
import { describe, expect, it } from 'vitest';

async function sheet(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

// phone is the text of a sheet's phone blocks, @media (max-width:767px), joined.
const phone = (css: string) => [...css.matchAll(/@media \(max-width:767px\)\{([\s\S]*?)\n\}/g)].map((m) => m[1]).join('\n');

describe('registry stylesheets', () => {
  it('stacks a Used by row on a phone, the name then its phrase under it; a Replace row is the kit\'s phone row', async () => {
    const used = await sheet('../../styles/whereused.css');
    expect(used).toContain('@media (max-width:640px){.wu-groups.wu-two{columns:1;column-rule:none}.wu-row{grid-template-columns:minmax(0,1fr);row-gap:2px}.wu-wh{white-space:normal}}');
    // Replace switches to its phone layout where the shell does, 767px, and lays its two-column steps out as one.
    const css = await sheet('../replace/replace.css');
    expect(css).not.toContain('640px');
    expect(phone(css)).toContain('.rp-page .rp-one,.rp-page .rp-three{grid-template-columns:minmax(0,1fr)}');
    expect(css).toContain('@media (min-width:768px){');
  });

  it('fits the Load now table in its card at 1280: a shorter meter, and a hold that wraps between its parts', async () => {
    const css = await sheet('load.css');
    expect(css).toContain('.ld .ld-meter{flex:none;width:56px}');
    expect(css).toContain('.ld .ld-hold{align-items:flex-start;line-height:1.45;white-space:normal}');
    expect(css).toContain('.ld-rate{display:flex;flex-direction:column;gap:2px}');
  });

  it('puts the Load now label under its meter on a phone, where "9 in flight of 24 learned" and the bar do not fit one line', async () => {
    const css = await sheet('load.css');
    expect(phone(css)).toContain('.ld .ld-lim{flex-wrap:wrap;row-gap:4px}');
    expect(css.replace(/@media[\s\S]*?\n\}/g, '')).not.toContain('flex-wrap:wrap;row-gap:4px}'); // a desktop row keeps one line
  });

  it("keeps a model's types on one line on the Models list", async () => expect(await sheet('models-bulk.css')).toContain('.rg .rg-types{white-space:nowrap}'));

  it("keeps a ticked row's tint inside its card's round corners", async () => {
    const css = await sheet('registry.css');
    expect(css).toContain('.rg .card > .dtbl-wrap:last-child .dtbl tbody tr.sel:last-child > *{background:var(--violet-row)}');
    expect(css).toContain('.rg .card > .dtbl-wrap:last-child .dtbl tbody tr:last-child > :first-child{border-bottom-left-radius:10px}');
    expect(phone(css)).toContain('.rg .card > .dtbl-wrap:last-child .dtbl tbody tr:last-child{border-radius:0 0 10px 10px}');
  });

  it("moves a ticked foot row's tint onto its cells only where a row is a table row: a phone row is one block", async () => {
    const css = await sheet('registry.css');
    const desktop = [...css.matchAll(/@media \(min-width:768px\)\{([\s\S]*?)\n\}/g)].map((m) => m[1]).join('\n');
    for (const rule of [
      '.rg .card > .dtbl-wrap:last-child .dtbl tbody tr.sel:last-child{background:none}',
      '.rg .card > .dtbl-wrap:last-child .dtbl tbody tr.sel:last-child > *{background:var(--violet-row)}',
      '.rg .card > .dtbl-wrap:last-child .dtbl tbody tr:last-child > :first-child{border-bottom-left-radius:10px}',
      '.rg .card > .dtbl-wrap:last-child .dtbl tbody tr:last-child > :last-child{border-bottom-right-radius:10px}',
    ]) expect(desktop).toContain(rule);
    // On a phone the cells of a row are blocks with gaps between them: a tint on each would draw stripes.
    expect(css.replace(/@media \(min-width:768px\)\{[\s\S]*?\n\}/g, '')).not.toMatch(/tr\.sel:last-child( > \*)?\{/);
  });

  it('draws a picked name in mono in the editor drawers, and a placeholder in sans', async () => {
    expect(await sheet('settings-form.css')).toContain(
      ':is(.sf,.of) .sf-name .combo-in:not(:placeholder-shown),:is(.sf,.of) select.sf-name:not(.sel-ph){font-family:var(--mono);font-size:12.5px}');
  });

  it("lets a drawer block's description take the block's width, and lines Add a vendor up with the fields", async () => {
    const css = await sheet('settings-form.css');
    expect(css).toContain('.sf .sf-bd{margin:2px 0 0;font-size:12.5px;line-height:1.45;color:var(--muted)}');
    // The add button is flush in every form now, by the kit's own rule (ui/form.test.tsx).
    expect(css).not.toContain('.rowlist-add');
  });

  it('holds no avatar rule the History card does not use', async () => {
    const css = await sheet('registry.css');
    expect(css).not.toContain('.avatar.ag');
    expect(css).not.toContain('.avatar.sys');
  });

  // Replace's steps, tables, group rows, notes, fold and buttons are the kit's: its sheet has no rule that draws one.
  it("leaves Replace's group rows, its step numbers, its boxes and its fold to the kit", async () => {
    const css = await sheet('../replace/replace.css');
    for (const own of ['.rp-g ', '.rp-g{', '.rp-sh', '.rp-cmp th', '.rp-warns{', '.rp-new', '.rp-err', '.rp-more', 'border-radius:50%']) expect(css).not.toContain(own);
    expect(css).not.toMatch(/background:var\(--(amber|red|green)-bg\)/);
  });

  it("writes the model names of Replace's Now, after column in the text face: the code font is for an id", async () => {
    const css = await sheet('../replace/replace.css');
    // The cell holds two model names and a sentence: all of it is the table's own face and size.
    expect(css).toContain('.rp-page .rp-na{display:flex;flex-direction:column}');
    expect(css).not.toMatch(/\.rp-na[^{}]*\{[^}]*font-family/);
    expect(css).toContain('.rp-page .rp-na small{font-size:12px;color:var(--text-2)}');
  });

  it('keeps an operation\'s thinking level on one line', async () => {
    expect(await sheet('registry.css')).toContain('.rg .rg-think{white-space:nowrap}');
  });

  it('lays the operations list out flush: a line for the one group it shows, and no card rule of its own', async () => {
    const css = await sheet('registry.css');
    expect(css).toContain('.rg .rg-gline{display:flex;flex-wrap:wrap;align-items:center;gap:6px 12px;flex:none;min-height:44px;padding:6px 14px 6px 20px;border-top:1px solid var(--line);background:var(--well)}');
    expect(css).toContain('.rg .rg-flags{display:inline-flex;align-items:center;gap:6px}');
    // The kit docks the bulk bar under the list and hides the status header's word: the sheet has no rule for either.
    for (const gone of ['.rg-ops', '.rg-gh', '.rg-gbox', '.rg-gcount', '.rg-ticked', '.rg > .bulk-bar', '.rg-sr{']) expect(css).not.toContain(gone);
  });

  it("puts what a group sets on a line of its own under its name and tools on a phone", async () => {
    expect(phone(await sheet('registry.css'))).toContain('.rg .rg-gline .rg-gset{order:1;flex-basis:100%}');
  });

  it('lays a settings row out as label, then value with its source; on a phone, one column', async () => {
    const css = await sheet('registry.css');
    expect(css).toContain('.rg .rg-set{grid-template-columns:minmax(96px,auto) minmax(0,1fr)}');
    expect(css).toContain('.rg .kv dd > .rg-from{margin-left:8px}');
    expect(phone(css)).toContain('.rg .kv.rg-set{grid-template-columns:minmax(0,1fr);row-gap:2px}');
    expect(phone(css)).toContain('.rg .kv.rg-set dd > .rg-from{display:block;margin:2px 0 0}');
  });

  it('fits the operations table with every column ticked in a 1280px window, and says a phone row\'s numbers with their nouns', async () => {
    const css = await sheet('operations.css');
    // 6px at each side of a cell from 768px up, as the trace list's sheet does for its own table: with the kit's
    // 10px the eleven columns are 8px wider than the list.
    const wide = [...css.matchAll(/@media \(min-width:768px\)\{([\s\S]*?)\n\}/g)].map((m) => m[1]).join('\n');
    expect(wide).toContain('.rg .dtbl[aria-label="Operations"] :is(th,td):not(:first-child){padding-left:6px}');
    expect(wide).toContain('.rg .dtbl[aria-label="Operations"] :is(th,td):not(:last-child):not(.dtbl-ic){padding-right:6px}');
    // A phone's card has one shape: the calls and the error rate after their label, on the line the p95 chip is on,
    // and the chip and the cost after theirs.
    expect(phone(css)).toContain('.rg :is(.rg-n,.rg-lab)::before{content:attr(data-label) " ";');
    expect(phone(css)).toContain('.rg .dtbl-row > td:is(:has(.rg-n),:has(.rg-p95)){order:6}');
  });

  it('leaves an override row to the kit table: no grid of its own', async () => {
    // What an override sets still shows on a phone: OperationOverview.test.tsx reads it off the table's cells.
    expect(await sheet('registry.css')).not.toContain('.rg-ov');
  });

  it('lets a route bar wrap rather than cut a vendor name', async () => {
    const css = await sheet('registry.css');
    expect(css).toContain('.rg .rv .rbar{flex-wrap:wrap;height:auto;row-gap:3px}');
    expect(css).toContain('.rg .rv .rseg{min-width:fit-content;height:34px}');
  });

  it("lays a page's props out as two columns on a phone, and a model's upstream state as an amber line above its cards", async () => {
    const css = await sheet('registry.css');
    expect(phone(css)).toContain('.rg .props{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:10px 16px}');
    expect(css).toContain('.rg .props{display:flex;flex-wrap:wrap;gap:8px 20px;margin:0 0 20px;font-size:13px}');
    expect(css).toContain('.rg .rg-upn{margin:0 0 16px}');
    expect(css).not.toContain('.rg-upr');
  });

  it("keeps a name of a model's upstream line whole: it wraps as one piece, never at its hyphen", async () => {
    const css = await sheet('registry.css');
    // "large-" over "1" on a phone: a hyphen is a place a line may break. An inline block goes to the next line
    // whole, and one longer than the line still breaks inside it (the note's overflow-wrap), so nothing runs out.
    expect(css).toContain('.rg .rg-whole{display:inline-block;max-width:100%}');
    // Never nowrap: a name may be longer than a phone's line, and it must still wrap inside the note then.
    expect(css).not.toMatch(/\.rg \.rg-upn :is\(\.nm,\.ent\)\{white-space:nowrap\}/);
    expect(css).not.toMatch(/\.rg \.rg-whole\{[^}]*white-space:nowrap/);
  });

  // A model page's header ends in its More menu and Edit, at the right of a phone. The menu opens leftward from its
  // button, as the kit's does everywhere: a rule that opened it rightward would end it past the right edge.
  it("leaves a header's More menu to open as the kit's does on a phone", async () => {
    expect(await sheet('registry.css')).not.toContain('.more-list');
  });

  it("leaves the Models list's toolbar, its docked bar of ticked rows and its hidden status header to the kit", async () => {
    const css = await sheet('models-bulk.css');
    expect(css).not.toContain('.mb-tb');
    expect(css).not.toContain('.mb-chip');
    // The bar is the kit's dock "foot" and the header the kit's class sr: the sheet has no rule for either.
    expect(css).not.toContain('.bulk-bar');
    expect(css).not.toContain('.mb-dock');
    expect(css).not.toContain('.mb-sr');
  });

  it('draws the A/B split, the variant tags and the thinking track in greys, and the chosen level in text weight 600', async () => {
    const css = await sheet('registry.css');
    expect(css).toContain('.rg .wbar .a{background:var(--fill)}');
    expect(css).toContain('.rg .wbar .b,.rg .wbar .c{background:var(--line-strong)}');
    expect(css).toContain('.rg .vtag.b,.rg .vtag.c{background:transparent;box-shadow:inset 0 0 0 1px var(--line-strong);color:var(--text)}');
    expect(css).toContain('.rg .ladder i.f{background:var(--fill)}');
    expect(css).toContain('.rg .lad-l span.on{color:var(--text);font-weight:600}');
    expect(css).not.toMatch(/\.rg \.(wbar|vtag|ladder|lad-l)[^{]*\{[^}]*(violet|--sel)/);
  });

  it("draws a history entry's fold toggle as a grey line", async () => {
    expect(await sheet('registry.css')).toContain('.rg .chg .rg-fold{margin-top:2px;padding:0;border:0;background:none;font-size:12.5px;color:var(--muted)}');
  });

  it('sets the list prices in tabular figures on one line', async () => {
    expect(await sheet('models-bulk.css')).toContain('.rg .mb-rate,.rg .mb-out{white-space:nowrap;font-variant-numeric:tabular-nums}');
  });

  // A phone row is two lines, so the wide screen's stacked price is not drawn there (the kit's hide-phone): the sheet
  // has no phone rule for it, only the one-sentence price the kit's only-phone shows.
  it("gives a phone's In cell one sentence for both prices, and no phone rule for the stacked figure", async () => {
    const css = await sheet('models-bulk.css');
    expect(css).toContain('.rg .mb-phone{font-variant-numeric:tabular-nums}');
    expect(phone(css)).toBe('');
  });

  // The row's mark carries the amber of a change that waits (VendorList.test.tsx pins it), so the sheet colours
  // nothing amber of its own.
  it('puts the Vendors list in the shared page, leaves the amber to the row\'s mark, and lets a row menu open past the table', async () => {
    const css = await sheet('vendors-bulk.css');
    expect(css).not.toContain('.vb-page');
    expect(css).not.toContain('.vb-needs');
    expect(css).not.toContain('var(--amber)');
    expect(css).toContain('.rg .vb-list .dtbl-wrap.x:has(.more-list){overflow:visible}');
  });

  // Under 1440px Vendors.tsx leaves whole columns out (VendorList.test.tsx), so the row fits from 1024px up and
  // Privacy takes what is left: the sheet lets it give way from that width, not only from 1200px.
  it('lets the Vendors list fit from 1024px up: Privacy gives way there, and is cut at a fixed width only under it', async () => {
    const css = await sheet('vendors-bulk.css');
    expect(css).toContain('@media (min-width:1024px){\n  .rg .vb-list td:has(> .dtbl-v > .rg-priv){max-width:0}');
    expect(css).toContain('@media (min-width:768px) and (max-width:1023px){\n  .rg .vb-list .rg-badges > .pill:first-child{max-width:112px}');
    expect(css).not.toContain('1199px');
  });

  // The reason is one line in the secondary tone, a size down and a gap from the name, never a pill. A window from 768px to 1151px has no room for it
  // beside the columns that stay: there the mark's tooltip and the vendor's page say it.
  it('says why a vendor row\'s mark is not green in plain text, and leaves it to the mark where a window has no room', async () => {
    const css = await sheet('vendors-bulk.css');
    expect(css).toContain('.rg .vb-why{margin-left:6px;color:var(--muted);font-size:12.5px;font-weight:400;white-space:nowrap}');
    expect(css).toContain('@media (min-width:768px) and (max-width:1151px){\n  .rg .vb-list .vb-why{display:none}\n}');
  });

  it("centres the empty state inside a card's table, as the kit's empty state is elsewhere", async () => {
    // The kit pads a card's first cell 16px on the left, and that rule outranked its own for the empty row: a vendor
    // no model routes to said so 8px right of its card's middle. The kit's own rule now outranks it in every
    // card (styles/alignment.test.ts), so this screen has no rule of its own for it.
    expect(await sheet('../../styles/datatable.css')).toContain('.dtbl tr.dtbl-empty > td:has(> .empty){padding:0}');
    expect(await sheet('registry.css')).not.toContain('.dtbl-empty');
  });

  it('draws an unmet privacy check as an amber box', async () => {
    expect(await sheet('registry.css')).toContain(
      '.rg .rg-unmet{display:flex;gap:10px;align-items:flex-start;margin:6px 0 2px;padding:10px 12px;border-radius:8px;background:var(--amber-bg);font-size:13px;font-weight:400;color:var(--text)}');
  });
});
