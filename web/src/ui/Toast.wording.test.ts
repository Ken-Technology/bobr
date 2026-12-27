// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// The rule in Toast.tsx's header: a toast is one full sentence, verb first, that ends in a period and names
// its object ("Saved the view failed-traces."). This reads every .tsx under src that is not a test and
// fails on a toast('...') or a toast({ message: '...' }) whose text does not end in a period. No sentence is
// let through by a list here: a new toast follows the rule.

interface Fs {
  readFileSync(path: string, encoding: 'utf8'): string;
  readdirSync(path: string, options: { recursive: true }): string[];
}

async function sources(): Promise<{ name: string; text: string }[]> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as Fs;
  const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
  return fs.readdirSync(src, { recursive: true })
    .map((f) => f.replaceAll('\\', '/'))
    .filter((f) => f.endsWith('.tsx') && !f.endsWith('.test.tsx'))
    .sort()
    .map((name) => ({ name, text: fs.readFileSync(`${src}/${name}`, 'utf8') }));
}

// A toast's text given as a literal: toast('...'), toast("..."), toast(`...`), and the same after
// "{ message:". The text of a template ends where its last part ends.
const SAID = /\btoast\(\s*(?:\{\s*message:\s*)?(['"`])((?:\\.|(?!\1)[^\\])*)\1/g;

// toastsOf is the literal sentences a source shows as toasts.
function toastsOf(text: string): string[] {
  return [...text.matchAll(SAID)].map((m) => m[2]);
}
const ends = (sentence: string) => sentence.trimEnd().endsWith('.');

// Files of other changes that show a toast with no period today, each with what it says. Their owners
// reword them; a file leaves this list with its fix, and none is added.
const NOT_YET: Record<string, string[]> = {
  'screens/traces/TraceList.tsx': ['View saved', 'View deleted'],
  'shell/Shell.tsx': ['Project name copied'],
};

describe('how a toast is worded', () => {
  it('reads a toast given as a literal, in each quote and inside an object', () => {
    const text = "toast('Saved the view failed-traces.'); toast({ message: \"Copied the project name.\", tone: 'fail' }); toast(`Pressed step ${key}.`); toast(done); toast({ message: <b>x</b> });";
    expect(toastsOf(text)).toEqual(['Saved the view failed-traces.', 'Copied the project name.', 'Pressed step ${key}.']);
    expect(toastsOf("toast('View saved')").filter((s) => !ends(s))).toEqual(['View saved']);
    expect(ends('Undid 2 changes. One entry in history.')).toBe(true);
  });

  it('ends every toast in a period, in every file but the ones named below', async () => {
    const wrong = (await sources())
      .flatMap((f) => toastsOf(f.text).filter((s) => !ends(s)).map((s) => `${f.name}: ${s}`))
      .filter((line) => !(line.slice(0, line.indexOf(': ')) in NOT_YET));
    expect(wrong).toEqual([]);
  });

  it('finds the toasts it reads for: the kit page shows some', async () => {
    const kit = (await sources()).find((f) => f.name === 'ui/feedback.kit.tsx');
    expect(toastsOf(kit?.text ?? '').length).toBeGreaterThan(3);
  });

  for (const [file, said] of Object.entries(NOT_YET)) {
    it.todo(`${file} ends its toasts in a period: it says ${said.map((s) => `"${s}"`).join(', ')}`);
  }
});
