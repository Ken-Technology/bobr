// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Panel } from './kit';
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
    expect([panel.className, panel.parentElement!.className]).toEqual(['pop end flip', 'pop-wrap mine']);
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

  it('falls back to its first control when the marked row is disabled', async () => {
    const user = userEvent.setup();
    render(
      <Popover label="Sort by" button={(b) => <button type="button" {...b}>Sort</button>}>
        <button type="button" className="menu-row">Newest</button>
        <button type="button" className="menu-row" data-autofocus="" disabled>Cost</button>
      </Popover>,
    );
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Newest' }));
  });
});

// Grouped is a menu with the parts that take no focus: a group label, a separator, a disabled row.
function Grouped({ onClose = () => undefined }: { onClose?: () => void }) {
  return (
    <Panel title="Details" onClose={onClose}>
      <Popover label="Group by" button={(b) => <button type="button" {...b}>Group</button>}>
        <div className="pop-lbl" role="presentation">Group by</div>
        <button type="button" role="menuitem" className="menu-row">Operation</button>
        <button type="button" role="menuitem" className="menu-row" disabled>Tenant</button>
        <div className="pop-sep" role="separator" />
        <button type="button" role="menuitem" className="menu-row">No grouping</button>
      </Popover>
    </Panel>
  );
}

describe('Popover: the keys reach it wherever the focus is', () => {
  it('keeps the focus inside on a press on a part that takes none, and Escape then closes it and not the drawer', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(<Grouped onClose={onClose} />);
    const button = screen.getByRole('button', { name: 'Group' });
    for (const part of ['.pop-lbl', '.pop-sep', '.pop']) {
      await user.click(button);
      const menu = screen.getByRole('menu', { name: 'Group by' });
      expect(menu.tabIndex).toBe(-1);
      await user.click(menu.matches(part) ? menu : menu.querySelector<HTMLElement>(part)!);
      // The panel itself holds the focus: it has not gone to the page.
      expect(document.activeElement).toBe(menu);
      // The arrows still walk the rows from there.
      await user.keyboard('{ArrowDown}');
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Operation' }));
      await user.click(menu.matches(part) ? menu : menu.querySelector<HTMLElement>(part)!);
      await user.keyboard('{Escape}');
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(button);
    }
    expect(onClose).not.toHaveBeenCalled();
    // With the popover closed the Escape is the drawer's.
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('hears Escape and the arrows with the focus on the page, and the drawer around it stays open', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(<Grouped onClose={onClose} />);
    const button = screen.getByRole('button', { name: 'Group' });
    await user.click(button);
    // A focused control that goes away, or a browser that gives a pressed button no focus, leaves it on the page.
    act(() => (document.activeElement as HTMLElement).blur());
    expect(document.activeElement).toBe(document.body);
    expect(screen.getByRole('menu')).toBeTruthy();
    await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'No grouping' }));
    act(() => (document.activeElement as HTMLElement).blur());
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Operation' }));
    act(() => (document.activeElement as HTMLElement).blur());
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('closes when the focus goes from the page to something outside', async () => {
    const user = userEvent.setup();
    render(
      <>
        <Popover label="Sort by" button={(b) => <button type="button" {...b}>Sort</button>}>
          <button type="button" className="menu-row">Newest</button>
        </Popover>
        <button type="button">Elsewhere</button>
      </>,
    );
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    act(() => (document.activeElement as HTMLElement).blur());
    expect(screen.getByRole('menu')).toBeTruthy();
    act(() => screen.getByRole('button', { name: 'Elsewhere' }).focus());
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('leaves an Escape or an arrow that a control inside already used', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(
      <Panel title="Details" onClose={onClose}>
        <Popover label="Period" role="dialog" button={(b) => <button type="button" {...b}>Period</button>}>
          <input aria-label="Vendor" onKeyDown={(e) => (e.key === 'Escape' || e.key === 'ArrowDown') && e.preventDefault()} />
          <button type="button" className="menu-row">Last hour</button>
        </Popover>
      </Panel>,
    );
    await user.click(screen.getByRole('button', { name: 'Period' }));
    const field = screen.getByRole('textbox', { name: 'Vendor' });
    expect(document.activeElement).toBe(field);
    await user.keyboard('{Escape}{ArrowDown}');
    expect(screen.getByRole('dialog', { name: 'Period' })).toBeTruthy();
    expect(document.activeElement).toBe(field);
    // The drawer keeps Panel's own rule too: a used Escape is not its to take.
    expect(onClose).not.toHaveBeenCalled();
  });

  it('stops listening once it is closed or gone', async () => {
    const user = userEvent.setup();
    const added = vi.spyOn(document, 'addEventListener');
    const removed = vi.spyOn(document, 'removeEventListener');
    const { unmount } = render(<Popover label="Sort by" button={(b) => <button type="button" {...b}>Sort</button>}><button type="button" className="menu-row">Newest</button></Popover>);
    const count = (spy: typeof added | typeof removed) => spy.mock.calls.filter(([type]) => ['keydown', 'mousedown', 'focusin'].includes(type)).length;
    const before = [count(added), count(removed)];
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    const opened = count(added) - before[0];
    expect(opened).toBeGreaterThan(0);
    unmount();
    expect(count(removed) - before[1]).toBe(opened);
    added.mockRestore();
    removed.mockRestore();
  });
});

describe('Popover: where it opens', () => {
  afterEach(() => vi.restoreAllMocks());

  // lay gives the button a place in a 768px high window and the panel a height.
  const lay = (button: { top: number; bottom: number }, height: number) => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('pop-wrap') ? new DOMRect(100, button.top, 80, button.bottom - button.top) : new DOMRect();
    });
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('pop') ? height : 0;
    });
  };
  const menu = (placement?: 'down' | 'up') => (
    <Popover label="Sort by" placement={placement} button={(b) => <button type="button" {...b}>Sort</button>}>
      <button type="button" className="menu-row">Newest</button>
    </Popover>
  );

  it('opens above its button when it would leave the bottom of the window, and under it when it fits', async () => {
    const user = userEvent.setup();
    expect(window.innerHeight).toBe(768);
    lay({ top: 700, bottom: 730 }, 200);
    render(menu());
    const button = screen.getByRole('button', { name: 'Sort' });
    await user.click(button);
    expect(screen.getByRole('menu').className).toBe('pop flip');
    await user.click(button);
    lay({ top: 100, bottom: 130 }, 200);
    await user.click(button);
    expect(screen.getByRole('menu').className).toBe('pop');
  });

  it('stays under a button with less room above than below, and an upward one comes down the same way', async () => {
    const user = userEvent.setup();
    // Too tall for either side: it keeps the side with more room.
    lay({ top: 300, bottom: 330 }, 600);
    const { unmount } = render(menu());
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    expect(screen.getByRole('menu').className).toBe('pop');
    unmount();
    lay({ top: 40, bottom: 70 }, 200);
    render(menu('up'));
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    expect(screen.getByRole('menu').className).toBe('pop');
  });

  it('places itself again when the window changes size and when its content does', async () => {
    const user = userEvent.setup();
    let grown: (() => void) | undefined;
    const seen: Element[] = [];
    const gone = vi.fn();
    vi.stubGlobal('ResizeObserver', class {
      constructor(fn: () => void) { grown = fn; }
      observe(el: Element) { seen.push(el); }
      disconnect() { gone(); }
    });
    lay({ top: 100, bottom: 130 }, 200);
    render(menu());
    const button = screen.getByRole('button', { name: 'Sort' });
    await user.click(button);
    const panel = screen.getByRole('menu');
    expect(seen).toEqual([panel]);
    expect(panel.className).toBe('pop');
    // The window gets shorter: the button is now near its bottom edge.
    lay({ top: 500, bottom: 530 }, 200);
    vi.stubGlobal('innerHeight', 600);
    act(() => void window.dispatchEvent(new Event('resize')));
    expect(panel.className).toBe('pop flip');
    vi.stubGlobal('innerHeight', 768);
    act(() => void window.dispatchEvent(new Event('resize')));
    expect(panel.className).toBe('pop');
    // Its content grows (a form takes the place of a list) past the room under the button.
    lay({ top: 500, bottom: 530 }, 400);
    act(() => grown!());
    expect(panel.className).toBe('pop flip');
    await user.click(button);
    expect(gone).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });
});

describe('Popover: inside a box that scrolls or clips', () => {
  afterEach(() => vi.restoreAllMocks());

  interface Box { top: number; bottom: number; left?: number; right?: number }
  // lay gives the scroll box (.box) and the button their places in the 1024 by 768 window, and the panel a
  // height and, when asked, a place of its own. A box's inside is its rect: no border.
  const lay = (box: Box, button: { top: number; bottom: number }, height: number, panel?: DOMRect) => {
    const { left = 0, right = 1024 } = box;
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.classList.contains('box')) return new DOMRect(left, box.top, right - left, box.bottom - box.top);
      if (this.classList.contains('pop-wrap')) return new DOMRect(left + 20, button.top, 80, button.bottom - button.top);
      return this.classList.contains('pop') && panel ? panel : new DOMRect();
    });
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('pop') ? height : 0;
    });
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('box') ? box.bottom - box.top : 0;
    });
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('box') ? right - left : 0;
    });
  };
  const menu = (placement?: 'down' | 'up') => (
    <Popover label="Sort by" placement={placement} button={(b) => <button type="button" {...b}>Sort</button>}>
      <button type="button" className="menu-row">Newest</button>
    </Popover>
  );
  const opened = async (ui: React.ReactElement) => {
    const user = userEvent.setup();
    const { unmount } = render(ui);
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    const menuEl = screen.getByRole('menu');
    const said = [menuEl.className, menuEl.style.getPropertyValue('translate')];
    unmount();
    return said;
  };

  it('opens down under a sheet\'s bar, where the window has room above the button and the scroll box has none', async () => {
    // The sheet's body starts at 64px. An upward panel of 60px on a button at 100px fits the window (100px above)
    // and was drawn over the bar's line, cut by the body: the body has 36px above the button.
    lay({ top: 64, bottom: 700 }, { top: 100, bottom: 130 }, 60);
    expect(await opened(<div className="box" style={{ overflowY: 'auto' }}>{menu('up')}</div>)).toEqual(['pop', '']);
    // With the room it asks for inside the box it still opens up.
    lay({ top: 64, bottom: 700 }, { top: 400, bottom: 430 }, 60);
    expect(await opened(<div className="box" style={{ overflowY: 'auto' }}>{menu('up')}</div>)).toEqual(['pop flip', '']);
  });

  it('opens up at the foot of a peek\'s scroll box, where the window has room under the button and the box has none', async () => {
    // The peek's body ends at 500px of a 768px window: 200px of panel under a button at 440px fit the window and
    // hung out of the body's view.
    lay({ top: 100, bottom: 500 }, { top: 440, bottom: 470 }, 200);
    expect(await opened(<div className="box" style={{ overflowY: 'auto' }}>{menu()}</div>)).toEqual(['pop flip', '']);
    // A box that hides what leaves it (a panel, a card) counts the same; one that clips nothing is not measured.
    expect(await opened(<div className="box" style={{ overflowY: 'hidden' }}>{menu()}</div>)).toEqual(['pop flip', '']);
    expect(await opened(<div className="box" style={{ overflowY: 'clip' }}>{menu()}</div>)).toEqual(['pop flip', '']);
    expect(await opened(<div className="box">{menu()}</div>)).toEqual(['pop', '']);
    expect(await opened(<div className="box" style={{ overflowY: 'visible' }}>{menu()}</div>)).toEqual(['pop', '']);
  });

  it('measures every box around it, and stops at a box fixed to the window, which the boxes around it do not cut', async () => {
    // Two boxes, the inner one tall and the outer one short: the outer one is what cuts.
    lay({ top: 100, bottom: 500 }, { top: 440, bottom: 470 }, 200);
    const nested = <div className="box" style={{ overflowY: 'hidden' }}><div style={{ overflowY: 'auto' }}>{menu()}</div></div>;
    expect(await opened(nested)).toEqual(['pop flip', '']);
    // A sheet is fixed to the window: the page's card around it, which clips, does not cut what the sheet holds.
    const fixed = <div className="box" style={{ overflowY: 'hidden' }}><div style={{ position: 'fixed' }}>{menu()}</div></div>;
    expect(await opened(fixed)).toEqual(['pop', '']);
    // A layer placed by a box outside a plain scroll box is not cut by that scroll box.
    const escaped = <div style={{ position: 'relative' }}><div className="box" style={{ overflowY: 'auto' }}><div style={{ position: 'absolute' }}>{menu()}</div></div></div>;
    expect(await opened(escaped)).toEqual(['pop', '']);
  });

  it('slides back in by what sticks out at a side of the scroll box, not of the window', async () => {
    // A peek from 600px to 1000px of a 1024px window: a 220px panel at 900px ends 120px past the peek's side.
    lay({ top: 0, bottom: 768, left: 600, right: 1000 }, { top: 100, bottom: 130 }, 100, new DOMRect(900, 136, 220, 100));
    expect(await opened(<div className="box" style={{ overflowX: 'auto' }}>{menu()}</div>)).toEqual(['pop', '-128px']);
    // At its left side the same: 8px inside the box.
    lay({ top: 0, bottom: 768, left: 600, right: 1000 }, { top: 100, bottom: 130 }, 100, new DOMRect(580, 136, 220, 100));
    expect(await opened(<div className="box" style={{ overflowX: 'auto' }}>{menu()}</div>)).toEqual(['pop', '28px']);
    // A panel that fits stays put.
    lay({ top: 0, bottom: 768, left: 600, right: 1000 }, { top: 100, bottom: 130 }, 100, new DOMRect(640, 136, 220, 100));
    expect(await opened(<div className="box" style={{ overflowX: 'auto' }}>{menu()}</div>)).toEqual(['pop', '']);
  });

  it('keeps a menu in the bar of a floating peek inside the peek, which hides what leaves it', async () => {
    // The chart peek floats over its dashboard, placed by the page and with its overflow hidden (kit.css, .panel):
    // the range menu at the right end of its bar was cut by 10px at the peek's side, as it was kept inside the
    // window only. A peek from 400px to 900px, and a 220px menu that would end at 980px: it ends 8px inside.
    lay({ top: 10, bottom: 758, left: 400, right: 900 }, { top: 20, bottom: 50 }, 114, new DOMRect(760, 56, 220, 114));
    const peek = (
      <div className="box" style={{ position: 'absolute', overflow: 'hidden' }}>
        <div className="ph">{menu()}</div>
      </div>
    );
    expect(await opened(peek)).toEqual(['pop', '-88px']);
  });
});

describe('Popover: opened by its caller', () => {
  it('is open when open says so, and asks to change through onOpenChange', async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    const pop = (open: boolean) => (
      <>
        <Popover label="Sort by" open={open} onOpenChange={onOpenChange} button={(b) => <button type="button" {...b}>Sort</button>}>
          {(close) => <button type="button" className="menu-row" onClick={close}>Newest</button>}
        </Popover>
      </>
    );
    const { rerender } = render(pop(false));
    const button = screen.getByRole('button', { name: 'Sort' });
    await user.click(button);
    // The caller has not opened it yet.
    expect(onOpenChange.mock.calls).toEqual([[true]]);
    expect(screen.queryByRole('menu')).toBeNull();
    rerender(pop(true));
    expect(button.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Newest' }));
    await user.keyboard('{Escape}');
    expect(onOpenChange.mock.calls).toEqual([[true], [false]]);
    expect(screen.getByRole('menu')).toBeTruthy();
    // A chosen row asks the same way.
    await user.click(screen.getByRole('button', { name: 'Newest' }));
    expect(onOpenChange.mock.calls).toEqual([[true], [false], [false]]);
    rerender(pop(false));
    expect(screen.queryByRole('menu')).toBeNull();
    expect(button.getAttribute('aria-expanded')).toBe('false');
  });

  it('tells a caller that only listens, and still opens and closes by itself', async () => {
    const user = userEvent.setup();
    function Page() {
      const [log, setLog] = useState<boolean[]>([]);
      return (
        <>
          <Popover label="Sort by" onOpenChange={(o) => setLog((l) => [...l, o])} button={(b) => <button type="button" {...b}>Sort</button>}>
            <button type="button" className="menu-row">Newest</button>
          </Popover>
          <output>{log.join(' ')}</output>
        </>
      );
    }
    render(<Page />);
    await user.click(screen.getByRole('button', { name: 'Sort' }));
    expect(screen.getByRole('menu')).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(screen.getByRole('status').textContent).toBe('true false');
    fireEvent.mouseDown(document.body);
    expect(screen.getByRole('status').textContent).toBe('true false');
  });
});
