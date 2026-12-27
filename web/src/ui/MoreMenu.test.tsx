// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Panel } from './kit';
import { type MoreItem, MoreMenu } from './MoreMenu';

const items = (run: (key: string) => void = () => undefined): MoreItem[] => [
  { key: 'copy', label: 'Copy as JSON', hint: 'A read-only copy, for the API', icon: 'copy', run: () => run('copy') },
  { key: 'delete', label: 'Delete operation', icon: 'trash', danger: true, run: () => run('delete') },
];

describe('MoreMenu', () => {
  it('opens on its button with the focus on the first row, moves with the arrows, and runs the row picked', async () => {
    const run = vi.fn();
    const user = userEvent.setup();
    render(<MoreMenu items={items(run)} />);
    const button = screen.getByRole('button', { name: 'More' });
    expect(button.getAttribute('aria-haspopup')).toBe('menu');
    expect(button.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByRole('menu')).toBeNull();
    await user.click(button);
    expect(button.getAttribute('aria-expanded')).toBe('true');
    const rows = within(screen.getByRole('menu', { name: 'More' })).getAllByRole('menuitem');
    expect(document.activeElement).toBe(rows[0]);
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(rows[1]);
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(rows[0]);
    await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(rows[1]);
    await user.keyboard('{Enter}');
    expect(run).toHaveBeenCalledWith('delete');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it('names each row by its label, gives its hint as its description, and marks a danger row', async () => {
    const user = userEvent.setup();
    render(<MoreMenu items={items()} />);
    await user.click(screen.getByRole('button', { name: 'More' }));
    const copy = screen.getByRole('menuitem', { name: 'Copy as JSON' });
    expect(document.getElementById(copy.getAttribute('aria-describedby')!)!.textContent).toBe('A read-only copy, for the API');
    expect(copy.classList.contains('danger')).toBe(false);
    const del = screen.getByRole('menuitem', { name: 'Delete operation' });
    expect(del.getAttribute('aria-describedby')).toBeNull();
    expect(del.classList.contains('danger')).toBe(true);
  });

  it('closes on Escape, gives the focus back, and keeps the panel around it open', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Panel title="Operation" onClose={onClose}><MoreMenu items={items()} /></Panel>);
    const button = screen.getByRole('button', { name: 'More' });
    await user.click(button);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(onClose).not.toHaveBeenCalled();
    // With the menu closed, Escape is the panel's again.
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes on a press outside it and on Tab', async () => {
    const user = userEvent.setup();
    render(<><button type="button">Outside</button><MoreMenu items={items()} /></>);
    await user.click(screen.getByRole('button', { name: 'More' }));
    await user.click(screen.getByRole('button', { name: 'Outside' }));
    expect(screen.queryByRole('menu')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'More' }));
    await user.tab();
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('opens upward when placed up, as in a drawer footer, under its own label', async () => {
    const user = userEvent.setup();
    render(<MoreMenu items={items()} placement="up" label="More actions" />);
    await user.click(screen.getByRole('button', { name: 'More actions' }));
    expect(screen.getByRole('menu', { name: 'More actions' }).className).toBe('more-list flip');
  });

  it('draws nothing without items', () => {
    const { container } = render(<MoreMenu items={[]} />);
    expect(container.innerHTML).toBe('');
  });
});
