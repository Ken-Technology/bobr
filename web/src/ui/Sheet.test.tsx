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
  it('is a dialog named by its title, with Cancel and the filled button in its title bar', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Sheet title="New alert" onClose={onClose} primary={<Button variant="primary">Create alert</Button>}><p>fields</p></Sheet>);
    const dialog = screen.getByRole('dialog', { name: 'New alert' });
    expect(dialog.classList.contains('sht')).toBe(true);
    expect(dialog.getAttribute('aria-modal')).toBe('true');
    const bar = dialog.querySelector<HTMLElement>('.ph')!;
    const cancel = within(bar).getByRole('button', { name: 'Cancel' });
    const create = within(bar).getByRole('button', { name: 'Create alert' });
    // Cancel comes before the filled button, which is the last thing the caller put in the bar.
    expect(cancel.compareDocumentPosition(create) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.click(cancel);
    await user.click(within(bar).getByRole('button', { name: 'Close' }));
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(3);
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
    expect(css).toContain('.panel.sht.wide,.panel.sht.split{width:min(1120px,calc(100vw - 96px))}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.panel.sht .fsec{grid-template-columns:minmax(0,1fr);grid-template-rows:none;gap:3px;padding:18px 0}');
    expect(phone).toContain('.sht-body{flex-direction:column;overflow:auto}');
  });
});
