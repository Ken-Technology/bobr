// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { PromptSpec } from '../prompts/shared/types';
import { warningsFor } from './checks';

const SUMMARIES: { name: string; newest_version: number; labels: Record<string, number> }[] = [
  { name: 'support/tone', newest_version: 2, labels: { production: 1 } },
  { name: 'support/reply-system', newest_version: 4, labels: { production: 3, staging: 4 } },
];

const declared = (text: string, ...names: string[]): PromptSpec => ({ type: 'text', text, variables: names.map((name) => ({ name })) });

describe('warningsFor', () => {
  it('finds nothing wrong with a clean draft', () => {
    const spec = declared('Hi {{name}}. {{> support/tone}} {{> support/tone@latest}} {{> support/reply-system@v4}} {{> support/reply-system@staging}}', 'name');
    expect(warningsFor(spec, SUMMARIES)).toEqual([]);
  });

  it('names a variable the template uses but the list does not declare', () => {
    expect(warningsFor(declared('Hi {{name}} and {{ unknown }}.', 'name'), SUMMARIES)).toEqual([
      { kind: 'undeclared', text: '{{unknown}} is used but not declared' },
    ]);
  });

  it('declares nothing missing when the draft has no variables list', () => {
    expect(warningsFor({ type: 'text', text: 'Hi {{name}} and {{unknown}}.' }, SUMMARIES)).toEqual([]);
    expect(warningsFor({ type: 'text', text: 'Hi {{unknown}}.', variables: [] }, SUMMARIES)).toEqual([]);
  });

  it('names a declared variable the template does not use', () => {
    expect(warningsFor(declared('Hi {{name}}.', 'name', 'plan'), SUMMARIES)).toEqual([{ kind: 'unused', text: 'plan is declared but not used' }]);
  });

  it('reads the variables of every message of a chat prompt', () => {
    const spec: PromptSpec = {
      type: 'chat',
      messages: [{ role: 'system', content: 'Help {{name}}.' }, { placeholder: 'messages' }, { role: 'user', content: '{{question}}' }],
      variables: [{ name: 'name' }],
    };
    expect(warningsFor(spec, SUMMARIES)).toEqual([{ kind: 'undeclared', text: '{{question}} is used but not declared' }]);
  });

  it('warns on an include of a prompt that does not exist', () => {
    expect(warningsFor({ type: 'text', text: 'A {{> support/missing}}' }, SUMMARIES)).toEqual([
      { kind: 'include', text: '{{> support/missing}}: prompt support/missing does not exist' },
    ]);
  });

  it('warns on an include whose label the prompt lacks, production when it names none', () => {
    const summaries = [{ name: 'support/tone', newest_version: 2, labels: { staging: 2 } }];
    expect(warningsFor({ type: 'text', text: '{{> support/tone@canary}} {{> support/tone}}' }, summaries)).toEqual([
      { kind: 'include', text: '{{> support/tone@canary}}: support/tone has no label canary' },
      { kind: 'include', text: '{{> support/tone}}: support/tone has no label production' },
    ]);
  });

  it('warns on a missing label that every object has as a property', () => {
    expect(warningsFor({ type: 'text', text: '{{> support/tone@constructor}} {{> support/tone@__proto__}}' }, SUMMARIES)).toEqual([
      { kind: 'include', text: '{{> support/tone@constructor}}: support/tone has no label constructor' },
      { kind: 'include', text: '{{> support/tone@__proto__}}: support/tone has no label __proto__' },
    ]);
  });

  it('warns on an include of a version above the newest', () => {
    expect(warningsFor({ type: 'text', text: '{{> support/tone@v9}}' }, SUMMARIES)).toEqual([
      { kind: 'include', text: '{{> support/tone@v9}}: support/tone has no version 9' },
    ]);
  });

  it('lists undeclared, then unused, then include warnings', () => {
    const spec = declared('{{a}} {{> x}}', 'b');
    expect(warningsFor(spec, []).map((w) => w.kind)).toEqual(['undeclared', 'unused', 'include']);
  });
});
