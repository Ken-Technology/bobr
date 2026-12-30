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

describe('kit-more.css', () => {
  it('is loaded by the kit, which draws what it styles', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const kit = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../ui/kit.tsx`, 'utf8');
    expect(kit).toContain("import '../styles/kit-more.css';");
  });

  it('draws a small switch 26px high: 22px segments inside its 2px ring', async () => {
    const css = await sheet('kit-more.css');
    expect(css).toContain('div.seg.seg-sm button{height:22px;padding:0 8px;font-size:12px}');
    expect(css).toContain('div.seg.seg-sm.ic button{width:24px;padding:0}');
    // The switch's own padding is kit.css's.
    expect(await sheet('kit.css')).toContain('.seg{display:inline-flex;align-items:center;gap:2px;padding:2px;');
  });

  it('makes every switch 36px high on a phone, whatever its size and wherever it stands', async () => {
    const css = await sheet('kit-more.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // 32px segments inside the 2px ring: as high as a button there. A toolbar set its switch to 26px and a form
    // to 28px with a rule one class heavier than kit.css's phone rule, so the switch stayed small under a thumb.
    expect(phone).toContain('div.seg.seg-md button,div.seg.seg-sm button{height:32px;padding:0 12px;font-size:12.5px}');
    expect(phone).toContain('div.seg.seg-md.ic button,div.seg.seg-sm.ic button{width:32px;padding:0}');
    expect(await sheet('toolbar.css')).toContain('.tb .seg button{height:26px}');
    expect(await sheet('form.css')).toContain('.field .seg button{height:28px}');
    // The small size comes before the phone's in the sheet.
    expect(css.indexOf('div.seg.seg-sm button{height:22px')).toBeLessThan(css.indexOf('@media (max-width:767px)'));
  });

  it("draws a header's facts as one line of chips under the bar, inside the header's gutters", async () => {
    const css = await sheet('kit-more.css');
    expect(css).toContain('.hdr-facts{display:flex;flex-wrap:wrap;align-items:center;gap:6px;min-width:0;padding:0 14px 10px 20px}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.hdr-facts{padding:0 8px 10px 16px}');
  });

  it("keeps a header's facts 8px clear of the underline of the tabs over them, on a phone too", async () => {
    const css = await sheet('kit-more.css');
    // The tab that is on draws its underline at the bar's bottom edge, where the chips began. The rule names the
    // header that has tabs in its bar, so it outweighs the line's own padding in either block of the sheet.
    expect(css).toContain('.hdr:has(> .hdr-bar > .tabs) > .hdr-facts{padding-top:8px}');
    expect(css.indexOf('.hdr:has(> .hdr-bar > .tabs) > .hdr-facts{')).toBeLessThan(css.indexOf('@media (max-width:767px)'));
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).not.toContain('padding-top');
  });
  it("draws a phone header's status without its word when the bar says so, and with it otherwise", async () => {
    const css = await sheet('kit-more.css');
    const rules = css.slice(css.indexOf('@media (max-width:767px)'));
    // A StatusMark with its word and a Status hold the word as text: with no font size it is not drawn, and the
    // icon or the dot, sized in pixels, is.
    expect(rules).toContain('.hdr-bar[data-word="off"] > :is(.si-w,.st),.hdr-bar[data-word="off"] > :not(.title,.tabs,.acts) :is(.si-w,.st){gap:0;font-size:0}');
    expect(await sheet('chip.css')).toContain('.si{position:relative;display:inline-block;width:16px;height:16px;');
    // A StatusIcon that carries the name has its word in a span after it: not drawn in a bar that dropped the
    // word, and drawn in one that did not, whatever a screen's own sheet says of it on a phone.
    expect(rules).toContain('header.hdr .hdr-bar[data-word="off"] .si[role="img"] + span[aria-hidden="true"]{display:none}');
    expect(rules).toContain('header.hdr .hdr-bar:not([data-word="off"]) .si[role="img"] + span[aria-hidden="true"]{display:inline}');
    // The rules are in this sheet and not in kit.css: the status icon is chip.css's, and a first sheet that
    // names it would clash with it (classClash.test.ts).
    expect(await sheet('kit.css')).not.toMatch(/\.si(-w)?[^a-z-]/);
    // The same shapes ui/kit.tsx reads as a status's word.
    const kit = await sheet('../ui/kit.tsx');
    expect(kit).toContain("const NAMED = '.si-w, .st';");
    expect(kit).toContain('const WORDS = `${NAMED}, .si[role="img"] + span[aria-hidden="true"]`;');
  });

  it('draws a failing note as the red tint with a red icon and its word in red, the sentence in the text color', async () => {
    const css = await sheet('kit-more.css');
    // A purge or a download that failed: red is for failing only, and the color is never the one thing that says
    // so. The note has the failing icon and starts with its word in bold ("Purge failed:"); the reason after it
    // reads in the text's own color, as a warning's sentence does.
    expect(css).toContain('.note.fail{background:var(--red-bg);box-shadow:none;color:var(--text)}');
    expect(css).toContain('.note.fail > svg{color:var(--red)}');
    expect(css).toContain('.note.fail b{font-weight:600;color:var(--red)}');
    // After the warning in the sheet: a note that is both is the failing one.
    expect(css.indexOf('.note.fail{')).toBeGreaterThan(css.indexOf('.note.warn > svg{'));
  });

  it('draws a note line, and a warning as the amber tint with an amber icon and its words in the text color', async () => {
    const css = await sheet('kit-more.css');
    // One sentence beside a step's fields, its icon on the first line of a sentence that wraps.
    expect(css).toContain('.note{display:flex;align-items:flex-start;gap:8px;margin:0;padding:9px 12px;border-radius:8px;background:var(--well);box-shadow:inset 0 0 0 1px var(--line);font-size:13px;line-height:1.45;color:var(--text-2);overflow-wrap:anywhere}');
    expect(css).toContain('.note > svg{flex:none;margin-top:2px;color:var(--muted)}');
    // The quickstart's key step and a trace's stale line drew this by hand, one with amber words and one with
    // muted ones: the icon says warning, and the sentence reads in the text's own color.
    expect(css).toContain('.note.warn{background:var(--amber-bg);box-shadow:none;color:var(--text)}');
    expect(css).toContain('.note.warn > svg{color:var(--amber)}');
    // Amber is the only warning color, and no note is violet or green. Red is the failing note's alone.
    expect(css).not.toMatch(/\.note[^{]*\{[^}]*var\(--(violet|green)/);
    expect(css.match(/\.note[^{]*\{[^}]*var\(--red[^}]*\}/g)?.every((rule) => rule.startsWith('.note.fail'))).toBe(true);
    // The sheet's own class: no other sheet draws a .note.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string; readdirSync(path: string): string[] };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    for (const name of fs.readdirSync(dir).filter((f) => f.endsWith('.css') && f !== 'kit-more.css')) {
      expect(fs.readFileSync(`${dir}/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, ''), name).not.toMatch(/(^|[\s,>+~(}])\.note(?![\w-])/);
    }
  });
});
