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
    expect(css).toContain('.seg.seg-sm button{height:22px;padding:0 8px;font-size:12px}');
    expect(css).toContain('.seg.seg-sm.ic button{width:24px;padding:0}');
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
    expect(css.indexOf('.seg.seg-sm button{height:22px')).toBeLessThan(css.indexOf('@media (max-width:767px)'));
  });

  it("draws a header's facts as one line of chips under the bar, inside the header's gutters", async () => {
    const css = await sheet('kit-more.css');
    expect(css).toContain('.hdr-facts{display:flex;flex-wrap:wrap;align-items:center;gap:6px;min-width:0;padding:0 14px 10px 20px}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.hdr-facts{padding:0 8px 10px 16px}');
  });

  it('draws a link button like a button: no underline, and faint while it is off', async () => {
    const css = await sheet('kit-more.css');
    expect(css).toContain('a.btn-a{text-decoration:none}');
    expect(css).toContain('a.btn-a[aria-disabled="true"]{pointer-events:none}');
  });
});
