// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One Escape closes one thing: what is open over a peek or a sheet (a hover card, a popover, a menu, a
// chart's reading) goes first, and the peek or the sheet stays for the next press. Panel hears the key
// last, on the window, so the order two listeners were added in never decides it.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { type ReactElement, type ReactNode, useEffect } from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EntityLink } from './EntityLink';
import { HoverCard } from './HoverCard';
import { Button, Panel } from './kit';
import { MoreMenu } from './MoreMenu';
import { Peek, PeekLayout } from './Peek';
import { Popover } from './Popover';
import { Sheet } from './Sheet';

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const wait = (ms: number) => act(async () => {
  vi.advanceTimersByTime(ms);
});

// Each kind of panel a tag, a menu or a popover can sit in, with what a second Escape must close.
const AROUND: [string, (inside: ReactNode, onClose: () => void) => ReactElement][] = [
  ['a peek beside its list', (inside, onClose) => (
    <PeekLayout peek={<Peek title="tr_8f3a61c2" onClose={onClose}>{inside}</Peek>}><ul><li>row</li></ul></PeekLayout>
  )],
  ['a peek that floats', (inside, onClose) => <Peek title="tr_8f3a61c2" onClose={onClose}>{inside}</Peek>],
  ['a side panel', (inside, onClose) => <Panel title="Span" onClose={onClose}>{inside}</Panel>],
  ['a sheet', (inside, onClose) => <Sheet title="Edit operation" initialFocus="title" onClose={onClose}>{inside}</Sheet>],
];

describe.each(AROUND)('Escape inside %s', (_, around) => {
  it('closes an open hover card only, and the panel on the next press', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onClose = vi.fn();
    render(around(
      <HoverCard title="support-bot" icon="bot" links={[{ label: 'Open agent', href: '#/agents/support-bot' }]}>
        <a href="#/agents/support-bot">support-bot</a>
      </HoverCard>,
      onClose,
    ));
    fireEvent.mouseEnter(screen.getByRole('link', { name: 'support-bot' }));
    await wait(450);
    expect(screen.getByRole('dialog', { name: 'support-bot' })).toBeTruthy();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    await wait(0);
    expect(screen.queryByRole('dialog', { name: 'support-bot' })).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes the card of a linked name only, with the focus on the name or in the card', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onClose = vi.fn();
    render(around(
      <EntityLink kind="trace" name="tr_8f3a61c2" card={<HoverCard title="tr_8f3a61c2" links={[{ label: 'Open trace', href: '#/traces/t/tr_8f3a61c2' }]} />} />,
      onClose,
    ));
    const name = screen.getByRole('link', { name: 'tr_8f3a61c2' });
    act(() => name.focus());
    await wait(450);
    const card = screen.getByRole('dialog', { name: 'Trace tr_8f3a61c2' });
    fireEvent.keyDown(name, { key: 'ArrowDown' });
    expect(card.contains(document.activeElement)).toBe(true);
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    await wait(0);
    expect(screen.queryByRole('dialog', { name: 'Trace tr_8f3a61c2' })).toBeNull();
    expect(document.activeElement).toBe(name);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('closes an open popover only, with the focus in it or on the page', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(around(
      <Popover label="Columns" role="dialog" button={(b) => <Button {...b}>Columns</Button>}>
        <label><input type="checkbox" />Cost</label>
      </Popover>,
      onClose,
    ));
    const button = screen.getByRole('button', { name: 'Columns' });
    await user.click(button);
    expect(screen.getByRole('dialog', { name: 'Columns' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Columns' })).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
    // The focus on nothing, as after a press on the popover's own text in a browser that focuses nothing.
    await user.click(button);
    act(() => (document.activeElement as HTMLElement).blur());
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Columns' })).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes an open menu only', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(around(<MoreMenu items={[{ key: 'copy', label: 'Copy link', run: () => undefined }]} />, onClose));
    await user.click(screen.getByRole('button', { name: 'More' }));
    expect(screen.getByRole('menu', { name: 'More' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu', { name: 'More' })).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('leaves the panel open for an Escape that anything listening on the page used, whenever it started to listen', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    // A listener added after the panel opened, as a card or a reading opened inside it adds one.
    function Late() {
      useEffect(() => {
        const used = (e: KeyboardEvent) => e.key === 'Escape' && e.preventDefault();
        document.addEventListener('keydown', used);
        return () => document.removeEventListener('keydown', used);
      }, []);
      return <span>open over the panel</span>;
    }
    const { rerender } = render(around(null, onClose));
    rerender(around(<Late />, onClose));
    await user.keyboard('{Escape}');
    expect(onClose).not.toHaveBeenCalled();
    rerender(around(null, onClose));
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
