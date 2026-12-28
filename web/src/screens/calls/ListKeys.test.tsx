// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The keys that walk a list beside its open peek are said in the list's footer, the same on every list with a
// peek: Calls, the response cache, the prompt cache and the batch targets.
import { describe, expect, it } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { footOf, ListKeys } from './ListKeys';

const DEMO: FixtureRoute[] = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../*/fixtures.ts', { eager: true })).flatMap((m) => m.fixtures ?? []);
const keys = () => document.querySelector('.lbody-foot .lkeys');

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

  it.each([
    ['#/calls', 'Calls'],
    ['#/cache', 'Operations'],
    ['#/prompt-cache', 'Operations'],
    ['#/batch-targets', 'Targets'],
  ])('%s says them in its footer once a row is open, and only then', async (hash, label) => {
    const { user } = renderWithApp({ routes: DEMO, hash });
    const table = await screen.findByRole('table', { name: label });
    await waitFor(() => expect(table.querySelector('tbody tr.dtbl-row')).toBeTruthy());
    expect(document.querySelector('.lbody-foot')).toBeTruthy();
    expect(keys()).toBeNull();
    await user.click(table.querySelector<HTMLElement>('tbody tr.dtbl-row')!);
    await waitFor(() => expect(keys()).toBeTruthy());
    expect([...keys()!.querySelectorAll('kbd')].map((k) => k.textContent)).toEqual(['K', 'J']);
    // The hint stands in the footer's own part, after its words: one footer, one line.
    expect(keys()!.closest('.lbody-more')).toBeTruthy();
  });
});
