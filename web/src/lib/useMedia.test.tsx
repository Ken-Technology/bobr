// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { useMedia as fromRegistry } from '../screens/registry/useMedia';
import { windowOf } from '../test/window';
import { useMedia, useUnder } from './useMedia';

function Narrow() {
  return <p>{useMedia('(max-width: 1279px)') ? 'narrow' : 'wide'}</p>;
}

function Under({ widths }: { widths: number[] }) {
  return <p>{[...useUnder(widths)].join(' ') || 'none'}</p>;
}

describe('useMedia', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('is whether the window matches the query, and follows the window across it', () => {
    const w = windowOf(1024);
    const { unmount } = render(<Narrow />);
    expect(screen.getByText('narrow')).toBeTruthy();
    w.resize(1280);
    expect(screen.getByText('wide')).toBeTruthy();
    unmount();
    expect(w.state.listeners.size).toBe(0);
  });

  it('listens once, not again on each draw', () => {
    const w = windowOf(1024);
    const { rerender } = render(<Narrow />);
    rerender(<Narrow />);
    rerender(<Narrow />);
    expect(w.state.adds).toBe(1);
  });

  it('is false with no matchMedia', () => {
    render(<Narrow />);
    expect(screen.getByText('wide')).toBeTruthy();
  });

  it('is the same hook at the path the registry lists import it from', () => {
    expect(fromRegistry).toBe(useMedia);
  });
});

describe('useUnder', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('is the widths the window is narrower than: 1279px is under 1280 and 1280px is not', () => {
    const w = windowOf(1279);
    render(<Under widths={[1280, 1100, 1500, 1280]} />);
    expect(screen.getByText('1280 1500')).toBeTruthy();
    w.resize(1280);
    expect(screen.getByText('1500')).toBeTruthy();
    w.resize(1099);
    expect(screen.getByText('1100 1280 1500')).toBeTruthy();
    w.resize(1500);
    expect(screen.getByText('none')).toBeTruthy();
  });

  it('listens once for each width, and stops when it is gone', () => {
    const w = windowOf(1024);
    const { rerender, unmount } = render(<Under widths={[1280, 1500]} />);
    rerender(<Under widths={[1280, 1500]} />);
    expect(w.state.adds).toBe(2);
    unmount();
    expect(w.state.listeners.size).toBe(0);
  });

  it('is none with no widths, and with no matchMedia', () => {
    const { rerender } = render(<Under widths={[1280]} />);
    expect(screen.getByText('none')).toBeTruthy();
    windowOf(1024);
    rerender(<Under widths={[]} />);
    expect(screen.getByText('none')).toBeTruthy();
  });
});
