// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client';
import { ErrorState, Field, Mark, PageHeader, Panel, Segmented, Tabs } from './kit';

// Ask stands in for a Dialog: drawn in the body, outside the panel and its page, with the focus on its field.
function Ask({ title, children }: { title: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    box.current?.querySelector('input')?.focus();
  }, []);
  return createPortal(<div ref={box} role="dialog" aria-modal="true" aria-label={title}>{children}</div>, document.body);
}

describe('kit', () => {
  it('closes a panel on Escape and on its close button', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Panel title="Call" onClose={onClose}>body</Panel>);
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('stays open on an Escape a control inside already used', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(
      <Panel title="Call" onClose={onClose}>
        <input aria-label="Name" onKeyDown={(e) => e.key === 'Escape' && e.preventDefault()} />
      </Panel>,
    );
    await user.click(screen.getByLabelText('Name'));
    await user.keyboard('{Escape}');
    expect(onClose).not.toHaveBeenCalled();
  });

  it('closes only the newest modal panel on Escape, so a drawer opened from a drawer closes first', async () => {
    const outer = vi.fn();
    const user = userEvent.setup();
    function Two() {
      const [inner, setInner] = useState(true);
      return (
        <Panel modal title="Model" onClose={outer}>
          <input aria-label="Name" />
          {inner && <Panel modal title="Vendor" onClose={() => setInner(false)}><input aria-label="Base URL" /></Panel>}
        </Panel>
      );
    }
    render(<Two />);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Vendor' })).toBeNull();
    expect(outer).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(outer).toHaveBeenCalledTimes(1);
  });

  it('draws a wide panel only when asked', () => {
    const { rerender } = render(<Panel title="Edit" onClose={() => undefined}>body</Panel>);
    expect(screen.getByRole('complementary', { name: 'Edit' }).classList.contains('wide')).toBe(false);
    rerender(<Panel title="Edit" size="wide" onClose={() => undefined}>body</Panel>);
    expect(screen.getByRole('complementary', { name: 'Edit' }).classList.contains('wide')).toBe(true);
  });

  it('is a modal dialog when modal: focus moves to its first field, the page behind is inert, both come back on close', async () => {
    const user = userEvent.setup();
    function Page() {
      const [open, setOpen] = useState(false);
      return (
        <div className="app">
          <nav aria-label="Sections"><a href="#/spend">Spend</a></nav>
          <main>
            <button type="button" onClick={() => setOpen(true)}>New budget</button>
            {open && (
              <Panel title="New budget" modal onClose={() => setOpen(false)}>
                <p>Lowercase letters only.</p>
                <input aria-label="Name" />
              </Panel>
            )}
          </main>
        </div>
      );
    }
    render(<Page />);
    const opener = screen.getByRole('button', { name: 'New budget' });
    await user.click(opener);
    const dialog = screen.getByRole('dialog', { name: 'New budget' });
    expect(dialog.getAttribute('aria-modal')).toBe('true');
    expect(document.activeElement).toBe(screen.getByLabelText('Name'));
    expect(opener.closest('[inert]')).toBeTruthy();
    expect(screen.getByRole('navigation', { name: 'Sections' }).closest('[inert]')).toBeTruthy();
    expect(dialog.closest('[inert]')).toBeNull();

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.querySelector('[inert]')).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it('keeps the page behind a modal panel inert also for what it draws after the panel opened, but not a dialog over the panel', async () => {
    const user = userEvent.setup();
    function Page() {
      const [loaded, setLoaded] = useState(false);
      const [asking, setAsking] = useState(false);
      return (
        <div className="app">
          <nav aria-label="Sections"><a href="#/spend">Spend</a></nav>
          <main>
            {loaded && <ul><li><a href="#/budget/fc">fc</a> <button type="button">Edit fc</button></li></ul>}
            <Panel title="New budget" modal onClose={() => undefined}>
              <input aria-label="Name" />
              <button type="button" onClick={() => setLoaded(true)}>The list loads</button>
              <button type="button" onClick={() => setAsking(true)}>Ask</button>
              {asking && <Ask title="Discard your changes?"><input aria-label="Why" /></Ask>}
            </Panel>
          </main>
          {loaded && <p role="status">A note the page adds</p>}
        </div>
      );
    }
    const { unmount } = render(<Page />);
    await user.click(screen.getByRole('button', { name: 'The list loads' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Edit fc' }).closest('[inert]')).toBeTruthy());
    expect(screen.getByRole('link', { name: 'fc' }).closest('[inert]')).toBeTruthy();
    expect(screen.getByText('A note the page adds').closest('[inert]')).toBeTruthy();
    expect(screen.getByRole('dialog', { name: 'New budget' }).closest('[inert]')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Ask' }));
    const ask = screen.getByRole('dialog', { name: 'Discard your changes?' });
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(ask.closest('[inert]')).toBeNull();
    expect(document.activeElement).toBe(screen.getByLabelText('Why'));

    unmount();
    expect(document.querySelector('[inert]')).toBeNull();
  });

  it('focuses the title of a modal panel that asks for it, and closes on a press beside it', () => {
    const onClose = vi.fn();
    render(<Panel title="budget fake-a" modal initialFocus="title" onClose={onClose}><input aria-label="Limit" /></Panel>);
    expect(document.activeElement?.textContent).toBe('budget fake-a');
    fireEvent.mouseDown(document.querySelector('.panel-scrim')!);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('keeps a side panel as it was: a plain aside that takes no focus and leaves the page usable', async () => {
    const user = userEvent.setup();
    function Page() {
      const [open, setOpen] = useState(false);
      return (
        <div className="app">
          <nav aria-label="Sections"><a href="#/spend">Spend</a></nav>
          <main>
            <button type="button" onClick={() => setOpen(true)}>Open call</button>
            {open && <Panel title="Call" onClose={() => setOpen(false)}><input aria-label="Note" /></Panel>}
          </main>
        </div>
      );
    }
    render(<Page />);
    const opener = screen.getByRole('button', { name: 'Open call' });
    await user.click(opener);
    const aside = screen.getByRole('complementary', { name: 'Call' });
    expect(aside.tagName).toBe('ASIDE');
    expect(aside.className).toBe('panel');
    expect(aside.querySelector('.ph-t')!.hasAttribute('tabindex')).toBe(false);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.querySelector('.panel-scrim, .panel-modal, [inert], [aria-modal]')).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it('gives the focus back to what opened a loading panel when the form drawn in its place closes', async () => {
    const user = userEvent.setup();
    function Page() {
      const [state, setState] = useState<'closed' | 'loading' | 'form'>('closed');
      useEffect(() => {
        if (state !== 'loading') return;
        const t = setTimeout(() => setState('form'), 20);
        return () => clearTimeout(t);
      }, [state]);
      return (
        <main>
          <button type="button" onClick={() => setState('loading')}>Edit</button>
          {state === 'loading' && <Panel modal title="Loading" onClose={() => setState('closed')}><p>Loading</p></Panel>}
          {state === 'form' && <Panel modal title="Edit budget" onClose={() => setState('closed')}><input aria-label="Name" /></Panel>}
        </main>
      );
    }
    render(<Page />);
    const edit = screen.getByRole('button', { name: 'Edit' });
    await user.click(edit);
    expect(document.activeElement?.textContent).toBe('Loading');
    const name = await screen.findByLabelText('Name');
    // The panel moves the focus in an effect, which can run a moment after the field is on the page.
    await waitFor(() => expect(document.activeElement).toBe(name));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.querySelector('[inert]')).toBeNull();
    expect(document.activeElement).toBe(edit);
  });

  it('says what went wrong', () => {
    const { rerender } = render(<ErrorState error={new ApiError(503, 'unavailable', 'bobr cannot check keys right now; try again')} />);
    expect(screen.getByText('bobr cannot check keys right now; try again')).toBeTruthy();
    rerender(<ErrorState error={new TypeError('Failed to fetch')} onRetry={() => undefined} />);
    expect(screen.getByText('Something went wrong.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('labels a field and describes its error', () => {
    render(<Field label="Reason" error="Say why."><input className="input" /></Field>);
    const input = screen.getByLabelText('Reason');
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(input.getAttribute('aria-describedby')!)?.textContent).toBe('Say why.');
  });

  it('marks the chosen segment', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Segmented label="Break down by" value="group" onChange={onChange}
      options={[{ value: 'group', label: 'Group' }, { value: 'model', label: 'Model' }]} />);
    expect(screen.getByRole('button', { name: 'Group' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Model' }));
    expect(onChange).toHaveBeenCalledWith('model');
  });

  describe('a row of tabs', () => {
    // jsdom lays nothing out: place the row 390px wide, as on a phone, and each tab 80px wide, 20px after the one before it.
    const TABS = ['Project', 'Access', 'Notifications', 'Integrations', 'Export'].map((label) => ({ value: label.toLowerCase(), label, href: `#/${label.toLowerCase()}` }));
    let step = 100; // a tab's width and the gap after it
    const place = () => vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const row = this.closest('.tabs') as HTMLElement;
      if (this === row) return new DOMRect(0, 0, 390, 36);
      const i = [...row.children].indexOf(this);
      return new DOMRect(step * i - row.scrollLeft, 0, step - 20, 36);
    });
    afterEach(() => {
      vi.restoreAllMocks();
      step = 100;
      delete (document as { fonts?: unknown }).fonts;
    });

    it('scrolls a row too narrow for its tabs to the one that is on', () => {
      place();
      const { container, rerender } = render(<Tabs value="export" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      // Export spans 400 to 480: the row scrolls 90px, so it ends at the row's right edge.
      expect(row.scrollLeft).toBe(90);
      expect(screen.getByRole('link', { name: 'Export' }).getAttribute('aria-current')).toBe('page');
      rerender(<Tabs value="project" tabs={TABS} />);
      expect(row.scrollLeft).toBe(0);
    });

    it('shows the tab again once a late web font has widened the tabs', async () => {
      let loaded = () => {};
      Object.defineProperty(document, 'fonts', { configurable: true, value: { ready: new Promise<void>((resolve) => (loaded = resolve)) } });
      place();
      const { container } = render(<Tabs value="export" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      expect(row.scrollLeft).toBe(90);
      step = 102; // the font is in: Export now spans 408 to 490
      await act(async () => loaded());
      expect(row.scrollLeft).toBe(100);
    });

    it('leaves a row alone when the tab that is on already shows', () => {
      place();
      const { container } = render(<Tabs value="access" tabs={TABS} />);
      expect((container.querySelector('.tabs') as HTMLElement).scrollLeft).toBe(0);
    });

    it('keeps the tab that is on clear of the 24px fade at an end of a row that scrolls', () => {
      // A row that scrolls fades out over 24px at an end with more past it (kit.css, [data-more]). The inbox's
      // Dismissed tab ended under that fade, its count all but gone, because a row's padding was still past it.
      place();
      const width = (px: number) => function (this: Element) { return this.classList.contains('tabs') ? px : 0; };
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(width(390));
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(width(480));
      const { container, rerender } = render(<Tabs value="integrations" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      // Integrations spans 300 to 380, inside the row but under its right fade: the row scrolls 14px.
      expect(row.scrollLeft).toBe(14);
      row.scrollLeft = 200;
      rerender(<Tabs value="notifications" tabs={TABS} />);
      // Notifications spans 0 to 80 there, under the left fade: the row scrolls back 24px.
      expect(row.scrollLeft).toBe(176);
    });

    it('leaves a row that fits alone, its tab near an end too, as such a row never fades', () => {
      place();
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('tabs') ? 390 : 0; });
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('tabs') ? 390 : 0; });
      // Integrations spans 300 to 380, 10px from the right edge of a row with nothing past it.
      const { container } = render(<Tabs value="integrations" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      expect(row.scrollLeft).toBe(0);
      expect(row.hasAttribute('data-more')).toBe(false);
    });
  });

  describe('a row that scrolls sideways', () => {
    // jsdom lays nothing out: the row is 390px wide, as on a phone, and holds scrollWidth px of chips.
    const wide = (row: HTMLElement, scrollWidth: number) => {
      Object.defineProperty(row, 'clientWidth', { configurable: true, value: 390 });
      Object.defineProperty(row, 'scrollWidth', { configurable: true, value: scrollWidth });
    };
    const CHIPS = ['all', 'models', 'vendors', 'spend', 'quality'].map((v) => ({ value: v, label: v }));

    it('marks the edges of a row of chips that have more past them, for the fade', () => {
      const { container } = render(<Segmented label="Show" value="all" onChange={() => undefined} options={CHIPS} />);
      const row = container.querySelector('.seg') as HTMLElement;
      expect(row.hasAttribute('data-more')).toBe(false);
      wide(row, 600);
      fireEvent.scroll(row);
      expect(row.getAttribute('data-more')).toBe('end');
      row.scrollLeft = 100;
      fireEvent.scroll(row);
      expect(row.getAttribute('data-more')).toBe('both');
      row.scrollLeft = 210;
      fireEvent.scroll(row);
      expect(row.getAttribute('data-more')).toBe('start');
    });

    it('marks nothing on a row of tabs that fits', () => {
      const tabs = ['Project', 'Access', 'Export'].map((label) => ({ value: label.toLowerCase(), label, href: `#/${label.toLowerCase()}` }));
      const { container } = render(<Tabs value="project" tabs={tabs} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      wide(row, 390);
      fireEvent.scroll(row);
      expect(row.hasAttribute('data-more')).toBe(false);
    });
  });

  it('keeps the last crumb on a phone, as a back link in the mark\'s place', () => {
    // jsdom applies no stylesheet, so this reads the classes kit.css hides and shows by.
    const { container, rerender } = render(<PageHeader icon="ops" title="support.reply"
      crumbs={[{ label: 'Registry', href: '#/registry' }, { label: 'Operations', href: '#/operations' }]} />);
    const back = screen.getByRole('link', { name: 'Operations' });
    expect(back.getAttribute('href')).toBe('#/operations');
    expect(back.classList.contains('hide-phone')).toBe(false);
    expect(back.querySelector('svg.only-phone')).not.toBeNull();
    expect(screen.getByRole('link', { name: 'Registry' }).classList.contains('hide-phone')).toBe(true);
    expect(container.querySelector('.hdr-mark')).toBeNull();
    rerender(<PageHeader icon="ops" title="Operations" />);
    expect(container.querySelector('.hdr-mark')).not.toBeNull();
  });

  it('gives each mark its own mask id', () => {
    const { container } = render(<><Mark size={20} /><Mark size={18} /></>);
    const ids = [...container.querySelectorAll('mask')].map((m) => m.id);
    expect(new Set(ids).size).toBe(2);
    expect(ids.every((id) => /^[A-Za-z0-9_-]+$/.test(id))).toBe(true);
  });
});

describe('Escape and open panels', () => {
  // Two panels a page can have open at once: a side panel, and one opened over it, modal or not.
  function Two({ modal, closed }: { modal?: boolean; closed: string[] }) {
    const [first, setFirst] = useState(true);
    const [second, setSecond] = useState(false);
    return (
      <div className="app">
        <main>
          {first && (
            <Panel title="Span" modal={modal} onClose={() => { closed.push('Span'); setFirst(false); }}>
              <button type="button" onClick={() => setSecond(true)}>Add to dataset</button>
            </Panel>
          )}
        </main>
        {second && (
          <Panel title="Add to dataset" modal={modal} onClose={() => { closed.push('Add to dataset'); setSecond(false); }}>
            <input aria-label="Dataset" />
          </Panel>
        )}
      </div>
    );
  }

  it.each([['side panels', false], ['modal panels', true]])('closes only the panel opened last, for %s', async (_, modal) => {
    const closed: string[] = [];
    const user = userEvent.setup();
    render(<Two modal={modal} closed={closed} />);
    await user.click(screen.getByRole('button', { name: 'Add to dataset' }));
    await screen.findByLabelText('Dataset');
    await user.keyboard('{Escape}');
    expect(closed).toEqual(['Add to dataset']);
    expect(screen.queryByLabelText('Dataset')).toBeNull();
    expect(screen.getByRole('button', { name: 'Add to dataset' })).toBeTruthy();
    // The one under it is the top one now.
    await user.keyboard('{Escape}');
    expect(closed).toEqual(['Add to dataset', 'Span']);
  });

  it('closes a modal drawer opened from a side panel, and leaves the side panel open', async () => {
    const closed: string[] = [];
    const user = userEvent.setup();
    function SideThenDrawer() {
      const [drawer, setDrawer] = useState(false);
      return (
        <>
          <Panel title="Alert" onClose={() => closed.push('Alert')}>
            <button type="button" onClick={() => setDrawer(true)}>Edit</button>
          </Panel>
          {drawer && <Panel modal title="Edit alert" onClose={() => { closed.push('Edit alert'); setDrawer(false); }}><input aria-label="Name" /></Panel>}
        </>
      );
    }
    render(<SideThenDrawer />);
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    await screen.findByRole('dialog', { name: 'Edit alert' });
    await user.keyboard('{Escape}');
    expect(closed).toEqual(['Edit alert']);
    expect(screen.getByRole('complementary', { name: 'Alert' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(closed).toEqual(['Edit alert', 'Alert']);
  });

  it('closes the inner panel first when both are drawn at once', async () => {
    const closed: string[] = [];
    const user = userEvent.setup();
    function Nested() {
      const [inner, setInner] = useState(true);
      return (
        <Panel title="Outer" onClose={() => closed.push('Outer')}>
          {inner && <Panel title="Inner" onClose={() => { closed.push('Inner'); setInner(false); }}>body</Panel>}
        </Panel>
      );
    }
    render(<Nested />);
    await user.keyboard('{Escape}');
    expect(closed).toEqual(['Inner']);
    await user.keyboard('{Escape}');
    expect(closed).toEqual(['Inner', 'Outer']);
  });

  it('keeps a modal panel drawn beside an open one usable, and the one under it inert until it closes', async () => {
    const user = userEvent.setup();
    render(<Two modal closed={[]} />);
    const add = screen.getByRole('button', { name: 'Add to dataset' });
    await user.click(add);
    const field = await screen.findByLabelText('Dataset');
    // The first panel hears of the new one after the update, as the page's own additions.
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(field.closest('[inert]')).toBeNull();
    expect(document.activeElement).toBe(field);
    expect(add.closest('[inert]')).toBeTruthy();

    await user.keyboard('{Escape}');
    expect(screen.queryByLabelText('Dataset')).toBeNull();
    expect(add.closest('[inert]')).toBeNull();
    expect(document.activeElement).toBe(add);
  });
});
