// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { Toolbar } from './Toolbar';

// FOLD is the selector that hides a marked part beside an open peek, and LINE the one that shows the summary
// line there: under an ancestor marked data-peek, and never inside a panel: the peek's own, a peek that floats
// over the list, a sheet or a drawer.
const FOLD = '[data-peek] .pk-hide:not(.panel *)';
const LINE = '[data-peek] .tb-sum:not(.panel *)';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function look(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/toolbar.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('Toolbar', () => {
  it('is a named toolbar with its controls, the end ones in a box a peek hides', () => {
    render(
      <Toolbar label="Traces" id="t1" end={<button type="button">Columns</button>}>
        <button type="button">Scope</button>
      </Toolbar>,
    );
    const tb = screen.getByRole('toolbar', { name: 'Traces' });
    expect(tb.className).toBe('tb');
    expect(tb.id).toBe('t1');
    expect(within(tb).getByRole('button', { name: 'Scope' }).parentElement).toBe(tb);
    const end = within(tb).getByRole('button', { name: 'Columns' }).parentElement!;
    expect(end.className).toBe('tb-r pk-hide');
    expect(tb.lastElementChild).toBe(end);
  });

  it('gives every control of the row one height: a small button, a field and a picker are as high as the buttons', async () => {
    const css = await look();
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // A button is 30px, the search 30px, the switch 26px in its 2px rim. A field is 32px in a form and a small
    // button 28px: beside the others in a toolbar each is 30px. The element name outweighs kit.css's .btn.sm and
    // a form's field, whichever sheet loads last.
    const ONE = 'div.tb > :is(.btn,.input,.numf),div.tb > .combo > .combo-box,div.tb > :is(.pop-wrap,.fbld-wrap) > .btn';
    expect(wide).toContain(`${ONE}{height:30px}`);
    expect(wide).toMatch(/\.srch\{[^}]*height:30px/);
    expect(wide).toContain('.tb .seg button{height:26px}');
    // On a phone each is 36px, as the search is there: the wide rule would hold a button at 30px under a thumb.
    expect(phone).toContain(`${ONE}{height:36px}`);
    expect(phone).toContain('.tb > .srch{order:-2;flex:1 1 100%;max-width:none;height:36px}');
    // Not the chips' line (Clear all is small on purpose) and nothing inside a panel the row opens.
    expect(ONE).not.toMatch(/tb-chips|\.pop |\.tb \.input/);
  });

  it('has one order on a phone for every list: the scope, the search alone, then the view, the range and Add filter', async () => {
    const css = await look();
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // The scope switch is the first line, whatever the page's own order; one wider than the line scrolls inside itself.
    expect(phone).toContain('.tb > .seg{order:-3;max-width:100%;overflow-x:auto;scrollbar-width:none}');
    // The search and its error are the next, alone on their line.
    expect(phone).toContain('.tb > .srch{order:-2;flex:1 1 100%;max-width:none;height:36px}');
    expect(phone).toContain('.tb > .srch-err{order:-1}');
    // The scope switch is as high as the buttons beside it: 32px segments in its 2px rim.
    expect(phone).toContain('.tb .seg button{height:32px}');
    // Then the view and the range, in the page's order, and Add filter after them wherever the page wrote it
    // (Operations writes it first); what a page keeps in its end box is last. Nothing else is moved.
    expect(phone).toContain('.tb > .fbld-wrap{order:1}');
    expect(phone).toContain('.tb > .tb-r{order:2}');
    expect(phone.match(/\.tb[^{}]*\{[^}]*order:/g)).toHaveLength(5);
    // The chips' line stays under every control.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    expect(fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/filterbuilder.css`, 'utf8')).toContain('.tb > .tb-chips{flex:1 1 100%;order:9;margin-top:2px}');
    // A wide screen is as it was: no order there.
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    expect(wide).toContain('.tb .seg button{height:26px}');
    expect(wide).not.toMatch(/\.tb > \.(seg|srch|fbld-wrap|tb-r)\{[^}]*order:/);
  });

  it('draws no end box on a phone once the columns menu and the row height are not drawn there', async () => {
    const css = await look();
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.tb-r:empty{display:none}');
  });

  it('draws no end box without end controls, and keeps a class of its own', () => {
    render(<Toolbar label="Calls" className="wide"><span>x</span></Toolbar>);
    const tb = screen.getByRole('toolbar', { name: 'Calls' });
    expect(tb.className).toBe('tb wide');
    expect(tb.querySelector('.tb-r')).toBeNull();
  });

  it('draws no end box for an end that holds nothing', () => {
    // What a screen passes when its end controls are off: `show && <Menu />`, `count && <Menu />`, an empty list.
    for (const end of ['', 0, false, null, <></>, [], <>{false}{null}</>, [<></>, '']]) {
      const { unmount } = render(<Toolbar label="Calls" end={end}><span>x</span></Toolbar>);
      expect(screen.getByRole('toolbar', { name: 'Calls' }).querySelector('.tb-r'), JSON.stringify(end)).toBeNull();
      unmount();
    }
    render(<Toolbar label="Calls" end={<><button type="button">Columns</button></>}><span>x</span></Toolbar>);
    expect(screen.getByRole('button', { name: 'Columns' }).parentElement?.className).toBe('tb-r pk-hide');
  });

  it('folds into one line beside an open peek: what the list holds, as a button that brings the toolbar back', async () => {
    const user = userEvent.setup();
    const onSummary = vi.fn();
    render(
      <Toolbar label="Traces" summary="All traces · Last 24 hours" onSummary={onSummary} end={<button type="button">Columns</button>}>
        <button type="button">Scope</button>
      </Toolbar>,
    );
    const tb = screen.getByRole('toolbar', { name: 'Traces' });
    const line = within(tb).getByRole('button', { name: 'All traces · Last 24 hours' });
    expect([line.className, line.title]).toEqual(['tb-sum', 'Close the peek and show the full toolbar']);
    // After the end box: under the search when the row wraps.
    expect(tb.lastElementChild).toBe(line);
    await user.click(line);
    expect(onSummary).toHaveBeenCalledTimes(1);
  });

  it('draws the summary as plain text without a way back, and none for a summary that is nothing', () => {
    const { rerender } = render(<Toolbar label="Calls" summary="All calls · Last hour"><span>x</span></Toolbar>);
    const line = screen.getByText('All calls · Last hour');
    expect([line.tagName, line.className]).toEqual(['DIV', 'tb-sum']);
    for (const summary of ['', false, null, undefined]) {
      rerender(<Toolbar label="Calls" summary={summary} onSummary={() => undefined}><span>x</span></Toolbar>);
      expect(screen.getByRole('toolbar', { name: 'Calls' }).querySelector('.tb-sum'), JSON.stringify(summary)).toBeNull();
    }
  });

  it('shows the summary only under an ancestor marked data-peek, where every part with pk-hide is gone', async () => {
    const sheet = await look();
    // Any ancestor, not only the peek's own layout: a screen draws its toolbar over the list and the peek.
    expect(sheet).toContain(`${FOLD}{display:none !important}`);
    expect(sheet).toContain('.tb-sum{display:none}');
    expect(sheet).toContain(`${LINE}{display:block;`);
    expect(sheet.slice(sheet.indexOf(`${LINE}{`)).split('}')[0]).toContain('color:var(--muted)');
    // The rule that shows it comes after the one that hides it.
    expect(sheet.indexOf(`${LINE}{`)).toBeGreaterThan(sheet.indexOf('.tb-sum{display:none}'));
  });

  it('folds the list side only: a range chip or a filter inside the peek\'s own panel stays', async () => {
    const sheet = await look();
    // No rule hides a marked part under any ancestor at all.
    expect(sheet).not.toContain('[data-peek] .pk-hide{');
    expect(sheet).not.toContain('[data-peek] .tb-sum{');
    // The sheet's own selectors, run against a layout as drawn: a toolbar in the layout's slot, one over the
    // layout in a screen that marks itself, and the same parts inside the open peek.
    const { container } = render(
      <div data-peek="">
        <div className="tb" id="over"><span className="pk-hide" /><div className="tb-sum" /></div>
        <div className="peek-layout" data-peek="">
          <div className="peek-side">
            <div className="tb" id="slot"><span className="pk-hide" /><div className="tb-sum" /></div>
            <div className="peek-list"><span className="pk-hide" id="in-list" /></div>
          </div>
          <aside className="panel peek">
            <div className="tb" id="in-peek"><span className="pk-hide" /><div className="tb-sum" /></div>
          </aside>
        </div>
      </div>,
    );
    const folded = (sel: string) => [...container.querySelectorAll(sel)].map((el) => el.id || el.parentElement!.id);
    expect(folded(FOLD)).toEqual(['over', 'slot', 'in-list']);
    expect(folded(LINE)).toEqual(['over', 'slot']);
    // Without the mark nothing folds.
    container.querySelectorAll('[data-peek]').forEach((el) => el.removeAttribute('data-peek'));
    expect(folded(FOLD)).toEqual([]);
    expect(folded(LINE)).toEqual([]);
  });

  it('does not reach into a sheet, a drawer or a floating peek drawn inside the marked layout', async () => {
    const sheet = await look();
    // The peek's own panel was the only one left alone: a form opened from a row while its peek was open lost
    // its range chip and showed the list's summary line.
    expect(sheet).not.toContain('.panel.peek *');
    const { container } = render(
      <div className="peek-layout" data-peek="">
        <div className="peek-side">
          <div className="tb" id="slot"><span className="pk-hide" /><div className="tb-sum" /></div>
          <div className="peek-list">
            <div className="panel-modal"><div className="panel modal sht" role="dialog"><div className="tb" id="in-sheet"><span className="pk-hide" /><div className="tb-sum" /></div></div></div>
            <aside className="panel peek"><div className="tb" id="in-floating"><span className="pk-hide" /><div className="tb-sum" /></div></aside>
            <aside className="panel"><div className="tb" id="in-side"><span className="pk-hide" /><div className="tb-sum" /></div></aside>
          </div>
        </div>
        <aside className="panel peek">
          <div className="panel-modal"><div className="panel modal" role="dialog"><div className="tb" id="in-drawer"><span className="pk-hide" /><div className="tb-sum" /></div></div></div>
        </aside>
      </div>,
    );
    const folded = (sel: string) => [...container.querySelectorAll(sel)].map((el) => el.id || el.parentElement!.id);
    expect(folded(FOLD)).toEqual(['slot']);
    expect(folded(LINE)).toEqual(['slot']);
    // The peek's own sheet holds the same fold, written for its layout.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const peek = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/peek.css`, 'utf8');
    expect(peek).toContain('.peek-layout[data-peek] .pk-hide:not(.panel *){display:none !important}');
    expect(folded('.peek-layout[data-peek] .pk-hide:not(.panel *)')).toEqual(['slot']);
  });

  it('gives the focus to the row that was open when the summary line closes the peek, not to the page', async () => {
    const user = userEvent.setup();
    // Beside is a list beside its peek: the line closes the peek, and hides itself with it.
    function Beside({ row }: { row: 'opens' | 'links' | 'none' }) {
      const [open, setOpen] = useState(true);
      return (
        <div data-peek={open ? '' : undefined}>
          <Toolbar label="Traces" summary="All traces · Last 24 hours" onSummary={() => setOpen(false)}>
            <div className="srch"><input aria-label="Search traces" /></div>
          </Toolbar>
          <table>
            <tbody>
              <tr><th>support.reply</th></tr>
              {row === 'opens' && <tr tabIndex={0} aria-current={open ? 'true' : undefined} aria-label="open row"><th>docs.answer</th></tr>}
              {row === 'links' && <tr aria-current={open ? 'true' : undefined}><th><a href="#/traces/t1">docs.answer</a></th></tr>}
            </tbody>
          </table>
          {open && <aside className="panel peek"><ul><li aria-current="true" tabIndex={0}>a picked step</li></ul></aside>}
        </div>
      );
    }
    const { unmount } = render(<Beside row="opens" />);
    screen.getByRole('button', { name: 'All traces · Last 24 hours' }).focus();
    await user.keyboard('{Enter}');
    expect(screen.queryByText('a picked step')).toBeNull();
    // The row of the list, not the step the peek itself marked.
    expect(document.activeElement).toBe(screen.getByRole('row', { name: 'open row' }));
    unmount();
    // A row that takes no focus itself gives it to its link.
    const b = render(<Beside row="links" />);
    await user.click(screen.getByRole('button', { name: 'All traces · Last 24 hours' }));
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'docs.answer' }));
    b.unmount();
    // With no open row in sight, the search is what stays of the toolbar.
    render(<Beside row="none" />);
    await user.click(screen.getByRole('button', { name: 'All traces · Last 24 hours' }));
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Search traces' }));
  });
});
