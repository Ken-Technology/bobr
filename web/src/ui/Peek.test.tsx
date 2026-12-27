// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Dialog } from './form';
import { Panel } from './kit';
import { Peek, PeekLayout } from './Peek';

// jsdom lays nothing out, so the layout rules are read from the stylesheet, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const nothing = () => undefined;

afterEach(() => {
  vi.restoreAllMocks();
});

// jsdom answers :focus-visible as :focus, so every focused opener looks reached by the keyboard. This makes
// it answer as a browser does after a mouse press.
function pressedByMouse() {
  const matches = Element.prototype.matches;
  vi.spyOn(Element.prototype, 'matches').mockImplementation(function (this: Element, selector: string) {
    return selector === ':focus-visible' ? false : matches.call(this, selector);
  });
}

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

  it('leaves J and K held with Cmd or Alt, and a key something else already used', async () => {
    const onNext = vi.fn();
    const onPrev = vi.fn();
    const user = userEvent.setup();
    render(<Peek title="support.reply" onClose={nothing} onNext={onNext} onPrev={onPrev}>x</Peek>);
    await user.keyboard('{Meta>}j{/Meta}');
    await user.keyboard('{Alt>}k{/Alt}');
    fireEvent.keyDown(document.body, { key: 'J', metaKey: true });
    fireEvent.keyDown(document.body, { key: 'K', altKey: true });
    // A shortcut of the page that took the key first.
    const used = (e: KeyboardEvent) => e.preventDefault();
    document.addEventListener('keydown', used, true);
    await user.keyboard('jk');
    document.removeEventListener('keydown', used, true);
    expect([onNext.mock.calls.length, onPrev.mock.calls.length]).toEqual([0, 0]);
    // Shift is the capital letter, which moves.
    await user.keyboard('{Shift>}j{/Shift}');
    expect(onNext).toHaveBeenCalledTimes(1);
  });

  it('leaves J and K to whatever takes typing or a choice by its role, and moves from a plain button', async () => {
    const onNext = vi.fn();
    const user = userEvent.setup();
    render(
      <Peek title="support.reply" onClose={nothing} onNext={onNext}>
        <div role="textbox" tabIndex={0} aria-label="Note" />
        <div role="combobox" tabIndex={0} aria-label="Model" aria-expanded="false" aria-controls="none" />
        <div contentEditable suppressContentEditableWarning tabIndex={0} aria-label="Comment" data-testid="editable" />
        <select aria-label="Vendor"><option>fake-a</option></select>
        <ul role="listbox" aria-label="Models"><li role="option" aria-selected="false" tabIndex={0}>large-1</li></ul>
        <div role="menu" aria-label="More"><button type="button" role="menuitem">Purge</button></div>
        <button type="button">Copy the id</button>
      </Peek>,
    );
    const targets = [
      screen.getByRole('textbox', { name: 'Note' }), screen.getByRole('combobox', { name: 'Model' }), screen.getByTestId('editable'),
      screen.getByRole('combobox', { name: 'Vendor' }), screen.getByRole('option', { name: 'large-1' }), screen.getByRole('menuitem', { name: 'Purge' }),
    ];
    for (const target of targets) {
      target.focus();
      expect(document.activeElement).toBe(target);
      fireEvent.keyDown(target, { key: 'j' });
      expect(onNext, target.outerHTML).not.toHaveBeenCalled();
    }
    screen.getByRole('button', { name: 'Copy the id' }).focus();
    await user.keyboard('j');
    expect(onNext).toHaveBeenCalledTimes(1);
  });

  it('does not move while the focus is in a popover, a menu or a list that is not the peek, inside it or beside it', async () => {
    const onNext = vi.fn();
    const user = userEvent.setup();
    render(
      <>
        <Peek title="support.reply" onClose={nothing} onNext={onNext}>
          <div role="dialog" aria-label="Filter"><button type="button">Add a rule</button></div>
        </Peek>
        <div role="dialog" aria-label="Columns"><button type="button">Model</button></div>
        <div role="menu" aria-label="Views"><div role="menuitem" tabIndex={-1}>Slow calls</div></div>
        <div role="listbox" aria-label="Vendors"><div role="option" aria-selected="false" tabIndex={-1}>fake-a</div></div>
        <button type="button">Refresh</button>
      </>,
    );
    for (const el of [
      screen.getByRole('button', { name: 'Add a rule' }), screen.getByRole('button', { name: 'Model' }),
      screen.getByRole('menuitem', { name: 'Slow calls' }), screen.getByRole('option', { name: 'fake-a' }),
    ]) {
      el.focus();
      await user.keyboard('j');
      expect(onNext, el.outerHTML).not.toHaveBeenCalled();
    }
    // A plain button of the page beside the peek is no such place.
    screen.getByRole('button', { name: 'Refresh' }).focus();
    await user.keyboard('j');
    expect(onNext).toHaveBeenCalledTimes(1);
  });

  it('moves a peek that is itself a dialog, with the focus inside it', async () => {
    const onNext = vi.fn();
    const user = userEvent.setup();
    render(<Peek role="dialog" title="support.reply" onClose={nothing} onNext={onNext}><button type="button">Copy the id</button></Peek>);
    screen.getByRole('button', { name: 'Copy the id' }).focus();
    await user.keyboard('j');
    expect(onNext).toHaveBeenCalledTimes(1);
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

  it('keeps 120px of its title, or all of a shorter one: the position gives way first, then the keys, then the labels of its actions', async () => {
    const css = await sheet('peek.css');
    // The title's place holds the title, the keys and the position, drawn from the right. What has no room beside
    // the title wraps to a second line, which is cut off, so a position is whole or gone and its room is the title's.
    expect(css).toContain('.peek .ph-t{display:flex;flex-direction:row-reverse;flex-wrap:wrap;align-content:flex-start;height:28px;min-width:min-content;margin:0 8px;font-size:14px;font-weight:600;line-height:28px}');
    // The title's own box fills its place and is counted as at most 120px wide, so its place never gets less.
    expect(css).toContain('.pk-tw{flex:1 1 0;min-width:auto}');
    expect(css).toContain('.pk-t{display:block;min-width:100%;max-width:120px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.peek .pk-nav{order:-1;display:inline-flex;align-items:center;gap:2px;flex:none}');
    // A text button among the actions shrinks with an ellipsis once those are gone.
    expect(css).toContain('.peek .ph > .btn{display:block;flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;align-content:center}');
    render(<Peek title="support.reply" position="1,204 of 12,930" onClose={nothing} onNext={nothing}>x</Peek>);
    // In the page the title comes first, then the keys and the position, the first to wrap away.
    const place = document.querySelector('.peek .ph-t')!;
    expect(Array.from(place.children).map((el) => el.className)).toEqual(['pk-tw', 'pk-keys', 'pk-pos']);
    expect(place.textContent).toBe('support.replyJK1,204 of 12,930');
    expect(place.querySelector('.pk-keys')!.getAttribute('aria-hidden')).toBe('true');
    // The name of the peek is its title alone.
    expect(screen.getByRole('complementary', { name: 'support.reply' })).toBeTruthy();
    expect(Array.from(document.querySelectorAll('.pk-nav button')).map((b) => b.getAttribute('aria-label'))).toEqual(['Previous', 'Next']);
  });
});

describe('Peek over another panel', () => {
  // A trace's peek and a call's peek opened from it.
  function Two({ moved, top }: { moved: string[]; top?: 'peek' | 'still' | 'panel' }) {
    const [second, setSecond] = useState(false);
    const close = () => setSecond(false);
    return (
      <>
        <Peek title="Trace" onClose={nothing} onNext={() => moved.push('trace next')} onPrev={() => moved.push('trace prev')}>
          <button type="button" onClick={() => setSecond(true)}>Open the call</button>
        </Peek>
        {second && top === 'peek' && <Peek title="Call" onClose={close} onNext={() => moved.push('call next')}>x</Peek>}
        {second && top === 'still' && <Peek title="Call" onClose={close}>x</Peek>}
        {second && top === 'panel' && <Panel title="Add to dataset" onClose={close}>x</Panel>}
      </>
    );
  }

  it('moves only the peek opened last, the one Escape closes, then the one under it', async () => {
    const moved: string[] = [];
    const user = userEvent.setup();
    render(<Two moved={moved} top="peek" />);
    await user.keyboard('j');
    expect(moved).toEqual(['trace next']);
    await user.click(screen.getByRole('button', { name: 'Open the call' }));
    await user.keyboard('j');
    await user.keyboard('k');
    expect(moved).toEqual(['trace next', 'call next']);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary', { name: 'Call' })).toBeNull();
    await user.keyboard('k');
    expect(moved).toEqual(['trace next', 'call next', 'trace prev']);
  });

  it.each([['a peek that does not move', 'still' as const], ['a side panel that is no peek', 'panel' as const]])(
    'moves nothing under %s',
    async (_, top) => {
      const moved: string[] = [];
      const user = userEvent.setup();
      render(<Two moved={moved} top={top} />);
      await user.click(screen.getByRole('button', { name: 'Open the call' }));
      await user.keyboard('j');
      await user.keyboard('k');
      expect(moved).toEqual([]);
      await user.keyboard('{Escape}');
      await user.keyboard('j');
      expect(moved).toEqual(['trace next']);
    },
  );

  it('moves once a press when two peeks are on one page', async () => {
    const first = vi.fn();
    const second = vi.fn();
    const user = userEvent.setup();
    render(
      <>
        <Peek title="One" onClose={nothing} onNext={first}>x</Peek>
        <Peek title="Two" onClose={nothing} onNext={second}>x</Peek>
      </>,
    );
    await user.keyboard('j');
    expect([first.mock.calls.length, second.mock.calls.length]).toEqual([0, 1]);
  });
});

describe('Peek and the focus', () => {
  // A list of rows and the peek of the picked one. mark is how the list marks the picked row.
  function List({ rows, mark = 'aria-current', onAt }: { rows: string[]; mark?: 'aria-current' | 'data-active'; onAt?(at: string | undefined): void }) {
    const [at, setRaw] = useState<string>();
    const setAt = (to: string | undefined) => {
      setRaw(to);
      onAt?.(to);
    };
    const i = at === undefined ? -1 : rows.indexOf(at);
    const peek = at !== undefined && (
      <Peek title={at} onClose={() => setAt(undefined)} onPrev={i > 0 ? () => setAt(rows[i - 1]) : undefined}
        onNext={i < rows.length - 1 ? () => setAt(rows[i + 1]) : undefined}>
        <button type="button">Copy the id</button>
      </Peek>
    );
    return (
      <>
        <input aria-label="Search" />
        <button type="button" onClick={() => setAt(undefined)}>Clear</button>
        <PeekLayout peek={peek}>
          <ul>
            {rows.map((r) => (
              <li key={r}><button type="button" {...(r === at ? { [mark]: 'true' } : {})} onClick={() => setAt(r)}>{`Open ${r}`}</button></li>
            ))}
          </ul>
        </PeekLayout>
      </>
    );
  }
  const ROWS = ['support.reply', 'support.classify', 'docs.extract'];
  const row = (name: string) => screen.getByRole('button', { name: `Open ${name}` });
  const titleOf = (name: string) => document.getElementById(screen.getByRole('complementary', { name }).getAttribute('aria-labelledby')!)!;

  it('takes the focus to its title when a key opened it, and gives it back to the row on close, however it closes', async () => {
    const user = userEvent.setup();
    render(<List rows={ROWS} />);
    row('support.reply').focus();
    await user.keyboard('{Enter}');
    expect(document.activeElement).toBe(titleOf('support.reply'));
    await user.keyboard('{Escape}');
    expect(document.activeElement).toBe(row('support.reply'));

    await user.keyboard('{Enter}');
    expect(document.activeElement).toBe(titleOf('support.reply'));
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Close' }));
    await user.keyboard('{Enter}');
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.activeElement).toBe(row('support.reply'));
  });

  it('keeps the focus where it is inside the peek after J and K', async () => {
    const user = userEvent.setup();
    render(<List rows={ROWS} />);
    row('support.reply').focus();
    await user.keyboard('{Enter}');
    await user.keyboard('j');
    expect(document.activeElement).toBe(titleOf('support.classify'));
    screen.getByRole('button', { name: 'Copy the id' }).focus();
    await user.keyboard('j');
    await user.keyboard('k');
    expect(screen.getByRole('complementary', { name: 'support.classify' })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Copy the id' }));
    // It still closes back to the row that opened it.
    await user.keyboard('{Escape}');
    expect(document.activeElement).toBe(row('support.reply'));
  });

  it.each([['aria-current' as const], ['data-active' as const]])(
    'gives the focus to the picked row (%s) when the row that opened it has left the list',
    async (mark) => {
      const user = userEvent.setup();
      const { rerender } = render(<List rows={ROWS} mark={mark} />);
      row('support.reply').focus();
      await user.keyboard('{Enter}');
      await user.keyboard('j');
      rerender(<List rows={ROWS.slice(1)} mark={mark} />);
      expect(screen.queryByRole('button', { name: 'Open support.reply' })).toBeNull();
      await user.keyboard('{Escape}');
      expect(screen.queryByRole('complementary')).toBeNull();
      expect(document.activeElement).toBe(row('support.classify'));
    },
  );

  it('does not take the focus from a row a mouse press opened it from, and still gives it back on close', async () => {
    pressedByMouse();
    const user = userEvent.setup();
    render(<List rows={ROWS} />);
    await user.click(row('support.classify'));
    expect(screen.getByRole('complementary', { name: 'support.classify' })).toBeTruthy();
    expect(document.activeElement).toBe(row('support.classify'));
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(document.activeElement).toBe(row('support.classify'));
  });

  it('leaves the focus alone when it is elsewhere on the page as the peek closes', async () => {
    const user = userEvent.setup();
    render(<List rows={ROWS} />);
    row('support.reply').focus();
    await user.keyboard('{Enter}');
    const search = screen.getByRole('textbox', { name: 'Search' });
    search.focus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.activeElement).toBe(search);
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
