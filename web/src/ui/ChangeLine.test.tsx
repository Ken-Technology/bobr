// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { ChangeLine } from './ChangeLine';

describe('ChangeLine', () => {
  it('draws each name in backticks in mono, without the backticks', () => {
    const { container } = render(<p><ChangeLine text="Moved `fake-b` to the second tier, after `fake-a`." /></p>);
    expect(container.textContent).toBe('Moved fake-b to the second tier, after fake-a.');
    expect([...container.querySelectorAll('.mono')].map((s) => s.textContent)).toEqual(['fake-b', 'fake-a']);
  });

  it('draws a line with no name as plain text', () => {
    const { container } = render(<p><ChangeLine text="Turned on the response cache." /></p>);
    expect(container.querySelector('.mono')).toBeNull();
    expect(container.textContent).toBe('Turned on the response cache.');
  });
});
