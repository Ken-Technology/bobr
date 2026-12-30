// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One rule says a page's object is not there: the mark gone on the state that says so (EmptyState's gone, which
// ErrorState sets for the server's 404 to the read a page calls its own). The shell reads that mark and no
// sentence, so a page that says "No operation named support.reply" and forgets the mark would stay in Recently
// viewed without a word. This reads every screen for such a state and names the ones with no mark.
import { describe, expect, it } from 'vitest';

const files = {
  ...import.meta.glob<string>('../screens/**/*.tsx', { query: '?raw', import: 'default', eager: true }),
  ...import.meta.glob<string>('../kit/**/*.tsx', { query: '?raw', import: 'default', eager: true }),
};

const skipped = (path: string) => /\.test\.tsx?$|[Ff]ixtures?[^/]*\.tsx?$/.test(path);
// STATE is an <EmptyState ...> opening tag; its attributes may hold two levels of nested braces.
const STATE = /<EmptyState\b((?:[^>{]|\{(?:[^{}]|\{(?:[^{}]|\{[^{}]*\})*\})*\})*)>/g;
// NAMED is a title that says no object has the name asked for: title={`No model named ${name}`}.
const NAMED = /\btitle=\{?[`'"]No [^`'"]* named /;
const MARKED = /(^|\s)gone(\s|=|\/|$)/;

// unmarked are the states that say no object has that name and carry no mark, as "path:line".
export function unmarked(path: string, text: string): string[] {
  return [...text.matchAll(STATE)]
    .filter((m) => NAMED.test(m[1]) && !MARKED.test(m[1]))
    .map((m) => `${path.slice(3)}:${text.slice(0, m.index).split('\n').length}`);
}

describe('a page whose object is not there', () => {
  it('marks the state that says so gone, on every screen', () => {
    const read = Object.entries(files).filter(([p]) => !skipped(p));
    // The pages are read: the rule holds because they are, not because none was found.
    expect(read.filter(([, t]) => [...t.matchAll(STATE)].some((m) => NAMED.test(m[1]))).length).toBeGreaterThanOrEqual(10);
    expect(read.flatMap(([p, t]) => unmarked(p, t)), 'Mark these empty states gone: the shell keeps a page out of Recently viewed by that mark alone.').toEqual([]);
  });

  it('finds a state with no mark, and passes one with it', () => {
    expect(unmarked('../screens/x/X.tsx', 'a\n<EmptyState icon="ops" title={`No operation named ${name}`} action={<Button href={href(\'operations\')}>All</Button>}>')).toEqual(['screens/x/X.tsx:2']);
    expect(unmarked('../screens/x/X.tsx', '<EmptyState\n  gone\n  icon="label"\n  title={`No rubric named ${rubric}`}\n/>')).toEqual([]);
    expect(unmarked('../screens/x/X.tsx', '<EmptyState title="No calls yet" />')).toEqual([]);
  });
});
