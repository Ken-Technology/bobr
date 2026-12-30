// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Panel } from './kit';
import { type MoreItem, MoreMenu } from './MoreMenu';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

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

  it('draws a row that is off faint with its reason: it takes the focus, says why, and runs nothing', async () => {
    const run = vi.fn();
    const user = userEvent.setup();
    render(<MoreMenu items={[
      { key: 'rename', label: 'Rename', icon: 'prompt', run: () => run('rename') },
      { key: 'revoke', label: 'Revoke key', icon: 'trash', danger: true, disabled: true, reason: 'Only an admin can revoke a key.', run: () => run('revoke') },
      { key: 'copy', label: 'Copy key id', hint: 'For the API', disabled: true, run: () => run('copy') },
    ]} />);
    const button = screen.getByRole('button', { name: 'More' });
    await user.click(button);
    const off = screen.getByRole('menuitem', { name: 'Revoke key' });
    // aria-disabled, not disabled: a disabled button drops out of the arrows' reach and of what a screen reader meets.
    expect([off.getAttribute('aria-disabled'), (off as HTMLButtonElement).disabled, off.title]).toEqual(['true', false, 'Only an admin can revoke a key.']);
    expect(off.classList.contains('more-off')).toBe(true);
    // The reason is on the page as its description, so a screen reader says it after the name.
    const said = off.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)!.textContent);
    expect(said).toEqual(['Only an admin can revoke a key.']);
    // The arrows stop on it like on any row.
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(off);
    await user.keyboard('{Enter}');
    await user.click(off);
    expect(run).not.toHaveBeenCalled();
    // The menu stays open, with the focus where it was.
    expect(screen.getByRole('menu')).toBeTruthy();
    expect(document.activeElement).toBe(off);
    // A row that is off with a hint and no reason keeps the hint as its description, and has no tooltip.
    const copy = screen.getByRole('menuitem', { name: 'Copy key id' });
    expect([copy.getAttribute('aria-disabled'), copy.title]).toEqual(['true', '']);
    expect(document.getElementById(copy.getAttribute('aria-describedby')!)!.textContent).toBe('For the API');
    // A row that is on is as it was.
    const on = screen.getByRole('menuitem', { name: 'Rename' });
    expect([on.getAttribute('aria-disabled'), on.title, on.className]).toEqual([null, '', 'menu-row']);
    await user.click(on);
    expect(run).toHaveBeenCalledWith('rename');
  });

  it('draws a row that is off faint in the sheet, a danger row too, with no hover', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/menu.css`, 'utf8');
    expect(css).toContain('.more-list .more-off,.more-list .more-off svg,.more-list .more-off small{color:color-mix(in srgb,var(--text) 40%,transparent)}');
    expect(css).toContain('.more-list .more-off,.more-list .more-off:hover{background:transparent;cursor:default}');
    // It comes after the danger row's red, so a row that is both is faint.
    expect(css.indexOf('.more-list .more-off,')).toBeGreaterThan(css.indexOf('.more-list .danger:hover'));
  });

  it('indents a row without an icon to match the rows that have one, and nothing in a menu with no icons', async () => {
    const user = userEvent.setup();
    const none = () => undefined;
    const { unmount } = render(<MoreMenu items={[
      { key: 'calls', label: 'Open its calls', icon: 'ext', run: none },
      { key: 'rename', label: 'Rename', run: none },
      { key: 'revoke', label: 'Revoke', danger: true, run: none },
    ]} />);
    await user.click(screen.getByRole('button', { name: 'More' }));
    const rows = screen.getAllByRole('menuitem');
    // Each row starts with a 14px place: the icon, or a gap as wide as one, which a screen reader does not meet.
    expect(rows.map((r) => r.firstElementChild!.tagName.toLowerCase())).toEqual(['svg', 'span', 'span']);
    const gap = rows[1].firstElementChild!;
    expect([gap.className, gap.getAttribute('aria-hidden'), gap.textContent]).toEqual(['more-noi', 'true', '']);
    expect(rows.map((r) => r.getAttribute('aria-labelledby')).map((id) => document.getElementById(id!)!.textContent)).toEqual(['Open its calls', 'Rename', 'Revoke']);
    const css = await sheet('menu.css');
    expect(css).toContain('.more-noi{flex:none;width:14px}');
    unmount();
    // A menu where no row has an icon starts every row at the edge, as before.
    render(<MoreMenu items={[{ key: 'rename', label: 'Rename', run: none }, { key: 'revoke', label: 'Revoke', run: none }]} />);
    await user.click(screen.getByRole('button', { name: 'More' }));
    expect(screen.getAllByRole('menuitem').map((r) => r.firstElementChild!.className)).toEqual(['more-t', 'more-t']);
  });

  it('draws nothing without items', () => {
    const { container } = render(<MoreMenu items={[]} />);
    expect(container.innerHTML).toBe('');
  });
});
