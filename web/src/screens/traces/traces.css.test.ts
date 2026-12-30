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
  it("the bar's facts are laid out by the kit's rules, each whole on a line that wraps: this sheet has none for them", async () => {
    const css = await sheet();
    // The kit's peek lays each fact out as a part of the facts' own line, which wraps what does not fit onto a
    // second line of the bar, and gives the facts lines of their own on a phone (styles/peek.css). The trace's peek
    // had the same rules from before the kit did: a second copy would be left behind by the next change to the kit's.
    const kit = await sheet('../../styles/peek.css');
    expect(kit).toContain('.pk-meta > span{display:contents;');
    expect(kit).toContain('.pk-meta > span > *{flex:none;max-width:calc(100% - 8px);margin-left:8px;overflow:hidden;text-overflow:ellipsis}');
    const phone = block(kit, '@media (max-width:767px)');
    expect(phone).toMatch(/\.pk-meta\{[^}]*height:auto/);
    expect(phone).toContain('.pk-meta > span > *{max-width:calc(100% - 8px);overflow:hidden;text-overflow:ellipsis}');
    expect(css).not.toContain('.trp-fact');
    // The kit's own names for the box and the line are the kit's: this sheet does not take them.
    expect(css).not.toContain('.pk-meta');
  });

  it('the timeline indents its label by the tree row\'s own step and cap, and the bar of a step that failed is the failing series\' red', async () => {
    const css = await sheet();
    expect(css).toContain('.traces-page :is(.tv-row,.tv-tm-row){--step:18px;--cap:10;--in:calc(min(var(--depth),var(--cap)) * var(--step))}');
    expect(css).toMatch(/\.traces-page \.tv-main\{[^}]*padding:7px 8px 7px calc\(8px \+ var\(--in\)\)/);
    expect(css).toMatch(/\.traces-page \.tv-tm-label\{[^}]*padding-left:var\(--in\)/);
    // Every other bar keeps the first series' ink: only a row marked failed has a red bar.
    expect(css).toContain('.traces-page .tv-tm-bar{position:absolute;top:0;bottom:0;border-radius:3px;background:var(--series-1)}');
    expect(css).toContain('.traces-page .tv-tm-row.failed .tv-tm-bar{background:var(--series-fail)}');
  });

  it('why the trace failed is in the text\'s tone after its red mark; on a phone the step\'s name wraps and its id has a line of its own', async () => {
    const css = await sheet();
    expect(css).toMatch(/\.trb-why\{[^}]*font-size:13px;[^}]*color:var\(--text\)/);
    const phone = block(css, '@media (max-width:767px)');
    // The name is whole: it wraps, and the line break before the id is drawn here, after the name and the action.
    expect(phone).toMatch(/\.trb-detail \.sd-h h2\{[^}]*white-space:normal/);
    expect(phone).toContain(".trb-detail .sd-h::after{content:'';order:4;flex-basis:100%;height:0}");
    expect(phone).toMatch(/\.trb-detail \.sd-h \.idchip\{order:5;/);
    // The picker's name takes two lines when it must, and is not cut on one.
    expect(phone).toMatch(/\.trb-pick-b b\{[^}]*-webkit-line-clamp:2/);
    expect(phone).not.toMatch(/\.trb-pick-b b\{[^}]*white-space:nowrap/);
  });

  it("on a phone the trace's name keeps its width in the page's header, so the id wraps under it instead of cutting it; a flag in an eval action's empty line is not split from its value", async () => {
    const css = await sheet();
    expect(block(css, '@media (max-width:767px)')).toContain('.tv-page .tv-hdr .hdr-bar > .title{flex-basis:auto}');
    expect(css).toContain('.ev-pop .ev-flag{white-space:nowrap}');
  });

  it('a tree row keeps its cost at 1280px: the steps column is wide enough for four chips', async () => {
    const css = await sheet();
    expect(css).toContain('.trb-steps{display:flex;flex-direction:column;flex:0 0 292px;');
    const wide = block(css, '@media (min-width:1280px)');
    expect(wide).toContain('.trb-steps{flex-basis:320px}');
  });

  it('on the trace\'s own page the steps have half the width, 480px at least, from a 1024px window up; beside the list they stay narrow', async () => {
    const css = await sheet();
    const page = block(css, '@media (min-width:1024px)');
    expect(page).toContain('.tv-page .trb-steps{flex-basis:max(50%,480px)}');
    // No other width gives the page's column a size, and the step totals and the graph still take the whole body.
    expect(css.match(/\.tv-page \.trb-steps\{/g)).toHaveLength(1);
    expect(css).toContain('.trb.all .trb-steps{flex:1;border-right:0}');
    // The step has what is left, 308px in a 1024px window: a long status wraps in its row there and is not cut.
    expect(css).toContain('.sd .tv-own .tv-own-st{white-space:normal}');
  });

  it("on a phone the step picker's previous and next are 36px, a finger's width", async () => {
    const css = await sheet();
    expect(block(css, '@media (max-width:767px)')).toContain('.trb-pick .ibtn{width:36px;height:36px}');
  });
});
