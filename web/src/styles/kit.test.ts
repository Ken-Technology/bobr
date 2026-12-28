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

  it("keeps a header's actions on the title's line: the title gives way and is cut with an ellipsis", async () => {
    const rules = await phoneRules();
    // When the bar decides what fits on its line the title counts as its own width, guessed from the length of
    // its text, or as half the bar when it is longer. It grows to its own width at most, and takes nearly all the
    // room before the spacer does: the More button stays beside a long title, which is cut.
    expect(rules).toContain('.hdr-bar > .title{flex:999 1 min(calc(var(--title-ch,12) * .55em),50%);min-width:2.5em;max-width:max-content}');
    // The icon before the title is drawn on a phone too, and never squeezed.
    expect(rules).toContain('.hdr-bar > svg{flex:none}');
    const css = await sheet('kit.css');
    // The box that cuts reaches a sliver past the text, and its margin takes the sliver back: the title's tight
    // spacing would end the box inside the last letter's ink, and an r or a y would lose its right edge.
    expect(css).toContain('.hdr .title{margin:0 -.12em 0 0;padding-right:.12em;min-width:0;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.hdr .title{font-size:16px;font-weight:600;letter-spacing:-.01em;white-space:nowrap}');
  });

  it('grows a button under a thumb as the mock does: 36px, a small one 32px, and 34px in the bar of a panel or a sheet', async () => {
    // A finger needs 32px. On a phone the buttons stayed 30px, 28px and 26px, the wide screen's sizes.
    const rules = await phoneRules();
    expect(rules).toContain('.btn{height:36px;padding:0 12px}');
    expect(rules).toContain('.btn.sm,.btn.xs{height:32px}');
    expect(rules).toContain('.ph .btn,.ph-acts .btn{height:34px}');
    // A segment of a switch grows too; an icon-only one stays square.
    expect(rules).toContain('.seg button{height:30px}');
    expect(rules).toContain('.seg.ic button{width:30px}');
    // An icon button is drawn as large as before and takes a tap 7px above and below it.
    expect(rules).toContain('.ibtn::after{content:"";position:absolute;inset:-7px -4px}');
    // The phone's sizes come after the wide screen's in the sheet, so they win at the same weight.
    const css = await sheet('kit.css');
    expect(css.indexOf('.btn.xs{height:26px')).toBeLessThan(css.indexOf('.btn.sm,.btn.xs{height:32px}'));
    // A toast's button and the sign-in button keep the height their own rule gives them, a class heavier.
    expect(await sheet('toast.css')).toContain('.toast .btn.out{height:28px;');
    expect(css).toContain('.signin .btn.pri{width:100%;height:36px}');
  });

  it('scrolls a row of tabs or chips sideways, with no scrollbar', async () => {
    // At 390 px the inbox's chips cut "Quality" to "Q", and a budget list's chips wrapped one chip onto a line of its own.
    const rules = await phoneRules();
    expect(rules).toContain('.tabs,.seg{max-width:100%;overflow-x:auto;scrollbar-width:none}');
    expect(rules).toContain('.tabs::-webkit-scrollbar,.seg::-webkit-scrollbar{display:none}');
  });
});

// dark reads the dark theme's colors from tokens.css: the name of each token with its value.
async function dark(): Promise<Record<string, string>> {
  const css = await sheet('tokens.css');
  const block = css.slice(css.indexOf('.dark{'));
  return Object.fromEntries([...block.slice(0, block.indexOf('}')).matchAll(/(--[a-z0-9-]+):([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
}

// light reads the light theme's colors, the first block of tokens.css.
async function light(): Promise<Record<string, string>> {
  const css = await sheet('tokens.css');
  const block = css.slice(css.indexOf(':root{'));
  return Object.fromEntries([...block.slice(0, block.indexOf('}')).matchAll(/(--[a-z0-9-]+):([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
}

// color resolves a hex, var(--token) and color-mix(in srgb,a N%,b) over the tokens, to red, green and blue. A
// color mixed with transparent is drawn over the surface, which is what a person sees of it.
function color(value: string, tokens: Record<string, string>): number[] {
  const v = value.trim();
  if (v === 'transparent') return color('var(--surface)', tokens);
  const hex = /^#([0-9a-f]{6})$/i.exec(v);
  if (hex) return [0, 2, 4].map((i) => parseInt(hex[1].slice(i, i + 2), 16));
  const mix = /^color-mix\(in srgb,(.+?) (\d+)%,(.+)\)$/.exec(v);
  if (mix) {
    const [a, b, share] = [color(mix[1], tokens), color(mix[3], tokens), Number(mix[2]) / 100];
    return a.map((x, i) => x * share + b[i] * (1 - share));
  }
  return color(tokens[/^var\((--[a-z0-9-]+)\)$/.exec(v)![1]], tokens);
}

// contrast is the WCAG contrast ratio of two colors.
function contrast(a: number[], b: number[]): number {
  const lum = (c: number[]) => c.map((x) => x / 255).map((x) => (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4))
    .reduce((sum, x, i) => sum + x * [0.2126, 0.7152, 0.0722][i], 0);
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

describe('a field at rest', () => {
  it('has the ring every control at rest has, the hairline, and a focus ring of 3:1 or more on every surface a form is drawn on', async () => {
    // One ring for a control at rest: an outline button, a switch of segments, a field and the toolbar's search.
    // On the strong line a field read as the one with the focus beside the buttons and pickers of its row.
    const RING = 'box-shadow:inset 0 0 0 1px var(--line)';
    const kit = await sheet('kit.css');
    expect(/\.btn\.out\{([^}]*)\}/.exec(kit)![1]).toContain(RING);
    expect(/(?:^|\n)\.seg\{([^}]*)\}/.exec(kit)![1]).toContain(RING);
    const form = await sheet('form.css');
    // The rule that draws a field's is form.css's, pinned in ui/form.test.tsx.
    expect(form).toContain(`:root :is(.input,.combo-box,.combo-multi){${RING}}`);
    expect(/(?:^|\n)\.srch\{([^}]*)\}/.exec(await sheet('toolbar.css'))![1]).toContain(RING);
    // What says where the focus is stays strong: the violet ring, in both themes.
    expect(form).toContain(':root :is(.input:focus,.combo-box:focus-within,.combo-multi:focus-within){box-shadow:inset 0 0 0 1px var(--violet),');
    for (const tokens of [await light(), await dark()]) {
      for (const surface of ['--surface', '--sheet', '--raised']) {
        const under = color(`var(${surface})`, tokens);
        expect(contrast(color('var(--violet)', tokens), under), `--violet on ${surface}`).toBeGreaterThanOrEqual(3);
      }
    }
  });
});

describe('the refreshed rows, by their stylesheets', () => {
  it('shortens an id chip that has a width in its middle, and a header\'s only where the bar is short of room', async () => {
    const css = await sheet('kit.css');
    // The chip is at most as wide as it was told (IdChip maxWidth sets --id-max), and never wider than its place.
    expect(css).toContain('.idchip.mid{max-width:min(100%,var(--id-max,100%))}');
    // The id's two parts sit in a row: the start shrinks and ends in the ellipsis, the last four keep their width.
    expect(css).toContain('.idchip.mid > .idchip-v{display:flex}');
    expect(css).toContain('.idchip-a{flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.idchip-z{flex:none}');
    // A 32-character trace id is 247px: beside a title, tabs and three buttons it wrapped the bar at 1280px. From
    // 1440px the header has the room, and its chip is whole again.
    expect(css).toMatch(/@media \(min-width:1440px\)\{\s*\.hdr-bar > \.idchip\.mid\{max-width:100%\}\s*\}/);
    // The rules come after the chip's own, which they outweigh by a class.
    expect(css.indexOf('.idchip.mid{')).toBeGreaterThan(css.indexOf('.idchip{'));
  });

  it('cuts a long id in its chip with an ellipsis and never its copy icon', async () => {
    const css = await sheet('kit.css');
    // A 67-character id measured 491px in a 342px phone header, id and icon clipped.
    const chip = /\.idchip\{([^}]*)\}/.exec(css)![1];
    expect(chip).toContain('max-width:100%;min-width:0;');
    // It gives no room to its neighbors, so the title is cut first and a short id never is.
    expect(chip).toContain('flex:none;');
    expect(css).toContain('.idchip-v{min-width:0;overflow:hidden;text-overflow:ellipsis}');
    // The icon is an svg.i, which tokens.css keeps from shrinking.
    expect(await sheet('tokens.css')).toMatch(/svg\.i\{[^}]*flex:none/);
  });

  it("gives a header's tabs a row of their own on a phone, from the bar's left edge, as a section's tabs have", async () => {
    const rules = await phoneRules();
    // Plain tabs kept the wide screen's 14px left margin and shared a row with the actions.
    expect(rules).toContain('.hdr .tabs{order:3;flex-basis:100%;align-self:stretch;height:36px;margin:0 0 -9px}');
    // shell/sections.css sets the same row for section tabs, so those look as they did.
    const sections = await sheet('../shell/sections.css');
    expect(sections).toContain('.hdr .tabs.sec-tabs{order:3;flex-basis:100%;height:36px;margin:0 0 -9px;overflow-x:auto;scrollbar-width:none}');
  });

  it("runs a phone header's tabs from one edge of the header to the other, and fades a cut edge all the way out", async () => {
    const rules = await phoneRules();
    // The row ended 8px before the bar's padding and 16px before the header's edge, and its fade ended 8px before
    // that: a tab cut there ("Datasets" without its last letter, a sliver of "Review") read as a word cut short
    // in the middle of the header. The row now spans the header: its tabs start at the title's 16px, scroll
    // under both edges, and a cut edge fades over 32px to nothing at the header's own edge. The element name
    // outweighs shell/sections.css's rule for a section's tabs, whichever sheet loads last.
    expect(rules).toContain('header.hdr .hdr-bar > .tabs{flex-basis:calc(100% + 24px);max-width:none;margin:0 -8px -9px -16px;padding:0 16px;gap:16px}');
    // The fade starts where the cut tab does (--fade-start and --fade-end, which useSideScroll sets), 32px at least.
    expect(rules).toContain('header.hdr .hdr-bar > .tabs[data-more="end"]{-webkit-mask-image:linear-gradient(to right,#000 calc(100% - var(--fade-end,32px)),rgba(0,0,0,.35) calc(100% - var(--fade-end,32px)/2),transparent);mask-image:linear-gradient(to right,#000 calc(100% - var(--fade-end,32px)),rgba(0,0,0,.35) calc(100% - var(--fade-end,32px)/2),transparent)}');
    expect(rules).toContain('header.hdr .hdr-bar > .tabs[data-more="start"]{-webkit-mask-image:linear-gradient(to left,#000 calc(100% - var(--fade-start,32px)),rgba(0,0,0,.35) calc(100% - var(--fade-start,32px)/2),transparent);mask-image:linear-gradient(to left,#000 calc(100% - var(--fade-start,32px)),rgba(0,0,0,.35) calc(100% - var(--fade-start,32px)/2),transparent)}');
    expect(rules).toContain('header.hdr .hdr-bar > .tabs[data-more="both"]{-webkit-mask-image:linear-gradient(to right,transparent,rgba(0,0,0,.35) calc(var(--fade-start,32px)/2),#000 var(--fade-start,32px),#000 calc(100% - var(--fade-end,32px)),rgba(0,0,0,.35) calc(100% - var(--fade-end,32px)/2),transparent);mask-image:linear-gradient(to right,transparent,rgba(0,0,0,.35) calc(var(--fade-start,32px)/2),#000 var(--fade-start,32px),#000 calc(100% - var(--fade-end,32px)),rgba(0,0,0,.35) calc(100% - var(--fade-end,32px)/2),transparent)}');
    // That least fade is the room useSideScroll keeps between the tab that is on and an edge.
    const side = await sheet('../ui/sideScroll.ts');
    expect(side).toContain('const FADE = 32;');
  });

  it("folds a phone header's actions onto the title's line: the plain buttons into More, then the filled one to its icon", async () => {
    const rules = await phoneRules();
    const css = await sheet('kit.css');
    // More is in the page on a phone whenever a bar has buttons to fold, and drawn only in a folded bar.
    expect(css).toContain('.hdr-more{display:none}');
    expect(css.indexOf('.hdr-more{display:none}')).toBeLessThan(css.indexOf('@media (max-width:767px)'));
    expect(rules).toContain('.hdr-bar[data-acts] > .acts > .hdr-more{display:inline-flex}');
    // The buttons it holds are not drawn: the same buttons ui/kit.tsx lists in it (FOLDS).
    expect(rules).toContain('.hdr-bar[data-acts] > .acts > :is(button,a).btn:not(.pri):not([aria-haspopup]){display:none}');
    const kit = await sheet('../ui/kit.tsx');
    expect(kit).toContain("const FOLDS = ':scope > :is(button,a).btn:not(.pri):not([aria-haspopup])';");
    // Its menu opens from the bar's right edge, so it is never cut at the screen's left.
    expect(rules).toContain('.hdr-bar[data-acts] > .acts{position:relative}');
    expect(rules).toContain('.hdr-more > .more{position:static}');
    // The filled button as its icon: a square as high as the button, its words still in the page.
    expect(rules).toContain('.hdr-bar[data-acts="icons"] > .acts > .btn.pri:has(> svg:first-child){width:36px;padding:0;gap:0;font-size:0}');
    expect(rules).toContain('.hdr-bar[data-acts="icons"] > .acts > .btn.pri.sm:has(> svg:first-child){width:32px}');
  });

  it('keeps a few letters of the page name in a crumb line too long for its box, so no slash ends the line', async () => {
    expect(await sheet('kit.css')).toContain('.crumb-here{flex-shrink:999;min-width:2.5em;font-weight:500;color:var(--text-2)}');
  });

  it('takes a tap on a crumb or a quiet link 7px above and below it on a phone, without moving the layout', async () => {
    const rules = await phoneRules();
    // A crumb cuts its text (overflow:hidden), which would cut a pseudo-element too: its own box grows instead.
    // The line's own links only: a link in the menu of earlier pages is a menu row.
    expect(rules).toContain('.hdr-crumbs > a{margin:-7px -4px;padding:7px 4px}');
    expect(rules).toContain('.qlink{position:relative}');
    expect(rules).toContain('.qlink::after{content:"";position:absolute;inset:-7px -4px}');
  });

  it('takes a tap on an icon button 7px above and below it and 4px beside on a phone, drawn as large as before', async () => {
    const rules = await phoneRules();
    // A 30px button under a finger: the hit area grows to 38 by 44px, and the button's own box does not.
    expect(rules).toContain('.ibtn{position:relative}');
    expect(rules).toContain('.ibtn::after{content:"";position:absolute;inset:-7px -4px}');
    expect(rules).not.toMatch(/\.ibtn\{[^}]*(width|height)/);
  });

  it('shows the box of a failing, a warning, a passing and a running chip in dark, with text that reads on it', async () => {
    const [css, tokens] = [await sheet('chip.css'), await dark()];
    const surface = color('var(--surface)', tokens);
    // The failing chip has its own pair of reds (tokens.css), raised in the dark theme; the others take the theme's.
    expect(css).toContain('.chip.fail{background:var(--red-chip-bg);color:var(--red-chip)}');
    for (const [tone, text] of [['fail', '--red-chip'], ['warn', '--amber'], ['ok', '--green'], ['run', '--green']]) {
      const own = new RegExp(`\\.dark \\.chip\\.${tone}\\{background:([^;}]*)\\}`).exec(css);
      const box = color((own ?? new RegExp(`\\.chip\\.${tone}\\{background:([^;}]*);`).exec(css)!)[1], tokens);
      // The neutral chip's box stands 1.16:1 off the surface; the failing one stood 1.03:1, bare red text.
      expect(contrast(box, surface), tone).toBeGreaterThan(1.1);
      expect(contrast(color(`var(${text})`, tokens), box), tone).toBeGreaterThan(4.5);
    }
    // Colors come from the tokens only.
    expect(css).not.toMatch(/#[0-9a-f]{3,8}\b|rgba?\(|hsl/i);
  });

  it('gives an empty table outside a card the compact padding of one in a card', async () => {
    // datatable.css zeroes the cell's padding for an EmptyState, and kit.css made only one in a card or a panel compact:
    // a table on the page drew a 135px empty row.
    expect(await sheet('datatable.css')).toContain('.dtbl .dtbl-empty .empty{padding:28px 16px}');
    expect(await sheet('kit.css')).toContain('.empty.sm,.card .empty,.pbody .empty{padding:28px 16px}');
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

  it('marks a panel\'s title that has the focus with a line under its text, not a ring around the whole title line', async () => {
    const css = await sheet('kit.css');
    // The title is as wide as the bar: a ring around it read as a field.
    expect(css).toContain('.ph-t:focus-visible{outline:none;text-decoration:underline;text-decoration-color:var(--focus);text-decoration-thickness:2px;text-underline-offset:3px}');
    expect(css).toContain('.ph-t:focus:not(:focus-visible){outline:none}');
    // A sheet's title line also holds the muted line beside the title: only the title's own text is marked.
    const sht = await sheet('sheet.css');
    expect(sht).toContain('.sht .ph-t:focus-visible{text-decoration:none}');
    // The line is the title box's, not a text underline: an underline is drawn per run of text, so it sat at one
    // height under the kind ("operation", the text font) and at another under the name (the code font). The box
    // is as wide as its text while it is marked, and never wider than its place, so what Sheet measures holds.
    expect(sht).toContain('.sht .ph-t:focus-visible .sht-t{width:fit-content;max-width:100%;box-shadow:0 2px 0 var(--focus)}');
    expect(sht).not.toMatch(/\.sht-t\{[^}]*text-decoration:underline/);
    expect(sht).not.toMatch(/\.sht[^{]*:focus-visible[^{]*\{[^}]*text-decoration:underline/);
  });

  it('keeps the header bar on a phone as it wrapped before, under a crumb line that stays', async () => {
    const rules = await phoneRules();
    // shell/sections.css hangs the section tabs 9px below the bar: the bar keeps that padding.
    expect(rules).toContain('.hdr-bar,.hdr-crumbs + .hdr-bar{flex-wrap:wrap;height:auto;min-height:48px;row-gap:8px;padding:9px 8px 9px 16px}');
    expect(rules).toContain('.hdr-crumbs{height:34px;padding:8px 8px 0 16px}');
    expect(rules).not.toContain('.crumb.back');
    const css = await sheet('kit.css');
    // The page's name is real text in the line, not printed by CSS.
    expect(css).not.toContain('.crumb-here::after');
    expect(css).not.toContain('attr(data-label)');
    // The name is in the title below too, so a line too long for its box cuts the name before it cuts a crumb.
    expect(css).toContain('.crumb-here{flex-shrink:999;min-width:2.5em;font-weight:500;color:var(--text-2)}');
    expect(css).toContain('.hdr-crumbs > a,.crumb-here{min-width:0;overflow:hidden;text-overflow:ellipsis}');
  });

  it("draws the control a phone's crumb line folds its earlier pages into as a small grey box that takes a finger", async () => {
    const css = await sheet('kit.css');
    expect(css).toContain('.crumb-more{position:relative;display:inline-flex;align-items:center;justify-content:center;width:24px;height:20px;padding:0;border:0;border-radius:6px;background:var(--hover);color:var(--text-2);flex:none;transition:background-color 150ms var(--ease),color 150ms var(--ease)}');
    // Under the pointer and while its menu is open it is a step darker, in grey: violet is for what is selected.
    expect(css).toContain('.crumb-more:hover,.crumb-more[aria-expanded="true"]{background:var(--sel);color:var(--text)}');
    // A tap lands 7px above and below it, as on a crumb.
    expect(css).toContain('.crumb-more::after{content:"";position:absolute;inset:-7px -4px}');
    // The line's hover underline and its ellipsis are its own links', not the menu's rows'.
    expect(css).toContain('.hdr-crumbs > a:hover{color:var(--text);text-decoration:underline;text-underline-offset:3px}');
    expect(css).not.toMatch(/\.hdr-crumbs a[,{:]/);
  });

  it("outlines a page header's id chip, as the version chip beside a title is, and leaves every other id chip filled", async () => {
    const css = await sheet('kit.css');
    // The chip's own look is the grey ground.
    expect(/\.idchip\{([^}]*)\}/.exec(css)![1]).toContain('background:var(--hover);color:var(--muted);');
    // In a header's bar it is a hairline box with no fill, the look of chip.css's outlined chip.
    expect(css).toContain('.hdr-bar > .idchip{background:transparent;box-shadow:inset 0 0 0 1px var(--line);color:var(--text-2)}');
    expect(await sheet('chip.css')).toContain('.chip.ol{background:transparent;box-shadow:inset 0 0 0 1px var(--line)}');
    expect(css).toContain('.hdr-bar > .idchip:hover{background:var(--hover);color:var(--text)}');
    expect(css).toContain('.hdr-bar > .idchip svg{color:var(--muted)}');
    // The rules come after the chip's own, which they outweigh by a class.
    expect(css.indexOf('.hdr-bar > .idchip{')).toBeGreaterThan(css.indexOf('.idchip:hover{'));
  });

  it("lets a phone header's title take what its line has left when the bar says the actions would be alone under it", async () => {
    const rules = await phoneRules();
    // It counts as 4em at most when the bar decides what fits, so it is never cut to less than a few letters: a
    // button that does not fit beside that keeps a line of its own.
    expect(rules).toContain('.hdr-bar[data-title="tight"] > .title{flex-basis:min(calc(var(--title-ch,12) * .55em),4em)}');
    // After the title's own rule, which it outweighs by an attribute.
    expect(rules.indexOf('.hdr-bar[data-title="tight"] > .title{')).toBeGreaterThan(rules.indexOf('.hdr-bar > .title{'));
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
  });

  it('fades a row that scrolls sideways at the edge with more of it past it', async () => {
    const css = await sheet('kit.css');
    expect(css).toContain('[data-more="end"]{-webkit-mask-image:linear-gradient(to right,#000 calc(100% - var(--fade-end,32px)),transparent calc(100% - 8px));mask-image:linear-gradient(to right,#000 calc(100% - var(--fade-end,32px)),transparent calc(100% - 8px))}');
    expect(css).toContain('[data-more="start"]{-webkit-mask-image:linear-gradient(to left,#000 calc(100% - var(--fade-start,32px)),transparent calc(100% - 8px));mask-image:linear-gradient(to left,#000 calc(100% - var(--fade-start,32px)),transparent calc(100% - 8px))}');
    expect(css).toContain('[data-more="both"]{-webkit-mask-image:linear-gradient(to right,transparent 8px,#000 var(--fade-start,32px),#000 calc(100% - var(--fade-end,32px)),transparent calc(100% - 8px));mask-image:linear-gradient(to right,transparent 8px,#000 var(--fade-start,32px),#000 calc(100% - var(--fade-end,32px)),transparent calc(100% - 8px))}');
  });
});

describe('kit.css: the batch lanes', () => {
  it('marks every lane in a neutral color: a lane is told by its label, never by violet, amber or green', async () => {
    const css = await sheet('kit.css');
    const lanes = [...css.matchAll(/\.lane-(\w+)\{--lane:var\((--[\w-]+)\)\}/g)].map((m) => [m[1], m[2]]);
    expect(lanes).toEqual([['sync', '--text-2'], ['flex', '--muted'], ['batch', '--line-strong']]);
    // No rule anywhere in the sheet gives a lane another color.
    expect(css.match(/--lane:[^;}]*/g)).toHaveLength(3);
  });
});

describe('the ring of a field', () => {
  it('is drawn by form.css alone: kit.css and combobox.css keep no ring of their own under it', async () => {
    // form.css draws the ring of every field at rest, with the focus and with a problem, from :root, so it
    // outranks a field's own sheet. The older rules under it never showed and are gone.
    const form = await sheet('form.css');
    expect(form).toContain(':root :is(.input,.combo-box,.combo-multi){box-shadow:inset 0 0 0 1px var(--line)}');
    expect(form).toContain(':root :is(.input:focus,.combo-box:focus-within,.combo-multi:focus-within){');
    expect(form).toContain(':root :is(.input[aria-invalid="true"],.combo-box.bad,.combo-multi.bad){');
    const kit = await sheet('kit.css');
    expect(/(?:^|[}\s])\.input\{([^}]*)\}/.exec(kit)![1]).not.toContain('box-shadow');
    expect(kit).not.toContain('.input:focus');
    const combo = await sheet('combobox.css');
    const rings = combo.split('}').filter((rule) => /^\s*[^{]*\.combo-(box|multi)(?![a-z-])[^{]*\{[^}]*box-shadow/.test(rule));
    expect(rings).toEqual([]);
    // Every other part of the two boxes stays: their shape, their fill and the faded look of one turned off.
    expect(combo).toContain('.combo-box{display:flex;align-items:center;height:32px;border-radius:8px;background:var(--surface);cursor:text}');
    expect(combo).toContain('.combo-box.off,.combo-multi.off{opacity:.5;cursor:default}');
  });
});

describe('where a list and a page put what is in them', () => {
  it('positions both scrollers, so hidden words for a screen reader stay inside them', async () => {
    // .sr is position:absolute. With no positioned box between it and main, which clips, main held as much more than
    // it shows as the words stood down the page: 885px on an agent's page on a phone, 3,522px on Calls at 1280px.
    expect(await sheet('kit.css')).toMatch(/\.scroll\{[^}]*position:relative/);
    expect(await sheet('listbody.css')).toMatch(/\.lbody\{[^}]*position:relative/);
  });

  it('says where a list\'s row starts in one place: by what leads its rows on a wide screen, and on a phone', async () => {
    const css = await sheet('listbody.css');
    const [wide, phone] = [css.slice(css.indexOf('@media (min-width:768px)'), css.indexOf('@media (max-width:767px)')), css.slice(css.indexOf('@media (max-width:767px)'))];
    // A status with no checkbox stands at the table's own edge, and so does a list beside an open peek.
    expect(css).toMatch(/\.lbody\{--row-icon:20px;--row-name:46px;/);
    // A checkbox and a status, a checkbox alone, and neither: a list keeps no room for a column it does not have.
    const page = '.lbody:not(.panel *,.card *) > .dtbl-wrap > .dtbl';
    expect(wide).toContain(`${page}.can-sel:not(.brief){--row-icon:44px;--row-name:76px}`);
    expect(wide).toContain(`${page}.can-sel:not(.brief):not(:has(> colgroup > .dtbl-iccol)){--row-name:46px}`);
    expect(wide).toContain(`${page}:not(.brief,.can-sel):not(:has(> colgroup > .dtbl-iccol)){--row-name:20px}`);
    expect(phone).toContain('.lbody{--row-icon:16px;--row-name:44px}');
    // No rule pads a row's first cell to those places any longer: the cells that are there put the name there.
    expect(wide).not.toContain('padding-left:var(--row-icon)');
    expect(wide).not.toContain('padding-left:var(--row-name)');
  });
});

describe('kit.css: the page column, the sentence link and hidden text', () => {
  it('draws the page column 1064px wide with 20px gutters, as the mock does', async () => {
    const css = await sheet('kit.css');
    // It was 1000px with 28px gutters, so pages that wanted the mock's column each carried a class of their own.
    expect(css).toContain('.content{max-width:1064px;margin:0 auto;padding:24px 20px 56px}');
    expect(css).not.toContain('max-width:1000px');
    // A page with a table too wide for the column takes all the room.
    expect(css).toContain('.content.wide{max-width:none}');
    // A phone keeps its 16px gutters.
    expect(await phoneRules()).toContain('.content{padding:18px 16px 40px}');
  });

  it('draws a link in a sentence in the color and weight of the text with a thin quiet underline at rest, which takes the text color under the pointer and on keyboard focus, never in violet', async () => {
    const css = await sheet('kit.css');
    // Regular weight and the text's own color: a page of links read as bold words. The underline is what says it is
    // a link, so it is there at rest, 1px in the strong line color, 3px under the text; with none a person could not
    // tell a link from the sentence around it. Violet is for selection, focus and the active tab only.
    const link = /\.link\{([^}]*)\}/.exec(css)![1];
    expect(link).toBe('color:var(--text);font-size:13px;text-decoration-line:underline;text-decoration-thickness:1px;text-decoration-color:var(--line-strong);text-underline-offset:3px');
    expect(link).not.toContain('font-weight');
    // Under the pointer and on keyboard focus the line takes the color of the text; nothing else about it moves.
    expect(css).toContain('.link:hover,.link:focus-visible{text-decoration-color:var(--text)}');
    expect(css).not.toMatch(/\.link[^{]*\{[^}]*var\(--violet\)/);
    // Only these two rules set the look of .link in the kit's sheet.
    expect([...css.matchAll(/([^{}]*)\{[^}]*\}/g)].map((m) => m[1].trim()).filter((sel) => /\.link(?![\w-])/.test(sel))).toEqual(['.link', '.link:hover,.link:focus-visible']);
  });

  it('leaves a linked name plain at rest: its place in a column or a header says it is a link, and the underline shows under the pointer, on focus and while its card is open', async () => {
    const css = await sheet('kit.css');
    expect(/\.ent\{([^}]*)\}/.exec(css)![1]).toBe('color:inherit');
    expect(css).toContain('a.ent:hover,a.ent:focus-visible,a.ent[aria-describedby]{text-decoration:underline;text-decoration-thickness:1px;text-underline-offset:3px}');
  });

  it('keeps the look of a sentence link on every screen: no screen sheet underlines it at rest, takes its underline off or colors it', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string; readdirSync(path: string, options: { recursive: true }): string[] };
    const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
    const bad: string[] = [];
    for (const p of fs.readdirSync(src, { recursive: true }).map((x) => x.replace(/\\/g, '/')).filter((x) => x.endsWith('.css') && x !== 'styles/kit.css')) {
      const css = fs.readFileSync(`${src}/${p}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
      for (const m of css.matchAll(/([^{}]*)\{([^}]*)\}/g)) {
        if (/\.link(?![\w-])/.test(m[1]) && /text-decoration|(^|;)color:/.test(m[2])) bad.push(`${p}: ${m[1].trim()}`);
      }
    }
    expect(bad).toEqual([]);
  });

  it('has one class for text only a screen reader gets, with no exception: nothing else is rooted at sr', async () => {
    const css = await sheet('kit.css');
    // Every list carried its own copy of this rule (tl-sr, of-sr, chip-sr). It passed over a dialog while two eval
    // dialogs were rooted at .sr; their root is ev-run now, so the rule is the plain class.
    expect(css).toContain('.sr{position:absolute;width:1px;height:1px;margin:-1px;padding:0;border:0;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
    expect(css).not.toContain('.sr:not(');
    // No screen sheet styles .sr as something else.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string; readdirSync(path: string, options: { recursive: true }): string[] };
    const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
    const others = fs.readdirSync(src, { recursive: true }).map((x) => x.replace(/\\/g, '/')).filter((x) => x.endsWith('.css') && x !== 'styles/kit.css');
    expect(others.filter((x) => /(^|[^\w-])\.sr(?![\w-])/.test(fs.readFileSync(`${src}/${x}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')))).toEqual([]);
  });

  it('starts a side panel under the page header, 10px under its line, and leaves a drawer, a sheet and a peek where they are', async () => {
    const peek = await sheet('peek.css');
    const css = await sheet('kit.css');
    // The header is its bar (48px, or a 30px crumb line and 46px) and its 1px line. The graph's node panel sat
    // over the page's title and actions.
    expect(css).toContain('.view:has(.hdr){--hdr-h:49px}');
    expect(css).toContain('.view:has(.hdr-crumbs){--hdr-h:77px}');
    expect(css).toContain('.panel:not(.modal){top:calc(var(--hdr-h,0px) + 10px)}');
    // A floating peek lies over the header, on its scrim: its own sheet says so, a class heavier.
    expect(peek).toContain('.panel.peek:not(.modal){top:10px}');
    // The heights are the header's own.
    expect(css).toContain('.hdr-crumbs{display:flex;align-items:center;gap:6px;height:30px;');
    expect(css).toContain('.hdr-bar{display:flex;align-items:center;gap:10px;height:48px;');
    expect(css).toContain('.hdr-crumbs + .hdr-bar{height:46px}');
    expect(css).toContain('.hdr{flex:none;border-bottom:1px solid var(--line);');
    // On a phone a panel is the whole screen, the header under it.
    expect(await phoneRules()).toContain('.panel:not(.modal){top:0}');
    expect(peek.slice(peek.indexOf('@media (max-width:767px)'))).toContain('.panel.peek:not(.modal){top:0}');
  });
});
