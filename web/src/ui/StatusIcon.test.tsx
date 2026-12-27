// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { StatusIcon } from './StatusIcon';

describe('StatusIcon', () => {
  it('is an image named by its word, with the word as its tooltip', () => {
    render(<StatusIcon tone="fail" label="Error" />);
    const icon = screen.getByRole('img', { name: 'Error' });
    expect([icon.tagName, icon.className, icon.getAttribute('data-tone'), icon.title]).toEqual(['SPAN', 'si', 'fail', 'Error']);
    expect(icon.textContent).toBe('');
  });

  it('draws a glyph for ok, fail and warn, each its own, and none for running and none', () => {
    const glyph = (tone: 'ok' | 'fail' | 'warn' | 'running' | 'none') => {
      const { container, unmount } = render(<StatusIcon tone={tone} label={tone} />);
      const d = container.querySelector('svg[aria-hidden="true"] path')?.getAttribute('d') ?? null;
      unmount();
      return d;
    };
    const drawn = [glyph('ok'), glyph('fail'), glyph('warn')];
    expect(drawn.every((d) => typeof d === 'string' && d.length > 0)).toBe(true);
    expect(new Set(drawn).size).toBe(3);
    expect([glyph('running'), glyph('none')]).toEqual([null, null]);
  });

  it('is 16px by default and 14px when asked, and keeps the caller\'s class and attributes', () => {
    const { rerender } = render(<StatusIcon tone="ok" label="Success" />);
    expect(screen.getByRole('img').className).toBe('si');
    rerender(<StatusIcon tone="ok" label="Success" size={14} className="mine" data-row="3" />);
    const icon = screen.getByRole('img', { name: 'Success' });
    expect([icon.className, icon.getAttribute('data-row')]).toEqual(['si s14 mine', '3']);
  });
});
