// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/alerts.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('alerts stylesheet', () => {
  it('draws a scope as words on the line, with no box that could cut a descender', () => {
    // The kind is in the secondary tone; the name after it takes the row's own face and color.
    expect(css).toMatch(/\.al \.al-scope-k\{color:var\(--muted\)\}/);
    expect(css).toMatch(/\.al \.al-scope\{white-space:nowrap\}/);
    // The old chip cut its text in a block 22px high (al-where): no rule of it is left.
    expect(css).not.toMatch(/al-where/);
    // A filter as written is cut at its end only, on the line's own height.
    expect(css).toMatch(/\.al \.al-scope-f\{display:inline-block;max-width:240px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;vertical-align:bottom;line-height:inherit\}/);
    // In the opened alert it has the panel's width, and wraps.
    expect(css).toMatch(/\.al \.al-kv \.al-scope-f\{display:inline;max-width:none;white-space:normal;overflow-wrap:anywhere\}/);
  });

  it('writes Muted as a plain word in the secondary tone', () => {
    expect(css).toMatch(/\.al \.al-muted\{font-size:12\.5px;font-weight:400;color:var\(--muted\);white-space:nowrap\}/);
    expect(css).not.toMatch(/\.al-muted\{[^}]*background/);
  });

  it("gives the threshold's entry of the legend the dashed red swatch of its line", () => {
    expect(css).toMatch(/\.al \.al-chart i\.al-thr-k\{[^}]*background:repeating-linear-gradient\(90deg,var\(--series-fail\) 0 4px,transparent 4px 7px\)\}/);
  });

  it("restyles no part of the kit's charts or chips: the legend and the chips are drawn with the kit's classes as they are", () => {
    expect(css).not.toMatch(/\.(ch-[\w-]+|chip|chips)\b/);
  });

  it('folds the channels after the first into the "+1" chip only where the row has no room for them', () => {
    // Off by default: a wide window and a phone's row draw every channel.
    expect(css).toMatch(/\.al \.al-chans > \.al-rest\{display:none\}/);
    const fold = css.slice(css.indexOf('@media (min-width:768px) and (max-width:1359px)'));
    expect(fold).toMatch(/^@media \(min-width:768px\) and \(max-width:1359px\)\{\s*\.al \.al-chans > :nth-child\(n\+2\):not\(\.al-rest\)\{display:none\}\s*\.al \.al-chans > \.al-rest\{display:inline-flex\}\s*\}/);
  });

  it('colors with the tokens only', () => {
    expect(css).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgba?\(/);
  });
});
