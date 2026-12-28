// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { defaultOf, needWords, optionalWords, type PromptVariableUse, variablesCsv } from './variables';

const use = (prompts: PromptVariableUse['prompts']): PromptVariableUse => ({ name: 'tone', prompts });

describe('optionalWords', () => {
  it('says how many of the prompts that use a variable leave it optional, and nothing when every one requires it', () => {
    expect(optionalWords(use([{ prompt: 'a', version: 1, required: true }, { prompt: 'b', version: 2, required: true }]))).toBeUndefined();
    expect(optionalWords(use([{ prompt: 'a', version: 1, required: false }]))).toBe('optional');
    expect(optionalWords(use([
      { prompt: 'a', version: 1, required: true }, { prompt: 'b', version: 2, required: false }, { prompt: 'c', version: 3, required: false },
    ]))).toBe('optional in 2 of 3');
  });
});

describe('needWords', () => {
  it("says Required or Optional, the words the prompt's page and the editor say, and in how many prompts when they differ", () => {
    expect(needWords(use([{ prompt: 'a', version: 1, required: true }, { prompt: 'b', version: 2, required: true }]))).toBe('Required');
    expect(needWords(use([{ prompt: 'a', version: 1, required: false }]))).toBe('Optional');
    expect(needWords(use([
      { prompt: 'a', version: 1, required: true }, { prompt: 'b', version: 2, required: false }, { prompt: 'c', version: 3, required: false },
    ]))).toBe('Optional in 2 of 3');
  });
});

describe('defaultOf', () => {
  it('is the default the prompts that give one agree on', () => {
    const v = use([
      { prompt: 'billing/invoice-note', version: 1, required: false, default: 'plain' },
      { prompt: 'billing/letter', version: 2, required: false, default: 'plain' },
      { prompt: 'support/reply', version: 4, required: true },
    ]);
    expect(defaultOf(v)).toEqual({ text: 'plain' });
  });

  it('lists each default with its prompt when they differ', () => {
    const v = use([
      { prompt: 'billing/invoice-note', version: 1, required: false, default: 'plain' },
      { prompt: 'billing/letter', version: 2, required: false, default: 'formal' },
    ]);
    expect(defaultOf(v)).toEqual({ differs: 'plain in billing/invoice-note v1; formal in billing/letter v2' });
  });

  it('is nothing when no prompt gives one', () => {
    expect(defaultOf(use([{ prompt: 'a', version: 1, required: false }, { prompt: 'b', version: 1, required: true }]))).toEqual({});
  });
});

describe('variablesCsv', () => {
  it('writes a line per variable and prompt, quoting a description that holds a comma', () => {
    const csv = variablesCsv([
      { name: 'invoice_id', prompts: [{ prompt: 'billing/invoice-note', version: 1, required: true, description: 'The invoice number, as printed' }] },
      {
        name: 'tone',
        prompts: [
          { prompt: 'billing/invoice-note', version: 1, required: false, default: 'plain' },
          { prompt: 'support/reply', version: 4, required: true },
        ],
      },
    ]);
    expect(csv).toBe(
      'variable,prompt,version,required,default,description\r\n' +
        'invoice_id,billing/invoice-note,1,yes,,"The invoice number, as printed"\r\n' +
        'tone,billing/invoice-note,1,no,plain,\r\n' +
        'tone,support/reply,4,yes,,\r\n',
    );
  });

  it('is the header alone with no variables', () => {
    expect(variablesCsv([])).toBe('variable,prompt,version,required,default,description\r\n');
  });
});
