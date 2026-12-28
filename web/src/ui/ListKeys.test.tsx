// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { footOf, ListKeys } from './ListKeys';

describe('the keys of a list with a peek', () => {
  it('are K and J, as key caps, with what they do', () => {
    const { container } = render(<ListKeys />);
    expect([...container.querySelectorAll('kbd')].map((k) => k.textContent)).toEqual(['K', 'J']);
    expect(container.textContent).toBe('KJprevious and next');
    // A hint for the eye: the peek's own Previous and Next are what a screen reader is told.
    expect(container.firstElementChild!.getAttribute('aria-hidden')).toBe('true');
  });

  it('follow the footer\'s own words while a row is open, and are not there while none is', () => {
    expect(footOf('In the last 24 hours', false)).toBe('In the last 24 hours');
    expect(footOf(undefined, false)).toBeUndefined();
    expect(footOf('', false)).toBeUndefined();
    const { container } = render(<span>{footOf('In the last 24 hours', true)}</span>);
    expect(container.textContent).toBe('In the last 24 hoursKJprevious and next');
    // After words the keys keep clear of them; alone they start the footer's part.
    expect(container.querySelector('.lkeys')!.classList.contains('after')).toBe(true);
    expect(render(<span>{footOf(undefined, true)}</span>).container.querySelector('.lkeys')!.classList.contains('after')).toBe(false);
  });

  it('is not drawn on a phone, where the peek lies over the list', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/listkeys.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.lkeys{display:none}');
  });
});
