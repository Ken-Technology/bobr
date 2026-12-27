// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Dialog } from './form';
import { Peek, PeekLayout } from './Peek';

// jsdom lays nothing out, so the layout rules are read from the stylesheet, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const nothing = () => undefined;

describe('Peek', () => {
  it('is a side panel named by its title, with its position and its body', () => {
    render(<Peek title="support.reply" position="2 of 14" onClose={nothing} onPrev={nothing} onNext={nothing}><p>the trace</p></Peek>);
    const peek = screen.getByRole('complementary', { name: 'support.reply' });
    expect(peek.classList.contains('peek')).toBe(true);
    expect(within(peek).getByText('2 of 14')).toBeTruthy();
    expect(within(peek).getByText('the trace')).toBeTruthy();
  });

  it('moves with its buttons and with J and K, in either case', async () => {
    const onPrev = vi.fn();
    const onNext = vi.fn();
    const user = userEvent.setup();
    render(<Peek title="support.reply" onClose={nothing} onPrev={onPrev} onNext={onNext}>x</Peek>);
    await user.click(screen.getByRole('button', { name: 'Next' }));
    await user.click(screen.getByRole('button', { name: 'Previous' }));
    expect([onNext.mock.calls.length, onPrev.mock.calls.length]).toEqual([1, 1]);
    await user.keyboard('j');
    await user.keyboard('K');
    expect([onNext.mock.calls.length, onPrev.mock.calls.length]).toEqual([2, 2]);
  });

  it('turns off the button at an end of the list, and shows none for a detail that stands alone', () => {
    const { rerender } = render(<Peek title="support.reply" onClose={nothing} onNext={nothing}>x</Peek>);
    expect((screen.getByRole('button', { name: 'Previous' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(false);
    rerender(<Peek title="support.reply" onClose={nothing}>x</Peek>);
    expect(screen.queryByRole('button', { name: 'Next' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Previous' })).toBeNull();
  });

  it('leaves J and K to a field, to a key held with Ctrl, and to a dialog over the page', async () => {
    const onNext = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<Peek title="support.reply" onClose={nothing} onNext={onNext}><input aria-label="Note" /></Peek>);
    await user.type(screen.getByRole('textbox', { name: 'Note' }), 'jk');
    expect(onNext).not.toHaveBeenCalled();
    (document.activeElement as HTMLElement).blur();
    await user.keyboard('{Control>}j{/Control}');
    expect(onNext).not.toHaveBeenCalled();
    rerender(
      <>
        <Peek title="support.reply" onClose={nothing} onNext={onNext}>x</Peek>
        <Dialog title="Delete it?" onClose={nothing}>It cannot be brought back.</Dialog>
      </>,
    );
    await user.keyboard('j');
    expect(onNext).not.toHaveBeenCalled();
  });

  it('closes with its button and with Escape', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Peek title="support.reply" onClose={onClose}>x</Peek>);
    await user.click(screen.getByRole('button', { name: 'Close' }));
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('links to the full page only when there is one, after the caller\'s own actions', () => {
    const { rerender } = render(
      <Peek title="support.reply" onClose={nothing} expandHref="#/traces/t/abc" actions={<button type="button">Add to dataset</button>}>x</Peek>,
    );
    const link = screen.getByRole('link', { name: 'Open full page' });
    expect(link.getAttribute('href')).toBe('#/traces/t/abc');
    const own = screen.getByRole('button', { name: 'Add to dataset' });
    expect(own.compareDocumentPosition(link) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    rerender(<Peek title="support.reply" onClose={nothing}>x</Peek>);
    expect(screen.queryByRole('link', { name: 'Open full page' })).toBeNull();
  });

  it('is wide when asked', () => {
    render(<Peek title="support.reply" size="wide" onClose={nothing}>x</Peek>);
    expect(screen.getByRole('complementary', { name: 'support.reply' }).classList.contains('wide')).toBe(true);
  });
});

describe('PeekLayout', () => {
  it('marks itself while a peek is open, with the list first and the peek after it', () => {
    const { container, rerender } = render(<PeekLayout><table aria-label="Traces" /></PeekLayout>);
    const root = container.querySelector('.peek-layout')!;
    expect(root.hasAttribute('data-peek')).toBe(false);
    expect(root.querySelector('.peek-list table')).toBeTruthy();
    rerender(<PeekLayout peek={<Peek title="support.reply" onClose={nothing}>x</Peek>}><table aria-label="Traces" /></PeekLayout>);
    expect(root.hasAttribute('data-peek')).toBe(true);
    expect(root.firstElementChild!.classList.contains('peek-list')).toBe(true);
    expect(root.lastElementChild!.classList.contains('peek')).toBe(true);
  });

  it('keeps only the kept columns beside a peek, narrows the list for a wide one, and gives a phone the peek alone', async () => {
    // The table's own sheet hides the cells a peek leaves no room for; the layout's marks are the ones it reads.
    expect(await sheet('datatable.css')).toContain('.peek-layout[data-peek] .peek-list .dtbl:has(> colgroup > [data-keep]) > * > tr > :not([data-keep]){display:none}');
    const css = await sheet('peek.css');
    expect(css).toContain('.peek-layout[data-peek] .pk-hide{display:none !important}');
    expect(css).toContain('.peek-layout[data-peek]:has(> .panel.peek.wide) > .peek-list{flex:0 0 304px}');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.peek-layout[data-peek] > .peek-list{display:none}');
  });
});
