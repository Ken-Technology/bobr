// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { declaredOrInferred, needWord, render, scanTemplate, usedIncludes, usedVariables } from './template';
import type { PromptSpec } from './types';

interface Vector { name: string; template: string; variables: Record<string, unknown>; output: string }

// Five vectors copied from sdk/testcases/prompts/render.json, which pins the template language for
// the server and every SDK. Vitest serves no file outside web/, so the test cannot import it.
const VECTORS: Vector[] = [
  { name: 'spaces_inside_braces', template: 'Hi {{  name }}.', variables: { name: 'Ana' }, output: 'Hi Ana.' },
  { name: 'tab_inside_braces_is_text', template: '{{\tname}}', variables: {}, output: '{{\tname}}' },
  { name: 'value_is_never_scanned', template: '{{a}}', variables: { a: '{{b}}', b: 'no' }, output: '{{b}}' },
  { name: 'triple_braces_keep_outer_brace', template: '{{{name}}}', variables: { name: 'Ana' }, output: '{Ana}' },
  {
    name: 'numbers_and_booleans_as_json_writes_them', template: '{{n}} {{f}} {{b}} {{e}} {{s}}',
    variables: { n: 3, f: 1.5, b: true, e: 1e21, s: 0.0000001 }, output: '3 1.5 true 1e+21 1e-7',
  },
];

const text: PromptSpec = { type: 'text', text: 'Hi {{ name }}, welcome to {{product}}. Bye {{name}}. {{> support/tone@production}}' };
const chat: PromptSpec = {
  type: 'chat',
  messages: [
    { role: 'system', content: 'You help {{customer}} with {{product}}. {{> support/tone}}' },
    { placeholder: 'history' },
    { role: 'user', content: '{{question}} from {{customer}} {{> support/tone}} {{> support/tone@v2}}' },
  ],
};

describe('scanTemplate', () => {
  it('splits text, variables and includes, and joins back to the input', () => {
    const s = 'Hi {{ name }}, {{> support/tone@v2}} {{bad-name}} {{';
    const tokens = scanTemplate(s);
    expect(tokens).toEqual([
      { kind: 'text', text: 'Hi ' },
      { kind: 'variable', text: '{{ name }}', name: 'name' },
      { kind: 'text', text: ', ' },
      { kind: 'include', text: '{{> support/tone@v2}}', name: 'support/tone', version: 2 },
      { kind: 'text', text: ' {{bad-name}} {{' },
    ]);
    expect(tokens.map((t) => t.text).join('')).toBe(s);
  });

  it('reads an include by label, and refuses a bad name, label or version as text', () => {
    expect(scanTemplate('{{>  a/b-c@staging }}')).toEqual([{ kind: 'include', text: '{{>  a/b-c@staging }}', name: 'a/b-c', label: 'staging' }]);
    expect(scanTemplate('{{> a/b@latest}}')[0]).toMatchObject({ kind: 'include', label: 'latest' });
    for (const s of ['{{> a//b}}', '{{> a/..b}}', '{{> .a}}', '{{> a@v0}}', '{{> a@v01}}', '{{> a@}}', '{{> A}}', '{{\tname}}', '{{}}']) {
      expect(scanTemplate(s)).toEqual([{ kind: 'text', text: s }]);
    }
    expect(scanTemplate('{{{name}}}')).toEqual([
      { kind: 'text', text: '{' },
      { kind: 'variable', text: '{{name}}', name: 'name' },
      { kind: 'text', text: '}' },
    ]);
  });
});

describe('variables and includes of a spec', () => {
  it('lists the variables of a text and a chat prompt in order of first use, each once', () => {
    expect(usedVariables(text)).toEqual(['name', 'product']);
    expect(usedVariables(chat)).toEqual(['customer', 'product', 'question']);
  });

  it('lists the includes in order, each once', () => {
    expect(usedIncludes(chat).map((t) => t.text)).toEqual(['{{> support/tone}}', '{{> support/tone@v2}}']);
    expect(usedIncludes(text)).toEqual([{ kind: 'include', text: '{{> support/tone@production}}', name: 'support/tone', label: 'production' }]);
  });

  it('takes the declared variables when there are some, else every used one as required', () => {
    expect(declaredOrInferred(text)).toEqual([{ name: 'name', required: true }, { name: 'product', required: true }]);
    const declared: PromptSpec = { ...text, variables: [{ name: 'name' }, { name: 'product', required: false, default: 'bobr' }] };
    expect(declaredOrInferred(declared)).toBe(declared.variables);
    // A chat prompt's are those of every message, each once.
    expect(declaredOrInferred(chat)).toEqual([{ name: 'customer', required: true }, { name: 'product', required: true }, { name: 'question', required: true }]);
  });
});

describe('needWord', () => {
  it('says Required unless the variable says it is not, the one word of every screen that lists variables', () => {
    expect([needWord({ name: 'a' }), needWord({ name: 'a', required: true }), needWord({ name: 'a', required: false })]).toEqual(['Required', 'Required', 'Optional']);
  });
});

describe('render', () => {
  it.each(VECTORS.map((c) => [c.name, c] as const))('agrees with render.json: %s', (_, c) => {
    // A value that is not a string is written as JSON writes it, as the server does.
    const values = Object.fromEntries(Object.entries(c.variables).map(([k, v]) => [k, typeof v === 'string' ? v : JSON.stringify(v)]));
    expect(render(c.template, values)).toBe(c.output);
  });

  it('leaves a variable with no value as written, and applies no default', () => {
    expect(render('Plan {{ plan }} for {{name}}', { name: 'Ana' })).toBe('Plan {{ plan }} for Ana');
  });
});
