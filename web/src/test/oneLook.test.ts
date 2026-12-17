// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Two looks the kit owns (docs/web.md, "How things look"). A link in the code font is a linked name: it carries the
// class ent, which draws it one way on every screen. And an amount goes through money, a price through priceUsd:
// no file puts a "$" before a number itself, outside MONEY_ALLOWED.
import { describe, expect, it } from 'vitest';

const files = {
  ...import.meta.glob<string>('../screens/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob<string>('../ui/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob<string>('../lib/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob<string>('../shell/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }),
};

const skipped = (path: string) => /\.test\.tsx?$|[Ff]ixtures?[^/]*\.tsx?$/.test(path);
const lineOf = (text: string, index: number) => text.slice(0, index).split('\n').length;

// ANCHOR is an <a ...> opening tag; its attributes may hold one level of nested braces (href={href('models', m)}).
const ANCHOR = /<a\b((?:[^>{]|\{(?:[^{}]|\{[^{}]*\})*\})*)>/g;
const CLASS = /className=(?:"([^"]*)"|'([^']*)'|\{([^}]*)\})/;

// monoLinks are the links in the code font that are not drawn as a linked name, as "path:line".
export function monoLinks(path: string, text: string): string[] {
  const found: string[] = [];
  for (const m of text.matchAll(ANCHOR)) {
    const c = CLASS.exec(m[1]);
    const cls = c ? (c[1] ?? c[2] ?? c[3] ?? '') : '';
    if (/\bmono\b/.test(cls) && !/\bent\b/.test(cls)) found.push(`${path.slice(3)}:${lineOf(text, m.index)}`);
  }
  return found;
}

// MONEY_ALLOWED is file -> reason: the helpers themselves, a chart's axis labels (scale marks in one precision per
// axis, "$1.2k"), and an experiment's metric amounts, which follow the server's report units.
export const MONEY_ALLOWED: Record<string, string> = {
  '../lib/format.ts': 'money, the helper for amounts',
  '../lib/objects.ts': 'priceUsd, the helper for prices',
  '../screens/alerts/AlertChart.tsx': "the chart's axis labels",
  '../screens/analytics/Chart.tsx': "the chart's axis labels",
  '../screens/budget/BurnChart.tsx': "the chart's axis labels",
  '../screens/spend/data.ts': "the chart's axis labels (axisFormat)",
  '../screens/experiments/units.ts': "an experiment's metric, in the server's report units",
  '../screens/experiments/History.tsx': "an experiment's metric, in the server's report units",
  '../screens/experiments/ExperimentForm.tsx': "a guardrail's amount, in the experiment's units",
};

// BY_HAND is a "$" put before a number: `$${...}` in a template, or '$' + ... .
const BY_HAND = /\$\$\{|(['"])\$\1\s*\+/g;

export function byHand(path: string, text: string): string[] {
  return [...text.matchAll(BY_HAND)].map((m) => `${path.slice(3)}:${lineOf(text, m.index)}`);
}

describe('one look', () => {
  it('draws every link in the code font as a linked name', () => {
    const found = Object.entries(files).filter(([p]) => !skipped(p)).flatMap(([p, t]) => monoLinks(p, t));
    expect(found, 'Give these links the class ent, or draw them with EntityLink: a linked name looks one way (docs/web.md).').toEqual([]);
  });

  it('writes amounts with money and prices with priceUsd, never a "$" by hand', () => {
    const found = Object.entries(files).filter(([p]) => !skipped(p) && !(p in MONEY_ALLOWED)).flatMap(([p, t]) => byHand(p, t));
    expect(found, 'Write these with money or priceUsd (docs/web.md).').toEqual([]);
  });

  it('allows only files that exist and still put a "$" before a number', () => {
    expect(Object.keys(MONEY_ALLOWED).filter((p) => !(p in files)), 'These allowed files are gone: remove them from MONEY_ALLOWED.').toEqual([]);
    const stale = Object.keys(MONEY_ALLOWED).filter((p) => p in files && !byHand(p, files[p]).length);
    expect(stale, 'These allowed files no longer build an amount by hand: remove them from MONEY_ALLOWED.').toEqual([]);
  });

  it('catches the forms it means and passes the rest', () => {
    expect(monoLinks('../x.tsx', `<a className="mono rg-name" href={href('models', m)}>{m}</a>`)).toEqual(['x.tsx:1']);
    expect(monoLinks('../x.tsx', `<a className="link mono" href={entityHref('group', g)} onClick={onClose}>{g}</a>`)).toEqual(['x.tsx:1']);
    expect(monoLinks('../x.tsx', `<a className="ent mono" href={href('models', m)}>{m}</a>`)).toEqual([]);
    expect(monoLinks('../x.tsx', `<a className={['ent', mono && 'mono', className].filter(Boolean).join(' ')}>`)).toEqual([]);
    expect(monoLinks('../x.tsx', '<a className="link" href="#/models">All models</a>')).toEqual([]);
    expect(byHand('../x.ts', 'const a = `$${count(v)}`;')).toEqual(['x.ts:1']);
    expect(byHand('../x.ts', "const a = '$' + n;")).toEqual(['x.ts:1']);
    expect(byHand('../x.ts', 'const a = `${money(v)} of ${money(l)}`;')).toEqual([]);
  });
});
