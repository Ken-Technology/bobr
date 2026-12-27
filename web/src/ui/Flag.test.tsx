// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Flag } from './Flag';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('Flag', () => {
  it('is an icon that carries its word as text for a screen reader, with its sentence as the description', () => {
    render(<Flag icon="lock" label="Text not stored" help="Its operation is sensitive, so bobr keeps no text of the call." />);
    const word = screen.getByText('Text not stored');
    expect(word.className).toBe('flag-w');
    const mark = word.closest<HTMLElement>('.term')!;
    // Real text in the page, not a tooltip a screen reader may never get; the icon is decoration.
    expect(mark.textContent).toBe('Text not stored');
    expect(mark.querySelector('svg')!.getAttribute('aria-hidden')).toBe('true');
    expect(document.getElementById(mark.getAttribute('aria-describedby')!)!.textContent).toBe('Its operation is sensitive, so bobr keeps no text of the call.');
    expect(mark.closest('.flag')).not.toBeNull();
  });

  it('says its sentence on hover, on focus and on a press: nothing is for a pointer alone', async () => {
    const user = userEvent.setup();
    const under = vi.fn();
    render(<div onClick={under}><Flag icon="lock" label="Text not stored" help="The call asked for zero retention." /></div>);
    const mark = screen.getByText('Text not stored').closest<HTMLElement>('.term')!;
    expect(screen.queryByRole('tooltip')).toBeNull();
    await user.tab();
    expect(document.activeElement).toBe(mark);
    expect(screen.getByRole('tooltip').textContent).toBe('The call asked for zero retention.');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('tooltip')).toBeNull();
    fireEvent.click(mark);
    expect(screen.getByRole('tooltip')).toBeTruthy();
    expect(under).not.toHaveBeenCalled();
  });

  it('draws the word beside the icon on a phone, and keeps it for a screen reader alone on a wide screen', async () => {
    const css = await sheet('parts.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).toContain('.flag-w{position:absolute;width:1px;height:1px;margin:-1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
    expect(phone).toContain('.flag:not(.flag-c) .flag-w{position:static;width:auto;height:auto;margin:0;overflow:visible;clip-path:none}');
  });

  it('stays an icon on a phone when compact, for a line with no room, and takes a tone', () => {
    const { container } = render(<Flag icon="clock" tone="warn" compact label="Stale" help="Picked large-1; small-1 ran." />);
    expect(container.querySelector('.flag')!.className).toBe('term-w flag flag-c warn');
  });
});
