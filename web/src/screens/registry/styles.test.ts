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
  it('stacks a Used by row and a Replace row on a phone: the name, then its phrase under it', async () => {
    const used = await sheet('../../styles/whereused.css');
    expect(used).toContain('@media (max-width:640px){.wu-groups.wu-two{columns:1;column-rule:none}.wu-row{grid-template-columns:minmax(0,1fr);row-gap:2px}.wu-wh{white-space:normal}}');
    // The 640 px block is the last one in replace.css: the rules must sit after its opening.
    const css = await sheet('../replace/replace.css');
    const at = css.indexOf('@media (max-width: 640px){');
    expect(at).toBeGreaterThan(-1);
    expect(css.slice(at)).toContain('.rp-page .rp-now li{flex-direction:column;align-items:flex-start;gap:2px}');
    expect(css.slice(at)).toContain('.rp-page .rp-where{margin-left:0;font-size:12.5px}');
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
    expect(css).toContain('.sf .rowlist-add{margin-left:-10px}');
  });

  it('holds no avatar rule the History card does not use', async () => {
    const css = await sheet('registry.css');
    expect(css).not.toContain('.avatar.ag');
    expect(css).not.toContain('.avatar.sys');
  });

  it("draws Replace's group headers white between hairlines, as the Used by card's", async () => {
    const css = await sheet('../replace/replace.css');
    expect(css).toContain('.rp-page .rp-g h3{margin:0;padding:8px 16px;border-top:1px solid var(--line);border-bottom:1px solid var(--line);font-size:12.5px;font-weight:600;color:var(--text-2)}');
    expect(css).toContain('.rp-page .rp-g h3 + .rp-now > li:first-child{border-top:0}');
    expect(css).not.toMatch(/\.rp-g h3\{[^}]*background/);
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
    expect(phone(css)).toContain('.rg :is(.rg-n-calls,.rg-n-errors)::after{content:" " attr(data-unit);');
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

  // A model page's More menu is the first of its header's actions. Opened leftward from its button, as a menu opens
  // elsewhere, it would end past a phone's left edge; Edit and Replace everywhere to its right leave it room.
  it("opens a header's first More menu rightward on a phone, inside the page", async () => {
    expect(phone(await sheet('registry.css'))).toContain('.rg .hdr .acts > .more:first-child .more-list{right:auto;left:0}');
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

  it("sets a phone's In cell at the left of its card, as Out and every other value are", async () => {
    const p = phone(await sheet('models-bulk.css'));
    expect(p).toContain('.rg .mb-price{align-items:flex-start}');
    expect(p).toContain('.rg .mb-price small{text-align:left}');
    expect(p).toContain('.rg .mb-rate{white-space:normal}');
  });

  it('puts the Vendors list in the shared page, says Needs you in amber, and lets a row menu open past the table', async () => {
    const css = await sheet('vendors-bulk.css');
    expect(css).not.toContain('.vb-page');
    expect(css).toContain('.rg .vb-needs{color:var(--amber)}');
    expect(css).toContain('.rg .vb-list .dtbl-wrap.x:has(.more-list){overflow:visible}');
  });

  it('draws an unmet privacy check as an amber box', async () => {
    expect(await sheet('registry.css')).toContain(
      '.rg .rg-unmet{display:flex;gap:10px;align-items:flex-start;margin:6px 0 2px;padding:10px 12px;border-radius:8px;background:var(--amber-bg);font-size:13px;font-weight:400;color:var(--text)}');
  });
});
