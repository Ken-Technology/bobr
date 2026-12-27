// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheet, without its comments.
async function sheet(name = 'traces.css'): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
// block is the rules of the first media query that starts with head.
const block = (css: string, head: string) => {
  const from = css.indexOf(`${head}{\n`);
  return from < 0 ? '' : css.slice(from, css.indexOf('\n}', from));
};

describe('traces.css: a trace beside its list', () => {
  it("the bar's facts give way one at a time, the last first, by the kit's rules: this sheet has none for them", async () => {
    const css = await sheet();
    // The kit's peek lays each fact out as a part of the bar's own line, which wraps what does not fit onto a line
    // that is not shown, and gives the facts lines of their own on a phone (styles/peek.css). The trace's peek had
    // the same rules from before the kit did: a second copy would be left behind by the next change to the kit's.
    const kit = await sheet('../../styles/peek.css');
    expect(kit).toContain('.pk-meta > span{display:contents;');
    expect(kit).toContain('.pk-meta > span > *{flex:none;margin-left:8px}');
    const phone = block(kit, '@media (max-width:767px)');
    expect(phone).toMatch(/\.pk-meta\{[^}]*height:auto/);
    expect(phone).toContain('.pk-meta > span > *{max-width:calc(100% - 8px);overflow:hidden;text-overflow:ellipsis}');
    expect(css).not.toContain('.trp-fact');
    // The kit's own names for the box and the line are the kit's: this sheet does not take them.
    expect(css).not.toContain('.pk-meta');
  });

  it('the timeline indents its label by the tree row\'s own step and cap, and leaves a failed step\'s red to its mark', async () => {
    const css = await sheet();
    expect(css).toContain('.traces-page :is(.tv-row,.tv-tm-row){--step:18px;--cap:10;--in:calc(min(var(--depth),var(--cap)) * var(--step))}');
    expect(css).toMatch(/\.traces-page \.tv-main\{[^}]*padding:7px 8px 7px calc\(8px \+ var\(--in\)\)/);
    expect(css).toMatch(/\.traces-page \.tv-tm-label\{[^}]*padding-left:var\(--in\)/);
    expect(css).not.toMatch(/\.tv-tm-bar\{[^}]*--red/);
  });

  it('a tree row keeps its cost at 1280px: the steps column is wide enough for four chips', async () => {
    const css = await sheet();
    expect(css).toContain('.trb-steps{display:flex;flex-direction:column;flex:0 0 292px;');
    const wide = block(css, '@media (min-width:1280px)');
    expect(wide).toContain('.trb-steps{flex-basis:320px}');
    // The page's own column is wider still, and its rule comes later, so it wins.
    expect(wide.indexOf('.tv-page .trb-steps{flex-basis:360px}')).toBeGreaterThan(wide.indexOf('.trb-steps{flex-basis:320px}'));
  });

  it("on a phone the step picker's previous and next are 36px, a finger's width", async () => {
    const css = await sheet();
    expect(block(css, '@media (max-width:767px)')).toContain('.trb-pick .ibtn{width:36px;height:36px}');
  });
});
