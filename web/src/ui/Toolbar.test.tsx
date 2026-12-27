// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import { Toolbar } from './Toolbar';

describe('Toolbar', () => {
  it('is a named toolbar with its controls, the end ones in a box a peek hides', () => {
    render(
      <Toolbar label="Traces" id="t1" end={<button type="button">Columns</button>}>
        <button type="button">Scope</button>
      </Toolbar>,
    );
    const tb = screen.getByRole('toolbar', { name: 'Traces' });
    expect(tb.className).toBe('tb');
    expect(tb.id).toBe('t1');
    expect(within(tb).getByRole('button', { name: 'Scope' }).parentElement).toBe(tb);
    const end = within(tb).getByRole('button', { name: 'Columns' }).parentElement!;
    expect(end.className).toBe('tb-r pk-hide');
    expect(tb.lastElementChild).toBe(end);
  });

  it('draws no end box without end controls, and keeps a class of its own', () => {
    render(<Toolbar label="Calls" className="wide"><span>x</span></Toolbar>);
    const tb = screen.getByRole('toolbar', { name: 'Calls' });
    expect(tb.className).toBe('tb wide');
    expect(tb.querySelector('.tb-r')).toBeNull();
  });
});
