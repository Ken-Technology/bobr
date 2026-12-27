// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// Every sheet ends up in one page, so a class is one name for the whole app. A new kit sheet that picks a
// name a screen already uses restyles that screen the day a page imports both. These read every stylesheet
// under src as text and fail on such a name.

// The kit's first sheets. Their classes are the shared vocabulary every screen builds on, and they are older
// than this test. Every other file in src/styles is a new sheet and is held to the rules below.
const FIRST = new Set([
  'bulk.css', 'combobox.css', 'datatable.css', 'daterange.css', 'entity.css', 'form.css', 'kit.css', 'menu.css',
  'object-editor.css', 'pickers.css', 'rename.css', 'route.css', 'tokens.css', 'undo.css', 'valuerows.css', 'whereused.css',
]);

// The kit's own vocabulary: classes of the first sheets that a new sheet builds on or styles inside its own
// part.
const KIT = new Set([
  'btn', // the button: menus.css draws a picker's button, toolbar.css orders a plain one in the row on a phone
  'gh', // the ghost button, with btn
  'ibtn', // the icon button: views.css sizes the one in a saved view's row
  'input', // the text field: filterbuilder.css sizes the builder's fields
  'menu-row', // a menu's row: menus.css and views.css draw the rows of their own menus
  'mono', // the mono face: chip.css sets a chip in it
  'peek-layout', // the list beside a peek (datatable.css): toolbar.css tightens the toolbar's padding there
  'peek-list', // with peek-layout
  's14', // an icon's size (tokens.css): chip.css sizes the status icon by it
  'seg', // the segmented switch: toolbar.css sizes the one in a toolbar
]);

// State words: a class that says how a part is, written on a part or under one in every sheet (.chip.ok,
// .menu-row .tick). They are shared by design, and safe only while no sheet starts a rule with one: a rule
// that does would reach every part in that state. A test below holds that.
const STATE = new Set([
  'err', // has an error: the search field, an object editor's note
  'fail', // failed: a chip, a status
  'ok', // passed: a chip, a status
  'on', // selected: a menu row, a tab, a day
  'pick', // a picker: a button that picks (menus.css), a table rows are picked in (a screen's)
  'tick', // the tick of a selected menu row, a tick on a chart's axis
  'warn', // warns: a chip, a status
]);

// Clashes that were here when this test was written, in files of other changes. Add none; a line whose clash
// is fixed can go.
const KNOWN = new Set([
  // menus.css opens a popover upward with .pop.up, as combobox.css and menu.css do, and the upstream screen's
  // root is .up{display:flex;flex-direction:column;flex:1;min-height:0}: with that screen's sheet loaded a
  // popover that opens upward becomes a column that fills its parent.
  'up',
]);

// Classes two new sheets may both start a rule with, each with why.
const SHARED_START = new Set([
  'tb', // the toolbar's row (toolbar.css): filterbuilder.css places the builder's button and chips in it
]);

interface Fs {
  readFileSync(path: string, encoding: 'utf8'): string;
  readdirSync(path: string, options: { recursive: true }): string[];
}

interface Sheet {
  name: string; // the path under src: "styles/toolbar.css"
  fresh: boolean; // a new kit sheet
  classes: Set<string>; // every class in a selector
  starts: Set<string>; // every class a rule's selector starts with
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

const CLASS = /\.(-?[A-Za-z_][\w-]*)/g;

function read(name: string, css: string, fresh: boolean): Sheet {
  const classes = new Set<string>();
  const starts = new Set<string>();
  for (const sel of selectorsOf(css)) {
    // A quoted attribute value is no class: [href$=".css"].
    const bare = sel.replace(/"[^"]*"|'[^']*'/g, '');
    for (const m of bare.matchAll(CLASS)) classes.add(m[1]);
    const first = /^\.(-?[A-Za-z_][\w-]*)/.exec(bare);
    if (first) starts.add(first[1]);
  }
  return { name, fresh, classes, starts };
}

async function sheets(): Promise<Sheet[]> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as Fs;
  const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
  return fs.readdirSync(src, { recursive: true })
    .map((p) => p.replace(/\\/g, '/'))
    .filter((p) => p.endsWith('.css'))
    .sort()
    .map((p) => read(p, fs.readFileSync(`${src}/${p}`, 'utf8'), p.startsWith('styles/') && !FIRST.has(p.slice('styles/'.length))));
}

describe('class names across the stylesheets', () => {
  it('reads the selectors of a sheet', () => {
    const css = '/* .gone{} */.a,.b > .c:not(.d,.e){x:1}@media (max-width:767px){.f .a{y:.5px}}@keyframes k{from{o:0}}a[href$=".css"]{z:1}';
    expect(selectorsOf(css)).toEqual(['.a', '.b > .c:not(.d,.e)', '.f .a', 'from', 'a[href$=".css"]']);
    const s = read('x.css', css, true);
    expect([...s.classes].sort()).toEqual(['a', 'b', 'c', 'd', 'e', 'f']);
    expect([...s.starts].sort()).toEqual(['a', 'b', 'f']);
  });

  it('finds the new sheets, and the first ones by name', async () => {
    const all = await sheets();
    const fresh = all.filter((s) => s.fresh).map((s) => s.name);
    expect(fresh).toContain('styles/toolbar.css');
    expect(fresh).toContain('styles/filterbuilder.css');
    expect(fresh.every((n) => n.startsWith('styles/'))).toBe(true);
    // A first sheet that is gone would leave a name here that guards nothing.
    const names = new Set(all.map((s) => s.name));
    expect([...FIRST].filter((n) => !names.has(`styles/${n}`))).toEqual([]);
    expect(all.length).toBeGreaterThan(50);
  });

  it('no new kit sheet uses a class that a sheet outside the new ones uses', async () => {
    const all = await sheets();
    const clashes: string[] = [];
    for (const a of all.filter((s) => s.fresh)) {
      for (const c of a.classes) {
        if (KIT.has(c) || STATE.has(c) || KNOWN.has(c)) continue;
        const others = all.filter((b) => !b.fresh && b.classes.has(c)).map((b) => b.name);
        if (others.length) clashes.push(`.${c}: ${a.name} and ${others.join(', ')}`);
      }
    }
    expect(clashes).toEqual([]);
  });

  it('no two new kit sheets start a rule with the same class', async () => {
    const fresh = (await sheets()).filter((s) => s.fresh);
    const clashes: string[] = [];
    fresh.forEach((a, i) => {
      for (const b of fresh.slice(i + 1)) {
        for (const c of a.starts) {
          if (b.starts.has(c) && !SHARED_START.has(c)) clashes.push(`.${c}: ${a.name} and ${b.name}`);
        }
      }
    });
    expect(clashes).toEqual([]);
  });

  it('no sheet starts a rule with a state word', async () => {
    const bare: string[] = [];
    for (const s of await sheets()) {
      for (const c of s.starts) {
        if (STATE.has(c)) bare.push(`.${c}: ${s.name}`);
      }
    }
    expect(bare).toEqual([]);
  });
});
