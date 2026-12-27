// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Popover } from './Popover';

function Menu({ onPick = () => undefined, role }: { onPick?: (v: string) => void; role?: 'menu' | 'dialog' }) {
  return (
    <>
      <Popover label="Sort by" role={role} button={(b) => <button type="button" {...b}>Sort</button>}>
        {(close) => (
          <>
            <button type="button" className="menu-row" onClick={() => { close(); onPick('new'); }}>Newest</button>
            <button type="button" className="menu-row" disabled>Oldest</button>
            <button type="button" className="menu-row" data-autofocus="" onClick={() => { close(); onPick('cost'); }}>Cost</button>
          </>
        )}
      </Popover>
      <button type="button">Elsewhere</button>
    </>
  );
}

describe('Popover', () => {
  it('opens under its button, named and marked open, with the focus on the marked row', async () => {
    const user = userEvent.setup();
    const { container } = render(<Menu />);
    const button = screen.getByRole('button', { name: 'Sort' });
    expect([button.getAttribute('aria-haspopup'), button.getAttribute('aria-expanded')]).toEqual(['menu', 'false']);
    expect(screen.queryByRole('menu')).toBeNull();
    await user.click(button);
    const menu = screen.getByRole('menu', { name: 'Sort by' });
    expect(menu.className).toBe('pop');
    expect(menu.parentElement).toBe(container.querySelector('.pop-wrap'));
    expect(button.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cost' }));
    await user.click(button);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('puts the focus on its first control when none is marked, and takes a role, a side and a direction', async () => {
    const user = userEvent.setup();
    render(
      <Popover label="Columns" role="dialog" align="end" placement="up" className="mine" button={(b) => <button type="button" {...b}>Columns</button>}>
        <input aria-label="Search columns" />
      </Popover>,
    );
    const button = screen.getByRole('button', { name: 'Columns' });
    expect(button.getAttribute('aria-haspopup')).toBe('dialog');
    await user.click(button);
    const panel = screen.getByRole('dialog', { name: 'Columns' });
    expect([panel.className, panel.parentElement!.className]).toEqual(['pop end up', 'pop-wrap mine']);
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Search columns' }));
  });

  it('closes when a row is chosen and gives the focus back to its button', async () => {
    const user = userEvent.setup();
    const onPick = vi.fn();
    render(<Menu onPick={onPick} />);
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    await user.click(screen.getByRole('button', { name: 'Newest' }));
    expect(onPick).toHaveBeenCalledWith('new');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Sort' }));
  });

  it('closes on Escape, keeps the Escape to itself and gives the focus back, so a drawer around it stays open', async () => {
    const user = userEvent.setup();
    const seen: boolean[] = [];
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && seen.push(e.defaultPrevented);
    document.addEventListener('keydown', onKey);
    render(<Menu />);
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Sort' }));
    // The page's own Escape listener (Panel's) never gets an unused Escape from an open popover: it does not hear
    // it at all, or hears it as already used.
    expect(seen.includes(false)).toBe(false);
    // A closed popover leaves Escape alone.
    await user.keyboard('{Escape}');
    expect(seen.at(-1)).toBe(false);
    document.removeEventListener('keydown', onKey);
  });

  it('moves between its rows with the arrow keys, over a disabled one, and around the ends', async () => {
    const user = userEvent.setup();
    render(<Menu />);
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    const [newest, , cost] = screen.getAllByRole('button').filter((b) => b.classList.contains('menu-row'));
    expect(document.activeElement).toBe(cost);
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(newest);
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(cost);
    await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(newest);
  });

  it('leaves the arrow keys to a field that steps with them: a date, a number, a select', async () => {
    const user = userEvent.setup();
    render(
      <Popover label="Period" role="dialog" button={(b) => <button type="button" {...b}>Period</button>}>
        <button type="button" className="menu-row">Last hour</button>
        <input type="date" aria-label="From" />
        <input type="text" aria-label="Note" />
      </Popover>,
    );
    await user.click(screen.getByRole('button', { name: 'Period' }));
    const from = screen.getByLabelText('From');
    from.focus();
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(from);
    // A text field has no use for them, so they go to the rows.
    screen.getByLabelText('Note').focus();
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Last hour' }));
  });

  it('slides back in by what sticks out at a side of the screen, and stays put when it fits', async () => {
    const user = userEvent.setup();
    let left = window.innerWidth - 100;
    const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('pop') ? new DOMRect(left, 40, 220, 100) : new DOMRect();
    });
    render(<Menu />);
    const button = screen.getByRole('button', { name: 'Sort' });
    await user.click(button);
    // 120px are off the right side, and it keeps 8px to the side.
    expect(screen.getByRole('menu').style.getPropertyValue('translate')).toBe('-128px');
    await user.click(button);
    left = -20;
    await user.click(button);
    expect(screen.getByRole('menu').style.getPropertyValue('translate')).toBe('28px');
    await user.click(button);
    left = 300;
    await user.click(button);
    expect(screen.getByRole('menu').style.getPropertyValue('translate')).toBe('');
    rect.mockRestore();
  });

  it('closes on a press outside and when the focus moves outside, and not on a press inside', async () => {
    const user = userEvent.setup();
    render(<Menu role="dialog" />);
    const button = screen.getByRole('button', { name: 'Sort' });
    await user.click(button);
    await user.pointer({ keys: '[MouseLeft]', target: screen.getByRole('dialog') });
    expect(screen.getByRole('dialog')).toBeTruthy();
    await user.pointer({ keys: '[MouseLeft]', target: document.body });
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.click(button);
    expect(screen.getByRole('dialog')).toBeTruthy();
    // Tab from the last row leaves the popover: it closes, and the focus is where Tab put it.
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Elsewhere' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
