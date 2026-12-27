// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Button } from './kit';
import { Sheet } from './Sheet';

// jsdom lays nothing out, so the layout rules are read from the stylesheet, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const nothing = () => undefined;

describe('Sheet', () => {
  it('is a dialog named by its title, with Cancel and the filled button for its title bar', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Sheet title="New alert" onClose={onClose} primary={<Button variant="primary">Create alert</Button>}><p>fields</p></Sheet>);
    const dialog = screen.getByRole('dialog', { name: 'New alert' });
    expect(dialog.classList.contains('sht')).toBe(true);
    expect(dialog.getAttribute('aria-modal')).toBe('true');
    const bar = dialog.querySelector<HTMLElement>('.ph-acts')!;
    const cancel = within(bar).getByRole('button', { name: 'Cancel' });
    const create = within(bar).getByRole('button', { name: 'Create alert' });
    // Cancel comes before the filled button, which is the last thing the caller put in the bar.
    expect(cancel.compareDocumentPosition(create) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(cancel);
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it('is tabbed through as a form is filled: its fields, then Cancel, the filled button and Close', async () => {
    const user = userEvent.setup();
    render(
      <Sheet title="New alert" onClose={nothing} primary={<Button variant="primary">Create alert</Button>} footer={<a href="#/docs">How alerts work</a>}>
        <input aria-label="Name" />
        <input aria-label="Measure" />
      </Sheet>,
    );
    const dialog = screen.getByRole('dialog', { name: 'New alert' });
    const seen: string[] = [];
    for (let i = 0; i < 6; i++) {
      const el = document.activeElement as HTMLElement;
      seen.push(el.getAttribute('aria-label') ?? el.textContent ?? '');
      await user.tab();
    }
    expect(seen).toEqual(['Name', 'Measure', 'How alerts work', 'Cancel', 'Create alert', 'Close']);
    // The order in the page is the order of the keys: the title, the form, its buttons, Close.
    expect(Array.from(dialog.children).map((el) => el.className)).toEqual(['ph', 'pbody', 'ph-acts', 'ibtn ph-x']);
    expect(dialog.querySelector('.ph')!.textContent).toBe('New alert');
  });

  it('is named by its title also when the title is more than text', () => {
    render(<Sheet title={<>Edit <code>errors-high</code></>} onClose={nothing}>x</Sheet>);
    const dialog = screen.getByRole('dialog', { name: 'Edit errors-high' });
    expect(dialog.getAttribute('aria-label')).toBeNull();
    expect(document.getElementById(dialog.getAttribute('aria-labelledby')!)!.textContent).toBe('Edit errors-high');
    // A caller's own name for it wins.
    render(<><h2 id="own">Alert errors-high</h2><Sheet title={<b>Edit</b>} aria-labelledby="own" onClose={nothing}>x</Sheet></>);
    expect(screen.getByRole('dialog', { name: 'Alert errors-high' })).toBeTruthy();
  });

  it('names its cancel button as its caller asks', () => {
    render(<Sheet title="Connect an agent" cancelLabel="Done" onClose={nothing}>x</Sheet>);
    expect(screen.getByRole('button', { name: 'Done' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
  });

  it('moves the focus to its first field, or to its title, and gives it back on close', async () => {
    const user = userEvent.setup();
    function Harness({ focus }: { focus?: 'field' | 'title' }) {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>New alert</button>
          {open && <Sheet title="Alert" initialFocus={focus} onClose={() => setOpen(false)}><input aria-label="Name" /></Sheet>}
        </>
      );
    }
    const first = render(<Harness />);
    await user.click(screen.getByRole('button', { name: 'New alert' }));
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Name' }));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'New alert' }));
    first.unmount();
    render(<Harness focus="title" />);
    await user.click(screen.getByRole('button', { name: 'New alert' }));
    expect(document.activeElement?.classList.contains('ph-t')).toBe(true);
  });

  it('makes the page behind it inert', () => {
    render(
      <>
        <main data-testid="page">the list</main>
        <Sheet title="New alert" onClose={nothing}>x</Sheet>
      </>,
    );
    expect(screen.getByTestId('page').hasAttribute('inert')).toBe(true);
  });

  it('splits for a preview and draws a footer under the body', () => {
    render(
      <Sheet title="New alert" onClose={nothing} preview={<p>the last 24 hours</p>} footer={<span>Checked with a dry run</span>}>
        <p>fields</p>
      </Sheet>,
    );
    const dialog = screen.getByRole('dialog', { name: 'New alert' });
    expect(dialog.classList.contains('split')).toBe(true);
    expect(within(screen.getByRole('complementary', { name: 'Preview' })).getByText('the last 24 hours')).toBeTruthy();
    expect(dialog.querySelector('.sht-foot')!.textContent).toBe('Checked with a dry run');
    expect(dialog.querySelector('.sht-scroll')!.textContent).toBe('fields');
  });

  it('is one column of content without a preview, and wide when asked', () => {
    render(<Sheet title="New alert" size="wide" onClose={nothing}>x</Sheet>);
    const dialog = screen.getByRole('dialog', { name: 'New alert' });
    expect(dialog.classList.contains('split')).toBe(false);
    expect(dialog.classList.contains('wide')).toBe(true);
    expect(screen.queryByRole('complementary', { name: 'Preview' })).toBeNull();
    expect(dialog.querySelector('.sht-foot')).toBeNull();
  });

  it('lays a form section out in two columns, and stacks it on a phone', async () => {
    const css = await sheet('sheet.css');
    expect(css).toContain('.panel.sht .fsec{display:grid;grid-template-columns:200px minmax(0,1fr);grid-template-rows:auto 1fr;gap:3px 32px;padding:22px 0}');
    expect(css).toContain('.panel.sht{position:fixed;top:8px;right:8px;bottom:8px;width:min(880px,calc(100vw - 96px));max-width:none}');
    // The mock's two widths: 880px, and 1040px with a preview. At 1280px neither reaches the 228px sidebar.
    expect(css).toContain('.panel.sht.wide{width:min(880px,calc(100vw - 96px))}');
    expect(css).toContain('.panel.sht.split{width:min(1040px,calc(100vw - 96px))}');
    expect(css).not.toContain('1120px');
    expect(1280 - 8 - 1040).toBeGreaterThanOrEqual(228);
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.panel.sht .fsec,.panel.sht.split .fsec{grid-template-columns:minmax(0,1fr);grid-template-rows:none;gap:3px;padding:18px 0}');
    expect(phone).toContain('.sht-body{flex-direction:column;overflow:auto}');
  });

  it('ends its fields where the dividers end, and keeps them to 560px only beside a preview', async () => {
    const css = await sheet('sheet.css');
    expect(css).toContain('.panel.sht .fsec .fsec-body{grid-column:2;grid-row:1 / span 2;max-width:none;margin-top:0;padding-bottom:0;gap:14px}');
    expect(css).toContain('.panel.sht.split .fsec .fsec-body{max-width:560px}');
    // The rule for a section inside a section comes later and wins over it.
    expect(css.indexOf('.panel.sht .fsec .fsec .fsec-body{max-width:none;margin-top:14px}')).toBeGreaterThan(css.indexOf('.panel.sht.split .fsec .fsec-body{max-width:560px}'));
  });

  it('draws its bar as one row of a grid: the collapse chevron, the title, then the buttons, whole', async () => {
    const css = await sheet('sheet.css');
    // Close and the buttons come after the form in the page; the grid draws them in the first row.
    expect(css).toContain('.panel.sht{display:grid;grid-template-columns:auto minmax(0,1fr) auto;grid-template-rows:55px minmax(0,1fr)}');
    expect(css).toContain('.sht > .ph-x{grid-column:1;grid-row:1;align-self:center;margin-left:10px}');
    expect(css).toContain('.sht > .ph-acts{grid-column:3;grid-row:1;display:flex;align-items:center;gap:8px;margin:0 14px 0 8px}');
    expect(css).toContain('.sht > .pbody{grid-column:1 / -1;grid-row:2;display:flex;flex-direction:column;min-height:0;padding:0;border-top:1px solid var(--line);overflow:clip}');
    // The title is cut with an ellipsis before a button is: no button of the bar shrinks beside a pointer.
    expect(css).toContain('.sht-t{flex:0 1 auto;min-width:0;margin:0;font-size:16px;font-weight:600;letter-spacing:-.01em;line-height:1.3;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}');
    render(<Sheet title="New alert" onClose={nothing}>x</Sheet>);
    const title = screen.getByRole('dialog', { name: 'New alert' }).querySelector('.ph-t > .sht-t')!;
    expect(title.textContent).toBe('New alert');
    expect(title.tagName).toBe('H2');
  });

  it('closes from a collapse chevron at the left of its bar, drawn over the panel\'s cross', async () => {
    const css = await sheet('sheet.css');
    expect(css).toContain('.sht > .ph-x svg{display:none}');
    expect(css).toMatch(/\.sht > \.ph-x::before\{content:"";width:16px;height:16px;background:currentColor;[^}]*mask:url\("data:image\/svg\+xml,[^"]*m6 7 5 5-5 5M13 7l5 5-5 5[^"]*"\) center\/16px 16px no-repeat\}/);
    render(<Sheet title="New alert" onClose={nothing}>x</Sheet>);
    // One way to close beside Cancel, and it keeps its name.
    expect(screen.getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['Cancel', 'Close']);
  });

  it('draws Cancel as an outline button, so the filled one is the only filled one', () => {
    render(<Sheet title="New alert" onClose={nothing} primary={<Button variant="primary">Create alert</Button>}>x</Sheet>);
    expect(screen.getByRole('button', { name: 'Cancel' }).className).toBe('btn out');
    expect(document.querySelectorAll('.ph-acts .btn.pri')).toHaveLength(1);
  });

  it('draws a more menu before Cancel, and a line after the title', async () => {
    const user = userEvent.setup();
    render(
      <Sheet title="Alert errors-high" sub="Version 3, changed Nov 20" more={<button type="button">More</button>} onClose={nothing}
        primary={<Button variant="primary">Review changes</Button>}>
        <input aria-label="Name" />
      </Sheet>,
    );
    const dialog = screen.getByRole('dialog', { name: 'Alert errors-high' });
    expect(within(dialog.querySelector<HTMLElement>('.ph-acts')!).getAllByRole('button').map((b) => b.textContent)).toEqual(['More', 'Cancel', 'Review changes']);
    // The line is beside the title, outside the dialog's name.
    expect(dialog.querySelector('.ph-t > .sht-sub')!.textContent).toBe('Version 3, changed Nov 20');
    const seen: string[] = [];
    for (let i = 0; i < 5; i++) {
      const el = document.activeElement as HTMLElement;
      seen.push(el.getAttribute('aria-label') ?? el.textContent ?? '');
      await user.tab();
    }
    expect(seen).toEqual(['Name', 'More', 'Cancel', 'Review changes', 'Close']);
  });

  it('lets its caller say what the cancel button does: Back in a second step, while the chevron still closes', async () => {
    const [onClose, onCancel] = [vi.fn(), vi.fn()];
    const user = userEvent.setup();
    render(<Sheet title="Review changes" cancelLabel="Back" onCancel={onCancel} onClose={onClose}>x</Sheet>);
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect([onCancel.mock.calls.length, onClose.mock.calls.length]).toEqual([1, 0]);
    await user.click(screen.getByRole('button', { name: 'Close' }));
    await user.keyboard('{Escape}');
    expect([onCancel.mock.calls.length, onClose.mock.calls.length]).toEqual([1, 2]);
  });

  it('does not split for a preview that is nothing', () => {
    for (const preview of [undefined, null, false, '']) {
      const view = render(<Sheet title="New alert" onClose={nothing} preview={preview}>x</Sheet>);
      expect(screen.getByRole('dialog', { name: 'New alert' }).classList.contains('split')).toBe(false);
      expect(screen.queryByRole('complementary', { name: 'Preview' })).toBeNull();
      view.unmount();
    }
  });

  it('beside a preview keeps the mock\'s slimmer label column and preview', async () => {
    const css = await sheet('sheet.css');
    expect(css).toContain('.sht-aside{flex:0 0 360px;');
    expect(css).toContain('.panel.sht.split .fsec{grid-template-columns:176px minmax(0,1fr);column-gap:24px}');
    expect(css).toContain('.panel.sht.split .sht-scroll{padding:4px 24px 40px}');
  });

  it('on a phone keeps the title readable on two lines and both buttons on screen', async () => {
    const css = await sheet('sheet.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // The title's column is at least its longest word, up to 120px; the title wraps there, to two lines.
    expect(phone).toContain('.panel.sht{grid-template-columns:auto minmax(auto,1fr) minmax(0,auto)}');
    expect(phone).toContain('.sht-t{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;line-clamp:2;min-width:100%;max-width:120px;font-size:15px;line-height:1.25;white-space:normal;overflow-wrap:break-word}');
    expect(phone).toContain('.sht-sub{display:none}');
    // Cancel and the more menu keep their size; only the filled button's label gives way, when a long one must.
    expect(phone).toContain('.sht > .ph-acts > *{flex:none}');
    expect(phone).toContain('.sht > .ph-acts > .btn.pri{display:block;flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis}');
  });

  it('wraps a section\'s aside under its title in the label column, so the two never collide', async () => {
    const css = await sheet('sheet.css');
    // A title that does not fit beside its aside keeps its line: the aside goes to the next one.
    expect(css).toContain('.panel.sht .fsec-h{grid-column:1;grid-row:1;align-items:flex-start;flex-wrap:wrap;gap:4px 10px;min-height:0}');
    expect(css).toContain('.panel.sht .fsec-h h3{flex:1 1 auto;min-width:0;max-width:100%;line-height:1.4;overflow-wrap:break-word}');
  });
});
