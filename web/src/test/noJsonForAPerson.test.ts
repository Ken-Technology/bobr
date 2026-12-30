// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// No screen shows a person raw JSON (docs/web.md). Pretty-printed JSON and JSON drawn as a JSX child are
// refused outside ALLOWED, whose every entry is a kind the product allows: the three code fields (a mapped
// vendor's sample request and response, a schema check's JSON Schema, a privacy rule's request body), Copy as
// JSON, the JSON side of a message card, and setup files the app hands to other tools. Compact JSON used as a
// key, a comparison or a request body is not display, and passes.
import { describe, expect, it } from 'vitest';

const files = {
  ...import.meta.glob<string>('../screens/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob<string>('../ui/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob<string>('../lib/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }),
};

// ALLOWED is file -> reason. A later file that must show JSON adds its line here, with a reason of a kind above.
export const ALLOWED: Record<string, string> = {
  '../screens/agents/clients.ts': 'the MCP setup files an agent client reads',
  '../screens/evals/suite.ts': "a schema check's JSON Schema, in its code field",
  '../screens/registry/VendorForm.tsx': "a privacy rule's request body, in its code field",
  '../screens/registry/VendorMapping.tsx':
    "a mapped vendor's sample request and response: their code fields, and the request and answer a test run built from them",
  '../screens/settings/General.tsx': "the More menu's Copy as JSON, as the sheet's",
  '../ui/ObjectEditor.tsx': "the More menu's Copy as JSON",
  '../ui/MessageCard.tsx': "a message's JSON side, behind the format switch of a step's input and output",
};

// PRETTY is JSON.stringify with an indent, on one line or across several. CHILD is JSON.stringify drawn
// straight into JSX: a "{" that opens neither a prop (key={...}) nor a template literal (`${...}`).
const PRETTY = /JSON\.stringify\((?:(?!JSON\.stringify)[^;])*?,\s*(?:null|undefined)\s*,\s*(?:\d+|'[^']*'|"[^"]*")\s*\)/g;
const CHILD = /(?<![=$\w])\{\s*JSON\.stringify\(/g;

const skipped = (path: string) => /\.test\.tsx?$|[Ff]ixtures[^/]*\.tsx?$/.test(path);

// hits is each place in text one of the patterns matches, as "path:line: the line".
function hits(path: string, text: string): string[] {
  const lines = text.split('\n');
  const at = new Set<number>();
  for (const re of [PRETTY, CHILD]) {
    for (const m of text.matchAll(re)) at.add(text.slice(0, m.index).split('\n').length);
  }
  return [...at].sort((a, b) => a - b).map((n) => `${path.slice(3)}:${n}: ${lines[n - 1].trim()}`);
}

describe('no JSON for a person', () => {
  it('draws values as rows or sentences, never as JSON', () => {
    const found: string[] = [];
    for (const [path, text] of Object.entries(files)) {
      if (skipped(path) || path in ALLOWED) continue;
      found.push(...hits(path, text));
    }
    expect(found, 'Draw these with ValueRows (web/src/ui/ValueRows.tsx) or a sentence; JSON is not for a person.').toEqual([]);
  });

  it('allows only files that exist and still show JSON', () => {
    expect(Object.keys(ALLOWED).filter((p) => !(p in files)), 'These allowed files are gone: remove them from ALLOWED.').toEqual([]);
    const stale = Object.keys(ALLOWED).filter((p) => p in files && !hits(p, files[p]).length);
    expect(stale, 'These allowed files no longer show JSON: remove them from ALLOWED.').toEqual([]);
  });

  it('catches pretty-printed JSON and JSON drawn into JSX, and passes keys, bodies and compact values', () => {
    const bad = [
      'const s = JSON.stringify(v, null, 2);',
      'const s = JSON.stringify(v, undefined, 4);',
      "const s = JSON.stringify(v, null, '\\t');",
      'const s = JSON.stringify({\n  a: 1,\n}, null, 2);',
      '<pre>{JSON.stringify(v)}</pre>',
      '<pre>{ JSON.stringify(v) }</pre>',
    ];
    for (const text of bad) expect(hits('../x.tsx', text), text).toHaveLength(1);
    const fine = [
      '<tr key={JSON.stringify([a, b])}>',
      'const body = `${JSON.stringify(line)}\\n`;',
      'const key = JSON.stringify([path, query ?? {}]);',
      'if (JSON.stringify(a) === JSON.stringify(b)) return;',
      'const a = JSON.stringify(x);\nconst b = f(y, null, 2);',
    ];
    for (const text of fine) expect(hits('../x.tsx', text), text).toEqual([]);
    expect(hits('../x.tsx', 'a\nb\n<pre>{JSON.stringify(v, null, 2)}</pre>')).toEqual(['x.tsx:3: <pre>{JSON.stringify(v, null, 2)}</pre>']);
  });

  it('skips tests and fixtures', () => {
    for (const p of ['../screens/a/A.test.tsx', '../screens/a/b.test.ts', '../screens/a/fixtures.ts', '../screens/a/fixtures.bulk.ts', '../screens/a/quotaFixtures.ts']) {
      expect(skipped(p), p).toBe(true);
    }
    expect(skipped('../screens/a/A.tsx')).toBe(false);
  });
});
