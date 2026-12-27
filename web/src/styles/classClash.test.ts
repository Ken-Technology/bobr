// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// Every sheet ends up in one page, so a class is one name for the whole app. A new kit sheet that takes a
// name another sheet uses restyles that sheet's part the day a page loads both: the search field's root was
// the settings form's, and the filter builder's was the route bar's fallback segment. These read every
// stylesheet under src as text and fail on such a name, with the class and the files.
//
// Three words. A sheet starts a rule with a class when a selector of it begins with that class (.tb,
// .tb > .seg, .btn.pick): its rules reach every element with the class. It starts one bare when the class
// stands alone there (.tb, .tb > .seg, not .btn.pick). A class is the kit's own when a first sheet starts a
// rule with it (.btn, .input, .panel): new sheets build on those, on their own part or inside it.

// The kit's first sheets, older than this test. Every other file in src/styles is a new sheet and is held to
// the rules below.
const FIRST = new Set([
  'bulk.css', 'combobox.css', 'datatable.css', 'daterange.css', 'entity.css', 'form.css', 'kit.css', 'menu.css',
  'object-editor.css', 'pickers.css', 'rename.css', 'route.css', 'tokens.css', 'undo.css', 'valuerows.css', 'whereused.css',
]);

// Sharing that is meant, as "<class>: <new sheet>", each with why. Keep it small: a new part gets a name of
// its own.
const MEANT = new Set<string>([
  // The toolbar's row is toolbar.css's; filterbuilder.css places the builder's button and chips in that row.
  'tb: styles/filterbuilder.css',
  // The list beside a peek is peek.css's. datatable.css names it only as the place where a table drops
  // columns, and toolbar.css as the place where the toolbar's padding tightens.
  'peek-layout: styles/peek.css',
  'peek-list: styles/peek.css',
  'peek-layout: styles/toolbar.css',
]);

// Clashes that were here when this test was written, in files of other changes, as "<class>: <new sheet>".
// Add none; a line whose clash is fixed can go.
const KNOWN = new Set<string>([
  // menus.css opens a popover upward with .pop.up, as combobox.css and menu.css do with their lists, and the
  // upstream screen's root is .up{display:flex;flex-direction:column;flex:1;min-height:0}: with that screen's
  // sheet in the page, a popover that opens upward is laid out as that root.
  'up: styles/menus.css',
]);

interface Fs {
  readFileSync(path: string, encoding: 'utf8'): string;
  readdirSync(path: string, options: { recursive: true }): string[];
}

interface Sheet {
  name: string; // the path under src: "styles/toolbar.css"
  fresh: boolean; // a new kit sheet
  first: boolean; // one of the kit's first sheets
  classes: Set<string>; // every class in a selector
  starts: Set<string>; // every class a rule starts with
  bare: Set<string>; // every class a rule starts with bare
}

// selectorsOf is the selectors of a sheet's rules, one per comma: the text before each "{" that is not an
// at-rule's, without comments. A rule inside @media is read like any other.
function selectorsOf(css: string): string[] {
  const out: string[] = [];
  for (const m of css.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{};]*)\{/g)) {
    const prelude = m[1].trim();
    if (prelude === '' || prelude.startsWith('@')) continue;
    let depth = 0;
    let cur = '';
    for (const ch of prelude) {
      if (ch === '(') depth++;
      if (ch === ')') depth--;
      if (ch === ',' && depth === 0) {
        out.push(cur.trim());
        cur = '';
      } else {
        cur += ch;
      }
    }
    out.push(cur.trim());
  }
  return out;
}

const NAME = '-?[A-Za-z_][\\w-]*';

function read(name: string, css: string): Sheet {
  const classes = new Set<string>();
  const starts = new Set<string>();
  const bare = new Set<string>();
  for (const sel of selectorsOf(css)) {
    // A quoted attribute value is no class: [href$=".css"].
    const text = sel.replace(/"[^"]*"|'[^']*'/g, '');
    for (const m of text.matchAll(new RegExp(`\\.(${NAME})`, 'g'))) classes.add(m[1]);
    const lead = new RegExp(`^\\.(${NAME})(\\.)?`).exec(text);
    if (lead) starts.add(lead[1]);
    if (lead && !lead[2]) bare.add(lead[1]);
  }
  const inKit = name.startsWith('styles/');
  const first = inKit && FIRST.has(name.slice('styles/'.length));
  return { name, fresh: inKit && !first, first, classes, starts, bare };
}

async function sheets(): Promise<Sheet[]> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as Fs;
  const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
  return fs.readdirSync(src, { recursive: true })
    .map((p) => p.replace(/\\/g, '/'))
    .filter((p) => p.endsWith('.css'))
    .sort()
    .map((p) => read(p, fs.readFileSync(`${src}/${p}`, 'utf8')));
}

// clashes is every clash of the sheets, as "<class>: <new sheet>" with the other files after it.
function clashes(all: Sheet[]): Map<string, string> {
  const out = new Map<string, string>();
  const fresh = all.filter((s) => s.fresh);
  const kit = new Set(all.filter((s) => s.first).flatMap((s) => [...s.starts]));
  fresh.forEach((a, i) => {
    for (const c of a.classes) {
      const others = all.filter((b) => b !== a && b.classes.has(c));
      let why = '';
      if (kit.has(c)) {
        // The kit's own class: built on (.btn.pick) or styled inside a part (.tb .seg), never taken over.
        if (a.bare.has(c)) why = `starts a rule with the kit's own class, bare; it is in ${others.filter((b) => b.first).map((b) => b.name).join(', ')}`;
      } else {
        // Any other class: a clash when one side starts a rule with it, so its rules reach the other's part.
        const hit = others.filter((b) => !b.fresh && (a.starts.has(c) || b.starts.has(c)));
        if (hit.length) why = `is also in ${hit.map((b) => b.name).join(', ')}`;
        // Two new sheets: both start a rule with it.
        const twin = fresh.slice(i + 1).filter((b) => a.starts.has(c) && b.starts.has(c));
        if (!why && twin.length) why = `also starts a rule in ${twin.map((b) => b.name).join(', ')}`;
      }
      if (why) out.set(`${c}: ${a.name}`, why);
    }
  });
  return out;
}

describe('class names across the stylesheets', () => {
  it('reads the selectors of a sheet', () => {
    const css = '/* .gone{} */.a,.b > .c:not(.d,.e){x:1}@media (max-width:767px){.f.a .g{y:.5px}}@keyframes k{from{o:0}}a[href$=".css"]{z:1}';
    expect(selectorsOf(css)).toEqual(['.a', '.b > .c:not(.d,.e)', '.f.a .g', 'from', 'a[href$=".css"]']);
    const s = read('styles/x.css', css);
    expect([...s.classes].sort()).toEqual(['a', 'b', 'c', 'd', 'e', 'f', 'g']);
    expect([...s.starts].sort()).toEqual(['a', 'b', 'f']);
    expect([...s.bare].sort()).toEqual(['a', 'b']);
    expect([s.fresh, read('styles/kit.css', '').fresh, read('screens/x/x.css', '').fresh]).toEqual([true, false, false]);
  });

  it('names the clashes this test was written for, and lets a new sheet build on the kit', () => {
    const found = (...all: Sheet[]) => [...clashes(all).keys()];
    const kit = read('styles/kit.css', '.btn{x:1}.btn.gh{x:1}.seg{x:1}.input{x:1}');
    // The search field took the settings form's root class.
    expect(found(kit, read('styles/toolbar.css', '.sf{x:1}.sf > input{x:1}'), read('screens/registry/settings-form.css', '.sf{y:1}.sf .sf-f{y:1}')))
      .toEqual(['sf: styles/toolbar.css']);
    // The filter builder's root was a state of the route bar's segment.
    expect(found(kit, read('styles/filterbuilder.css', '.fb > *{x:1}'), read('styles/route.css', '.rseg.fb{y:1}'))).toEqual(['fb: styles/filterbuilder.css']);
    // A screen's root is a state word of a new sheet's part.
    expect(found(kit, read('styles/menus.css', '.pop.up{x:1}'), read('screens/upstream/upstream.css', '.up{y:1}'))).toEqual(['up: styles/menus.css']);
    // Two new sheets start a rule with one class.
    expect(found(kit, read('styles/a.css', '.card{x:1}'), read('styles/b.css', '.card.wide{y:1}'))).toEqual(['card: styles/a.css']);
    // A new sheet takes over a class of the kit.
    expect(found(kit, read('styles/a.css', '.seg{x:1}'))).toEqual(['seg: styles/a.css']);
    // Building on the kit, and a state word under two parts, are no clash.
    expect(found(kit, read('styles/a.css', '.tb .seg button{x:1}.btn.pick{x:1}.tb > .btn.gh{x:1}.chip.ok{x:1}.fchip .k{x:1}'),
      read('screens/x/x.css', '.x .btn{y:1}.x-dot.ok{y:1}.x-num .k{y:1}'))).toEqual([]);
  });

  it('finds every sheet, and the first ones by name', async () => {
    const all = await sheets();
    const fresh = all.filter((s) => s.fresh).map((s) => s.name);
    expect(fresh).toContain('styles/toolbar.css');
    expect(fresh).toContain('styles/filterbuilder.css');
    expect(all.filter((s) => !s.name.startsWith('styles/')).length).toBeGreaterThan(50);
    // A first sheet that is gone would leave a name here that guards nothing.
    const names = new Set(all.map((s) => s.name));
    expect([...FIRST].filter((n) => !names.has(`styles/${n}`))).toEqual([]);
  });

  it('no new kit sheet takes a class another sheet uses', async () => {
    const found = [...clashes(await sheets())].filter(([k]) => !MEANT.has(k) && !KNOWN.has(k)).map(([k, why]) => `.${k} ${why}`);
    expect(found).toEqual([]);
  });
});
