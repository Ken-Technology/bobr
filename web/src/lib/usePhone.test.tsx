// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import { PHONE, usePhone } from './usePhone';

function Probe() {
  return <p>{usePhone() ? 'phone' : 'wide'}</p>;
}

// media is a matchMedia whose phone query matches while phone is set; change() tells its listeners.
// adds counts the listeners ever added.
function media(phone: boolean) {
  const state = { phone, listeners: new Set<() => void>(), adds: 0 };
  const matchMedia = vi.fn((query: string) => ({
    get matches() {
      return query === PHONE && state.phone;
    },
    addEventListener: (_: string, fn: () => void) => {
      state.adds++;
      state.listeners.add(fn);
    },
    removeEventListener: (_: string, fn: () => void) => state.listeners.delete(fn),
  }));
  vi.stubGlobal('matchMedia', matchMedia);
  return {
    state,
    change(next: boolean) {
      state.phone = next;
      state.listeners.forEach((fn) => fn());
    },
  };
}

describe('usePhone', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('is true at the phone width, and follows the window across it', () => {
    const m = media(true);
    const { unmount } = render(<Probe />);
    expect(screen.getByText('phone')).toBeTruthy();
    act(() => m.change(false));
    expect(screen.getByText('wide')).toBeTruthy();
    unmount();
    expect(m.state.listeners.size).toBe(0);
  });

  it('listens once, not again on each draw', () => {
    const m = media(false);
    const { rerender } = render(<Probe />);
    rerender(<Probe />);
    rerender(<Probe />);
    expect(m.state.adds).toBe(1);
  });

  it('is false without matchMedia', () => {
    vi.stubGlobal('matchMedia', undefined);
    render(<Probe />);
    expect(screen.getByText('wide')).toBeTruthy();
  });
});
