// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { MoreChip } from './MoreChip';

afterEach(cleanup);

describe('MoreChip', () => {
  it('counts what a row did not name in a ring chip, and names it in its tooltip and for a screen reader', () => {
    render(<MoreChip hidden={['fake-c', 'fake-d']} noun={['vendor', 'vendors']} />);
    const chip = screen.getByText('+2');
    expect([...chip.classList]).toEqual(['chip', 'ol']);
    expect(chip.tagName).toBe('SPAN');
    expect(chip.getAttribute('title')).toBe('fake-c, fake-d');
    // No link: the count is named as one thing, by the words.
    expect(chip.getAttribute('role')).toBe('img');
    expect(chip.getAttribute('aria-label')).toBe('2 more vendors: fake-c, fake-d');
  });

  it('says one of a kind in the singular, and names no kind where it is given none', () => {
    render(<><MoreChip hidden={['fake-c']} noun={['vendor', 'vendors']} /><MoreChip hidden={['a', 'b', 'c']} /></>);
    expect(screen.getByText('+1').getAttribute('aria-label')).toBe('1 more vendor: fake-c');
    expect(screen.getByText('+3').getAttribute('aria-label')).toBe('3 more: a, b, c');
  });

  it('is a link to where they are all listed, and its name says what the link opens', () => {
    render(<MoreChip hidden={['group support', 'billing.note']} href="#/prompts/support%2Freply?tab=bindings" opens="Used by" />);
    const link = screen.getByRole('link', { name: '2 more: group support, billing.note. Open Used by' });
    expect(link.textContent).toBe('+2');
    expect(link.getAttribute('href')).toBe('#/prompts/support%2Freply?tab=bindings');
    expect(link.getAttribute('title')).toBe('group support, billing.note');
    expect([...link.classList]).toEqual(['chip', 'ol']);
    expect(link.getAttribute('role')).toBeNull();
  });

  it('is the small chip in a line of small chips', () => {
    render(<MoreChip hidden={['Tools']} size="sm" />);
    expect([...screen.getByText('+1').classList]).toEqual(['chip', 'sm', 'ol']);
  });

  it('draws nothing when nothing is hidden', () => {
    const { container } = render(<MoreChip hidden={[]} />);
    expect(container.firstChild).toBeNull();
  });
});
