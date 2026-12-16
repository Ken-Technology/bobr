// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { settingText } from './Settings';

describe('settingText', () => {
  it('writes each setting in words', () => {
    expect(settingText('model', 'small-1')).toBe('small-1');
    expect(settingText('vendors', ['fake-a', 'fake-b'])).toBe('fake-a, fake-b');
    expect(settingText('max_tokens', 1024)).toBe('1,024');
    expect(settingText('temperature', 0.7)).toBe('0.7');
    expect(settingText('prompt', { name: 'support/tone', version: 2 })).toBe('support/tone@v2');
    expect(settingText('prompt', { name: 'support/tone' })).toBe('support/tone@production');
  });

  it('writes any other value in words, never as JSON', () => {
    expect(settingText('capture', true)).toBe('yes');
    expect(settingText('cache', { mode: 'auto', ttl_seconds: 3600 })).toBe('mode: auto; ttl_seconds: 3,600');
  });
});
