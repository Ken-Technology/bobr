// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Rules of the settings form that jsdom cannot draw or that span files: where a field's lines sit, and the one
// wording for a value nobody set. Each test reads files of this folder as text.
import { describe, expect, it } from 'vitest';

async function read(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8');
}

describe('the settings form: where a field puts its lines', () => {
  it('keeps the line of where a value comes from under the field, left-aligned, at every width', async () => {
    const css = (await read('settings-form.css')).replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).not.toMatch(/text-align:right|justify-self:end/);
    // Nothing is reordered on a phone: the page reads in the order it is written.
    expect(css).not.toMatch(/[{;]order:/);
    expect(css).not.toContain('grid-template-columns:auto minmax(0,1fr)');
  });
});

// The forms of this folder that draw a field a person may leave empty.
const FORMS = [
  'CacheFields.tsx', 'GroupForm.tsx', 'ModelForm.tsx', 'OperationForm.tsx', 'PrivacyFields.tsx', 'ProjectBlocks.tsx', 'RouteEditor.tsx',
  'RouteEntryFields.tsx', 'SettingLine.tsx', 'Settings.tsx', 'SettingsForm.tsx',
];
// The other ways these forms said "nobody set this". "Inherited:" (where a value comes from) is not one of them.
const OLD: [RegExp, string][] = [
  [/unsetWord/, 'unsetWord'],
  [/['"`>]Inherit\b(?!ed)/, 'Inherit'],
  [/Not set \(/, 'Not set (...)'],
  [/placeholder="(No |Any |Not set)/, 'a placeholder of its own words'],
  [/placeholder="Pick a model or a family"/, 'Pick a ... on an optional field'],
  [/['"`>]Not set['"`<]/, 'the literal, not NOT_SET'],
];

describe('the registry forms: one wording for a value nobody set', () => {
  it.each(FORMS)('%s says it with NOT_SET of ui/form', async (file) => {
    const code = (await read(file)).replace(/\/\/.*$/gm, '').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(OLD.filter(([re]) => re.test(code)).map(([, what]) => what)).toEqual([]);
  });
});
