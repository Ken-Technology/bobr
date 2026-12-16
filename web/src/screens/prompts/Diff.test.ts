// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { diffDocument } from './Diff';

describe('diffDocument', () => {
  it('writes a chat prompt as blocks: each role on a line with its template under it, or its placeholder', () => {
    const doc = diffDocument({
      type: 'chat',
      messages: [
        { role: 'system', content: 'Sort the message into billing, bug or question.\nAnswer with one word.' },
        { placeholder: 'history' },
        { role: 'user', content: '{{message}}' },
        { role: 'assistant', content: '' },
      ],
    });
    expect(doc).toBe([
      'System:\nSort the message into billing, bug or question.\nAnswer with one word.',
      'Placeholder: history',
      'User:\n{{message}}',
      'Assistant:\n',
    ].join('\n\n'));
    expect(doc).not.toMatch(/[{[]\s*"|":/);
  });

  it('keeps a text prompt as its text, and an empty one empty', () => {
    expect(diffDocument({ type: 'text', text: 'Reply to {{name}}.\n\nBe brief.' })).toBe('Reply to {{name}}.\n\nBe brief.');
    expect(diffDocument({ type: 'text' })).toBe('');
    expect(diffDocument({ type: 'chat' })).toBe('');
  });
});
