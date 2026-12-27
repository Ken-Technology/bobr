// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The cheap guard behind everyEditor.test.tsx: every screen folder whose source draws an ObjectEditor,
// a Sheet or a modal Panel (a create or edit drawer) must be named by a row of that test's table, so a
// new editor cannot slip past the form-first guard. It reads the sources as text and the table's screen
// names from the test file itself, so it runs no screen.
import { describe, expect, it } from 'vitest';
import table from './everyEditor.test.tsx?raw';

const sources = import.meta.glob<string>('../screens/**/*.tsx', { query: '?raw', import: 'default', eager: true });

// drawsEditor says a source draws a create or edit drawer: an ObjectEditor, a Sheet, or a Panel with modal.
function drawsEditor(source: string): boolean {
  if (/<(ObjectEditor|Sheet)\b/.test(source)) return true;
  for (const m of source.matchAll(/<Panel\b/g)) {
    if (/(^|\s)modal(\s|=|\/|$)/.test(openingTag(source, m.index + m[0].length))) return true;
  }
  return false;
}

// openingTag is the props of the JSX tag that starts before at, up to its closing ">", with what sits
// in braces left out (an arrow function's "=>" among them).
function openingTag(source: string, at: number): string {
  let depth = 0;
  let out = '';
  for (let i = at; i < source.length; i++) {
    const c = source[i];
    if (c === '{') depth++;
    else if (c === '}') depth--;
    else if (depth === 0) {
      if (c === '>') return out;
      out += c;
    }
  }
  return out;
}

// namesJsonEditor says a source still opens a spec as JSON: it names the old editor, its marker or its
// tab. The More menu's read-only "Copy as JSON" is not an editor and passes.
function namesJsonEditor(source: string): boolean {
  return /\bSpecEditor\b|data-json-editor|Edit as JSON/.test(source);
}

// screensInTable is every screen a row of the table names.
function screensInTable(text: string): Set<string> {
  return new Set([...text.matchAll(/\bscreen: '([^']+)'/g)].map((m) => m[1]));
}

describe('the editor table', () => {
  it('names every screen that draws an editor', () => {
    const named = screensInTable(table);
    const missing: string[] = [];
    for (const [path, source] of Object.entries(sources)) {
      if (/\.test\.tsx$/.test(path) || !drawsEditor(source)) continue;
      const folder = path.split('/')[2];
      if (!named.has(folder)) missing.push(`${path.slice(3)} (screen "${folder}")`);
    }
    expect(missing, `Add this editor to the table in web/src/test/everyEditor.test.tsx: ${missing.join(', ')}`).toEqual([]);
  });

  it('finds no JSON spec editor in any screen', () => {
    const left = Object.entries(sources)
      .filter(([path, source]) => !/\.test\.tsx$/.test(path) && namesJsonEditor(source))
      .map(([path]) => path.slice(3));
    expect(left, `These screens still open a spec as JSON: ${left.join(', ')}`).toEqual([]);
  });

  it('finds the editors it looks for', () => {
    expect(drawsEditor('<ObjectEditor<BudgetSpec> kind="budget">')).toBe(true);
    expect(drawsEditor('<Sheet title="New alert" onClose={close} primary={save}>')).toBe(true);
    expect(drawsEditor('<Sheet\n      title="New dataset"\n      onClose={close}>')).toBe(true);
    expect(drawsEditor('<SheetList rows={rows} />')).toBe(false);
    expect(drawsEditor('<MoreSheet open={more} />')).toBe(false);
    expect(drawsEditor('<Panel modal title="New dataset" onClose={close}>')).toBe(true);
    expect(drawsEditor('<Panel\n      size="wide"\n      modal\n      initialFocus="title">')).toBe(true);
    expect(drawsEditor('<Panel title={span.name} onClose={onClose}>')).toBe(false);
    expect(drawsEditor('<Panel title="x" modalish>')).toBe(false);
    expect(drawsEditor('<Panel onClose={() => close()} className={modal ? "a" : "b"}>')).toBe(false);
    expect(drawsEditor('<Panel onClose={() => close()} modal>')).toBe(true);
    expect(screensInTable("{ screen: 'budgets', name: 'new budget' }, { screen: 'registry', name: 'x' }")).toEqual(new Set(['budgets', 'registry']));
  });

  it('finds a JSON spec editor by its name, its marker or its tab, and lets the read-only copy through', () => {
    expect(namesJsonEditor("import { type EditTarget } from './SpecEditor';")).toBe(true);
    expect(namesJsonEditor('<SpecEditor target={editing} onClose={close} />')).toBe(true);
    expect(namesJsonEditor('<div data-json-editor>')).toBe(true);
    expect(namesJsonEditor('<Tab>Edit as JSON</Tab>')).toBe(true);
    // What must keep passing: the More menu's copy, a status that names it, a code field and an editor of
    // another name.
    expect(namesJsonEditor("{ label: 'Copy as JSON', hint: 'A read-only copy, for the API' }")).toBe(false);
    expect(namesJsonEditor('Copied the budget as JSON.')).toBe(false);
    expect(namesJsonEditor('<CodeField label="JSON Schema" value={text} />')).toBe(false);
    expect(namesJsonEditor('<SuiteEditor object={object} />')).toBe(false);
  });
});
