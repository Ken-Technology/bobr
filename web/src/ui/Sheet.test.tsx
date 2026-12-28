// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Button } from './kit';
import { Sheet, SheetExtra } from './Sheet';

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

  it('puts the focus on the page when it closes after what opened it left: the first row, or the heading', async () => {
    const user = userEvent.setup();
    function Page() {
      const [rows, setRows] = useState(['latency-high', 'spend-daily']);
      const [open, setOpen] = useState<string>();
      return (
        <section className="view">
          <header className="hdr"><h1 className="title">Alerts</h1></header>
          <table className="dtbl">
            <tbody>
              {rows.map((r) => (
                <tr key={r} className="dtbl-row">
                  <td><a className="dtbl-link" href={`#/alerts/${r}`}>{r}</a></td>
                  <td><button type="button" onClick={() => setOpen(r)}>Edit {r}</button></td>
                </tr>
              ))}
            </tbody>
          </table>
          {open && (
            <Sheet title={`Alert ${open}`} onClose={() => setOpen(undefined)}>
              <button type="button" onClick={() => {
                setRows(rows.filter((r) => r !== open));
                setOpen(undefined);
              }}>Delete the alert</button>
            </Sheet>
          )}
        </section>
      );
    }
    render(<Page />);
    await user.click(screen.getByRole('button', { name: 'Edit spend-daily' }));
    await user.click(screen.getByRole('button', { name: 'Delete the alert' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'latency-high' }));
    await user.click(screen.getByRole('button', { name: 'Edit latency-high' }));
    await user.click(screen.getByRole('button', { name: 'Delete the alert' }));
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Alerts' }));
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
    // The body is the one scroll box at every width (below); a phone stacks what is in it.
    expect(phone).toContain('.sht-body{flex-direction:column;align-items:stretch}');
    expect(phone).toMatch(/\.sht-aside\{position:static;flex:none;height:auto;overflow:visible;/);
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

  it('draws one filled button and no outline one when done is set: a last step that only closes', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(
      <Sheet title="Connect an agent" done="Done" onClose={onClose} cancelLabel="Close" primary={<Button variant="primary">Copy the key</Button>}>
        <input aria-label="Name" />
      </Sheet>,
    );
    const dialog = screen.getByRole('dialog', { name: 'Connect an agent' });
    const bar = [...dialog.querySelectorAll<HTMLElement>('.ph-acts > .btn')];
    // The one filled button of the sheet: not Cancel beside it, and not the caller's own filled button either.
    expect(bar.map((b) => [b.textContent, b.className])).toEqual([['Done', 'btn pri']]);
    expect(screen.queryByRole('button', { name: 'Copy the key' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    // The chevron and Escape close it as they always do.
    await user.click(within(dialog).getByRole('button', { name: 'Close' }));
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it('keeps the more menu before the done button, and is tabbed through the same way', async () => {
    const user = userEvent.setup();
    render(
      <Sheet title="Connect an agent" done="Done" onClose={nothing} more={<button type="button">More</button>}>
        <input aria-label="Name" />
      </Sheet>,
    );
    const seen: string[] = [];
    for (let i = 0; i < 4; i++) {
      const el = document.activeElement as HTMLElement;
      seen.push(el.getAttribute('aria-label') ?? el.textContent ?? '');
      await user.tab();
    }
    expect(seen).toEqual(['Name', 'More', 'Done', 'Close']);
  });

  it('has one button named Close when its outline button says Close: the chevron is then for the pointer only', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    // A sheet that only says something: its one action is Close.
    const { rerender } = render(<Sheet title="Replay on a suite" cancelLabel="Close" onClose={onClose} initialFocus="title"><p>No suite fits.</p></Sheet>);
    const dialog = screen.getByRole('dialog', { name: 'Replay on a suite' });
    const named = within(dialog).getAllByRole('button', { name: 'Close' });
    expect(named.map((b) => b.className)).toEqual(['btn out']);
    // The chevron stays where a pointer looks for it. It is out of the tab order and unnamed for a screen reader.
    const chevron = dialog.querySelector<HTMLElement>('.ph-x')!;
    expect([chevron.getAttribute('aria-hidden'), chevron.tabIndex, chevron.hasAttribute('aria-label'), chevron.title]).toEqual(['true', -1, false, 'Close']);
    await user.tab();
    expect(document.activeElement).toBe(named[0]);
    await user.tab();
    expect(document.activeElement).not.toBe(chevron);
    await user.click(chevron);
    await user.click(named[0]);
    expect(onClose).toHaveBeenCalledTimes(2);
    // Beside a filled button too (a key's sheet: Close and Done).
    rerender(<Sheet title="Replay on a suite" cancelLabel="Close" onClose={onClose} primary={<Button variant="primary">Done</Button>}>x</Sheet>);
    expect(within(dialog).getAllByRole('button', { name: 'Close' })).toHaveLength(1);
    // A button named anything else, or one named Close that does something else, leaves the chevron its name.
    rerender(<Sheet title="Replay on a suite" onClose={onClose}>x</Sheet>);
    expect(within(dialog).getByRole('button', { name: 'Close' })).toBe(dialog.querySelector('.ph-x'));
    expect(dialog.querySelector<HTMLElement>('.ph-x')!.tabIndex).toBe(0);
    rerender(<Sheet title="Replay on a suite" cancelLabel="Close" onCancel={() => undefined} onClose={onClose}>x</Sheet>);
    expect(within(dialog).getAllByRole('button', { name: 'Close' })).toHaveLength(2);
    // And done's one filled button named Close is the same case as the outline one.
    rerender(<Sheet title="Replay on a suite" done="Close" onClose={onClose}>x</Sheet>);
    expect(within(dialog).getAllByRole('button', { name: 'Close' }).map((b) => b.className)).toEqual(['btn pri']);
  });

  it('starts its text over: it does not take the size, weight or alignment of where its button sits', async () => {
    const css = await sheet('sheet.css');
    // A sheet is drawn in place, inside the table cell or the header that holds its button, and would inherit
    // that cell's right alignment, its nowrap and its tabular figures, a header's weight, a small label's size
    // and color. The values are the page's own (tokens.css, body); font also puts the figures back to proportional.
    expect(css).toContain('.panel.sht{font:400 14px/1.5 var(--sans);font-feature-settings:"cv11" 1;letter-spacing:normal;text-align:left;text-transform:none;white-space:normal;color:var(--text)}');
    // Before the sheet's own rules for its parts, so the title's size and weight still win.
    expect(css.indexOf('.panel.sht{font:')).toBeLessThan(css.indexOf('.sht-t{'));
    render(<table><tbody><tr><td style={{ textAlign: 'right' }}><Sheet title="New suite" onClose={nothing}>x</Sheet></td></tr></tbody></table>);
    expect(screen.getByRole('dialog', { name: 'New suite' }).className).toBe('panel modal sht');
  });

  it('draws Cancel and the filled button as before when done is not set, or is empty', () => {
    render(<Sheet title="New alert" done="" onClose={nothing} primary={<Button variant="primary">Create alert</Button>}>x</Sheet>);
    expect([...document.querySelectorAll('.ph-acts > .btn')].map((b) => b.textContent)).toEqual(['Cancel', 'Create alert']);
  });

  it('scrolls the whole body, the preview\'s side too, so a layer a field opens is cut only at the sheet\'s own edge', async () => {
    const css = await sheet('sheet.css');
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    // One scroll box: the body. The form inside it is no scroll box, so a filter's panel or a date range wider
    // than the form's column draws over the preview and is not cut at the form's edge.
    expect(wide).toContain('.sht-body{display:flex;flex:1;align-items:flex-start;min-height:0;overflow:auto}');
    expect(wide).toMatch(/\.sht-scroll\{[^}]*\}/);
    expect(wide.match(/\.sht-scroll\{[^}]*\}/g)!.join('')).not.toContain('overflow');
    // The form is at least as tall as the body, so its padding ends where the sheet does.
    expect(wide).toContain('.sht-scroll{flex:1;min-width:0;min-height:100%;padding:4px 28px 40px}');
    // The preview stays in view while the form scrolls, as tall as the body, and scrolls by itself when taller.
    expect(wide).toMatch(/\.sht-aside\{position:sticky;top:0;flex:0 0 min\(360px,40%\);height:100%;overflow:auto;/);
    // Nothing in the sheet's own rules gives a layer a new box to be cut by.
    expect(wide).not.toMatch(/\.sht-(scroll|body)[^{}]*\{[^}]*(overflow:hidden|overflow:clip|contain:)/);
  });

  it('does not split for a preview that is nothing', () => {
    for (const preview of [undefined, null, false, '']) {
      const view = render(<Sheet title="New alert" onClose={nothing} preview={preview}>x</Sheet>);
      expect(screen.getByRole('dialog', { name: 'New alert' }).classList.contains('split')).toBe(false);
      expect(screen.queryByRole('complementary', { name: 'Preview' })).toBeNull();
      view.unmount();
    }
  });

  it('beside a preview keeps the mock\'s slimmer label column, and gives the preview 360px', async () => {
    const css = await sheet('sheet.css');
    // 360px in the 1040px sheet, as the design draws it, so the form has 680px: at 400px a switch of five and a
    // sentence of fields each took two lines. In a sheet a narrow window makes narrower, two fifths, so the form
    // keeps the rest.
    expect(css).toMatch(/\.sht-aside\{[^}]*flex:0 0 min\(360px,40%\);/);
    expect(css).not.toContain('400px');
    expect(css).toContain('.panel.sht.split .fsec{grid-template-columns:176px minmax(0,1fr);column-gap:24px}');
    expect(css).toContain('.panel.sht.split .sht-scroll{padding:4px 24px 40px}');
  });

  it('on a phone keeps the title on one line beside the buttons, which shorten before the title moves', async () => {
    const css = await sheet('sheet.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // The title is one line at every width: the two lines it had on a phone ("New" over "budget") are gone.
    expect(phone).toContain('.panel.sht{grid-template-columns:auto minmax(0,1fr) auto}');
    expect(css).toMatch(/\.sht-t\{[^}]*white-space:nowrap;overflow:hidden;text-overflow:ellipsis\}/);
    expect(phone).not.toMatch(/\n\s*\.sht-t\{[^}]*white-space:normal/);
    expect(phone).not.toContain('max-height:2.5em');
    // The bar's measures at 390px: the title keeps its 16px, the buttons are 36px tall with 12px inside and 8px
    // apart (the bar's own gap). The bar has the form's inset, 16px at both ends: the Close button's box and the
    // last button's end where the fields' boxes do, and a chevron's drawing (16px in its 30px button) where the
    // fields' text column starts.
    expect(phone).not.toMatch(/\.sht-t\{[^}]*font-size/);
    expect(css).toMatch(/\.sht-t\{[^}]*font-size:16px/);
    expect(phone).toContain('.sht > .ph-acts{margin:0 16px 0 8px}');
    expect(phone).toContain('.sht > .ph-x{margin-left:9px}');
    expect(phone).toMatch(/\.sht:not\(\[data-done\]\) > \.ph-x:not\(\[aria-hidden\]\)\{[^}]*margin-left:16px[;}]/);
    expect(phone).toContain('.sht-scroll,.panel.sht.split .sht-scroll{flex:none;min-height:0;padding:0 16px 24px}');
    expect(phone).toContain('.sht-foot{padding:12px 16px}');
    expect(phone).toContain('.sht > .ph-acts > .btn{height:36px;padding:0 12px}');
    expect(css).toContain('.sht > .ph-acts{grid-column:3;grid-row:1;display:flex;align-items:center;gap:8px;margin:0 14px 0 8px}');
    expect(phone).toContain('.sht-sub{display:none}');
    expect(phone).toContain('.sht > .ph-acts > *{flex:none}');
    // When the title needs the room (Sheet measures it: data-bar="short"), Cancel is its icon in a square and a
    // button drops the words it marked (SheetExtra). On a wide screen Cancel's icon is never drawn.
    // The icon is hidden by a rule that outranks the one every icon is shown by (svg.i in tokens.css): a class
    // alone would lose to it, and the full button would draw its icon and its word.
    expect(css).toContain('.btn > svg.sht-ci{display:none}');
    expect(phone).toContain('.sht[data-bar="short"] > .ph-acts > .btn:has(> .sht-lbl){width:36px;padding:0}');
    expect(phone).toContain('.sht[data-bar="short"] > .ph-acts .sht-ci{display:block}');
    expect(phone).toContain('.sht[data-bar="short"] > .ph-acts .sht-lbl,.sht[data-bar="short"] > .ph-acts .sht-x{display:none}');
    // The marked words follow the button's first by a word space, not by the 6px between a button's parts.
    expect(css).toContain('.btn > .sht-x{margin-left:-.2em}');
    // No rule cuts the filled button's words with an ellipsis: 'Review changes' never reads 'Review chang…'.
    expect(phone).not.toContain('.btn.pri');
    expect(phone).not.toContain('text-overflow:ellipsis');
  });

  it('on a phone draws a title that does not fit beside the buttons on its own line under them', async () => {
    const css = await sheet('sheet.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.panel.sht[data-title="under"]{grid-template-rows:50px auto minmax(0,1fr)}');
    expect(phone).toContain('.sht[data-title="under"] > .ph{grid-column:1 / -1;grid-row:2;margin:0;padding:0 16px 12px}');
    expect(phone).toContain('.sht[data-title="under"] > .ph-acts{grid-column:2 / -1;justify-self:end}');
    expect(phone).toContain('.sht[data-title="under"] > .pbody{grid-row:3}');
    // There the whole title is drawn, on as many lines as it needs; a word wider than the screen breaks last.
    expect(phone).toContain('.sht[data-title="under"] .sht-t{overflow:visible;white-space:normal;overflow-wrap:break-word}');
  });

  describe('on a phone', () => {
    afterEach(() => {
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
    });
    const onPhone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener: nothing, removeEventListener: nothing }));

    it('says the word a wide screen says, in the corner: Cancel beside a submit button, Close where it only shows', async () => {
      onPhone();
      const onClose = vi.fn();
      const user = userEvent.setup();
      const { rerender } = render(<Sheet title="New alert" onClose={onClose} primary={<Button variant="primary">Create alert</Button>}>x</Sheet>);
      const dialog = screen.getByRole('dialog', { name: 'New alert' });
      // A sheet with a submit button: the way out is Cancel, as on a wide screen, and no button says Close.
      const cancel = within(dialog).getByRole('button', { name: 'Cancel' });
      expect(within(dialog).queryByRole('button', { name: 'Close' })).toBeNull();
      // The word is in the button, for the eye; sheet.css draws it on a phone and the chevron on a wide screen.
      expect(cancel.querySelector('.ph-xw')?.textContent).toBe('Cancel');
      expect(cancel).toBe(dialog.querySelector('.ph-x'));
      expect(cancel.title).toBe('Cancel');
      await user.click(cancel);
      expect(onClose).toHaveBeenCalledTimes(1);
      const css = await sheet('sheet.css');
      const at = css.indexOf('@media (max-width:767px)');
      expect(css.slice(0, at)).toContain('.ph-xw{display:none}');
      const phone = css.slice(at);
      expect(phone).toContain('.sht:not([data-done]) > .ph-x:not([aria-hidden]){width:auto;height:36px;margin-left:16px;padding:0 12px;border-radius:8px;box-shadow:inset 0 0 0 1px var(--line);color:var(--text);font-size:13px;font-weight:500}');
      expect(phone).toContain('.sht:not([data-done]) > .ph-x:not([aria-hidden])::before{display:none}');
      expect(phone).toContain('.sht:not([data-done]) > .ph-x:not([aria-hidden]) > .ph-xw{display:inline}');
      expect(dialog.hasAttribute('data-done')).toBe(false);
      // A sheet that only shows something says Close, as its outline button does on a wide screen.
      rerender(<Sheet title="New alert" cancelLabel="Close" onClose={onClose}>x</Sheet>);
      expect(within(dialog).getByRole('button', { name: 'Close' })).toBe(dialog.querySelector('.ph-x'));
      expect(dialog.querySelector('.ph-x .ph-xw')!.textContent).toBe('Close');
      expect(within(dialog).queryByRole('button', { name: 'Cancel' })).toBeNull();
      // A second step keeps Back, and the corner still says the sheet's way out: Cancel beside a submit button,
      // Close with none.
      rerender(<Sheet title="New alert" cancelLabel="Back" onCancel={nothing} onClose={onClose} primary={<Button variant="primary">Create alert</Button>}>x</Sheet>);
      expect([...dialog.querySelectorAll('.ph-acts > .btn, .ph-x')].map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['Back', 'Create alert', 'Cancel']);
      rerender(<Sheet title="New alert" cancelLabel="Back" onCancel={nothing} onClose={onClose}>x</Sheet>);
      expect([...dialog.querySelectorAll('.ph-acts > .btn, .ph-x')].map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['Back', 'Close']);
      // A sheet whose last step is one filled button that closes says the way out there: its corner keeps the chevron.
      rerender(<Sheet title="New alert" done="Done" onClose={onClose}>x</Sheet>);
      expect(dialog.getAttribute('data-done')).toBe('');
      expect(within(dialog).getByRole('button', { name: 'Close' })).toBe(dialog.querySelector('.ph-x'));
      // A sheet whose own button already says Close keeps the chevron for the pointer: one word Close, not two.
      rerender(<Sheet title="New alert" done="Close" onClose={onClose}>x</Sheet>);
      expect(dialog.querySelector('.ph-x')!.getAttribute('aria-hidden')).toBe('true');
      expect(dialog.querySelector('.ph-x .ph-xw')).toBeNull();
      expect(within(dialog).getAllByRole('button', { name: 'Close' }).map((b) => b.className)).toEqual(['btn pri']);
    });

    it('says one word for its way out at every width', () => {
      // The way out in a word: the outline button of a wide screen's bar, the corner button of a phone's.
      const cases = [
        <Sheet key="a" title="New alert" onClose={nothing} primary={<Button variant="primary">Create alert</Button>}>x</Sheet>,
        <Sheet key="b" title="A key" cancelLabel="Close" onClose={nothing}>x</Sheet>,
      ];
      const said: string[][] = [];
      for (const sheetOf of cases) {
        vi.unstubAllGlobals();
        const wide = render(sheetOf);
        const onWide = document.querySelector('.ph-acts > .btn.out')!.textContent;
        wide.unmount();
        onPhone();
        const small = render(sheetOf);
        expect(document.querySelector('.ph-acts > .btn.out')).toBeNull();
        said.push([onWide, document.querySelector('.ph-x .ph-xw')!.textContent]);
        small.unmount();
      }
      expect(said).toEqual([['Cancel', 'Cancel'], ['Close', 'Close']]);
    });
    // jsdom lays nothing out: sizes says how wide the title's text is, and how wide its box is beside the buttons
    // as they are (full), beside the short ones, and under the bar.
    const sizes = (text: number, box: { full: number; short: number; under?: number }) => {
      const boxOf = (el: Element) => {
        const panel = el.closest('.panel');
        if (panel?.getAttribute('data-title') === 'under') return box.under ?? 358;
        return panel?.getAttribute('data-bar') === 'short' ? box.short : box.full;
      };
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) {
        return this.classList.contains('sht-t') ? Math.max(text, boxOf(this)) : 0;
      });
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) {
        return this.classList.contains('sht-t') ? boxOf(this) : 0;
      });
    };
    const draw = (title = 'budget quota.caller.ana-example-com.f13e92a8') => {
      render(<Sheet title={title} onClose={nothing} primary={<Button variant="primary">Review <SheetExtra>changes</SheetExtra></Button>}><input aria-label="Limit" /></Sheet>);
      return screen.getByRole('dialog', { name: title });
    };

    it('leaves a title that fits beside the buttons where it is, and the buttons whole', () => {
      onPhone();
      sizes(96, { full: 120, short: 200 });
      const dialog = draw('alert support-errors');
      expect(dialog.hasAttribute('data-title')).toBe(false);
      expect(dialog.hasAttribute('data-bar')).toBe(false);
    });

    it('shortens the buttons for a title cut by less than a pixel, which the whole-number widths do not show', () => {
      onPhone();
      // "New operation" beside Cancel and "Review and create" at 390px: the text is 109.94px in a box of 109.59px,
      // so it is drawn "New operati…", while scrollWidth and clientWidth both say 110.
      sizes(110, { full: 110, short: 180 });
      const exact = (el: Element) => (el.closest('.panel')?.getAttribute('data-bar') === 'short' ? 180 : 109.59375);
      const rect = (width: number) => ({ width, height: 21, top: 0, left: 0, right: width, bottom: 21, x: 0, y: 0, toJSON: nothing }) as DOMRect;
      vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
        return rect(this.classList.contains('sht-t') ? exact(this) : 0);
      });
      Range.prototype.getBoundingClientRect ??= () => rect(0);
      vi.spyOn(Range.prototype, 'getBoundingClientRect').mockImplementation(function (this: Range) {
        return rect((this.commonAncestorContainer as Element).classList?.contains('sht-t') ? 109.9375 : 0);
      });
      const dialog = draw('New operation');
      expect(dialog.getAttribute('data-bar')).toBe('short');
      expect(dialog.hasAttribute('data-title')).toBe(false);
    });

    it('shortens the buttons when the title does not fit beside them whole, and keeps the title on its line', () => {
      onPhone();
      sizes(140, { full: 60, short: 180 });
      const dialog = draw('New experiment');
      expect(dialog.getAttribute('data-bar')).toBe('short');
      expect(dialog.hasAttribute('data-title')).toBe(false);
      // The filled button keeps the word that says what it does.
      const go = within(dialog).getByRole('button', { name: 'Review changes' });
      expect(go.querySelector('.sht-x')!.textContent).toBe('changes');
      expect(go.textContent).toBe('Review changes');
    });

    it('puts a title under the bar only when it does not fit beside the short buttons either, and gives the buttons their words back', () => {
      onPhone();
      sizes(326, { full: 60, short: 180 });
      const dialog = draw();
      expect(dialog.getAttribute('data-title')).toBe('under');
      expect(dialog.hasAttribute('data-bar')).toBe(false);
    });

    it('does not draw the outline button that only closes: the corner closes, and says the word of that button', async () => {
      onPhone();
      sizes(96, { full: 120, short: 200 });
      const onClose = vi.fn();
      const user = userEvent.setup();
      const { rerender } = render(<Sheet title="New alert" onClose={onClose} primary={<Button variant="primary">Create alert</Button>}><input aria-label="Name" /></Sheet>);
      const dialog = screen.getByRole('dialog', { name: 'New alert' });
      expect([...dialog.querySelectorAll('.ph-acts > *')].map((b) => b.textContent)).toEqual(['Create alert']);
      const chevron = dialog.querySelector<HTMLElement>('.ph-x')!;
      // One button says Cancel, the corner's, and none says Close.
      expect(within(dialog).getAllByRole('button', { name: 'Cancel' })).toEqual([chevron]);
      expect(within(dialog).queryByRole('button', { name: 'Close' })).toBeNull();
      await user.click(chevron);
      expect(onClose).toHaveBeenCalledTimes(1);
      // An outline button named Close leaves too, and the chevron takes its name back: on a wide screen the bar's
      // button is the one Close and the chevron is for the pointer only.
      rerender(<Sheet title="New alert" cancelLabel="Close" onClose={onClose} initialFocus="title"><p>Shown once.</p></Sheet>);
      expect(within(dialog).getAllByRole('button', { name: 'Close' })).toEqual([chevron]);
      expect([chevron.getAttribute('aria-hidden'), chevron.tabIndex]).toEqual([null, 0]);
      expect(dialog.querySelector('.ph-acts')!.children).toHaveLength(0);
      // A last step's one filled button stays: it is the sheet's button, not an outline one.
      rerender(<Sheet title="New alert" done="Done" onClose={onClose}>x</Sheet>);
      expect(within(dialog).getByRole('button', { name: 'Done' }).className).toBe('btn pri');
    });

    it('keeps an outline button that does something else: Back, drawn as the arrow when the title needs the room', () => {
      onPhone();
      sizes(140, { full: 60, short: 180 });
      const back = vi.fn();
      render(<Sheet title="New experiment" onClose={nothing} cancelLabel="Back" onCancel={back}>x</Sheet>);
      const dialog = screen.getByRole('dialog', { name: 'New experiment' });
      const button = within(dialog).getByRole('button', { name: 'Back' });
      expect(button.className).toBe('btn out');
      expect(button.querySelector('svg.sht-ci')).not.toBeNull();
      expect(button.querySelector('.sht-lbl')!.textContent).toBe('Back');
      expect(dialog.getAttribute('data-bar')).toBe('short');
      button.click();
      expect(back).toHaveBeenCalledTimes(1);
    });

    it('draws the outline button on a wide screen as before', () => {
      render(<Sheet title="New alert" onClose={nothing} primary={<Button variant="primary">Create alert</Button>}>x</Sheet>);
      const dialog = screen.getByRole('dialog', { name: 'New alert' });
      expect([...dialog.querySelectorAll('.ph-acts > *')].map((b) => b.textContent)).toEqual(['Cancel', 'Create alert']);
    });

    it('measures the title again when the title changes: the review\'s short title goes back beside the buttons', () => {
      onPhone();
      let text = 326;
      const boxOf = (el: Element) => (el.closest('.panel')?.getAttribute('data-title') === 'under' ? 358 : el.closest('.panel')?.getAttribute('data-bar') === 'short' ? 180 : 96);
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('sht-t') ? Math.max(text, boxOf(this)) : 0; });
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('sht-t') ? boxOf(this) : 0; });
      const page = (title: string) => <Sheet title={title} onClose={nothing} primary={<Button variant="primary">Review changes</Button>}>x</Sheet>;
      const { rerender } = render(page('budget quota.caller.ana-example-com.f13e92a8'));
      expect(screen.getByRole('dialog').getAttribute('data-title')).toBe('under');
      text = 96;
      rerender(page('Review changes'));
      expect(screen.getByRole('dialog').hasAttribute('data-title')).toBe(false);
      expect(screen.getByRole('dialog').hasAttribute('data-bar')).toBe(false);
    });

    it('measures again when a button\'s words change with the step, though the title and the width did not', () => {
      onPhone();
      // The room beside the buttons follows the filled button's words: "Review and create" leaves 60px, "Create" 150px.
      let full = 60;
      const boxOf = (el: Element) => (el.closest('.panel')?.getAttribute('data-bar') === 'short' ? 180 : full);
      vi.spyOn(Element.prototype, 'scrollWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('sht-t') ? Math.max(140, boxOf(this)) : 0; });
      vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) { return this.classList.contains('sht-t') ? boxOf(this) : 0; });
      const page = (label: string) => <Sheet title="New experiment" onClose={nothing} primary={<Button variant="primary">{label}</Button>}>x</Sheet>;
      const { rerender } = render(page('Review and create'));
      expect(screen.getByRole('dialog').getAttribute('data-bar')).toBe('short');
      full = 150;
      rerender(page('Create'));
      expect(screen.getByRole('dialog').hasAttribute('data-bar')).toBe(false);
    });

    it('does not measure again on a draw that changes neither the title, the buttons nor the width, as a key typed in a field', () => {
      onPhone();
      sizes(326, { full: 60, short: 180 });
      const read = vi.mocked(Object.getOwnPropertyDescriptor(Element.prototype, 'scrollWidth')!.get!);
      const page = (value: string) => (
        <Sheet title="budget quota.caller.ana-example-com.f13e92a8" onClose={nothing} primary={<Button variant="primary">Review changes</Button>}>
          <input aria-label="Limit" value={value} onChange={nothing} />
        </Sheet>
      );
      const { rerender } = render(page('1'));
      expect(screen.getByRole('dialog').getAttribute('data-title')).toBe('under');
      const before = read.mock.calls.length;
      rerender(page('12'));
      expect(read.mock.calls.length).toBe(before);
      expect(screen.getByRole('dialog').getAttribute('data-title')).toBe('under');
    });

    it('measures nothing on a wide screen: the title is cut with an ellipsis there, and the buttons are whole', () => {
      sizes(326, { full: 60, short: 180 });
      const dialog = draw();
      expect(dialog.hasAttribute('data-title')).toBe(false);
      expect(dialog.hasAttribute('data-bar')).toBe(false);
    });
  });

  it('wraps a section\'s aside under its title in the label column, so the two never collide', async () => {
    const css = await sheet('sheet.css');
    // A title that does not fit beside its aside keeps its line: the aside goes to the next one.
    expect(css).toContain('.panel.sht .fsec-h{grid-column:1;grid-row:1;align-items:flex-start;flex-wrap:wrap;gap:4px 10px;min-height:0}');
    expect(css).toContain('.panel.sht .fsec-h h3{flex:1 1 auto;min-width:0;max-width:100%;line-height:1.4;overflow-wrap:break-word}');
  });
});
