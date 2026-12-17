// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { ChangeLine } from './ChangeLine';

describe('ChangeLine', () => {
  it('draws each name in backticks in mono, without the backticks', () => {
    const { container } = render(<p><ChangeLine text="Moved `fake-b` to the second tier, after `fake-a`." /></p>);
    expect(container.textContent).toBe('Moved fake-b to the second tier, after fake-a.');
    expect([...container.querySelectorAll('.mono')].map((s) => s.textContent)).toEqual(['fake-b', 'fake-a']);
  });

  it('links a name the change names, and leaves any other in mono', () => {
    render(<ChangeLine text="Added `fake-b` to the second tier, as `b-large`." names={new Map([['fake-b', 'vendor' as const]])} />);
    const link = screen.getByRole('link', { name: 'fake-b' });
    expect([link.getAttribute('href'), link.className]).toEqual(['#/vendors/fake-b', 'ent mono']);
    expect(screen.getByText('b-large').tagName).toBe('SPAN');
  });

  it('draws a line with no name as plain text', () => {
    const { container } = render(<p><ChangeLine text="Turned on the response cache." /></p>);
    expect(container.querySelector('.mono')).toBeNull();
    expect(container.textContent).toBe('Turned on the response cache.');
  });

  it('lets a name break only after a dot or a slash, or at a hyphen before a letter, when asked', () => {
    const { container } = render(<p><ChangeLine breaks text="Moved `tenant-a.support.classify` and `embed-2` to `acme/swift-4`." /></p>);
    const names = [...container.querySelectorAll('.mono')];
    expect(names.map((n) => n.innerHTML)).toEqual(['tenant-<wbr>a.<wbr>support.<wbr>classify', 'embed-2', 'acme/<wbr>swift-4']);
    expect(names.map((n) => n.textContent)).toEqual(['tenant-a.support.classify', 'embed-2', 'acme/swift-4']);
  });

  it('adds no break to a name without breaks', () => {
    const { container } = render(<p><ChangeLine text="Moved `tenant-a.support.classify`." /></p>);
    expect(container.querySelector('wbr')).toBeNull();
  });
});
