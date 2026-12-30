// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Dialog } from './form';
import { IdChip, Panel } from './kit';
import { Peek, PeekLayout } from './Peek';
import { StatusIcon } from './StatusIcon';
import { ToastHost } from './Toast';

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

  it('lays its bar out as status, title, id chip and meta, then position, previous and next, the actions, Copy link, the full page and close', async () => {
    const onCopyLink = vi.fn();
    const user = userEvent.setup();
    render(
      <Peek title="invoke_agent support-bot" position="1 of 14" onClose={nothing} onPrev={nothing} onNext={nothing}
        status={<StatusIcon tone="warn" label="Recovered" />} idChip="tr_8f3a61c2" meta="Dec 27, 00:40"
        expandHref="#/traces/t/tr_8f3a61c2" onCopyLink={onCopyLink} actions={<button type="button">Add to dataset</button>}>
        x
      </Peek>,
    );
    const bar = document.querySelector('.peek .ph')!;
    // The status and the title lead the bar, in a box of their own with the id; the facts come after it, and the
    // position and the moves end the title's place.
    expect([...bar.querySelector('.ph-t')!.children].map((c) => c.className)).toEqual(['pk-head', 'pk-go pk-meta', 'pk-go pk-pos', 'pk-nav', 'pk-brk']);
    expect([...bar.querySelector('.pk-head')!.children].map((c) => c.className)).toEqual(['pk-st', 'pk-t', 'pk-id']);
    // Every control and every fact of the bar, in the order a person reads them and Tab walks them.
    const parts = [...bar.querySelectorAll('button, a, kbd, .pk-pos, .pk-st, .pk-t, .pk-meta')].map((el) =>
      el.getAttribute('aria-label') ?? (el.matches('.pk-st') ? `status ${el.querySelector('[role="img"]')!.getAttribute('aria-label')}` : el.textContent));
    expect(parts).toEqual([
      'status Recovered', 'invoke_agent support-bot', 'Copy the id tr_8f3a61c2', 'Dec 27, 00:40',
      '1 of 14', 'Previous', 'K', 'Next', 'J', 'Add to dataset', 'Copy link', 'Open full page', 'Close',
    ]);
    // The peek's name is its title alone: the status, the id and the meta are not part of it.
    expect(screen.getByRole('complementary', { name: 'invoke_agent support-bot' })).toBeTruthy();
    expect(bar.querySelector('.pk-keys')!.getAttribute('aria-hidden')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Copy link' }));
    expect(onCopyLink).toHaveBeenCalledTimes(1);
  });

  it('draws its menu, the actions it is given as data, as small buttons before Copy link', async () => {
    const user = userEvent.setup();
    const edit = vi.fn();
    render(
      <Peek title="support-errors" onClose={nothing} link actions={<button type="button">Mute</button>}
        menu={[{ key: 'edit', label: 'Edit', run: edit }, { key: 'revert', label: 'Revert', icon: 'undo', run: nothing, disabled: true, reason: 'Only an admin can revert.' }]}>
        x
      </Peek>,
    );
    const bar = document.querySelector<HTMLElement>('.peek .ph')!;
    expect([...bar.querySelectorAll('button')].map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual(['Mute', 'Edit', 'Revert', 'Copy link', 'Close']);
    // In the bar an action is its word, as a screen's own button there is: the icon is the menu row's.
    const button = within(bar).getByRole('button', { name: 'Edit' });
    expect(button.className).toBe('btn out sm');
    expect(within(bar).getByRole('button', { name: 'Revert' }).querySelector('svg')).toBeNull();
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull();
    await user.click(button);
    expect(edit).toHaveBeenCalledTimes(1);
    // One that is off says why.
    const off = within(bar).getByRole('button', { name: 'Revert' }) as HTMLButtonElement;
    expect([off.disabled, off.title]).toEqual([true, 'Only an admin can revert.']);
  });

  it('draws an id that is a node as it is, and leaves out what it was not given', () => {
    const { rerender } = render(<Peek title="A cached answer" onClose={nothing} idChip={<IdChip value="key_4c1e9a02" label="key id" />}>x</Peek>);
    expect(screen.getByRole('button', { name: 'Copy the key id key_4c1e9a02' }).parentElement!.className).toBe('pk-id');
    rerender(<Peek title="A cached answer" onClose={nothing}>x</Peek>);
    const bar = document.querySelector('.peek .ph')!;
    expect(bar.querySelector('.pk-id, .pk-meta, .pk-st, .pk-pos, .pk-nav, .pk-link, .pk-back')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Copy link' })).toBeNull();
  });

  it('draws each fact of the meta as its own part of the bar, so a full bar drops them one at a time', () => {
    const { rerender } = render(<Peek title="support.reply" onClose={nothing} meta="Dec 27, 00:40">x</Peek>);
    const facts = () => [...document.querySelector('.peek .ph .pk-meta > span')!.children];
    // Text is one fact, in a part of its own.
    expect(facts().map((f) => [f.tagName, f.className, f.textContent])).toEqual([['SPAN', '', 'Dec 27, 00:40']]);
    // Several facts, however the screen groups them: each element is a part as it is, each text gets one, and
    // what draws nothing is no part.
    rerender(
      <Peek title="support.reply" onClose={nothing} meta={<><time title="Started, UTC">00:40:12</time>{false}<><a className="ent" href="#/traces/users/user-7">user-7</a>{null}sess-42</></>}>
        x
      </Peek>,
    );
    expect(facts().map((f) => [f.tagName, f.className, f.textContent])).toEqual([['TIME', '', '00:40:12'], ['A', 'ent', 'user-7'], ['SPAN', '', 'sess-42']]);
    expect(document.querySelector('.peek .ph .pk-meta')!.textContent).toBe('00:40:12user-7sess-42');
    // A meta that draws nothing has no place in the bar.
    rerender(<Peek title="support.reply" onClose={nothing} meta={<>{false}{null}</>}>x</Peek>);
    expect(document.querySelector('.peek .ph .pk-meta')).toBeNull();
  });

  it('keeps the id chip whole and puts it and the facts on a second line where one has no room; what gives way on the first is the keys, then action labels, then the title', async () => {
    const css = await sheet('peek.css');
    // The title's place is a size container: what goes follows the peek's own width, not the window's. With room
    // it is one line: the status, the title, the id and the facts, and the moves at its end.
    expect(css).toMatch(/\.peek \.ph-t\{display:flex;flex-wrap:wrap;align-items:center;gap:0 2px;flex:1 1 0;min-width:min\(240px,50%\);height:auto;min-height:30px;[^}]*container-type:inline-size/);
    // The box of the status, the title and the id is as wide as its words and no wider than what the facts and
    // the moves leave it: it starts from nothing, so a long title is cut and never pushes the moves off the line.
    expect(css).toContain('.pk-head{display:flex;align-items:center;gap:2px;flex:1 1 0;min-width:0;max-width:max-content;height:30px}');
    // The moves end the first line at every width: the first of them (the position, or Previous with none) takes
    // the room left before it, and the last key stands 12px before what follows the title's place.
    expect(css).toContain('.peek .pk-pos,.peek :not(.pk-pos) + .pk-nav > .pk-prev{margin-left:auto}');
    expect(css).toContain('.peek .pk-nav > .pk-keys:last-child{margin-right:6px}');
    // The bar is as tall as its lines, 44px with one, and its buttons stay on the first.
    expect(css).toContain('.peek .ph{align-items:flex-start;height:auto;min-height:44px;gap:2px;padding:7px 8px 6px 10px;min-width:0}');
    // Under 720px of room the bar always has two lines, whatever the title's length, so it keeps one height as J
    // and K move through a list: the first line's box is no box, the title takes the rest of that line before
    // the moves, and a break after them starts the line of the id chip, whole, and the facts. No width hides the
    // id or a fact. The position goes only under 280px.
    const wide = css.slice(css.indexOf('@media (min-width:768px){\n  @container'));
    expect(wide.slice(0, wide.indexOf('\n}\n') + 2)).toBe([
      '@media (min-width:768px){',
      '  @container (max-width:719px){',
      '    .pk-head{display:contents}',
      '    .pk-t{flex:1 1 0}',
      '    .pk-brk{display:block;flex-basis:100%;height:0}',
      '    .pk-id > *{order:1;max-width:100%}',
      '    .pk-meta{order:1}',
      '  }',
      '  @container (max-width:279px){',
      '    .pk-pos{display:none}',
      '  }',
      '}',
    ].join('\n'));
    // A key is whole or gone: its box is 1px wider than the key, so the bar's rounding does not take it. The keys
    // give way first, a million times before the title does: the list's footer says the keys too.
    expect(css).toContain('.pk-keys{flex:0 1000000 25px;margin-left:-2px;font-weight:400}');
    expect(css).toContain('.pk-keys > *{width:20px;padding:0;margin:0 4px 0 0}');
    // A key that is gone leaves no gap behind: its box takes back the line's 2px gap before it, so Previous and
    // Next stand 2px apart, not 4px.
    const [keys] = /\.pk-keys\{[^}]*\}/.exec(css)!;
    const [line] = /\.pk-head\{[^}]*\}/.exec(css)!;
    expect([/margin-left:(-?\d+)px/.exec(keys)![1], /[{;]gap:(\d+)px/.exec(line)![1]]).toEqual(['-2', '2']);
    expect(css).toContain('.pk-go{display:flex;flex-wrap:wrap;align-items:center;align-content:flex-start;flex:0 1 auto;height:28px;min-width:0;overflow:hidden}');
    // The id chip is never cut by the row: it does not shrink, and is as wide as its id or as its screen holds it,
    // 168px at most (a page header's width for an id). Cut to make room for the facts it read "4bf92…".
    expect(css).toContain('.pk-id > *{flex:none;max-width:min(100%,168px);margin-left:6px}');
    expect(css).not.toMatch(/\.pk-id > \.idchip/);
    // Every fact is shown: the facts are a line that wraps, 22px tall, and none is hidden with what does not fit.
    // A single fact wider than its line is cut inside it.
    expect(css).toContain('.pk-meta{flex:0 1 auto;max-width:100%;height:auto;min-height:22px;margin-left:-2px;overflow:visible;line-height:22px}');
    expect(css).toContain('.pk-meta > span{display:contents;font-size:12px;font-weight:400;color:var(--muted);white-space:nowrap}');
    expect(css).toContain('.pk-meta > span > *{flex:none;max-width:calc(100% - 8px);margin-left:8px;overflow:hidden;text-overflow:ellipsis}');
    // The parts of the first line stand 8px apart: the status after the back chevron, the id after the title.
    // The line's own 2px gap is part of each.
    expect(css).toContain('.pk-st{display:inline-flex;align-items:center;flex:none;margin:0 -2px 0 6px}');
    // The title stands 6px after its status mark, as a mark's word does. The position stands 8px after the
    // title and 5px before Previous.
    expect(css).toContain('.pk-t{flex:0 1 auto;min-width:0;margin-left:6px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.pk-pos > span{margin:0 3px 0 8px;font-size:12.5px;font-weight:400;color:var(--muted);white-space:nowrap}');
    // The position is never cut: it is whole until the rule above takes it.
    expect(css).toContain('.pk-pos{flex:none}');
    // A text button among the actions shrinks with an ellipsis, and keeps 36px.
    expect(css).toContain('.peek .ph > .btn{display:block;flex:0 1000 auto;min-width:36px;overflow:hidden;text-overflow:ellipsis;align-content:center}');
    // Close and the icons are flex:none items of the bar (kit.css, .ibtn), so nothing pushes them out of it.
    expect(await sheet('kit.css')).toMatch(/\.ibtn\{[^}]*flex:none\}/);
  });

  it('gives a phone a bar of two lines: the id and the meta under the title, and a text action on the title\'s line, whole and 36px tall', async () => {
    const css = await sheet('peek.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.peek .ph{flex-wrap:wrap;align-items:flex-start;height:auto;min-height:48px;');
    expect(phone).toContain('.pk-keys,.pk-pos,.pk-link{display:none}');
    expect(phone).toContain('.pk-brk{display:block;flex-basis:100%;height:0}');
    // The first line's box is no box on a phone: its parts and the facts are the title's place's own. Previous
    // and Next follow the title there too, and the id and the facts under them keep the place's whole width.
    expect(phone).toContain('.pk-head{display:contents}');
    // A text action stays on the title's line, with the icons: an opened alert had Edit alone on a line of its own
    // under the title. It is whole there, never a stub, and the title beside it is what is cut.
    expect(phone).toMatch(/\.peek \.ph > \.btn\{flex:none;height:36px;min-height:36px;margin:2px 0 0 4px;padding:0 12px\}/);
    expect(phone).not.toMatch(/\.peek \.ph > \.btn\{[^}]*order:/);
    // Only a picker with no icon to stand for it takes the line after.
    expect(phone).toContain('.pk-ab{display:block;flex-basis:100%;height:0;order:2}');
    expect(phone).toContain('.peek .ph .ibtn{width:40px;height:40px}');
    // Every fact is shown there, on as many lines as they take, and a long one is cut inside its line.
    expect(phone).toContain('.pk-meta{order:1;margin:2px 0 8px;line-height:22px;height:auto;min-height:22px}');
    expect(phone).toContain('.pk-meta > span > *{max-width:calc(100% - 8px);overflow:hidden;text-overflow:ellipsis}');
    // The rules that drop the facts and the id by the bar's width are not a phone's.
    expect(phone).not.toContain('@container');
  });

  it("draws a picker among the actions (a chart's range) as its icon on a phone, on the title's line", async () => {
    const { RangeChip } = await import('./RangeChip');
    render(
      <Peek title="Calls" onClose={nothing} onCopyLink={nothing}
        actions={<RangeChip value="7d" onChange={nothing} options={[{ value: '24h', label: 'Last 24 hours' }, { value: '7d', label: 'Last 7 days' }]} />}>
        x
      </Peek>,
    );
    // The chip is a part of the bar itself, a popover's wrapper around its picker button: what the rule names.
    const chip = screen.getByRole('button', { name: 'Time range: Last 7 days' });
    expect(chip.matches('.peek .ph > .pop-wrap > .btn.pick')).toBe(true);
    const css = await sheet('peek.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // It is as wide as its value, and beside the title it left the title two letters: there it is its icon, the size of
    // the bar's other icons. Its value stays in its name, and is ticked in the list it opens.
    expect(phone).toContain('.peek .ph > .pop-wrap > .pick:has(> svg + .pick-v){width:40px;height:40px;padding:0;background:none;box-shadow:none}');
    expect(phone).toContain('.pick:has(> svg + .pick-v) > :is(.pick-v,.pick-chev){display:none}');
    expect(chip.matches(':has(> svg + .pick-v)')).toBe(true);
    expect([...chip.children].filter((x) => !x.matches('.pick-v, .pick-chev')).map((x) => x.tagName.toLowerCase())).toEqual(['svg']);
    // One with no icon has nothing to be drawn as: it keeps its words, on the line after the title's.
    expect(phone).toContain('.peek .ph > .pop-wrap:has(> .pick > .pick-v:first-child){order:3;margin:0 0 6px 6px}');
    expect(phone).toContain('.peek .ph > .pop-wrap > .pick{height:36px}');
    expect(phone).toContain('.pk-ab{display:block;flex-basis:100%;height:0;order:2}');
    // At desktop widths it stays in the bar, among the actions.
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toContain('.pop-wrap');
  });

  it('starts at the top of a phone: the page header over the layout is not drawn while a peek covers the list', async () => {
    const css = await sheet('peek.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain(':has(> .peek-layout[data-peek]) > .hdr{display:none}');
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toContain('.hdr');
    // The rule names the shell's markup: a page is its header and, beside it, the layout. It holds while the peek
    // is open and lets go when it closes, so the header is back with the list.
    const Page = ({ open }: { open: boolean }) => (
      <div className="page">
        <header className="hdr">Calls</header>
        <PeekLayout peek={open ? <Peek title="support.reply" onClose={nothing}>x</Peek> : undefined}>list</PeekLayout>
      </div>
    );
    const { rerender } = render(<Page open />);
    const hidden = () => document.querySelector(':has(> .peek-layout[data-peek]) > .hdr');
    expect(hidden()).toBe(document.querySelector('.hdr'));
    rerender(<Page open={false} />);
    expect(hidden()).toBeNull();
    // A peek that floats (drawn in the list, not in the layout's slot) covers the page by itself: no header goes.
    rerender(<div className="page"><header className="hdr">Calls</header><PeekLayout><Peek title="support.reply" onClose={nothing}>x</Peek></PeekLayout></div>);
    expect(hidden()).toBeNull();
  });
});

describe('Peek on a phone', () => {
  afterEach(() => vi.unstubAllGlobals());
  const onPhone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));

  it('keeps Copy link within reach: in a More menu in its bar, where the icon has no room', async () => {
    onPhone();
    const user = userEvent.setup();
    const onCopyLink = vi.fn();
    const onClose = vi.fn();
    render(<Peek title="tr_8f3a61c2" onClose={onClose} onCopyLink={onCopyLink} expandHref="#/traces/t/tr_8f3a61c2">x</Peek>);
    const bar = screen.getByRole('complementary', { name: 'tr_8f3a61c2' }).querySelector('.ph')!;
    expect(screen.queryByRole('button', { name: 'Copy link' })).toBeNull();
    expect([...bar.querySelectorAll('.ibtn')].map((b) => b.getAttribute('aria-label'))).toEqual(['Open full page', 'More', 'Close']);
    await user.click(within(bar as HTMLElement).getByRole('button', { name: 'More' }));
    const row = screen.getByRole('menuitem', { name: 'Copy link' });
    expect(document.activeElement).toBe(row);
    // Escape closes the menu, not the peek.
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
    await user.click(within(bar as HTMLElement).getByRole('button', { name: 'More' }));
    await user.click(screen.getByRole('menuitem', { name: 'Copy link' }));
    expect(onCopyLink).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('folds its menu into More, before Copy link: no action has a line of its own under the title', async () => {
    onPhone();
    const user = userEvent.setup();
    const edit = vi.fn();
    render(<Peek title="support-errors" onClose={nothing} link menu={[{ key: 'edit', label: 'Edit', run: edit }]}>x</Peek>);
    const bar = screen.getByRole('complementary', { name: 'support-errors' }).querySelector<HTMLElement>('.ph')!;
    // The bar holds icons only: the title has the rest of its line.
    expect(bar.querySelector('.btn')).toBeNull();
    expect([...bar.querySelectorAll('.ibtn')].map((b) => b.getAttribute('aria-label'))).toEqual(['More', 'Close']);
    await user.click(within(bar).getByRole('button', { name: 'More' }));
    expect(screen.getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Edit', 'Copy link']);
    await user.click(screen.getByRole('menuitem', { name: 'Edit' }));
    expect(edit).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('has a More menu for its menu alone, with no link to copy', async () => {
    onPhone();
    const user = userEvent.setup();
    render(<Peek title="support-errors" onClose={nothing} menu={[{ key: 'edit', label: 'Edit', run: nothing }]}>x</Peek>);
    await user.click(screen.getByRole('button', { name: 'More' }));
    expect(screen.getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Edit']);
  });

  it('says "Copied the link." itself once the screen\'s copy settles, and that it could not when the copy is refused', async () => {
    const user = userEvent.setup();
    const copy = vi.fn<() => Promise<void>>(() => Promise.resolve());
    render(<><ToastHost /><Peek title="tr_8f3a61c2" onClose={nothing} onCopyLink={copy}>x</Peek></>);
    const said = () => [...document.querySelectorAll('.toast')].map((t) => [t.getAttribute('role'), t.querySelector('.toast-m')?.textContent ?? t.textContent]);
    await user.click(screen.getByRole('button', { name: 'Copy link' }));
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    expect(said().filter(([role]) => role === 'status')).toHaveLength(1);
    // The browser refused the clipboard: one failed line, and no "Copied".
    copy.mockImplementationOnce(() => Promise.reject(new Error('denied')));
    await user.click(screen.getByRole('button', { name: 'Copy link' }));
    expect((await screen.findByRole('alert')).textContent).toContain('Could not copy the link. Copy it from the address bar.');
    expect(said().filter(([role]) => role === 'status')).toHaveLength(1);
    // A browser with no clipboard throws at once, and this one has no other way to copy either: the same line.
    copy.mockImplementationOnce(() => { throw new TypeError('no clipboard'); });
    await user.click(screen.getByRole('button', { name: 'Copy link' }));
    await waitFor(() => expect(screen.getAllByRole('alert')).toHaveLength(2));
    for (const t of screen.getAllByRole('button', { name: 'Dismiss' })) await user.click(t);
  });

  // Plain HTTP on a host that is not localhost: the browser gives the page no clipboard, and the id chip beside
  // the link copies by a field nobody sees. field stands in for the browser's own copy of the selected text.
  describe('where the browser has no clipboard', () => {
    const exec = (document as { execCommand?: unknown }).execCommand;
    const clipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    afterEach(() => {
      (document as { execCommand?: unknown }).execCommand = exec;
      if (clipboard) Object.defineProperty(navigator, 'clipboard', clipboard);
      else delete (navigator as { clipboard?: unknown }).clipboard;
      window.location.hash = '';
    });
    const field = (ok = true) => {
      const copied: string[] = [];
      (document as { execCommand?: unknown }).execCommand = vi.fn(() => {
        const at = document.activeElement;
        if (ok && at instanceof HTMLTextAreaElement) copied.push(at.value);
        return ok;
      });
      return copied;
    };
    const noClipboard = () => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined });

    it('copies the link itself: the address of the page, by the field, and says "Copied the link."', async () => {
      window.location.hash = '#/calls/c_81';
      const user = userEvent.setup();
      noClipboard();
      const copied = field();
      render(<><ToastHost /><Peek title="support.reply" onClose={nothing} link>x</Peek></>);
      const button = screen.getByRole('button', { name: 'Copy link' });
      await user.click(button);
      expect(await screen.findByText('Copied the link.')).toBeTruthy();
      expect(copied).toEqual([window.location.href]);
      expect(window.location.href.endsWith('#/calls/c_81')).toBe(true);
      // The field is gone and the focus is back on the button.
      expect(document.querySelector('textarea')).toBeNull();
      expect(document.activeElement).toBe(button);
      await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    });

    it('copies by the field as well when a screen that copies for itself could not', async () => {
      window.location.hash = '#/traces?peek=tr_8f3a61c2';
      const user = userEvent.setup();
      noClipboard();
      const copied = field();
      // What screens passed before the peek copied: it throws where navigator.clipboard is undefined.
      render(<><ToastHost /><Peek title="tr_8f3a61c2" onClose={nothing} onCopyLink={() => navigator.clipboard.writeText(location.href)}>x</Peek></>);
      await user.click(screen.getByRole('button', { name: 'Copy link' }));
      expect(await screen.findByText('Copied the link.')).toBeTruthy();
      expect(copied).toEqual([window.location.href]);
      expect(screen.queryByRole('alert')).toBeNull();
      await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    });

    it('says it could not only when the field copied nothing either', async () => {
      const user = userEvent.setup();
      noClipboard();
      field(false);
      render(<><ToastHost /><Peek title="support.reply" onClose={nothing} link>x</Peek></>);
      await user.click(screen.getByRole('button', { name: 'Copy link' }));
      expect((await screen.findByRole('alert')).textContent).toContain('Could not copy the link. Copy it from the address bar.');
      expect(screen.queryByText('Copied the link.')).toBeNull();
      await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    });
  });

  it('copies the link itself by the clipboard where the browser has one, and by the field when the clipboard refuses', async () => {
    window.location.hash = '#/calls/c_81';
    const user = userEvent.setup();
    const writeText = vi.fn<(text: string) => Promise<void>>(() => Promise.resolve());
    vi.spyOn(navigator, 'clipboard', 'get').mockReturnValue({ writeText } as unknown as Clipboard);
    const exec = (document as { execCommand?: unknown }).execCommand;
    const execCommand = vi.fn(() => true);
    (document as { execCommand?: unknown }).execCommand = execCommand;
    try {
      render(<><ToastHost /><Peek title="support.reply" onClose={nothing} link>x</Peek></>);
      await user.click(screen.getByRole('button', { name: 'Copy link' }));
      expect(await screen.findByText('Copied the link.')).toBeTruthy();
      expect(writeText.mock.calls).toEqual([[window.location.href]]);
      expect(execCommand).not.toHaveBeenCalled();
      await user.click(screen.getByRole('button', { name: 'Dismiss' }));
      await waitFor(() => expect(screen.queryByText('Copied the link.')).toBeNull());
      // The page is not allowed the clipboard this time.
      writeText.mockImplementationOnce(() => Promise.reject(new Error('denied')));
      await user.click(screen.getByRole('button', { name: 'Copy link' }));
      expect(await screen.findByText('Copied the link.')).toBeTruthy();
      expect(execCommand.mock.calls).toEqual([['copy']]);
      await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    } finally {
      (document as { execCommand?: unknown }).execCommand = exec;
      window.location.hash = '';
    }
  });

  it('copies another address when link names one', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn<(text: string) => Promise<void>>(() => Promise.resolve());
    vi.spyOn(navigator, 'clipboard', 'get').mockReturnValue({ writeText } as unknown as Clipboard);
    render(<><ToastHost /><Peek title="support.reply" onClose={nothing} link="http://bobr.example/#/calls/c_81">x</Peek></>);
    await user.click(screen.getByRole('button', { name: 'Copy link' }));
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    expect(writeText.mock.calls).toEqual([['http://bobr.example/#/calls/c_81']]);
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
  });

  it('leaves the saying to a screen whose onCopyLink answers nothing: it has said so itself', async () => {
    const user = userEvent.setup();
    const copy = vi.fn(() => undefined);
    render(<><ToastHost /><Peek title="tr_8f3a61c2" onClose={nothing} onCopyLink={copy}>x</Peek></>);
    await user.click(screen.getByRole('button', { name: 'Copy link' }));
    await act(async () => { await Promise.resolve(); });
    expect(copy).toHaveBeenCalledTimes(1);
    expect(document.querySelector('.toast')).toBeNull();
  });

  it('says it from the More menu on a phone too', async () => {
    onPhone();
    const user = userEvent.setup();
    render(<><ToastHost /><Peek title="tr_8f3a61c2" onClose={nothing} onCopyLink={() => Promise.resolve()}>x</Peek></>);
    await user.click(screen.getByRole('button', { name: 'More' }));
    await user.click(screen.getByRole('menuitem', { name: 'Copy link' }));
    expect(await screen.findByText('Copied the link.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
  });

  it('has no More menu with no link to copy, and none on a wide screen, where Copy link is its own button', () => {
    const { unmount } = render(<Peek title="tr_8f3a61c2" onClose={nothing} onCopyLink={nothing}>x</Peek>);
    expect(screen.getByRole('button', { name: 'Copy link' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull();
    unmount();
    onPhone();
    render(<Peek title="tr_8f3a61c2" onClose={nothing}>x</Peek>);
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull();
  });

  it('opens the menu under its button, inside the screen, from the right edge', async () => {
    const css = await sheet('peek.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.peek .ph > .more .more-list{min-width:200px}');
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

describe('a Peek that floats', () => {
  it('lies over a scrim that dims the page and closes it on a press, as the mock\'s expanded chart does', async () => {
    const onClose = vi.fn();
    const { container } = render(<main className="main"><p>the dashboard</p><Peek title="Cost by operation" onClose={onClose}>x</Peek></main>);
    const scrim = container.querySelector('.pk-scrim')!;
    // The scrim comes right before the peek, so the peek is drawn over it.
    expect(scrim.nextElementSibling).toBe(screen.getByRole('complementary', { name: 'Cost by operation' }));
    // It is nothing to a screen reader and no stop for Tab: Escape and Close are the peek's.
    expect(scrim.getAttribute('aria-hidden')).toBe('true');
    fireEvent.mouseDown(scrim);
    expect(onClose).toHaveBeenCalledTimes(1);
    const css = await sheet('peek.css');
    // Over the whole page area, the header too, under the peek (z-index 10); half the scrim, as the mock draws it.
    expect(css).toContain('.pk-scrim{position:absolute;inset:0;z-index:9;background:var(--scrim);opacity:.5;animation:pfade 200ms var(--ease) backwards}');
    // On a phone the peek is the whole screen, with nothing left to dim.
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.pk-scrim{display:none}');
  });

  it('has no scrim beside its list, where the list stays in use', () => {
    const { container } = render(<PeekLayout peek={<Peek title="support.reply" onClose={nothing}>x</Peek>}><ul><li>row</li></ul></PeekLayout>);
    expect(container.querySelector('.pk-scrim')).toBeNull();
  });

  it('floats, with its scrim and no back chevron, when it is drawn inside the list and not as the layout\'s peek', () => {
    // A chart of a row expanded over the list: it is not the detail the layout makes room for.
    const { container } = render(
      <PeekLayout toolbar={<Peek title="In the toolbar" onClose={nothing}>x</Peek>}>
        <Peek title="Cost by operation" onClose={nothing}>x</Peek>
      </PeekLayout>,
    );
    expect(container.querySelectorAll('.pk-scrim').length).toBe(2);
    expect(screen.queryByRole('button', { name: 'Back to the list' })).toBeNull();
    expect(container.querySelector('.peek-layout > .panel.peek')).toBeNull();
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
    // The title comes before previous and next, so Tab from it goes to Next (Previous is off on the first row),
    // then on to close.
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Next' }));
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
  });

  it('gives the focus to the row shown last on close, not to the row first opened', async () => {
    const user = userEvent.setup();
    render(<List rows={ROWS} />);
    row('support.reply').focus();
    await user.keyboard('{Enter}');
    await user.keyboard('j');
    await user.keyboard('j');
    expect(screen.getByRole('complementary', { name: 'docs.extract' })).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.activeElement).toBe(row('docs.extract'));
  });

  it('below 1150px, where the peek covers its list, gives the focus to the row shown last once the list is drawn again', async () => {
    const user = userEvent.setup();
    // A browser gives no focus to what is not drawn: the list is display:none while the layout is marked
    // data-peek, which it still is as the closing peek leaves the page.
    const focus = HTMLElement.prototype.focus;
    vi.spyOn(HTMLElement.prototype, 'focus').mockImplementation(function (this: HTMLElement, o?: FocusOptions) {
      if (this.closest('.peek-layout[data-peek] .peek-list')) return;
      focus.call(this, o);
    });
    render(<List rows={ROWS} />);
    focus.call(row('support.reply'));
    await user.keyboard('{Enter}');
    await user.keyboard('j');
    expect(screen.getByRole('complementary', { name: 'support.classify' })).toBeTruthy();
    await user.keyboard('{Escape}');
    await act(async () => {
      await new Promise((r) => setTimeout(r, 30));
    });
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(document.activeElement).toBe(row('support.classify'));
  });

  it('leaves the focus where a person put it while the covered list was still hidden', async () => {
    const user = userEvent.setup();
    const focus = HTMLElement.prototype.focus;
    vi.spyOn(HTMLElement.prototype, 'focus').mockImplementation(function (this: HTMLElement, o?: FocusOptions) {
      if (this.closest('.peek-layout[data-peek] .peek-list')) return;
      focus.call(this, o);
    });
    render(<List rows={ROWS} />);
    focus.call(row('support.reply'));
    await user.keyboard('{Enter}');
    await user.keyboard('{Escape}');
    // The focus moved on before the list came back: it is not taken away.
    focus.call(screen.getByLabelText('Search'));
    await act(async () => {
      await new Promise((r) => setTimeout(r, 30));
    });
    expect(document.activeElement).toBe(screen.getByLabelText('Search'));
  });

  it('gives the focus to the row shown last when a toolbar stands above the list too', async () => {
    const user = userEvent.setup();
    function WithBar() {
      const [at, setAt] = useState<string>();
      const i = at === undefined ? -1 : ROWS.indexOf(at);
      const peek = at !== undefined && (
        <Peek title={at} onClose={() => setAt(undefined)} onNext={i < ROWS.length - 1 ? () => setAt(ROWS[i + 1]) : undefined}>x</Peek>
      );
      return (
        <PeekLayout peek={peek} toolbar={<div role="toolbar" aria-label="Traces">Search</div>}>
          {ROWS.map((r) => <button key={r} type="button" aria-current={r === at ? 'true' : undefined} onClick={() => setAt(r)}>{`Open ${r}`}</button>)}
        </PeekLayout>
      );
    }
    render(<WithBar />);
    row('support.reply').focus();
    await user.keyboard('{Enter}');
    await user.keyboard('j');
    await user.keyboard('{Escape}');
    expect(document.activeElement).toBe(row('support.classify'));
  });

  it('gives the focus back to what opened it when no row is marked', async () => {
    const user = userEvent.setup();
    function Alone() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>Open the peek</button>
          {open && <Peek title="A cached answer" onClose={() => setOpen(false)}>x</Peek>}
        </>
      );
    }
    render(<Alone />);
    screen.getByRole('button', { name: 'Open the peek' }).focus();
    await user.keyboard('{Enter}');
    await user.keyboard('{Escape}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Open the peek' }));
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

  it('draws a toolbar above the list inside itself, so the toolbar knows a peek is open', () => {
    // The toolbar stood outside the layout, so its pk-hide parts never folded beside a peek.
    const bar = (
      <div role="toolbar" aria-label="Traces">
        <input aria-label="Search traces" />
        <button type="button" className="pk-hide">Add filter</button>
      </div>
    );
    const { container, rerender } = render(<PeekLayout toolbar={bar}><table aria-label="Traces" /></PeekLayout>);
    const root = container.querySelector('.peek-layout')!;
    const toolbar = screen.getByRole('toolbar', { name: 'Traces' });
    expect(toolbar.closest('.peek-layout')).toBe(root);
    expect(toolbar.closest('[data-peek]')).toBeNull();
    // The toolbar, then the list, in one column; the peek beside both.
    expect([...root.children].map((el) => el.className)).toEqual(['peek-side']);
    expect([...root.firstElementChild!.children].map((el) => el.className)).toEqual(['peek-tb', 'peek-list']);
    rerender(<PeekLayout toolbar={bar} peek={<Peek title="support.reply" onClose={nothing}>x</Peek>}><table aria-label="Traces" /></PeekLayout>);
    expect(screen.getByRole('button', { name: 'Add filter' }).closest('[data-peek]')).toBe(root);
    expect([...root.children].map((el) => el.classList[0])).toEqual(['peek-side', 'panel']);
    expect(root.querySelector('.peek-side > .peek-list table')).toBeTruthy();
  });

  it('keeps only the kept columns beside a peek, narrows the list for a wide one, and gives a phone the peek alone', async () => {
    // The table's own sheet hides the cells a peek leaves no room for; the layout's marks are the ones it reads.
    expect(await sheet('datatable.css')).toContain('.peek-layout[data-peek] .peek-list .dtbl:has(> colgroup > [data-keep]) > * > tr > :not([data-keep]){display:none}');
    const css = await sheet('peek.css');
    // The fold is for the list side: a marked part inside the peek's own panel stays.
    expect(css).toContain('.peek-layout[data-peek] .pk-hide:not(.panel *,.seg-sel,.tb > .tb-p > .fbld-wrap,.tb > .tb-p > .tb-chips){display:none !important}');
    expect(css).toContain('.peek-layout[data-peek]:has(> .panel.peek.wide) > .peek-list{flex:0 0 304px}');
    expect(css).toContain('.peek-layout[data-peek]:has(> .panel.peek.wide) > .peek-side{flex:0 0 304px}');
  });

  it('covers the list below 1150px, where the two have no room side by side, with a back chevron to return', async () => {
    // Between 768px and 1150px the picked step was 40 to 250px wide, and at 768px Close was off screen.
    const css = await sheet('peek.css');
    const narrow = css.slice(css.indexOf('@media (max-width:1149px)'), css.indexOf('@media (max-width:767px)'));
    expect(narrow).toContain('.peek-layout[data-peek] > .peek-list,.peek-layout[data-peek] > .peek-side{display:none}');
    expect(narrow).toContain('.peek-layout > .panel.peek,.peek-layout > .panel.peek.wide{flex:1 1 auto;border-left:0}');
    expect(narrow).toContain('.peek-layout > .panel.peek .pk-back{display:inline-flex}');
    // Anywhere else the chevron is not drawn.
    expect(css).toContain('.pk-back{display:none}');
    // On a phone the chevron is the close, so the cross gives its room to the title.
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.peek-layout > .panel.peek .ph > .ibtn[aria-label="Close"]{display:none}');
  });

  it('has the back chevron only for a peek in a layout, and it closes the peek', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<Peek title="support.reply" onClose={onClose}>x</Peek>);
    expect(screen.queryByRole('button', { name: 'Back to the list' })).toBeNull();
    rerender(<PeekLayout peek={<Peek title="support.reply" onClose={onClose} onNext={nothing}>x</Peek>}><table aria-label="Traces" /></PeekLayout>);
    const back = screen.getByRole('button', { name: 'Back to the list' });
    // It is first in the bar, before the title and the moves.
    expect(document.querySelector('.peek .ph')!.querySelector('button')).toBe(back);
    await user.click(back);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
