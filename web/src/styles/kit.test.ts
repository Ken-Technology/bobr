// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheet: the rules inside the phone block.
async function phoneRules(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  const css = fs.readFileSync(`${dir}/kit.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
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
});
