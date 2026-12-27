// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheet, without its comments.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/traces.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
// block is the rules of the first media query that starts with head.
const block = (css: string, head: string) => {
  const from = css.indexOf(`${head}{\n`);
  return from < 0 ? '' : css.slice(from, css.indexOf('\n}', from));
};

describe('traces.css: a trace beside its list', () => {
  it("the bar's facts give way one at a time, the last first: each is a part of the bar's line, which is cut after one line", async () => {
    const css = await sheet();
    // The kit draws the facts in one box that is whole or gone (styles/peek.css). Here the box is not a box, so
    // each fact is laid out by the line itself, which wraps what does not fit onto a line that is not shown.
    expect(css).toContain('.trp :has(> .trp-fact){display:contents}');
    expect(css).toContain('.trp .trp-fact{flex:none;margin-left:8px}');
    // No rule hides a fact by the window's width: what fits is shown.
    expect(css).not.toMatch(/\.trp-fact[^{}]*\{[^}]*display:none/);
    // On a phone the line of facts is as tall as they need, and a long fact is cut inside it.
    const phone = block(css, '@media (max-width:767px)');
    expect(phone).toContain('.trp :has(> * > .trp-fact){height:auto}');
    expect(phone).toContain('.trp .trp-fact{max-width:calc(100% - 8px);overflow:hidden;text-overflow:ellipsis}');
    // The kit's own names for the box and the line are the kit's: this sheet does not take them.
    expect(css).not.toContain('.pk-meta');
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
