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

  it('draws no end box for an end that holds nothing', () => {
    // What a screen passes when its end controls are off: `show && <Menu />`, `count && <Menu />`, an empty list.
    for (const end of ['', 0, false, null, <></>, [], <>{false}{null}</>, [<></>, '']]) {
      const { unmount } = render(<Toolbar label="Calls" end={end}><span>x</span></Toolbar>);
      expect(screen.getByRole('toolbar', { name: 'Calls' }).querySelector('.tb-r'), JSON.stringify(end)).toBeNull();
      unmount();
    }
    render(<Toolbar label="Calls" end={<><button type="button">Columns</button></>}><span>x</span></Toolbar>);
    expect(screen.getByRole('button', { name: 'Columns' }).parentElement?.className).toBe('tb-r pk-hide');
  });
});
