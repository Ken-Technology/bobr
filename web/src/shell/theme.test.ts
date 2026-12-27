// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { setTheme, useTheme } from './theme';

// device is a matchMedia whose light query matches while light is set; change() tells its listeners.
function device(light: boolean) {
  const state = { light, listeners: new Set<() => void>() };
  vi.stubGlobal('matchMedia', vi.fn((query: string) => ({
    get matches() {
      return query === '(prefers-color-scheme: light)' && state.light;
    },
    addEventListener: (_: string, fn: () => void) => state.listeners.add(fn),
    removeEventListener: (_: string, fn: () => void) => state.listeners.delete(fn),
  })));
  return {
    state,
    change(next: boolean) {
      state.light = next;
      state.listeners.forEach((fn) => fn());
    },
  };
}

// boot runs public/theme.js as the page does, before the app.
async function boot(): Promise<void> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  new Function(fs.readFileSync(`${dir}/../../public/theme.js`, 'utf8'))();
}

describe('the theme', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('starts as the device is set: light, dark, and dark where the browser cannot say', async () => {
    device(true);
    await boot();
    expect(document.documentElement.className).toBe('light');
    device(false);
    await boot();
    expect(document.documentElement.className).toBe('dark');
    vi.stubGlobal('matchMedia', undefined);
    await boot();
    expect(document.documentElement.className).toBe('dark');
  });

  it('puts the address first, then a stored choice, then the device', async () => {
    device(true);
    localStorage.setItem('bobr-theme', 'dark');
    await boot();
    expect(document.documentElement.className).toBe('dark');
    history.replaceState(null, '', '/?theme=light');
    await boot();
    expect(document.documentElement.className).toBe('light');
  });

  it('follows the device while the person has picked no theme here', async () => {
    const d = device(false);
    await boot();
    const { result, unmount } = renderHook(() => useTheme());
    expect(result.current[0]).toBe('dark');
    act(() => d.change(true));
    expect(result.current[0]).toBe('light');
    expect(document.documentElement.className).toBe('light');
    expect(localStorage.getItem('bobr-theme')).toBeNull();
    unmount();
    expect(d.state.listeners.size).toBe(0);
  });

  it('switches only the theme: a class another part of the page put on the document stays', async () => {
    const d = device(false);
    await boot();
    // The kit page of the demo marks the document so it grows for a full-page screenshot.
    document.documentElement.classList.add('kit-tall');
    renderHook(() => useTheme());
    act(() => d.change(true));
    expect([...document.documentElement.classList].sort()).toEqual(['kit-tall', 'light']);
    act(() => setTheme('dark'));
    expect([...document.documentElement.classList].sort()).toEqual(['dark', 'kit-tall']);
    act(() => setTheme('light'));
    expect([...document.documentElement.classList].sort()).toEqual(['kit-tall', 'light']);
  });

  it('keeps a picked theme when the device changes', async () => {
    const d = device(false);
    await boot();
    const { result } = renderHook(() => useTheme());
    act(() => result.current[1]('dark'));
    act(() => d.change(true));
    expect(result.current[0]).toBe('dark');
    expect(document.documentElement.className).toBe('dark');
  });

  it('keeps the theme the address names when the device changes', async () => {
    const d = device(false);
    history.replaceState(null, '', '/?theme=dark');
    await boot();
    const { result } = renderHook(() => useTheme());
    act(() => d.change(true));
    expect(result.current[0]).toBe('dark');
  });
});
