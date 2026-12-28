// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client';
import { Section } from './form';
import { Chip } from './Chip';
import { Button, CardHeader, EmptyState, ErrorState, Field, HeaderRoot, IdChip, landing, Mark, PageHeader, Panel, Pill, Segmented, Status, Tabs } from './kit';
import { MoreMenu } from './MoreMenu';
import { Popover } from './Popover';
import { Sheet } from './Sheet';
import { StatusIcon, StatusMark } from './StatusIcon';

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

  it('moves the focus to the first field a person can see: not one in a closed fold, hidden, not drawn or off', () => {
    const { unmount } = render(
      <Panel title="New alert" modal onClose={() => undefined}>
        <Section fold defaultOpen={false} title="Advanced"><input aria-label="In a closed fold" /></Section>
        <div hidden><input aria-label="Hidden" /></div>
        <div style={{ display: 'none' }}><p><input aria-label="Not drawn" /></p></div>
        <fieldset disabled><input aria-label="Off" /></fieldset>
        <Section title="Rule"><input aria-label="Measure" /><input aria-label="Is over" /></Section>
      </Panel>,
    );
    expect(document.activeElement).toBe(screen.getByLabelText('Measure'));
    unmount();
    // With no field to see, the title takes it, so the focus is never left on the page behind.
    render(
      <Panel title="New alert" modal onClose={() => undefined}>
        <Section fold defaultOpen={false} title="Advanced"><input aria-label="In a closed fold" /></Section>
      </Panel>,
    );
    expect(document.activeElement?.textContent).toBe('New alert');
  });

  it('leaves what is marked data-stays-live usable beside a modal panel: never inert, never hidden from a screen reader', async () => {
    const user = userEvent.setup();
    const pressed = vi.fn();
    function Page() {
      const [late, setLate] = useState(false);
      return (
        <div className="app">
          <nav aria-label="Sections"><a href="#/spend">Spend</a></nav>
          <main>
            <Panel title="New budget" modal onClose={() => undefined}>
              <input aria-label="Name" />
              <button type="button" onClick={() => setLate(true)}>Save</button>
            </Panel>
          </main>
          <div data-stays-live="" data-testid="toasts"><button type="button" onClick={pressed}>Dismiss</button></div>
          <div data-testid="wrap"><p>The page</p><div data-stays-live="" data-testid="inner">Saved</div></div>
          {late && <div data-stays-live="" data-testid="late">Could not save</div>}
        </div>
      );
    }
    render(<Page />);
    const alive = (id: string) => screen.getByTestId(id).closest('[inert], [aria-hidden="true"]');
    expect(screen.getByRole('navigation', { name: 'Sections' }).hasAttribute('inert')).toBe(true);
    expect(alive('toasts')).toBeNull();
    // One inside a part of the page stays live too: what is beside it there is made inert in its place.
    expect(alive('inner')).toBeNull();
    expect(screen.getByText('The page').hasAttribute('inert')).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(pressed).toHaveBeenCalledTimes(1);
    // One the page draws while the panel is open stays live as well.
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(alive('late')).toBeNull();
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

  // Page is a page with a header and a list, and a side panel over it: open from the start, as from an address,
  // or opened by its button.
  function SidePage({ rows = true, start = false }: { rows?: boolean; start?: boolean }) {
    const [open, setOpen] = useState(start);
    return (
      <section className="view">
        <header className="hdr"><h1 className="title">Traces</h1></header>
        <input aria-label="Search" />
        <button type="button" onClick={() => setOpen(true)}>Open span</button>
        {rows && (
          <table className="dtbl">
            <tbody>
              <tr className="dtbl-row"><td><a className="dtbl-link" href="#/traces/t/tr_1">invoke_agent support-bot</a></td></tr>
              <tr className="dtbl-row"><td><a className="dtbl-link" href="#/traces/t/tr_2">invoke_agent docs-bot</a></td></tr>
            </tbody>
          </table>
        )}
        {open && <Panel title="Span" onClose={() => setOpen(false)}><button type="button">Copy the id</button></Panel>}
      </section>
    );
  }

  it('puts the focus on the first row of the page when a side panel opened from its address closes, never on the body', async () => {
    const user = userEvent.setup();
    render(<SidePage start />);
    // Nothing opened it: the address did. Escape with the focus on nothing, then again with it inside the panel.
    expect(document.activeElement).toBe(document.body);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary', { name: 'Span' })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'invoke_agent support-bot' }));
  });

  it('puts it on the first row too when the focus was inside the panel, and on the heading of a page with no rows', async () => {
    const user = userEvent.setup();
    const { unmount } = render(<SidePage start />);
    screen.getByRole('button', { name: 'Copy the id' }).focus();
    await user.keyboard('{Escape}');
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'invoke_agent support-bot' }));
    unmount();
    render(<SidePage start rows={false} />);
    await user.click(screen.getByRole('button', { name: 'Close' }));
    const heading = screen.getByRole('heading', { level: 1, name: 'Traces' });
    expect(document.activeElement).toBe(heading);
    // The heading takes the focus from a script only: it is no stop for Tab.
    expect(heading.getAttribute('tabindex')).toBe('-1');
  });

  it('says in one place where a lost focus lands: the open sheet\'s title, else the first row that can take it, else the heading', () => {
    const { container, unmount } = render(
      <main>
        <section className="view">
          <header className="hdr"><h1 className="title">Traces</h1></header>
          <table className="dtbl">
            <tbody>
              <tr className="dtbl-row" hidden><td><a className="dtbl-link" href="#/traces/t/tr_0">a hidden row</a></td></tr>
              <tr className="dtbl-row"><td><a className="dtbl-link" href="#/traces/t/tr_1">invoke_agent support-bot</a></td></tr>
            </tbody>
          </table>
        </section>
      </main>,
    );
    const page = container.querySelector('.view')!;
    // A row out of sight takes no focus: the first one shown does, by its link.
    expect(landing(page)).toBe(screen.getByRole('link', { name: 'invoke_agent support-bot' }));
    // With no page named it is the app's main, so a toast and a closing panel land on one place.
    expect(landing()).toBe(landing(page));
    unmount();

    // A plain table counts by its first row that is a stop for Tab, and a page with no row by its heading.
    const plain = render(<main><h1>Alerts</h1><table><tbody><tr><td>no stop</td></tr><tr tabIndex={0}><td>old-check</td></tr></tbody></table></main>);
    expect(landing()).toBe(screen.getAllByRole('row')[1]);
    plain.unmount();
    const bare = render(<main><h1>Alerts</h1></main>);
    expect(landing()).toBe(screen.getByRole('heading', { name: 'Alerts' }));
    expect(screen.getByRole('heading', { name: 'Alerts' }).getAttribute('tabindex')).toBe('-1');
    bare.unmount();

    // Under an open sheet the page is inert: the sheet's title is the place, whatever the page holds.
    render(
      <main>
        <section className="view">
          <h1>Budgets</h1>
          <table><tbody><tr tabIndex={0}><td>team-a</td></tr></tbody></table>
          <Panel modal title="Edit team-a" onClose={() => undefined}><button type="button">Save</button></Panel>
        </section>
      </main>,
    );
    expect(landing()).toBe(screen.getByRole('dialog', { name: 'Edit team-a' }).querySelector('.ph-t'));
  });

  it('gives the focus back to what opened a side panel, and leaves it alone when it is elsewhere on the page', async () => {
    const user = userEvent.setup();
    render(<SidePage />);
    const opener = screen.getByRole('button', { name: 'Open span' });
    await user.click(opener);
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(document.activeElement).toBe(opener);
    // A person working in the search while the panel is open keeps the focus there when Escape closes it.
    await user.click(opener);
    const search = screen.getByLabelText('Search');
    await user.click(search);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary', { name: 'Span' })).toBeNull();
    expect(document.activeElement).toBe(search);
  });

  // ListPage is a page with a header and a list whose rows each open a modal panel: from the row's Edit button, or
  // from the start, as from an address. The panel can delete its row, and can turn every Edit button off the page.
  function ListPage({ names = ['fake-a', 'fake-b'], start, rowsFocus = false }: { names?: string[]; start?: string; rowsFocus?: boolean }) {
    const [rows, setRows] = useState(names);
    const [editing, setEditing] = useState<string | undefined>(start);
    const [locked, setLocked] = useState(false);
    return (
      <section className="view">
        <header className="hdr"><h1 className="title">Budgets</h1></header>
        <table className="dtbl">
          <tbody>
            {rows.map((r) => (
              <tr key={r} className="dtbl-row" tabIndex={rowsFocus ? 0 : undefined} aria-label={rowsFocus ? `Row ${r}` : undefined}>
                <td><a className="dtbl-link" href={`#/budget/${r}`}>{r}</a></td>
                <td>{!locked && <button type="button" onClick={() => setEditing(r)}>Edit {r}</button>}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {editing && (
          <Panel title={`Budget ${editing}`} modal onClose={() => setEditing(undefined)}>
            <input aria-label="Limit" />
            <button type="button" onClick={() => {
              setRows(rows.filter((r) => r !== editing));
              setEditing(undefined);
            }}>Delete</button>
            <button type="button" onClick={() => setLocked(true)}>Lock the list</button>
          </Panel>
        )}
      </section>
    );
  }

  it('puts the focus on the first row left when a modal panel closes after its opener left the page, never on the body', async () => {
    const user = userEvent.setup();
    const { unmount } = render(<ListPage />);
    await user.click(screen.getByRole('button', { name: 'Edit fake-b' }));
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('link', { name: 'fake-b' })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'fake-a' }));
    // The last row deleted: the page's heading takes it.
    await user.click(screen.getByRole('button', { name: 'Edit fake-a' }));
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    const heading = screen.getByRole('heading', { level: 1, name: 'Budgets' });
    expect(document.activeElement).toBe(heading);
    expect(heading.getAttribute('tabindex')).toBe('-1');
    unmount();
  });

  it('puts it there too when a modal panel opened from its address closes', async () => {
    const user = userEvent.setup();
    render(<ListPage start="fake-b" />);
    expect(document.activeElement).toBe(screen.getByLabelText('Limit'));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.querySelector('[inert]')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'fake-a' }));
  });

  it('puts it on the row of an opener that left, when the row is still there and takes the focus', async () => {
    const user = userEvent.setup();
    render(<ListPage rowsFocus />);
    await user.click(screen.getByRole('button', { name: 'Edit fake-b' }));
    await user.click(screen.getByRole('button', { name: 'Lock the list' }));
    expect(screen.queryByRole('button', { name: 'Edit fake-b' })).toBeNull();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('row', { name: 'Row fake-b' }));
  });

  it('keeps the focus in the panel below when a panel over it closes after its opener left', async () => {
    const user = userEvent.setup();
    function Page() {
      const [vendor, setVendor] = useState(false);
      const [step, setStep] = useState(1);
      return (
        <section className="view">
          <header className="hdr"><h1 className="title">Models</h1></header>
          <table className="dtbl"><tbody><tr className="dtbl-row"><td><a className="dtbl-link" href="#/models/large-1">large-1</a></td></tr></tbody></table>
          <Panel title="New model" modal onClose={() => undefined}>
            {step === 1 ? <button type="button" onClick={() => setVendor(true)}>New vendor</button> : <p>The vendor is fake-a.</p>}
          </Panel>
          {vendor && (
            <Panel title="New vendor" modal onClose={() => setVendor(false)}>
              <button type="button" onClick={() => {
                setStep(2);
                setVendor(false);
              }}>Save</button>
            </Panel>
          )}
        </section>
      );
    }
    render(<Page />);
    await user.click(screen.getByRole('button', { name: 'New vendor' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const below = screen.getByRole('dialog', { name: 'New model' });
    expect(screen.getAllByRole('dialog')).toEqual([below]);
    // The page behind is still inert, so its first row could not take it: the open panel's title does.
    expect(document.activeElement).toBe(below.querySelector('.ph-t'));
  });

  it('gives the focus back to what opened a loading panel when the form drawn in its place closes', async () => {
    const user = userEvent.setup();
    // The test says when the loading ends, so no timer races its checks.
    let loaded = () => {};
    function Page() {
      const [state, setState] = useState<'closed' | 'loading' | 'form'>('closed');
      loaded = () => setState('form');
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
    act(() => loaded());
    expect(document.activeElement).toBe(screen.getByLabelText('Name'));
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

  it('draws a help mark beside a field\'s label: what one line cannot hold, said on hover, focus and a press', () => {
    render(<Field label="Reason" hint="Why this change." help="The note is stored with the change and shown in the history."><input className="input" /></Field>);
    const input = screen.getByLabelText('Reason');
    const mark = screen.getByText('About Reason').closest('.flag') as HTMLElement;
    // The mark stands in the label's line, after the label, and is no part of the label's name.
    expect(mark.closest('.field-l')!.querySelector('label')!.textContent).toBe('Reason');
    expect(mark.previousElementSibling!.tagName).toBe('LABEL');
    expect(document.getElementById(input.getAttribute('aria-describedby')!)?.textContent).toBe('Why this change.');
    // A field with no help keeps its label straight in the field, as before.
    cleanup();
    render(<Field label="Reason"><input className="input" /></Field>);
    expect(screen.getByLabelText('Reason').closest('.field')!.querySelector(':scope > label')).toBeTruthy();
    expect(document.querySelector('.field-l')).toBeNull();
  });

  it('lays a field out with its label and its help at the left and its control at the right when asked', async () => {
    render(
      <Field layout="left" label="Keep for" hint="How long a stored call is kept." help="0 keeps it for good." beside={<a href="#/x">3 set</a>} error="Give a whole number.">
        <input className="input" />
      </Field>,
    );
    const input = screen.getByLabelText('Keep for');
    const field = input.closest('.field') as HTMLElement;
    expect(field.className).toBe('field field-row');
    // Left: the label's line (label, help mark, what stands beside it), then the line of help. Right: the control, then its error.
    expect([...field.children].map((c) => c.className)).toEqual(['field-t', 'field-c']);
    expect([...field.querySelector('.field-l')!.children].map((c) => c.tagName)).toEqual(['LABEL', 'SPAN', 'A']);
    expect(field.querySelector('.field-t > .field-hint')!.textContent).toBe('How long a stored call is kept.');
    expect([...field.querySelector('.field-c')!.children].map((c) => c.className)).toEqual(['input', 'field-err']);
    // Both lines are on the page at once, so the control is described by both, and is marked wrong.
    expect(input.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)!.textContent)).toEqual(['How long a stored call is kept.', 'Give a whole number.']);
    expect(input.getAttribute('aria-invalid')).toBe('true');
    // From 1024px the two stand side by side, the control 480px wide at most; narrower they stack.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/kit.css`, 'utf8');
    expect(css).toContain('.field-row{display:grid;grid-template-columns:minmax(0,1fr);gap:6px 24px;align-items:start}');
    // Side by side, the label's line is the control's first line: they share a baseline, whatever the control's height.
    expect(css).toMatch(/@media \(min-width:1024px\)\{[^@]*\.field-row\{grid-template-columns:minmax\(0,1fr\) minmax\(0,min\(480px,60%\)\);align-items:baseline\}/);
    // An add button's baseline is its words', not its icon's foot, and a Segmented keeps its own width here too.
    expect(css).toContain('.field-row > .field-c .btn:has(> svg:first-child)::before{content:"\\200b";width:0;margin-right:-6px}');
    expect(css).toContain('.field-row > .field-c > .seg{align-self:flex-start;max-width:100%}');
  });

  it('names a group of controls by a field\'s label, and takes the id a page gives its control', () => {
    render(
      <Field layout="left" control="cap" group label="Limits" hint="Per minute.">
        <div role="group" aria-labelledby="cap-l" aria-describedby="cap-what"><input aria-label="Calls" /><input aria-label="Tokens" /></div>
      </Field>,
    );
    const group = screen.getByRole('group', { name: 'Limits' });
    // A group has no one control for a label to point at: the label is text with an id, and so is the line of help.
    expect([document.getElementById('cap-l')!.tagName, document.getElementById('cap-what')!.textContent]).toEqual(['SPAN', 'Per minute.']);
    // The page wired the ids itself, so the field leaves its child as it is.
    expect([group.id, group.getAttribute('aria-describedby')]).toEqual(['', 'cap-what']);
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

  it('is one tab stop: Tab lands on the option that is on, the arrows move between options, and a press picks', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const options = [{ value: 'all', label: 'All' }, { value: 'open', label: 'Open' }, { value: 'done', label: 'Done' }];
    const { rerender } = render(<><button type="button">Before</button><Segmented label="Show" value="open" onChange={onChange} options={options} /><button type="button">After</button></>);
    const chip = (name: string) => screen.getByRole('button', { name });
    expect(['All', 'Open', 'Done'].map((nm) => chip(nm).tabIndex)).toEqual([-1, 0, -1]);
    chip('Before').focus();
    await user.tab();
    expect(document.activeElement).toBe(chip('Open'));
    // The arrows move the focus and pick nothing; they stop at either end. Home and End go to the ends.
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(chip('Done'));
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(chip('Done'));
    await user.keyboard('{Home}');
    expect(document.activeElement).toBe(chip('All'));
    await user.keyboard('{ArrowLeft}{End}{ArrowLeft}');
    expect(document.activeElement).toBe(chip('Open'));
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard('{ArrowLeft}{Enter}');
    expect(onChange).toHaveBeenCalledWith('all');
    // One Tab leaves the switch, whichever option has the focus.
    await user.tab();
    expect(document.activeElement).toBe(chip('After'));
    // A value that is no option of the switch leaves the first option as the stop.
    rerender(<Segmented label="Show" value={'gone' as string} onChange={onChange} options={options} />);
    expect(['All', 'Open', 'Done'].map((nm) => chip(nm).tabIndex)).toEqual([0, -1, -1]);
  });

  it('draws an option\'s count after its label, as the kit\'s own part', async () => {
    const { rerender } = render(<Segmented label="Show" value="all" onChange={() => undefined}
      options={[{ value: 'all', label: 'All', count: 1204 }, { value: 'spend', label: 'Spend', count: 0 }, { value: 'config', label: 'Config' }]} />);
    // The count is the kit's span, written with the thousands comma; the button reads "All 1,204".
    const all = screen.getByRole('button', { name: 'All 1,204' });
    expect(all.textContent).toBe('All 1,204');
    expect(all.querySelector('.seg-n')!.textContent).toBe('1,204');
    // Zero is a count; an option with none draws no span.
    expect(screen.getByRole('button', { name: 'Spend 0' }).querySelector('.seg-n')!.textContent).toBe('0');
    expect(screen.getByRole('button', { name: 'Config' }).querySelector('.seg-n')).toBeNull();
    // A count that is not read yet is left out, and the label stands alone.
    rerender(<Segmented label="Show" value="all" onChange={() => undefined} options={[{ value: 'all', label: 'All', count: undefined }]} />);
    expect(screen.getByRole('button', { name: 'All' }).textContent).toBe('All');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/kit.css`, 'utf8');
    // Faint beside the label, in the text weight and tabular figures; a step darker on the option that is on.
    expect(css).toContain('.seg-n{font-weight:400;color:var(--faint);font-variant-numeric:tabular-nums}');
    expect(css).toContain('.seg button.on .seg-n{color:var(--muted)}');
  });

  it('draws a small switch when asked, and marks every switch with its size for the sheet', () => {
    const options = [{ value: 'rendered', label: 'Rendered' }, { value: 'json', label: 'JSON' }];
    const { rerender } = render(<Segmented label="Format" value="rendered" onChange={() => undefined} options={options} />);
    expect(screen.getByRole('group', { name: 'Format' }).className).toBe('seg seg-md');
    rerender(<Segmented label="Format" value="rendered" onChange={() => undefined} options={options} size="sm" className="mine" />);
    expect(screen.getByRole('group', { name: 'Format' }).className).toBe('seg seg-sm mine');
    rerender(<Segmented label="View" value="rendered" onChange={() => undefined} iconOnly size="sm"
      options={options.map((o) => ({ ...o, title: o.label }))} />);
    expect(screen.getByRole('group', { name: 'View' }).className).toBe('seg ic seg-sm');
  });

  it('draws a button with an address as a link with the same classes', async () => {
    const onClick = vi.fn((e: { preventDefault(): void }) => e.preventDefault());
    const user = userEvent.setup();
    render(<Button href="#/quickstart" variant="primary" size="sm" icon="plus" className="mine" onClick={onClick}>Send a call</Button>);
    const link = screen.getByRole('link', { name: 'Send a call' });
    expect([link.tagName, link.className, link.getAttribute('href'), link.getAttribute('type'), link.getAttribute('target')])
      .toEqual(['A', 'btn pri sm mine', '#/quickstart', null, null]);
    expect(link.querySelector('svg')!.getAttribute('class')).toBe('i s14');
    expect(screen.queryByRole('button')).toBeNull();
    await user.click(link);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('opens a link button in a new tab when asked, and takes no press while it is off or held', async () => {
    const onClick = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<Button href="https://example.com/docs" newTab>Read the docs</Button>);
    const link = screen.getByRole('link', { name: 'Read the docs' });
    expect([link.className, link.getAttribute('target'), link.getAttribute('rel')]).toEqual(['btn out', '_blank', 'noreferrer']);
    // A link cannot be disabled: off or held, it has no address, says so and does nothing.
    for (const off of [{ disabled: true }, { held: true }]) {
      rerender(<Button href="#/quickstart" {...off} onClick={onClick}>Send a call</Button>);
      const held = screen.getByRole('link', { name: 'Send a call' });
      expect([held.getAttribute('href'), held.getAttribute('aria-disabled'), held.hasAttribute('disabled')]).toEqual([null, 'true', false]);
      await user.click(held);
      // A held link keeps the focus, as a held button does; one that is off is passed over, as a disabled button is.
      expect(held.getAttribute('tabindex')).toBe('held' in off ? '0' : null);
    }
    expect(onClick).not.toHaveBeenCalled();
  });

  it('moves the focus to the checked radio of a group, not to the group\'s first radio', () => {
    const { unmount } = render(
      <Panel title="Connect an agent" modal onClose={() => undefined}>
        <div role="radiogroup" aria-label="Role">
          <input type="radio" name="role" aria-label="call" defaultChecked={false} />
          <input type="radio" name="role" aria-label="change" defaultChecked />
          <input type="radio" name="role" aria-label="admin" defaultChecked={false} />
        </div>
        <input aria-label="Name" />
      </Panel>,
    );
    // Tab lands on the picked radio of a group, and so does the sheet's first focus: the arrows then move from it.
    expect(document.activeElement).toBe(screen.getByLabelText('change'));
    unmount();
    // A group with nothing picked yet, and a radio with no name, take the focus as the first field did.
    render(
      <Panel title="Connect an agent" modal onClose={() => undefined}>
        <input type="radio" name="role" aria-label="call" /><input type="radio" name="role" aria-label="change" />
      </Panel>,
    );
    expect(document.activeElement).toBe(screen.getByLabelText('call'));
    cleanup();
    // Another group's checked radio is not this group's, and a checked radio nobody can see is passed over.
    render(
      <Panel title="Connect an agent" modal onClose={() => undefined}>
        <input type="radio" name="unit" aria-label="request" />
        <div hidden><input type="radio" name="unit" aria-label="tenant" defaultChecked /></div>
        <input type="radio" name="role" aria-label="change" defaultChecked />
      </Panel>,
    );
    expect(document.activeElement).toBe(screen.getByLabelText('request'));
  });

  it('draws a danger button as a ghost button with red text and a red ground under the pointer', async () => {
    const { container } = render(<Button variant="danger" size="sm">Revoke</Button>);
    expect(container.firstElementChild!.className).toBe('btn gh dng sm');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/kit.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // Tokens only, so both themes have it. Not the class danger: that is the filled red button of a dialog (form.css).
    expect(css).toContain('.btn.gh.dng{color:var(--red)}');
    expect(css).toContain('.btn.gh.dng:hover,.btn.gh.dng[aria-haspopup][aria-expanded="true"]{background:var(--red-bg);color:var(--red)}');
    // One that is off is grey as any ghost button that is off: the rules for that come after, at the same weight.
    expect(css.indexOf('.btn.gh.dng:hover')).toBeLessThan(css.indexOf('.btn.gh:disabled,.btn.gh[aria-disabled="true"]{color:'));
    expect(css.indexOf('.btn.gh.dng:hover')).toBeLessThan(css.indexOf('.btn.gh:disabled:hover,.btn.gh[aria-disabled="true"]:hover{background:transparent}'));
    // As a link too.
    render(<Button variant="danger" href="#/keys">Revoke</Button>);
    expect(screen.getByRole('link', { name: 'Revoke' }).className).toBe('btn gh dng');
  });

  it('draws a card header\'s icon before its title, outside the heading\'s name', async () => {
    const { container, rerender } = render(<CardHeader title="Quota" icon="shield"><button type="button">Edit</button></CardHeader>);
    const head = container.firstElementChild!;
    expect(Array.from(head.children).map((el) => el.tagName.toLowerCase())).toEqual(['svg', 'h2', 'span', 'button']);
    expect(head.firstElementChild!.getAttribute('aria-hidden')).toBe('true');
    expect(screen.getByRole('heading', { name: 'Quota' })).toBeTruthy();
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/kit.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // Muted, never squeezed, 8px before the title where the header's other parts are 10px apart.
    expect(css).toContain('.card-h > svg:first-child{flex:none;margin-right:-2px;color:var(--muted)}');
    // Without one the header is as it was.
    rerender(<CardHeader title="Quota" />);
    expect(Array.from(container.firstElementChild!.children).map((el) => el.tagName.toLowerCase())).toEqual(['h2', 'span']);
  });

  it('draws what a card header is given beside its title after the title, before the spacer that sends the rest right', () => {
    const { container, rerender } = render(<CardHeader title="Cases" beside={<span className="muted">Pass and fail on the code checks</span>}><button type="button">All</button></CardHeader>);
    const head = container.firstElementChild!;
    expect(Array.from(head.children).map((el) => el.className || el.tagName.toLowerCase())).toEqual(['h2', 'muted', 'sp', 'button']);
    // The heading's name is the title alone.
    expect(screen.getByRole('heading', { name: 'Cases' })).toBeTruthy();
    // Nothing to draw there (false, as a condition leaves it) is no part, and a header without one is as it was.
    rerender(<CardHeader title="Cases" beside={false}><button type="button">All</button></CardHeader>);
    expect(Array.from(container.firstElementChild!.children).map((el) => el.className || el.tagName.toLowerCase())).toEqual(['h2', 'sp', 'button']);
    rerender(<CardHeader title="Cases"><button type="button">All</button></CardHeader>);
    expect(Array.from(container.firstElementChild!.children).map((el) => el.className || el.tagName.toLowerCase())).toEqual(['h2', 'sp', 'button']);
  });

  it('writes a tab\'s count after its label, and "50+" for a count that is at least that many, read as "50 or more"', () => {
    const tabs = [
      { value: 'runs', label: 'Runs', href: '#/evals', count: 50, atLeast: true },
      { value: 'suites', label: 'Suites', href: '#/suites', count: 1204 },
      { value: 'judges', label: 'Judges', href: '#/judges', count: 0, atLeast: true },
      { value: 'labels', label: 'Labels', href: '#/labels' },
    ];
    const { container } = render(<Tabs value="runs" tabs={tabs} />);
    // The name says what the mark means; the mark itself is not read.
    const runs = screen.getByRole('link', { name: 'Runs 50 or more' });
    expect(runs.querySelector('.n')!.textContent).toBe('50+50 or more');
    expect(runs.querySelector('.n [aria-hidden="true"]')!.textContent).toBe('50+');
    expect(runs.querySelector('.n .sr')!.textContent).toBe('50 or more');
    // An exact count is its number alone, as a caller's own count in the label is.
    const suites = screen.getByRole('link', { name: 'Suites 1,204' });
    expect(suites.innerHTML).toBe('Suites <span class="n">1,204</span>');
    // No count, and a count of nothing, are the label alone.
    expect(screen.getByRole('link', { name: 'Judges' }).innerHTML).toBe('Judges');
    expect(screen.getByRole('link', { name: 'Labels' }).innerHTML).toBe('Labels');
    expect(container.querySelectorAll('.n')).toHaveLength(2);
  });

  it('keeps a button without an address a button', () => {
    const { container } = render(<Button variant="ghost" size="xs" icon="copy">Copy</Button>);
    const button = container.firstElementChild!;
    expect([button.tagName, button.className, button.getAttribute('type'), button.getAttribute('href')]).toEqual(['BUTTON', 'btn gh xs', 'button', null]);
  });

  it('has a red pill, for what is failing', () => {
    render(<><Pill tone="red">guardrail</Pill><Pill>plain</Pill></>);
    expect(screen.getByText('guardrail').className).toBe('pill rd');
    expect(screen.getByText('plain').className).toBe('pill ol');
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

    it('shows the tab again once counts that loaded late have widened the tabs', () => {
      // The row is drawn before its counts are in: the last tab ends at the row's edge. The counts widen every
      // tab, the value is the same, and the tab that is on would be cut at the edge with nothing to say so.
      place();
      let wide = 480;
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('tabs') ? 390 : 0; });
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('tabs') ? wide : 0; });
      const { container, rerender } = render(<Tabs value="export" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      // Export spans 400 to 480 and stops 32px short of the row's right end, clear of the fade.
      expect(row.scrollLeft).toBe(122);
      step = 110; // with its count each tab is 10px wider: Export now spans 440 to 530
      wide = 530;
      const counted = TABS.map((t, i) => ({ ...t, label: <>{t.label} <span>{10 + i}</span></> }));
      rerender(<Tabs value="export" tabs={counted} />);
      expect(row.scrollLeft).toBe(172);
      // A draw that widens nothing leaves the row where a person scrolled it.
      row.scrollLeft = 0;
      rerender(<Tabs value="export" tabs={counted} />);
      expect(row.scrollLeft).toBe(0);
    });

    it('leaves a row alone when the tab that is on already shows', () => {
      place();
      const { container } = render(<Tabs value="access" tabs={TABS} />);
      expect((container.querySelector('.tabs') as HTMLElement).scrollLeft).toBe(0);
    });

    it('keeps the tab that is on clear of the 32px fade at an end of a row that scrolls', () => {
      // A row that scrolls fades out over 32px at an end with more past it (kit.css, [data-more]). The inbox's
      // Dismissed tab ended under that fade, its count all but gone, because a row's padding was still past it.
      place();
      const width = (px: number) => function (this: Element) { return this.classList.contains('tabs') ? px : 0; };
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(width(390));
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(width(480));
      const { container, rerender } = render(<Tabs value="integrations" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      // Integrations spans 300 to 380, inside the row but under its right fade: the row scrolls 22px.
      expect(row.scrollLeft).toBe(22);
      row.scrollLeft = 200;
      rerender(<Tabs value="notifications" tabs={TABS} />);
      // Notifications spans 0 to 80 there, under the left fade: the row scrolls back 32px.
      expect(row.scrollLeft).toBe(168);
    });

    it('brings the tab that is on back into view when a count that loads widens the tabs before it', () => {
      place();
      const width = (px: () => number) => function (this: Element) { return this.classList.contains('tabs') ? px() : 0; };
      let all = 480;
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(width(() => 390));
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(width(() => all));
      const { container, rerender } = render(<Tabs value="export" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      // Export spans 400 to 480: the row scrolls so it ends 32px inside.
      expect(row.scrollLeft).toBe(122);
      step = 114; // the counts are in: Export spans 456 to 550
      all = 550;
      rerender(<Tabs value="export" tabs={TABS.map((t) => ({ ...t, label: `${t.label} 12` }))} />);
      expect(row.scrollLeft).toBe(192);
      // A redraw that widens nothing leaves the row where a person scrolled it.
      row.scrollLeft = 0;
      rerender(<Tabs value="export" tabs={TABS.map((t) => ({ ...t, label: `${t.label} 14` }))} />);
      expect(row.scrollLeft).toBe(0);
    });

    it('fades a cut tab from its own start, so the last one that shows never reads as a word cut short', () => {
      place();
      const width = (px: number) => function (this: Element) { return this.classList.contains('tabs') ? px : 0; };
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(width(350));
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(width(480));
      step = 90; // each tab 70px wide: Export spans 360 to 430
      const { container } = render(<Tabs value="project" tabs={TABS} />);
      const row = container.querySelector('.tabs') as HTMLElement;
      const fade = (end: string) => row.style.getPropertyValue(`--fade-${end}`);
      // The row is 390px wide here, so Export shows 30px: the fade is the 32px it is at least.
      expect(row.getAttribute('data-more')).toBe('end');
      expect([fade('start'), fade('end')]).toEqual(['32px', '32px']);
      row.scrollLeft = 24;
      fireEvent.scroll(row);
      // Export shows 54px, and Project, cut at the other end, 46px: each fades over what it shows.
      expect([fade('start'), fade('end')]).toEqual(['46px', '54px']);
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

  it('draws the crumbs on a line above the bar, each a link, and the page itself last as text', () => {
    const { container } = render(<PageHeader icon="ops" title="support.reply"
      crumbs={[{ label: 'Registry', href: '#/registry' }, { label: 'Operations', href: '#/operations' }]} />);
    const line = container.querySelector('.hdr > nav.hdr-crumbs')!;
    expect(line.getAttribute('aria-label')).toBe('Breadcrumb');
    expect([...line.querySelectorAll('a')].map((a) => [a.className, a.getAttribute('href'), a.textContent])).toEqual([
      ['crumb', '#/registry', 'Registry'],
      ['crumb', '#/operations', 'Operations'],
    ]);
    // On a phone too: no crumb hides, and none turns into a back link.
    expect(line.querySelector('.hide-phone, .only-phone, .back')).toBeNull();
    // The page's own name ends the line as real text, marked as the page a person is on: a screen reader hears
    // "Registry, Operations, support.reply", and the name can be found on the page and copied.
    const here = line.lastElementChild!;
    expect([here.className, here.getAttribute('data-label'), here.getAttribute('aria-current'), here.textContent]).toEqual(['crumb-here', 'support.reply', 'page', 'support.reply']);
    expect(here.hasAttribute('aria-hidden')).toBe(false);
    expect(line.textContent).toBe('Registry/Operations/support.reply');
    expect(container.querySelector('.hdr > .hdr-bar > h1.title')!.textContent).toBe('support.reply');
    expect(screen.getByRole('heading', { name: 'support.reply' })).toBeTruthy();
  });

  it('draws the bar alone for a page with no crumbs under no root: icon, title, tabs, spacer, actions', () => {
    const { container } = render(<PageHeader icon="ops" title="Operations" tabs={<nav className="tabs" />} actions={<button type="button">New</button>} />);
    expect(container.querySelector('.hdr-crumbs')).toBeNull();
    expect(container.querySelector('.hdr-mark')).toBeNull();
    expect([...container.querySelector('.hdr > .hdr-bar')!.children].map((c) => `${c.tagName.toLowerCase()}.${c.getAttribute('class')}`)).toEqual([
      'svg.i s18', 'h1.title', 'nav.tabs', 'span.sp', 'div.acts',
    ]);
  });

  it('draws the title\'s icon on a phone too: nothing hides it there', () => {
    const { container } = render(<PageHeader icon="bot" title="support-bot" actions={<button type="button">More</button>} />);
    const icon = container.querySelector('.hdr-bar > svg')!;
    expect(icon.classList.contains('hide-phone')).toBe(false);
    expect(container.querySelector('.hdr-bar .hide-phone')).toBeNull();
  });

  it('tells the sheet how long the title\'s text is, so a phone\'s bar knows what fits beside it', () => {
    const { container, rerender } = render(<PageHeader title="support-bot" />);
    const h1 = container.querySelector<HTMLElement>('h1.title')!;
    expect(h1.style.getPropertyValue('--title-ch')).toBe('11');
    // A title that is more than text counts the text it draws, and a new title is counted again.
    rerender(<PageHeader title={<><span className="mono">support.reply</span> <Pill>v3</Pill></>} label="support.reply" />);
    expect(h1.style.getPropertyValue('--title-ch')).toBe('16');
  });

  describe("a page header's actions on a phone", () => {
    afterEach(() => {
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
    });
    const onPhone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener: () => {}, removeEventListener: () => {} }));
    type Level = 'full' | 'more' | 'icons';
    // jsdom lays nothing out. The title is 24px high, 10px down. beside names the drawings of the actions (as
    // they are, with More, with the filled button as its icon) that share the title's line; drawn another way
    // they are on a line of their own under it. whole names the drawings that leave the title uncut: all of
    // them unless said.
    const lay = (beside: Level[], whole: Level[] = ['full', 'more', 'icons']) => {
      const level = (el: Element) => (el.closest('.hdr-bar')?.getAttribute('data-acts') ?? 'full') as Level;
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
        if (this.classList.contains('title')) return new DOMRect(44, 10, 90, 24);
        if (this.classList.contains('acts')) return new DOMRect(150, beside.includes(level(this)) ? 6 : 42, 200, 32);
        return new DOMRect(0, 0, 0, 0);
      });
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('title') ? 90 : 0; });
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
        return this.classList.contains('title') && !whole.includes(level(this)) ? 140 : this.classList.contains('title') ? 90 : 0;
      });
    };
    const ACTIONS = (press: () => void = () => {}) => (
      <>
        <Button onClick={press}>New group</Button>
        <Button disabled title="Only an admin imports.">Import</Button>
        <Button variant="primary" icon="plus">New operation</Button>
      </>
    );
    const barOf = (container: HTMLElement) => container.querySelector<HTMLElement>('.hdr-bar')!;

    it('leaves the actions as they are when they fit beside the whole title', () => {
      onPhone();
      lay(['full', 'more', 'icons']);
      const { container } = render(<PageHeader icon="ops" title="Operations" actions={ACTIONS()} />);
      expect(barOf(container).hasAttribute('data-acts')).toBe(false);
      // More is in the page for the next measure, and the sheet draws it only in a folded bar.
      expect(screen.getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['More', 'New group', 'Import', 'New operation']);
    });

    it('folds the plain buttons into More, before the filled one, when the actions would take a line of their own', async () => {
      onPhone();
      lay(['more', 'icons']);
      const press = vi.fn();
      const user = userEvent.setup();
      const { container } = render(<PageHeader icon="ops" title="Operations" actions={ACTIONS(press)} />);
      const bar = barOf(container);
      expect(bar.getAttribute('data-acts')).toBe('more');
      const acts = bar.querySelector<HTMLElement>(':scope > .acts')!;
      expect([...acts.children].map((c) => c.className)).toEqual(['hdr-more', 'btn out', 'btn out', 'btn pri']);
      await user.click(within(acts).getByRole('button', { name: 'More' }));
      // A row a button: its words, and off when the button is, with the button's reason.
      const rows = screen.getAllByRole('menuitem');
      expect(rows.map((r) => [r.getAttribute('aria-disabled'), r.title])).toEqual([[null, ''], ['true', 'Only an admin imports.']]);
      expect(screen.getByRole('menuitem', { name: 'Import' })).toBe(rows[1]);
      // A row presses the button it stands for.
      await user.click(screen.getByRole('menuitem', { name: 'New group' }));
      expect(press).toHaveBeenCalledTimes(1);
      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('draws the filled button as its icon when More alone does not make the room', () => {
      onPhone();
      lay(['icons']);
      const { container, unmount } = render(<PageHeader icon="ops" title="Operations" actions={ACTIONS()} />);
      expect(barOf(container).getAttribute('data-acts')).toBe('icons');
      // It keeps its words for a screen reader: the sheet hides them, the page holds them.
      expect(screen.getByRole('button', { name: 'New operation' })).toBeTruthy();
      unmount();
      // With no plain button to fold, the icon is the one step; a filled button with no icon has none.
      const one = render(<PageHeader icon="model" title="Models" actions={<Button variant="primary" icon="plus">Add a model</Button>} />);
      expect(barOf(one.container).getAttribute('data-acts')).toBe('icons');
      expect(one.container.querySelector('.hdr-more')).toBeNull();
      one.unmount();
      const none = render(<PageHeader icon="model" title="Models" actions={<Button variant="primary">Add a model</Button>} />);
      expect(barOf(none.container).hasAttribute('data-acts')).toBe(false);
    });

    it('keeps the actions whole when no drawing brings them to the title\'s line, and the shortest when the title is still cut', () => {
      onPhone();
      // An id chip and a status fill the line: the actions are under the title however they are drawn.
      lay([]);
      const under = render(<PageHeader icon="ops" title="Operations" idChip="op_7c1e" actions={ACTIONS()} />);
      expect(barOf(under.container).hasAttribute('data-acts')).toBe(false);
      under.unmount();
      vi.restoreAllMocks();
      // A long name is cut beside the actions however they are drawn: the shortest drawing leaves it the most room.
      lay(['full', 'more', 'icons'], []);
      const cut = render(<PageHeader icon="ops" title="support.reply-with-a-long-name" actions={ACTIONS()} />);
      expect(barOf(cut.container).getAttribute('data-acts')).toBe('icons');
    });

    it("folds the plain buttons into the page's own menu when the bar has one: its rows first, then the menu's own", async () => {
      onPhone();
      lay(['more', 'icons']);
      const press = vi.fn();
      const user = userEvent.setup();
      const own = render(<PageHeader icon="bot" title="support-bot"
        actions={<><Button href="#/calls?caller=support-bot">See its calls</Button><Button disabled title="Only an admin renames.">Rename</Button><Button onClick={press}>Duplicate</Button><MoreMenu label="More for agent support-bot" items={[{ key: 'del', label: 'Revoke', danger: true, run: () => {} }]} /><Button variant="primary">Set quota</Button></>} />);
      // Two More buttons side by side would read as one thing twice: the bar draws none of its own, and the
      // page's menu takes the buttons the bar no longer draws.
      const bar = barOf(own.container);
      expect(bar.getAttribute('data-acts')).toBe('more');
      expect(own.container.querySelector('.hdr-more')).toBeNull();
      expect(screen.getAllByRole('button', { name: /^More/ })).toHaveLength(1);
      await user.click(screen.getByRole('button', { name: 'More for agent support-bot' }));
      const rows = screen.getAllByRole('menuitem');
      expect(rows.map((r) => [r.textContent, r.getAttribute('aria-disabled'), r.title])).toEqual([
        ['See its calls', null, ''], ['RenameOnly an admin renames.', 'true', 'Only an admin renames.'], ['Duplicate', null, ''], ['Revoke', null, ''],
      ]);
      // A row presses the button it stands for.
      await user.click(screen.getByRole('menuitem', { name: 'Duplicate' }));
      expect(press).toHaveBeenCalledTimes(1);
      expect(screen.queryByRole('menu')).toBeNull();
      own.unmount();
      vi.restoreAllMocks();
      // While the actions fit beside the title the buttons are drawn, and the menu holds its own rows alone.
      lay(['full', 'more', 'icons']);
      const fits = render(<PageHeader icon="bot" title="support-bot"
        actions={<><Button>Rename</Button><MoreMenu items={[{ key: 'del', label: 'Revoke', run: () => {} }]} /><Button variant="primary">Set quota</Button></>} />);
      expect(barOf(fits.container).hasAttribute('data-acts')).toBe(false);
      await user.click(screen.getByRole('button', { name: 'More' }));
      expect(screen.getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Revoke']);
    });

    it('leaves a button that opens a layer and a wrapped button out of More', () => {
      onPhone();
      lay(['more', 'icons']);
      const { container } = render(<PageHeader icon="ops" title="Operations"
        actions={<><Button aria-haspopup="dialog">Views</Button><span className="pop-wrap"><Button>Columns</Button></span><Button>New group</Button><Button variant="primary">New operation</Button></>} />);
      expect(barOf(container).getAttribute('data-acts')).toBe('more');
      fireEvent.click(within(container.querySelector<HTMLElement>('.hdr-more')!).getByRole('button', { name: 'More' }));
      expect(screen.getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['New group']);
    });

    it('never hides a plain button that no menu holds: beside a menu that is not the kit\'s, nothing folds and the filled button is not drawn as its icon', () => {
      onPhone();
      // Only the drawing with the filled button as its icon would fit: that drawing hides every plain button. A
      // menu the page drew by hand cannot take their rows, and the bar draws no More beside it.
      lay(['icons']);
      const hand = <div className="more"><button type="button" aria-haspopup="menu" aria-label="More">…</button></div>;
      const own = render(<PageHeader icon="ops" title="support.reply" actions={<><Button>Rename</Button>{hand}<Button variant="primary" icon="plus">New version</Button></>} />);
      expect(barOf(own.container).hasAttribute('data-acts')).toBe(false);
      expect(own.container.querySelector('.hdr-more')).toBeNull();
      own.unmount();
      // The kit's menu holds the button's row, so the bar may fold all the way: the button is in the menu.
      const menu = <MoreMenu items={[{ key: 'del', label: 'Delete', run: () => {} }]} />;
      const held = render(<PageHeader icon="ops" title="support.reply" actions={<><Button>Rename</Button>{menu}<Button variant="primary" icon="plus">New version</Button></>} />);
      expect(barOf(held.container).getAttribute('data-acts')).toBe('icons');
      fireEvent.click(screen.getByRole('button', { name: 'More' }));
      expect(screen.getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Rename', 'Delete']);
      held.unmount();
      // With no plain button beside the menu nothing would vanish, so the icon is still the step.
      const bare = render(<PageHeader icon="ops" title="support.reply" actions={<>{menu}<Button variant="primary" icon="plus">New version</Button></>} />);
      expect(barOf(bare.container).getAttribute('data-acts')).toBe('icons');
    });

    it("keeps its folded buttons out of the menu of a sheet opened from the bar, however often the bar is drawn", async () => {
      onPhone();
      lay(['more', 'icons']);
      const press = vi.fn();
      const user = userEvent.setup();
      // A page's editor is drawn where its button is, in the bar's actions (a sheet has no portal), and has a
      // More of its own. It is no menu of the bar: the bar keeps its More, and the sheet's lists its own rows.
      const page = (open: boolean) => (
        <PageHeader icon="scale" title="helpful" actions={(
          <>
            <Button>Edit</Button>
            {open && (
              <div className="host">
                <Sheet title="Judge helpful" onClose={() => {}} more={<MoreMenu items={[{ key: 'copy', label: 'Copy as JSON', run: () => {} }]} />}>
                  <input aria-label="Name" />
                </Sheet>
              </div>
            )}
            <Button onClick={press}>Calibrate</Button>
            <Button variant="primary">Label 11 more</Button>
          </>
        )} />
      );
      const { container, rerender } = render(page(false));
      expect(barOf(container).getAttribute('data-acts')).toBe('more');
      rerender(page(true));
      // The page reads itself again while the sheet is open, and the bar is drawn again.
      rerender(page(true));
      const sheet = screen.getByRole('dialog', { name: 'Judge helpful' });
      await user.click(within(sheet).getByRole('button', { name: 'More' }));
      expect(within(sheet).getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Copy as JSON']);
      expect(press).not.toHaveBeenCalled();
      const bar = barOf(container);
      expect(bar.getAttribute('data-acts')).toBe('more');
      const own = bar.querySelector<HTMLElement>(':scope > .acts > .hdr-more')!;
      expect(own).toBeTruthy();
      await user.click(within(own).getByRole('button', { name: 'More' }));
      expect(within(own).getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Edit', 'Calibrate']);
    });

    it("counts only a menu straight in the actions as the bar's: one inside a popover there is the popover's", async () => {
      onPhone();
      lay(['more', 'icons']);
      const user = userEvent.setup();
      const { container } = render(<PageHeader icon="ops" title="Operations" actions={(
        <>
          <Button>New group</Button>
          <Popover label="Views" role="dialog" open onOpenChange={() => {}} button={(b) => <Button {...b}>Views</Button>}>
            {() => <MoreMenu label="More for the view" items={[{ key: 'del', label: 'Delete the view', run: () => {} }]} />}
          </Popover>
          <Button variant="primary" icon="plus">New operation</Button>
        </>
      )} />);
      const bar = barOf(container);
      expect(bar.getAttribute('data-acts')).toBe('more');
      await user.click(screen.getByRole('button', { name: 'More for the view' }));
      expect(screen.getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Delete the view']);
      const own = bar.querySelector<HTMLElement>(':scope > .acts > .hdr-more')!;
      await user.click(within(own).getByRole('button', { name: 'More' }));
      expect(within(own).getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['New group']);
    });

    it('measures nothing on a wide screen', () => {
      lay([]);
      const { container } = render(<PageHeader icon="ops" title="Operations" actions={ACTIONS()} />);
      expect(barOf(container).hasAttribute('data-acts')).toBe(false);
      expect(container.querySelector('.hdr-more')).toBeNull();
      expect([...barOf(container).querySelector('.acts')!.children].map((c) => c.className)).toEqual(['btn out', 'btn out', 'btn pri']);
    });
  });

  describe("a page header's status, its title and its crumbs on a phone", () => {
    afterEach(() => {
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
    });
    const onPhone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener: () => {}, removeEventListener: () => {} }));
    // How the bar is marked while it is read: how its actions fold, whether the status still has its word, and
    // whether the title gave up its half of the bar.
    interface Marks { acts: string; word: boolean; tight: boolean }
    // jsdom lays nothing out. The title is 24px high, 10px down. under says, for a bar as it is marked, which of
    // its parts are on a line under the title (the actions, the status, the id chip) and whether the title is cut.
    // acts 'third' puts the actions on a third line, under the one an id chip or a status wrapped to.
    const lay = (under: (m: Marks) => { acts?: boolean | 'third'; status?: boolean; id?: boolean; cut?: boolean }) => {
      const at = (el: Element) => {
        const bar = el.closest('.hdr-bar');
        return under({ acts: bar?.getAttribute('data-acts') ?? 'full', word: bar?.getAttribute('data-word') !== 'off', tight: bar?.getAttribute('data-title') === 'tight' });
      };
      const status = (el: Element) => el.parentElement?.classList.contains('hdr-bar') && !el.matches('svg, .title, .idchip, .tabs, .sp, .acts');
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
        if (this.classList.contains('title')) return new DOMRect(44, 10, 90, 24);
        if (this.classList.contains('acts')) return new DOMRect(250, at(this).acts === 'third' ? 82 : at(this).acts ? 42 : 6, 100, 32);
        if (this.classList.contains('idchip')) return new DOMRect(140, at(this).id ? 47 : 11, 60, 22);
        if (status(this)) return new DOMRect(140, at(this).status ? 48 : 12, 60, 20);
        return new DOMRect(0, 0, 0, 0);
      });
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('title') ? 90 : 0; });
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
        return this.classList.contains('title') ? (at(this).cut ? 140 : 90) : 0;
      });
    };
    const barOf = (container: HTMLElement) => container.querySelector<HTMLElement>('.hdr-bar')!;
    const marksOf = (container: HTMLElement) => ['data-acts', 'data-word', 'data-title'].map((a) => barOf(container).getAttribute(a));

    it('keeps the word of a status that fits on the title\'s line', () => {
      onPhone();
      lay(() => ({}));
      const { container } = render(<PageHeader icon="graph" title="large" status={<StatusMark tone="warn" word="Stale" />} />);
      expect(marksOf(container)).toEqual([null, null, null]);
      const mark = container.querySelector<HTMLElement>('.hdr-bar > .si-w')!;
      expect([mark.textContent, mark.getAttribute('title'), mark.getAttribute('role'), mark.getAttribute('aria-label')]).toEqual(['Stale', null, null, null]);
    });

    it('draws a status that does not fit there as its icon, named by its word, and gives the word back when it fits', () => {
      onPhone();
      // With its word the status is under the title; without it, beside.
      lay((m) => ({ status: m.word }));
      const { container, rerender } = render(<PageHeader icon="graph" title="large" status={<StatusMark tone="warn" word="Stale" />} />);
      expect(marksOf(container)).toEqual([null, 'off', null]);
      const mark = screen.getByRole('img', { name: 'Stale' });
      // The word stays in the page, which the sheet does not draw: the icon's tooltip says it.
      expect([mark.className, mark.textContent, mark.title]).toEqual(['si-w', 'Stale', 'Stale']);
      vi.restoreAllMocks();
      lay(() => ({}));
      rerender(<PageHeader icon="graph" title="large-1" status={<StatusMark tone="warn" word="Stale" />} />);
      expect(marksOf(container)).toEqual([null, null, null]);
      expect([mark.getAttribute('title'), mark.getAttribute('role'), mark.getAttribute('aria-label')]).toEqual([null, null, null]);
    });

    it('drops the word when the title is cut beside it, and keeps a tooltip the page gave after the word', () => {
      onPhone();
      lay((m) => ({ cut: m.word }));
      const { container, rerender } = render(
        <PageHeader icon="budget" title="fake-a-monthly" status={<span className="badges"><StatusMark value="failed" word title="Spend is past the limit." /><Chip>Hard</Chip></span>} />,
      );
      expect(marksOf(container)).toEqual([null, 'off', null]);
      const mark = screen.getByRole('img', { name: 'Failed' });
      expect(mark.title).toBe('Failed: Spend is past the limit.');
      // A tooltip that already says the word is left as the page wrote it, and the page's own comes back with the word.
      rerender(<PageHeader icon="budget" title="fake-a-monthly" status={<span className="badges"><StatusMark value="failed" word title="Failed an hour ago" /><Chip>Hard</Chip></span>} />);
      expect(mark.title).toBe('Failed an hour ago');
      vi.restoreAllMocks();
      lay(() => ({}));
      rerender(<PageHeader icon="budget" title="fake-a" status={<span className="badges"><StatusMark value="failed" word title="Failed an hour ago" /><Chip>Hard</Chip></span>} />);
      expect(marksOf(container)).toEqual([null, null, null]);
      expect([mark.title, mark.getAttribute('role'), mark.getAttribute('aria-label')]).toEqual(['Failed an hour ago', null, null]);
    });

    it('reads a dot with its text, and an icon with its word beside it, as a status that has a word to drop', () => {
      onPhone();
      lay((m) => ({ status: m.word }));
      const dot = render(<PageHeader title="support.reply" status={<Status tone="ok">Active</Status>} />);
      expect(marksOf(dot.container)).toEqual([null, 'off', null]);
      expect(screen.getByRole('img', { name: 'Active' }).title).toBe('Active');
      dot.unmount();
      // The icon carries the name already: nothing of it is changed.
      const pair = render(<PageHeader title="large" status={<span><StatusIcon tone="ok" label="Following" /><span aria-hidden="true">Following</span></span>} />);
      expect(marksOf(pair.container)).toEqual([null, 'off', null]);
      expect(screen.getByRole('img', { name: 'Following' }).className).toBe('si');
      pair.unmount();
      // A pill has no icon to be drawn as: it is left whole, on whichever line it lands.
      const pill = render(<PageHeader title="support.reply" status={<Pill tone="green">active</Pill>} />);
      expect(marksOf(pill.container)).toEqual([null, null, null]);
    });

    it('folds the plain buttons into More before a status loses its word, and the word before the filled button its words', () => {
      onPhone();
      const actions = <><Button>Rename</Button><Button variant="primary" icon="play">Run</Button></>;
      const status = <StatusMark tone="warn" word="Stale" />;
      lay((m) => ({ acts: m.acts === 'full' }));
      const more = render(<PageHeader title="support.reply" status={status} actions={actions} />);
      expect(marksOf(more.container)).toEqual(['more', null, null]);
      more.unmount();
      vi.restoreAllMocks();
      lay((m) => ({ acts: m.word }));
      const word = render(<PageHeader title="support.reply" status={status} actions={actions} />);
      expect(marksOf(word.container)).toEqual(['more', 'off', null]);
      word.unmount();
      vi.restoreAllMocks();
      lay((m) => ({ acts: m.acts !== 'icons' }));
      const icons = render(<PageHeader title="support.reply" status={status} actions={actions} />);
      expect(marksOf(icons.container)).toEqual(['icons', 'off', null]);
    });

    it('gives a title its line cuts a second line before the ellipsis, and none to a title a fold makes room for', () => {
      onPhone();
      // A budget's page with no button: the name alone is longer than the bar.
      lay(() => ({ cut: true }));
      const alone = render(<PageHeader icon="budget" title="quota.tenant.tenant-a" />);
      expect(barOf(alone.container).getAttribute('data-lines')).toBe('2');
      alone.unmount();
      // With a button that has nothing to fold into and no icon to be drawn as, the title is cut at the bar's
      // one step: it wraps, and the button stays as written.
      const one = render(<PageHeader icon="budget" title="quota.tenant.tenant-a" actions={<Button variant="primary">Edit</Button>} />);
      expect([...marksOf(one.container), barOf(one.container).getAttribute('data-lines')]).toEqual([null, null, null, '2']);
      one.unmount();
      vi.restoreAllMocks();
      // Folding the plain buttons into More leaves the title its room: the fold comes first, and the title is one line.
      lay((m) => ({ cut: m.acts === 'full' }));
      const folded = render(<PageHeader icon="budget" title="quota.tenant.tenant-a" actions={<><Button>Rename</Button><Button variant="primary">Edit</Button></>} />);
      expect([...marksOf(folded.container), barOf(folded.container).getAttribute('data-lines')]).toEqual(['more', null, null, null]);
      folded.unmount();
      vi.restoreAllMocks();
      // A title that fits is as it was, and a wide screen marks nothing.
      lay(() => ({}));
      const fits = render(<PageHeader icon="budget" title="watch" actions={<Button variant="primary">Edit</Button>} />);
      expect(barOf(fits.container).hasAttribute('data-lines')).toBe(false);
    });

    it('reads the steps with the title on one line, also while it is drawn on two', () => {
      onPhone();
      // A wrapped title is never wider than its box: read as drawn, the bar would say it fits, take the second
      // line away, find it cut again, and so on. The mark is off for the reading and back after it.
      const seen: (string | null)[] = [];
      lay(() => ({ cut: true }));
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
        if (this.classList.contains('title')) seen.push(this.closest('.hdr-bar')!.getAttribute('data-lines'));
        return this.classList.contains('title') ? 140 : 0;
      });
      const { container, rerender } = render(<PageHeader icon="budget" title="quota.tenant.tenant-a" actions={<Button variant="primary">Edit</Button>} />);
      expect(barOf(container).getAttribute('data-lines')).toBe('2');
      seen.length = 0;
      rerender(<PageHeader icon="budget" title="quota.tenant.tenant-b" actions={<Button variant="primary">Edit</Button>} />);
      expect(seen.length).toBeGreaterThan(0);
      expect(seen.every((s) => s === null)).toBe(true);
      expect(barOf(container).getAttribute('data-lines')).toBe('2');
    });

    it('never leaves one button alone on a line under a long title: the title gives way to keep it on its line', () => {
      onPhone();
      // A budget's page: a long name, its state and its kind, and Edit, which has neither a plain button to fold
      // nor an icon to be drawn as. Only a title that gives up its half of the bar brings Edit beside it.
      const status = <span className="badges"><StatusMark value="failed" word /><Chip>Hard</Chip></span>;
      lay((m) => ({ acts: !m.tight, cut: m.tight }));
      const { container, unmount } = render(<PageHeader icon="budget" title="fake-a-monthly-with-a-long-name" status={status} actions={<Button variant="primary">Edit</Button>} />);
      expect(marksOf(container)).toEqual([null, 'off', 'tight']);
      unmount();
      vi.restoreAllMocks();
      // A title a little longer: with its word the status wraps too and shares Edit's line, without it Edit is
      // alone there again. The title gives way all the same, rather than leave the bar on two lines.
      lay((m) => (m.tight ? { cut: true } : { acts: true, status: m.word }));
      const longer = render(<PageHeader icon="budget" title="fake-a-monthly-with-a-longer-name" status={status} actions={<Button variant="primary">Edit</Button>} />);
      expect(marksOf(longer.container)).toEqual([null, 'off', 'tight']);
      longer.unmount();
      vi.restoreAllMocks();
      // With an id chip or a status on the actions' line they are not alone there: the bar stays as it wrapped.
      lay(() => ({ acts: true, id: true }));
      const shared = render(<PageHeader icon="eval" title="Nightly answers" idChip="run_8f3a61c2" actions={<><Button>Compare</Button><Button variant="primary">Run again</Button></>} />);
      expect(marksOf(shared.container)).toEqual([null, null, null]);
      shared.unmount();
      vi.restoreAllMocks();
      // Under a line the id chip wrapped to, a fold that brings them up to the chip's line is taken.
      lay((m) => ({ acts: m.acts === 'full' ? 'third' : true, id: true }));
      const third = render(<PageHeader icon="eval" title="Nightly answers" idChip="run_8f3a61c2" actions={<><Button>Compare</Button><Button variant="primary">Run again</Button></>} />);
      expect(marksOf(third.container)).toEqual(['more', null, null]);
      third.unmount();
      vi.restoreAllMocks();
      // And when not even that brings them up, they keep their line, whole.
      lay(() => ({ acts: true }));
      const never = render(<PageHeader icon="budget" title="fake-a-monthly" status={status} actions={<Button variant="primary">Edit</Button>} />);
      expect(marksOf(never.container)).toEqual([null, null, null]);
      never.unmount();
      vi.restoreAllMocks();
      // The title gives way for one button, not for a row of them: three controls keep their line under a whole
      // title, and so do two that More could not make one.
      lay((m) => ({ acts: !m.tight, cut: m.tight }));
      const row = render(<PageHeader icon="ops" title="support.reply"
        actions={<><Button aria-haspopup="dialog">See its calls</Button><MoreMenu items={[{ key: 'del', label: 'Delete', run: () => {} }]} /><Button variant="primary">Edit</Button></>} />);
      expect(marksOf(row.container)).toEqual([null, null, null]);
      row.unmount();
      // One button after More took the plain ones is still two controls.
      const two = render(<PageHeader icon="ops" title="support.reply" actions={<><Button>Rename</Button><Button>Duplicate</Button><Button variant="primary">Edit</Button></>} />);
      expect(marksOf(two.container)).toEqual([null, null, null]);
      two.unmount();
      // A bar whose every button went into More has that one control left.
      const more = render(<PageHeader icon="ops" title="support.reply-with-a-long-name" actions={<><Button>Rename</Button><Button>Duplicate</Button></>} />);
      expect(marksOf(more.container)).toEqual(['more', null, 'tight']);
    });

    const ROOTED = { project: { label: 'demo', href: '#/' }, root: { label: 'Registry', href: '#/operations' }, end: <button type="button" className="hdr-search">Search</button> };
    const lineOf = (container: HTMLElement) => [...container.querySelector('.hdr-crumbs')!.children].map((c) => `${c.className} ${c.matches('.sep') ? '' : c.textContent}`.trim());

    it('folds the crumbs before the last two parts of a long line into one control that opens them as links', async () => {
      onPhone();
      const user = userEvent.setup();
      const { container } = render(
        <HeaderRoot.Provider value={ROOTED}>
          <PageHeader icon="ops" title="support.reply" crumbs={[{ label: 'Operations', href: '#/operations' }, { label: 'Groups', href: '#/operations/groups' }]} />
        </HeaderRoot.Provider>,
      );
      // The last link and the page's own name are whole; the project, the root and the first crumb are behind "…".
      expect(lineOf(container)).toEqual(['pop-wrap crumb-fold', 'sep', 'crumb Groups', 'sep', 'crumb-here support.reply', 'hdr-search Search']);
      const fold = screen.getByRole('button', { name: 'Earlier pages' });
      expect([fold.title, fold.getAttribute('aria-haspopup'), fold.getAttribute('aria-expanded')]).toEqual(['Earlier pages', 'menu', 'false']);
      // By keyboard: Enter opens it with the focus on its first link, the arrows move, Escape gives the focus back.
      fold.focus();
      await user.keyboard('{Enter}');
      const menu = screen.getByRole('menu', { name: 'Earlier pages' });
      const rows = within(menu).getAllByRole('menuitem');
      expect(rows.map((a) => [a.tagName, a.textContent, a.getAttribute('href')])).toEqual([['A', 'demo', '#/'], ['A', 'Registry', '#/operations'], ['A', 'Operations', '#/operations']]);
      expect(document.activeElement).toBe(rows[0]);
      await user.keyboard('{ArrowDown}');
      expect(document.activeElement).toBe(rows[1]);
      await user.keyboard('{Escape}');
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(fold);
      // A link that is opened closes the menu.
      await user.click(fold);
      fireEvent.click(screen.getByRole('menuitem', { name: 'Registry' }));
      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('folds nothing in a line of three parts or fewer, nor on a wide screen', () => {
      onPhone();
      const three = render(
        <HeaderRoot.Provider value={ROOTED}><PageHeader title="Operations" label="Operations" crumbs={[]} /></HeaderRoot.Provider>,
      );
      expect(lineOf(three.container)).toEqual(['crumb-root demo', 'sep', 'crumb-root Registry', 'sep', 'crumb-here Operations', 'hdr-search Search']);
      three.unmount();
      // A page with no name yet counts its links alone: of four, the last two stay.
      const unnamed = render(
        <HeaderRoot.Provider value={ROOTED}>
          <PageHeader title="" crumbs={[{ label: 'Operations', href: '#/operations' }, { label: 'Groups', href: '#/operations/groups' }]} />
        </HeaderRoot.Provider>,
      );
      expect(lineOf(unnamed.container)).toEqual(['pop-wrap crumb-fold', 'sep', 'crumb Operations', 'sep', 'crumb Groups', 'hdr-search Search']);
      unnamed.unmount();
      vi.unstubAllGlobals();
      const wide = render(
        <HeaderRoot.Provider value={ROOTED}>
          <PageHeader title="support.reply" crumbs={[{ label: 'Operations', href: '#/operations' }, { label: 'Groups', href: '#/operations/groups' }]} />
        </HeaderRoot.Provider>,
      );
      expect(lineOf(wide.container)).toEqual(['crumb-root demo', 'sep', 'crumb-root Registry', 'sep', 'crumb Operations', 'sep', 'crumb Groups', 'sep', 'crumb-here support.reply', 'hdr-search Search']);
    });
  });

  it('tells the shell a name of its own for the list of viewed pages, apart from the name that ends the crumb line', () => {
    history.replaceState(null, '', '/#/prompts/support.reply/edit');
    const viewed = vi.fn();
    const { container } = render(
      <HeaderRoot.Provider value={{ viewed }}>
        <PageHeader title="Edit support.reply" label="Edit" viewedAs="Edit support.reply"
          crumbs={[{ label: 'Prompts', href: '#/prompts' }, { label: 'support.reply', href: '#/prompts/support.reply' }]} />
      </HeaderRoot.Provider>,
    );
    expect(container.querySelector('.crumb-here')!.textContent).toBe('Edit');
    expect(viewed.mock.calls).toEqual([[{ href: '#/prompts/support.reply/edit', label: 'Edit support.reply' }]]);
    history.replaceState(null, '', '/');
  });

  it("draws the shell's root first, unless the page's first crumb or its own title already names it", () => {
    const root = { label: 'Registry', href: '#/operations' };
    const links = (ui: ReactNode) => {
      const { container, unmount } = render(<HeaderRoot.Provider value={{ root }}>{ui}</HeaderRoot.Provider>);
      const found = [...container.querySelectorAll('.hdr-crumbs a')].map((a) => `${a.className} ${a.textContent} ${a.getAttribute('href')}`);
      const here = container.querySelector('.crumb-here')?.getAttribute('data-label');
      unmount();
      return [found, here];
    };
    expect(links(<PageHeader title="large-1" crumbs={[{ label: 'Models', href: '#/models' }]} />))
      .toEqual([['crumb-root Registry #/operations', 'crumb Models #/models'], 'large-1']);
    expect(links(<PageHeader title="support.reply" crumbs={[{ label: 'Registry', href: '#/registry' }]} />))
      .toEqual([['crumb Registry #/registry'], 'support.reply']);
    expect(links(<PageHeader title="Models" />)).toEqual([['crumb-root Registry #/operations'], 'Models']);
    // The root's own page has nothing above it to show.
    expect(links(<PageHeader title="Registry" />)).toEqual([[], undefined]);
  });

  it('tells the shell which page was opened: only a page with crumbs, by the text of its title', () => {
    history.replaceState(null, '', '/#/models/large-1');
    const viewed = vi.fn();
    const { container, rerender } = render(
      <HeaderRoot.Provider value={{ viewed }}>
        <PageHeader title={<span className="mono">large-1</span>} crumbs={[{ label: 'Models', href: '#/models' }]} />
      </HeaderRoot.Provider>,
    );
    expect(viewed.mock.calls).toEqual([[{ href: '#/models/large-1', label: 'large-1' }]]);
    expect(container.querySelector('.crumb-here')!.getAttribute('data-label')).toBe('large-1');
    rerender(<HeaderRoot.Provider value={{ viewed }}><PageHeader title="Models" /></HeaderRoot.Provider>);
    expect(viewed).toHaveBeenCalledTimes(1);
    history.replaceState(null, '', '/');
  });

  it('shows an id chip that copies the id, then a status, after the title', async () => {
    const user = userEvent.setup();
    const { container } = render(<PageHeader title="Nightly batch" idChip="batch_7c1e" status={<span className="pill gr">Done</span>} />);
    const chip = screen.getByRole('button', { name: 'Copy the id batch_7c1e' });
    // The header's chip is the kit's, held to a width: its class says so, and a short id is still whole.
    expect([chip.className, chip.textContent, chip.getAttribute('type')]).toEqual(['idchip mid', 'batch_7c1e', 'button']);
    expect(chip.previousElementSibling).toBe(container.querySelector('h1.title'));
    expect(chip.nextElementSibling!.textContent).toBe('Done');
    await user.click(chip);
    expect(await navigator.clipboard.readText()).toBe('batch_7c1e');
    expect(await screen.findByRole('button', { name: 'Copied batch_7c1e' })).toBe(chip);
  });

  it('draws a line of facts under the bar when it has them, and no line without', () => {
    const { container, rerender } = render(
      <PageHeader title="invoke_agent support-bot" idChip="tr_8f3a61c2" tabs={<span className="tabs" />}
        facts={<><Chip icon="clock">3.7 s</Chip><Chip>6 steps</Chip></>} />,
    );
    const facts = container.querySelector('.hdr > .hdr-facts')!;
    expect(facts.previousElementSibling).toBe(container.querySelector('.hdr-bar'));
    expect([...facts.children].map((c) => `${c.className}: ${c.textContent}`)).toEqual(['chip: 3.7 s', 'chip: 6 steps']);
    // The facts are no part of the page's name.
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('invoke_agent support-bot');
    rerender(<PageHeader title="invoke_agent support-bot" />);
    expect(container.querySelector('.hdr-facts')).toBeNull();
    rerender(<PageHeader title="invoke_agent support-bot" facts={false} />);
    expect(container.querySelector('.hdr-facts')).toBeNull();
  });

  it('names what an id chip copies, and runs the caller\'s click too', async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    render(<IdChip value="key_4c1e" label="key id" onClick={onClick} className="mine" />);
    const chip = screen.getByRole('button', { name: 'Copy the key id key_4c1e' });
    expect([chip.className, chip.title]).toEqual(['idchip mine', 'Copy the key id']);
    await user.click(chip);
    expect(onClick).toHaveBeenCalledTimes(1);
    expect(await navigator.clipboard.readText()).toBe('key_4c1e');
  });

  it('names the page by its label when the title holds more than the name, in the crumb line and for the shell', () => {
    history.replaceState(null, '', '/#/evals/runs/run-q3');
    const viewed = vi.fn();
    const title = <><span className="mono">support-quality</span><span className="mono">run-q3</span></>;
    const { container, rerender } = render(
      <HeaderRoot.Provider value={{ viewed }}>
        <PageHeader title={title} label="run-q3" crumbs={[{ label: 'Evals', href: '#/evals' }]} />
      </HeaderRoot.Provider>,
    );
    expect(container.querySelector('.crumb-here')!.getAttribute('data-label')).toBe('run-q3');
    expect(viewed.mock.calls).toEqual([[{ href: '#/evals/runs/run-q3', label: 'run-q3' }]]);
    // The title is drawn whole all the same.
    expect(container.querySelector('h1.title')!.textContent).toBe('support-qualityrun-q3');
    // A label outranks a text title too, and the root is compared with it.
    rerender(
      <HeaderRoot.Provider value={{ viewed, root: { label: 'Evals', href: '#/evals' } }}>
        <PageHeader title="All of the evals" label="Evals" />
      </HeaderRoot.Provider>,
    );
    expect(container.querySelector('.hdr-crumbs')).toBeNull();
    history.replaceState(null, '', '/');
  });

  it('draws two crumbs that open the same address without a React key warning', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      const { container } = render(<PageHeader title="Nightly answers"
        crumbs={[{ label: 'Evals', href: '#/kit/rows' }, { label: 'Runs', href: '#/kit/rows' }]} />);
      expect([...container.querySelectorAll('.hdr-crumbs a')].map((a) => a.textContent)).toEqual(['Evals', 'Runs']);
      expect(error).not.toHaveBeenCalled();
    } finally {
      error.mockRestore();
    }
  });

  it('ends the crumb line at its last link, with no dangling slash, while the page has no name', () => {
    const line = (ui: ReactNode) => {
      const { container, unmount } = render(ui);
      const found = [...container.querySelector('.hdr-crumbs')!.children].map((c) => c.className);
      unmount();
      return found;
    };
    expect(line(<PageHeader title="" crumbs={[{ label: 'Models', href: '#/models' }]} />)).toEqual(['crumb']);
    expect(line(<PageHeader title={<span />} crumbs={[{ label: 'Registry', href: '#/registry' }, { label: 'Models', href: '#/models' }]} />))
      .toEqual(['crumb', 'sep', 'crumb']);
    expect(line(<HeaderRoot.Provider value={{ root: { label: 'demo', href: '#/' } }}><PageHeader title="" /></HeaderRoot.Provider>))
      .toEqual(['crumb-root']);
    expect(line(<PageHeader title="large-1" crumbs={[{ label: 'Models', href: '#/models' }]} />)).toEqual(['crumb', 'sep', 'crumb-here']);
  });

  it('keeps the id of an id chip in a part of its own, so a long one is cut and the copy icon stays', () => {
    render(<IdChip value="tr_8f3a61c2" />);
    const chip = screen.getByRole('button', { name: 'Copy the id tr_8f3a61c2' });
    expect([...chip.children].map((c) => `${c.tagName.toLowerCase()}.${c.getAttribute('class')}`)).toEqual(['span.idchip-v', 'svg.i s12']);
    expect(chip.firstElementChild!.textContent).toBe('tr_8f3a61c2');
  });

  it('shortens a long id in its middle when it is given a width: the start and the last four stay, and a press copies all of it', async () => {
    const user = userEvent.setup();
    const id = '0af7651916cd43dd8448eb211c80319c';
    const { rerender } = render(<IdChip value={id} label="trace id" maxWidth={168} />);
    // Its name holds all of it, whatever is drawn.
    const chip = screen.getByRole('button', { name: `Copy the trace id ${id}` });
    expect(chip.className).toBe('idchip mid');
    expect(chip.style.getPropertyValue('--id-max')).toBe('168px');
    // The id is still one text in the page, in two parts: the start gives way with an ellipsis, the end keeps its width.
    const shown = chip.firstElementChild as HTMLElement;
    expect(shown.className).toBe('idchip-v');
    expect([...shown.children].map((c) => `${c.className}: ${c.textContent}`)).toEqual(['idchip-a: 0af7651916cd43dd8448eb211c80', 'idchip-z: 319c']);
    expect(shown.textContent).toBe(id);
    // All of it on hover, where the drawn id is cut.
    expect(shown.title).toBe(id);
    await user.click(chip);
    expect(await navigator.clipboard.readText()).toBe(id);
    expect(await screen.findByRole('button', { name: `Copied ${id}` })).toBe(chip);
    // A 36-character id, and a width in a CSS length.
    const uuid = '3f2b8c1e-9a47-4d0b-b6e2-51c7a0d9e4f8';
    rerender(<IdChip value={uuid} maxWidth="12rem" style={{ marginLeft: 4 }} />);
    expect(chip.style.getPropertyValue('--id-max')).toBe('12rem');
    expect(chip.style.marginLeft).toBe('4px');
    expect([...chip.firstElementChild!.children].map((c) => c.textContent)).toEqual(['3f2b8c1e-9a47-4d0b-b6e2-51c7a0d9', 'e4f8']);
    // An id of a few characters has no middle to give: it is one text, held to the width like any other.
    rerender(<IdChip value="k_4c1e" maxWidth={168} />);
    expect(chip.className).toBe('idchip mid');
    expect(chip.firstElementChild!.children).toHaveLength(0);
    expect(chip.firstElementChild!.textContent).toBe('k_4c1e');
    // Without a width nothing changes: no class, no variable, one text.
    rerender(<IdChip value={id} />);
    expect([chip.className, chip.style.getPropertyValue('--id-max'), chip.firstElementChild!.children.length, chip.firstElementChild!.getAttribute('title')]).toEqual(['idchip', '', 0, null]);
  });

  it('shows a short form of an id when given one: a press copies the whole id, and its name and its tooltip say the whole', async () => {
    const user = userEvent.setup();
    const id = 'batch_0194a3c05e1d7a008000000000000042';
    const { rerender } = render(<IdChip value={id} label="job id" short="batch_…0042" />);
    const chip = screen.getByRole('button', { name: `Copy the job id ${id}` });
    // The short form is the one text drawn, with no part of the id beside it.
    const shown = chip.firstElementChild as HTMLElement;
    expect([shown.className, shown.textContent, shown.children.length]).toEqual(['idchip-v', 'batch_…0042', 0]);
    expect(chip.textContent).toBe('batch_…0042');
    // The whole id on hover, on the chip and on its text.
    expect([chip.title, shown.title]).toEqual([`Copy the job id ${id}`, id]);
    await user.click(chip);
    expect(await navigator.clipboard.readText()).toBe(id);
    // The copy is said as for any id chip, and the short form stays drawn.
    expect(await screen.findByRole('button', { name: `Copied ${id}` })).toBe(chip);
    expect([chip.title, shown.textContent]).toEqual(['Copied', 'batch_…0042']);
    // A width holds the short form as it holds an id, and does not cut it in two.
    rerender(<IdChip value={id} label="job id" short="batch_…0042" maxWidth={120} />);
    expect([chip.className, chip.style.getPropertyValue('--id-max'), shown.children.length, shown.textContent]).toEqual(['idchip mid', '120px', 0, 'batch_…0042']);
    // Without a short form the chip is as it was: the id drawn, and a tooltip that names what a press copies.
    rerender(<IdChip value={id} label="job id" />);
    expect([shown.textContent, shown.getAttribute('title')]).toEqual([id, null]);
  });

  it('holds a page header\'s id chip to 168px, so a 32 or 36 character id does not push the bar to wrap', () => {
    const id = '0af7651916cd43dd8448eb211c80319c';
    render(<PageHeader title="invoke_agent support-bot" idChip={id} />);
    const chip = screen.getByRole('button', { name: `Copy the id ${id}` });
    expect(chip.className).toBe('idchip mid');
    expect(chip.style.getPropertyValue('--id-max')).toBe('168px');
    expect([...chip.firstElementChild!.children].map((c) => c.textContent)).toEqual([id.slice(0, -4), '319c']);
    expect(chip.parentElement!.className).toBe('hdr-bar');
  });

  describe('an id chip', () => {
    const clipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const setClipboard = (value: unknown) => Object.defineProperty(navigator, 'clipboard', { value, configurable: true });
    const exec = (document as { execCommand?: unknown }).execCommand;
    afterEach(() => {
      vi.useRealTimers();
      if (clipboard) Object.defineProperty(navigator, 'clipboard', clipboard);
      else delete (navigator as { clipboard?: unknown }).clipboard;
      (document as { execCommand?: unknown }).execCommand = exec;
    });

    it('says Copied in its tooltip as well as in its name, for 1.5 seconds', async () => {
      vi.useFakeTimers();
      setClipboard({ writeText: vi.fn(() => Promise.resolve()) });
      render(<IdChip value="key_4c1e" label="key id" />);
      const chip = screen.getByRole('button');
      expect([chip.title, chip.getAttribute('aria-label')]).toEqual(['Copy the key id', 'Copy the key id key_4c1e']);
      await act(async () => {
        fireEvent.click(chip);
      });
      expect([chip.title, chip.getAttribute('aria-label')]).toEqual(['Copied', 'Copied key_4c1e']);
      act(() => {
        vi.advanceTimersByTime(1499);
      });
      expect(chip.title).toBe('Copied');
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect([chip.title, chip.getAttribute('aria-label')]).toEqual(['Copy the key id', 'Copy the key id key_4c1e']);
    });

    it('copies through a hidden field where the page has no clipboard, as on plain http', () => {
      setClipboard(undefined);
      let selected: string | undefined;
      const execCommand = vi.fn(() => {
        const field = document.activeElement as HTMLTextAreaElement;
        selected = field.value.slice(field.selectionStart, field.selectionEnd);
        return true;
      });
      (document as { execCommand?: unknown }).execCommand = execCommand;
      render(<IdChip value="tr_8f3a61c2" />);
      const chip = screen.getByRole('button');
      chip.focus();
      fireEvent.click(chip);
      expect(execCommand.mock.calls).toEqual([['copy']]);
      expect(selected).toBe('tr_8f3a61c2');
      expect(chip.getAttribute('aria-label')).toBe('Copied tr_8f3a61c2');
      expect(chip.querySelector('svg')!.innerHTML).not.toBe('');
      // The field is gone and the focus is back on the chip.
      expect(document.querySelector('textarea')).toBeNull();
      expect(document.activeElement).toBe(chip);
    });

    it('falls back to the hidden field when the browser refuses the clipboard', async () => {
      setClipboard({ writeText: vi.fn(() => Promise.reject(new Error('denied'))) });
      const execCommand = vi.fn(() => true);
      (document as { execCommand?: unknown }).execCommand = execCommand;
      render(<IdChip value="tr_8f3a61c2" />);
      fireEvent.click(screen.getByRole('button'));
      expect(await screen.findByRole('button', { name: 'Copied tr_8f3a61c2' })).toBeTruthy();
      expect(execCommand).toHaveBeenCalledTimes(1);
    });

    it('says Copy failed for 1.5 seconds when neither way copies', () => {
      vi.useFakeTimers();
      setClipboard(undefined);
      for (const execCommand of [undefined, vi.fn(() => false), vi.fn(() => { throw new Error('no'); })]) {
        (document as { execCommand?: unknown }).execCommand = execCommand;
        const { unmount } = render(<IdChip value="tr_8f3a61c2" />);
        const chip = screen.getByRole('button');
        fireEvent.click(chip);
        expect([chip.title, chip.getAttribute('aria-label')]).toEqual(['Copy failed', 'Copy failed tr_8f3a61c2']);
        expect(chip.textContent).toBe('tr_8f3a61c2');
        act(() => {
          vi.advanceTimersByTime(1500);
        });
        expect([chip.title, chip.getAttribute('aria-label')]).toEqual(['Copy the id', 'Copy the id tr_8f3a61c2']);
        unmount();
      }
    });
  });

  it('draws an empty state as icon, title, one sentence, then the button and one quiet link', () => {
    const { container } = render(
      <EmptyState icon="pulse" title="No traces yet" action={<button type="button">Set up tracing</button>}
        link={{ label: 'Read the guide', href: '#/observability' }}>
        Traces appear when an agent sends its first span.
      </EmptyState>,
    );
    const box = container.querySelector('.empty')!;
    expect([...box.children].map((c) => `${c.tagName.toLowerCase()}.${c.className}`)).toEqual(['span.empty-i', 'p.empty-t', 'div.empty-b', 'div.empty-a']);
    expect(box.querySelector('.empty-i svg')!.getAttribute('class')).toBe('i s20');
    const link = screen.getByRole('link', { name: 'Read the guide' });
    expect([link.className, link.getAttribute('href')]).toEqual(['qlink', '#/observability']);
    expect(link.previousElementSibling!.textContent).toBe('Set up tracing');
  });

  it("draws an empty state's link that leaves the app with the arrow, and opens it in a new tab", () => {
    render(<EmptyState title="No calls yet" link={{ label: 'Read the quickstart', href: 'https://example.com/docs/quickstart', newTab: true }} />);
    const link = screen.getByRole('link', { name: 'Read the quickstart' });
    expect([link.className, link.getAttribute('target'), link.getAttribute('rel'), link.title]).toEqual(['qlink', '_blank', 'noreferrer', 'Opens in a new tab']);
    // The arrow comes after the words, as the mock draws it, and is no part of the link's name.
    const arrow = link.lastElementChild!;
    expect([arrow.tagName.toLowerCase(), arrow.getAttribute('class'), arrow.getAttribute('aria-hidden')]).toEqual(['svg', 'i s14', 'true']);
    expect(arrow.innerHTML).toContain('M7 17 17 7');
    // A link inside the app has neither.
    cleanup();
    render(<EmptyState title="No calls yet" link={{ label: 'Read the guide', href: '#/observability' }} />);
    const inside = screen.getByRole('link', { name: 'Read the guide' });
    expect([inside.getAttribute('target'), inside.getAttribute('rel'), inside.title, inside.querySelector('svg')]).toEqual([null, null, '', null]);
  });

  it('keeps an empty state with a title alone as it was', () => {
    const { container } = render(<EmptyState title="Nothing here" className="sm" />);
    expect(container.innerHTML).toBe('<div class="empty sm"><p class="empty-t">Nothing here</p></div>');
  });

  it("marks the empty state of an object that is not there, for the shell's list of viewed pages, and looks the same", () => {
    const { container } = render(<EmptyState gone title="This trace is not stored." />);
    expect(container.innerHTML).toBe('<div class="empty" data-gone=""><p class="empty-t">This trace is not stored.</p></div>');
    // An error keeps no such mark: a request that failed says nothing about the object.
    cleanup();
    const failed = render(<ErrorState error={new Error('down')} />);
    expect(failed.container.querySelector('[data-gone]')).toBeNull();
  });

  it("marks an error state gone only for the read of the page's own object, and then for the server's 404 and no other answer", () => {
    const missing = new ApiError(404, 'not_found', 'no session named s-1');
    // A 404 alone says only that some request found nothing: a card of a page that is there may show it.
    const part = render(<ErrorState error={missing} onRetry={() => undefined} />);
    expect(part.container.querySelector('[data-gone]')).toBeNull();
    cleanup();
    // The page says the read was of its own object: its 404 is the object that is not there.
    const { container } = render(<ErrorState own error={missing} onRetry={() => undefined} />);
    expect(container.querySelector('.empty')?.getAttribute('data-gone')).toBe('');
    expect(screen.getByText('no session named s-1')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    for (const error of [new ApiError(500, 'internal', 'the store is down'), new ApiError(403, 'forbidden', 'not yours'), new ApiError(400, 'invalid', 'bad filter'), new TypeError('Failed to fetch')]) {
      cleanup();
      expect(render(<ErrorState own error={error} />).container.querySelector('[data-gone]')).toBeNull();
    }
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
