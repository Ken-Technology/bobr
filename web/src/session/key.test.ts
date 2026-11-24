// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { forgetKey, storedKey, storeKey } from './key';

describe('stored key', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('reads no key, and stores and forgets without throwing, when the browser blocks storage', () => {
    const blocked = (): Storage => {
      throw new DOMException('The operation is insecure.', 'SecurityError');
    };
    vi.spyOn(window, 'sessionStorage', 'get').mockImplementation(blocked);
    vi.spyOn(window, 'localStorage', 'get').mockImplementation(blocked);
    expect(storedKey()).toBeNull();
    expect(() => storeKey('bobr_k', true)).not.toThrow();
    expect(() => forgetKey()).not.toThrow();
  });
});
