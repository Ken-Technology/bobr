// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Field, Panel } from './kit';
import { Combobox, MultiSelect, type Option } from './Combobox';

const MODELS: Option[] = [
  { value: 'large-2', label: 'Large 2', hint: 'demo vendor', group: 'Text' },
  { value: 'small-1', label: 'Small 1', hint: 'cheap and fast', group: 'Text' },
  { value: 'vision-3', label: 'Vision 3', hint: 'reads images', group: 'Images' },
  { value: 'old-0', label: 'Old 0', disabled: true, group: 'Text' },
];

const MANY: Option[] = Array.from({ length: 2000 }, (_, i) => ({ value: `opt-${i}` }));

function One(props: Partial<Parameters<typeof Combobox>[0]> & { seen?: (string | null)[]; start?: string | null }) {
  const { seen = [], start = null, options = MODELS, ...rest } = props;
  const [v, setV] = useState<string | null>(start);
  return (
    <Field label="Model">
      <Combobox {...rest} options={options} value={v} onChange={(x) => { seen.push(x); setV(x); }} />
    </Field>
  );
}

function Many(props: Partial<Parameters<typeof MultiSelect>[0]> & { seen?: string[][]; start?: string[]; error?: string }) {
  const { seen = [], start = [], options = MODELS, error, ...rest } = props;
  const [v, setV] = useState<string[]>(start);
  return (
    <Field label="Models" error={error}>
      <MultiSelect {...rest} options={options} value={v} onChange={(x) => { seen.push(x); setV(x); }} />
    </Field>
  );
}

const names = () => screen.queryAllByRole('option').map((o) => o.getAttribute('data-value'));

describe('Combobox', () => {
  it('brings an opened list into view, and opens it upward when there is no room below', async () => {
    const user = userEvent.setup();
    const rect = (top: number, bottom: number) => ({ top, bottom, left: 0, right: 300, width: 300, height: bottom - top, x: 0, y: top, toJSON: () => ({}) });
    // The field sits at 700-732 and its list, 280 high, would end at 1016, under the bottom of what can be seen.
    let shift = 0;
    const spy = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      if (this.classList.contains('combo')) return rect(700 - shift, 732 - shift) as DOMRect;
      if (this.classList.contains('scroller')) return rect(52, 764) as DOMRect;
      return rect(0, 0) as DOMRect;
    });
    const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')!;
    Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
      configurable: true,
      get(this: HTMLElement) {
        return this.classList.contains('combo-pop') ? 280 : 0;
      },
    });
    try {
      // In a drawer's scroll area, which ends above its footer at 764: it scrolls down by what is cut off.
      let top = 0;
      const { unmount } = render(<div className="scroller" style={{ overflowY: 'auto' }}><One /></div>);
      const scroller = document.querySelector('.scroller') as HTMLElement;
      Object.defineProperty(scroller, 'scrollTop', {
        get: () => top,
        set: (v: number) => {
          top = v;
          shift = v;
        },
      });
      await user.click(screen.getByRole('combobox', { name: 'Model' }));
      // Scrolled by what is cut off, and a little room: the list ends 4px above the footer, and opens down.
      expect(top).toBe(732 + 4 + 280 + 4 - 764);
      expect(document.querySelector('.combo-pop')!.classList.contains('up')).toBe(false);
      unmount();

      // At the foot of a page that cannot scroll, it opens upward, where there is more room.
      shift = 0;
      render(<div style={{ overflow: 'hidden' }}><One /></div>);
      await user.click(screen.getByRole('combobox', { name: 'Model' }));
      expect(document.querySelector('.combo-pop')!.classList.contains('up')).toBe(true);
    } finally {
      spy.mockRestore();
      Object.defineProperty(HTMLElement.prototype, 'offsetHeight', height);
    }
  });

  it('keeps a list wider than its field inside the window: no wider than its room, and slid back by what would leave it at the right', async () => {
    const user = userEvent.setup();
    // A 390px window. The field is in the right column, 220 to 376, and its list asks for 260px: 220 to 480.
    const where = { left: 220, right: 480 };
    const rect = (left: number, right: number) => ({ top: 100, bottom: 132, left, right, width: right - left, height: 32, x: left, y: 100, toJSON: () => ({}) });
    const spy = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      return (this.classList.contains('combo-pop') ? rect(where.left, where.right) : rect(220, 376)) as DOMRect;
    });
    const wide = vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(390);
    try {
      const { unmount } = render(<One />);
      await user.click(screen.getByRole('combobox', { name: 'Model' }));
      const pop = document.querySelector('.combo-pop') as HTMLElement;
      // 8px are kept to each side of the window.
      expect(pop.style.maxWidth).toBe('374px');
      expect(pop.style.translate).toBe('-98px');
      unmount();
      // A list that ends inside the window stays under its field's left edge.
      Object.assign(where, { left: 16, right: 276 });
      render(<One />);
      await user.click(screen.getByRole('combobox', { name: 'Model' }));
      expect((document.querySelector('.combo-pop') as HTMLElement).style.translate).toBe('');
    } finally {
      spy.mockRestore();
      wide.mockRestore();
    }
  });

  it('lets the list be wider than its field on a phone, as wide as its longest line, by its stylesheet', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/combobox.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // At every width it is under the field, edge to edge.
    expect(css).toContain('.combo-pop{position:absolute;top:calc(100% + 4px);left:0;right:0;');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.combo-pop{right:auto;width:max-content;min-width:100%;max-width:calc(100vw - 16px)}');
  });

  it('with nothing picked is an empty field like the others, not a disabled one: white, the same ring, its placeholder in the placeholder tone', async () => {
    const { container, rerender } = render(<Field label="Model"><Combobox value={null} options={MODELS} onChange={() => undefined} placeholder="Not set" /></Field>);
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    expect([input.value, input.placeholder, input.disabled]).toEqual(['', 'Not set', false]);
    expect(container.querySelector('.combo-box')!.className).toBe('combo-box');
    // Only a disabled box is dimmed.
    rerender(<Field label="Model"><Combobox value={null} options={MODELS} onChange={() => undefined} placeholder="Not set" disabled /></Field>);
    expect(container.querySelector('.combo-box')!.className).toBe('combo-box off');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const read = (name: string) => fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const css = read('combobox.css');
    // The fill of a text field and of a select (.input in kit.css), and no fill of its own on the input inside.
    expect(read('kit.css')).toMatch(/\.input\{[^}]*background:var\(--surface\)/);
    expect(css).toMatch(/\.combo-box\{[^}]*background:var\(--surface\)/);
    expect(css).toMatch(/\.combo-in\{[^}]*background:transparent/);
    // The tone of a select with nothing picked (.sel-ph) and of a search field's placeholder.
    expect(css).toContain('.combo-in::placeholder,.combo-multi-in::placeholder{color:var(--faint)}');
    expect(read('form.css')).toContain('.sel-in.sel-ph{color:var(--faint)}');
    // One ring for every field, drawn in one place.
    expect(read('form.css')).toContain(':root :is(.input,.combo-box,.combo-multi){box-shadow:inset 0 0 0 1px var(--line-strong)}');
    // Nothing but .off dims the box, and nothing tints it.
    expect(css.match(/[^{}]*\{[^}]*opacity:\.5[^}]*\}/g)!.map((r) => r.trim())).toEqual(['.combo-box.off,.combo-multi.off{opacity:.5;cursor:default}']);
    expect(css.match(/\.combo-(?:box|multi)(?![-\w])[^{}]*\{[^}]*background:[^;}]*/g)!.every((r) => r.endsWith('background:var(--surface)'))).toBe(true);
  });

  it('filters by value, label and hint as you type', async () => {
    const user = userEvent.setup();
    render(<One />);
    const input = screen.getByRole('combobox', { name: 'Model' });
    expect(input.getAttribute('aria-expanded')).toBe('false');
    await user.type(input, 'large');
    expect(input.getAttribute('aria-expanded')).toBe('true');
    expect(names()).toEqual(['large-2']);
    await user.clear(input);
    await user.type(input, 'Vision');
    expect(names()).toEqual(['vision-3']);
    await user.clear(input);
    await user.type(input, 'cheap');
    expect(names()).toEqual(['small-1']);
    await user.clear(input);
    await user.type(input, 'nothing like it');
    expect(names()).toEqual([]);
    expect(screen.getByText('No matches.')).toBeTruthy();
  });

  it('groups the list and picks by keyboard, skipping a disabled option', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<One seen={seen} />);
    const input = screen.getByRole('combobox', { name: 'Model' });
    input.focus();
    await user.keyboard('{ArrowDown}');
    expect(screen.getByRole('listbox')).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Text' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Images' })).toBeTruthy();
    expect(names()).toEqual(['large-2', 'small-1', 'old-0', 'vision-3']);
    const active = () => document.getElementById(input.getAttribute('aria-activedescendant')!)?.getAttribute('data-value');
    expect(active()).toBe('large-2');
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(active()).toBe('vision-3');
    await user.keyboard('{ArrowUp}');
    expect(active()).toBe('small-1');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['small-1']);
    expect((input as HTMLInputElement).value).toBe('Small 1');
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('opens on a click with no option on, so Enter and Tab pick nothing', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<><One seen={seen} /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Model' });
    await user.click(input);
    expect(input.getAttribute('aria-controls')).toBe(screen.getByRole('listbox').id);
    expect(input.getAttribute('aria-activedescendant')).toBeNull();
    await user.keyboard('{Enter}');
    expect(seen).toEqual([]);
    await user.keyboard('{ArrowUp}');
    expect(document.getElementById(input.getAttribute('aria-activedescendant')!)?.getAttribute('data-value')).toBe('vision-3');
    await user.keyboard('{Escape}');
    await user.click(input);
    await user.tab();
    expect(seen).toEqual([]);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Next' }));
  });

  it('picks with the mouse and not a disabled option', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<One seen={seen} />);
    const input = screen.getByRole('combobox', { name: 'Model' });
    await user.click(input);
    await user.click(screen.getByRole('option', { name: /Old 0/ }));
    expect(seen).toEqual([]);
    await user.click(screen.getByRole('option', { name: /Vision 3/ }));
    expect(seen).toEqual(['vision-3']);
    expect(document.activeElement).toBe(input);
  });

  it('closes on Escape, keeps the value and leaves the panel open', async () => {
    const seen: (string | null)[] = [];
    const onPanel = vi.fn();
    const user = userEvent.setup();
    render(<Panel title="Edit" onClose={onPanel}><One seen={seen} start="large-2" /></Panel>);
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    expect(input.value).toBe('Large 2');
    await user.clear(input);
    await user.type(input, 'sma');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(input.value).toBe('Large 2');
    expect(onPanel).not.toHaveBeenCalled();
    expect(seen).toEqual([]);
    await user.keyboard('{Escape}');
    expect(onPanel).toHaveBeenCalledTimes(1);
  });

  it('takes the highlighted option on Tab and moves on', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    const { unmount } = render(<><One seen={seen} /><button type="button">Next</button></>);
    await user.type(screen.getByRole('combobox', { name: 'Model' }), 'vis');
    await user.tab();
    expect(seen).toEqual(['vision-3']);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Next' }));
    unmount();
    // With allowCustom the typed text is lit first; the arrow keys move to the option.
    render(<><One seen={seen} allowCustom /><button type="button">Next</button></>);
    await user.type(screen.getByRole('combobox', { name: 'Model' }), 'vis{ArrowDown}');
    await user.tab();
    expect(seen).toEqual(['vision-3', 'vision-3']);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Next' }));
  });

  it('draws 50 of 2,000 options at first and says how many more', async () => {
    const user = userEvent.setup();
    render(<One options={MANY} />);
    const input = screen.getByRole('combobox', { name: 'Model' });
    await user.click(input);
    expect(screen.getAllByRole('option')).toHaveLength(50);
    expect(screen.getByText(/1,950 more/)).toBeTruthy();
    await user.type(input, 'opt-19');
    // opt-19, opt-190..199 and opt-1900..1999
    expect(screen.getAllByRole('option')).toHaveLength(50);
    expect(screen.getByText(/61 more/)).toBeTruthy();
    await user.type(input, '99');
    expect(names()).toEqual(['opt-1999']);
    expect(screen.queryByText(/more/)).toBeNull();
  });

  it('reaches every option by scrolling: the next 50 are drawn when the list is at its end', async () => {
    const user = userEvent.setup();
    const seen: (string | null)[] = [];
    render(<One seen={seen} options={MANY.slice(0, 120)} />);
    await user.click(screen.getByRole('combobox', { name: 'Model' }));
    const list = screen.getByRole('listbox');
    expect(names()).toHaveLength(50);
    expect(screen.getByText('70 more. Type to narrow the list.')).toBeTruthy();
    // jsdom lays nothing out: the list is told its sizes. Scrolled half way, nothing is added.
    const sizes = (top: number, height: number) => {
      Object.defineProperty(list, 'clientHeight', { value: 280, configurable: true });
      Object.defineProperty(list, 'scrollHeight', { value: height, configurable: true });
      list.scrollTop = top;
      fireEvent.scroll(list);
    };
    sizes(600, 1750);
    expect(names()).toHaveLength(50);
    sizes(1440, 1750);
    expect(names()).toHaveLength(100);
    expect(screen.getByText('20 more. Type to narrow the list.')).toBeTruthy();
    sizes(3200, 3500);
    expect(names()).toHaveLength(120);
    expect(screen.queryByText(/more\./)).toBeNull();
    // the last option of all can be picked
    await user.click(screen.getByRole('option', { name: 'opt-119' }));
    expect(seen).toEqual(['opt-119']);
    // opened again, the list starts over at its first 50, with the picked option before them
    await user.click(screen.getByRole('combobox', { name: 'Model' }));
    expect(names()).toHaveLength(51);
    expect(names()[0]).toBe('opt-119');
  });

  it('reaches every option by the arrow keys: a row past the last one drawn is drawn', async () => {
    const user = userEvent.setup();
    const seen: (string | null)[] = [];
    render(<One seen={seen} options={MANY.slice(0, 120)} />);
    const input = screen.getByRole('combobox', { name: 'Model' });
    input.focus();
    // the first press opens the list on its first row; 50 more reach the 51st, one past what was drawn
    await user.keyboard('{ArrowDown}'.repeat(51));
    expect(names().length).toBeGreaterThan(50);
    expect(document.getElementById(input.getAttribute('aria-activedescendant')!)!.getAttribute('data-value')).toBe('opt-50');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['opt-50']);
    // Up from no row (a list a click opened) starts at the bottom of the whole list
    cleanup();
    render(<One options={MANY.slice(0, 120)} />);
    const again = screen.getByRole('combobox', { name: 'Model' });
    await user.click(again);
    await user.keyboard('{ArrowUp}');
    expect(document.getElementById(again.getAttribute('aria-activedescendant')!)!.getAttribute('data-value')).toBe('opt-119');
    expect(names()).toHaveLength(120);
  });

  it('lets the multi-select reach every option too', async () => {
    const user = userEvent.setup();
    const seen: string[][] = [];
    render(<Many seen={seen} options={MANY.slice(0, 80)} />);
    await user.click(screen.getByRole('combobox', { name: 'Models' }));
    expect(names()).toHaveLength(50);
    fireEvent.scroll(screen.getByRole('listbox'));
    expect(names()).toHaveLength(80);
    await user.click(screen.getByRole('option', { name: 'opt-79' }));
    expect(seen).toEqual([['opt-79']]);
  });

  it('takes typed text only with allowCustom', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    const { unmount } = render(<One seen={seen} />);
    let input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    await user.type(input, 'my-model{Enter}');
    expect(seen).toEqual([]);
    await user.tab();
    expect(input.value).toBe('');
    unmount();

    render(<One seen={seen} allowCustom />);
    input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    await user.type(input, 'my-model');
    expect(screen.getByRole('option', { name: /my-model/ })).toBeTruthy();
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['my-model']);
    expect(input.value).toBe('my-model');
  });

  it('clears with its clear button', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<One seen={seen} start="large-2" clearable />);
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(seen).toEqual([null]);
    expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('combobox', { name: 'Model' }));
  });

  it('shows a value that is not an option, and says when it is loading', async () => {
    const user = userEvent.setup();
    render(<One start="custom-9" options={[]} loading emptyText="No models yet." />);
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    expect(input.value).toBe('custom-9');
    await user.click(input);
    expect(screen.getByText('Loading...')).toBeTruthy();
    expect(screen.queryByText('No models yet.')).toBeNull();
  });
});

describe('MultiSelect', () => {
  it('adds a chip and removes it with its button', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Many seen={seen} />);
    const input = screen.getByRole('combobox', { name: 'Models' });
    await user.type(input, 'small');
    await user.keyboard('{Enter}');
    expect(seen.at(-1)).toEqual(['small-1']);
    expect((input as HTMLInputElement).value).toBe('');
    expect(screen.getByRole('listbox').getAttribute('aria-multiselectable')).toBe('true');
    await user.click(screen.getByRole('option', { name: /Large 2/ }));
    expect(seen.at(-1)).toEqual(['small-1', 'large-2']);
    expect(screen.getByRole('option', { name: /Large 2/ }).getAttribute('aria-selected')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Remove Small 1' }));
    expect(seen.at(-1)).toEqual(['large-2']);
    expect(document.activeElement).toBe(input);
  });

  it('removes the last chip with Backspace in an empty input', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Many seen={seen} start={['large-2', 'vision-3']} />);
    const input = screen.getByRole('combobox', { name: 'Models' });
    await user.type(input, 'x{Backspace}');
    expect(seen).toEqual([]);
    await user.keyboard('{Backspace}');
    expect(seen.at(-1)).toEqual(['large-2']);
    expect(screen.queryByRole('button', { name: 'Remove Vision 3' })).toBeNull();
  });

  it('removes one chip when Backspace is held down', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Many seen={seen} start={['large-2', 'small-1', 'vision-3']} />);
    screen.getByRole('combobox', { name: 'Models' }).focus();
    await user.keyboard('{Backspace>3/}');
    expect(seen).toEqual([['large-2', 'small-1']]);
  });

  it('picks nothing on Enter in a list a click opened', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Many seen={seen} />);
    await user.click(screen.getByRole('combobox', { name: 'Models' }));
    await user.keyboard('{Enter}');
    expect(seen).toEqual([]);
    await user.keyboard('{ArrowDown}{Enter}');
    expect(seen.at(-1)).toEqual(['large-2']);
  });

  it('honours max', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Many seen={seen} start={['large-2']} max={1} />);
    const input = screen.getByRole('combobox', { name: 'Models' });
    await user.click(input);
    const small = screen.getByRole('option', { name: /Small 1/ });
    expect(small.getAttribute('aria-disabled')).toBe('true');
    await user.click(small);
    expect(seen).toEqual([]);
    expect(screen.getByText(/at most 1/i)).toBeTruthy();
    await user.click(screen.getByRole('option', { name: /Large 2/ }));
    expect(seen.at(-1)).toEqual([]);
  });

  it('adds typed text with allowCustom on Enter, and on leaving only when it names an option', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<><Many seen={seen} allowCustom /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Models' }) as HTMLInputElement;
    await user.type(input, 'team-a{Enter}');
    expect(seen.at(-1)).toEqual(['team-a']);
    // Text that names an option is that option.
    await user.type(input, 'Small 1');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(seen.at(-1)).toEqual(['team-a', 'small-1']);
    expect(input.value).toBe('');
  });

  it('keeps half-typed text with allowCustom when the field loses the focus, and says how to add or clear it', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<><Many seen={seen} allowCustom /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Models' }) as HTMLInputElement;
    await user.type(input, 'team-b');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    // Not added, and not lost.
    expect(seen).toEqual([]);
    expect(input.value).toBe('team-b');
    const line = screen.getByText('Press Enter to add "team-b", or clear it.');
    expect(input.getAttribute('aria-describedby')?.split(' ')).toContain(line.id);
    expect(input.dataset.pending).toBe('Press Enter to add "team-b", or clear it.');
    // Enter adds it, with the list closed too.
    await user.click(input);
    await user.keyboard('{Escape}');
    expect(input.value).toBe('');
    expect(screen.queryByText(/Press Enter to add/)).toBeNull();
    expect(input.dataset.pending).toBeUndefined();
    await user.type(input, 'team-b');
    await user.tab();
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(input);
    expect(screen.queryByRole('listbox')).toBeNull();
    await user.keyboard('{Enter}');
    expect(seen.at(-1)).toEqual(['team-b']);
    expect(input.value).toBe('');
    expect(screen.queryByText(/Press Enter to add/)).toBeNull();
  });

  it('leaves the error under the field to say it once the field is marked', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<><Many allowCustom /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Models' }) as HTMLInputElement;
    await user.type(input, 'team-b');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(screen.getByText('Press Enter to add "team-b", or clear it.')).toBeTruthy();
    rerender(<><Many allowCustom error='Press Enter to add "team-b", or clear it.' /><button type="button">Next</button></>);
    expect(input.value).toBe('team-b');
    expect(screen.getAllByText('Press Enter to add "team-b", or clear it.')).toHaveLength(1);
    expect(screen.getByText('Press Enter to add "team-b", or clear it.').className).toBe('field-err');
  });

  it('at max, keeps half-typed text with allowCustom and says to remove a value first, since Enter cannot add it', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<><Many seen={seen} start={['team-a']} max={1} allowCustom /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Models' }) as HTMLInputElement;
    await user.type(input, 'team-b');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    const said = 'You can pick at most 1. Remove one to add "team-b", or clear it.';
    expect(input.value).toBe('team-b');
    expect(screen.getByText(said)).toBeTruthy();
    expect(input.dataset.pending).toBe(said);
    await user.click(input);
    await user.keyboard('{Escape}{Enter}');
    expect(seen).toEqual([]);
    // Once a value is removed, Enter adds it.
    await user.type(input, 'team-b');
    await user.click(screen.getByRole('button', { name: 'Remove team-a' }));
    expect(screen.getByText('Press Enter to add "team-b", or clear it.')).toBeTruthy();
    await user.click(input);
    await user.keyboard('{Escape}');
    await user.type(input, 'team-b');
    await user.tab();
    await user.tab({ shift: true });
    await user.keyboard('{Enter}');
    expect(seen.at(-1)).toEqual(['team-b']);
  });

  it('drops half-typed text on leaving without allowCustom', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<><Many seen={seen} /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Models' }) as HTMLInputElement;
    await user.type(input, 'team-b');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(seen).toEqual([]);
    expect(input.value).toBe('');
    expect(input.dataset.pending).toBeUndefined();
    expect(screen.queryByText(/Press Enter to add/)).toBeNull();
  });

  it('opens no list inside a disabled fieldset', () => {
    render(<fieldset disabled><Many start={['large-2']} /></fieldset>);
    // A browser still sends a press on the box: only the input in it is disabled.
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Models' }).parentElement!);
    expect(screen.queryByRole('listbox')).toBeNull();
  });
});

describe('Combobox and its value', () => {
  it('starts a fresh search when the person types into a field that shows a value', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    const zones: Option[] = [{ value: 'UTC' }, { value: 'Europe/Berlin' }, { value: 'Europe/Paris' }];
    render(<One seen={seen} start="UTC" options={zones} />);
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    await user.type(input, 'Berlin');
    expect(input.value).toBe('Berlin');
    expect(names()).toEqual(['Europe/Berlin']);
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['Europe/Berlin']);
  });

  it('always draws the picked option, also past the first 50', async () => {
    const user = userEvent.setup();
    render(<One start="opt-300" options={MANY} />);
    await user.click(screen.getByRole('combobox', { name: 'Model' }));
    const picked = screen.getByRole('option', { name: 'opt-300' });
    expect(picked.getAttribute('aria-selected')).toBe('true');
    expect(screen.getAllByRole('option')).toHaveLength(51);
  });

  it('opens no list inside a disabled fieldset', () => {
    render(<fieldset disabled><One start="large-2" /></fieldset>);
    fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Model' }).parentElement!);
    expect(screen.queryByRole('listbox')).toBeNull();
  });
});

// The server lists objects by name, so a longer name that holds the typed text often comes first.
const QUEUES: Option[] = [{ value: 'customer-support' }, { value: 'support' }];
const GROUPED: Option[] = [{ value: 'billing.refund', hint: 'group support' }, { value: 'support' }];
const TENANTS: Option[] = [{ value: 'acme-eu' }, { value: 'globex' }];

describe('What Enter and Tab take from typed text', () => {
  const active = (input: HTMLElement) => document.getElementById(input.getAttribute('aria-activedescendant')!)?.getAttribute('data-value');

  it('takes the option the text names, not a longer name listed first, on Tab and Enter alike', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<><One seen={seen} options={QUEUES} /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    await user.type(input, 'support');
    expect(names()).toEqual(['support', 'customer-support']);
    expect(active(input)).toBe('support');
    await user.tab();
    expect(seen).toEqual(['support']);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Next' }));
    // A click away from the same typing gives the same value.
    await user.clear(input);
    await user.type(input, 'customer-support');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(seen).toEqual(['support', 'customer-support']);
    await user.clear(input);
    await user.type(input, 'support{Enter}');
    expect(seen).toEqual(['support', 'customer-support', 'support']);
  });

  it('takes the option the text names over one whose hint holds the text', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<One seen={seen} options={GROUPED} />);
    await user.type(screen.getByRole('combobox', { name: 'Model' }), 'support{Enter}');
    expect(seen).toEqual(['support']);
  });

  it('takes a new name as typed where typed names are allowed, not a longer option that holds it', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<><One seen={seen} options={TENANTS} allowCustom /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    await user.type(input, 'acme');
    expect(active(input)).toBe('acme');
    await user.tab();
    expect(seen).toEqual(['acme']);
    await user.clear(input);
    await user.type(input, 'acme{Enter}');
    expect(seen).toEqual(['acme']);
    expect(input.value).toBe('acme');
  });

  it('takes the first match when the text names nothing, and the row the arrow keys move to', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<><One seen={seen} options={QUEUES} /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    // Both names hold "port" and neither starts with it, so the list keeps its order.
    await user.type(input, 'port');
    expect(active(input)).toBe('customer-support');
    await user.tab();
    expect(seen).toEqual(['customer-support']);
    await user.clear(input);
    await user.type(input, 'support{ArrowDown}');
    expect(active(input)).toBe('customer-support');
    await user.keyboard('{Enter}');
    // customer-support was the value already, so nothing changed.
    expect(seen).toEqual(['customer-support']);
    await user.clear(input);
    await user.type(input, 'support{ArrowDown}{ArrowUp}{Enter}');
    expect(seen).toEqual(['customer-support', 'support']);
  });

  // Typing "support" in a budget's operation picker lit lead.fit, whose hint is "group support", above the
  // operations whose own name holds the text.
  it('lists the names that start with the text, then the names that hold it, then the rows only a hint matches', async () => {
    const user = userEvent.setup();
    const ops: Option[] = [
      { value: 'lead.fit', hint: 'group support' },
      { value: 'customer-support.reply', hint: 'group sales' },
      { value: 'support.reply', hint: 'group support' },
      { value: 'billing', label: 'Support billing' },
      { value: 'support.classify', hint: 'group support' },
    ];
    render(<One options={ops} />);
    const input = screen.getByRole('combobox', { name: 'Model' });
    await user.type(input, 'support');
    expect(names()).toEqual(['support.reply', 'billing', 'support.classify', 'customer-support.reply', 'lead.fit']);
    expect(active(input)).toBe('support.reply');
    // A group follows its best row, and each group shows once.
    const grouped: Option[] = [{ value: 'large-2', hint: 'vision too', group: 'Text' }, { value: 'vision-3', group: 'Images' }];
    render(<One options={grouped} />);
    const other = screen.getAllByRole('combobox').at(-1)!;
    await user.type(other, 'vision');
    expect(names()).toEqual(['vision-3', 'large-2']);
    expect(screen.getAllByRole('group').map((g) => g.querySelector('.combo-group')!.textContent)).toEqual(['Images', 'Text']);
  });

  it('does not take a row the pointer only passed over', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<One seen={seen} options={QUEUES} />);
    const input = screen.getByRole('combobox', { name: 'Model' });
    await user.type(input, 'support');
    await user.hover(screen.getByRole('option', { name: 'customer-support' }));
    expect(active(input)).toBe('support');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['support']);
  });

  it('takes the option the text names even past the first 50 matches', async () => {
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    const many: Option[] = [...Array.from({ length: 60 }, (_, i) => ({ value: `a${i}-support` })), { value: 'support' }];
    render(<One seen={seen} options={many} />);
    await user.type(screen.getByRole('combobox', { name: 'Model' }), 'support{Enter}');
    expect(seen).toEqual(['support']);
  });

  it('in the multi-select, adds the option the text names and a new name as typed', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<><Many seen={seen} options={[...QUEUES, ...GROUPED.slice(0, 1)]} /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Models' });
    await user.type(input, 'support');
    expect(active(input)).toBe('support');
    await user.keyboard('{Enter}');
    expect(seen.at(-1)).toEqual(['support']);
    await user.type(input, 'supp{Enter}');
    expect(seen.at(-1)).toEqual(['support', 'customer-support']);
  });

  // Enter on the typed name of a value picked already took it out again: typing a name means to have it.
  it('in the multi-select, Enter on the typed name of a picked value keeps it and clears the text', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Many seen={seen} start={['support']} options={QUEUES} />);
    const input = screen.getByRole('combobox', { name: 'Models' }) as HTMLInputElement;
    await user.type(input, 'support');
    expect(active(input)).toBe('support');
    await user.keyboard('{Enter}');
    expect(seen).toEqual([]);
    expect(input.value).toBe('');
    expect(screen.getByRole('button', { name: 'Remove support' })).toBeTruthy();
    // A click on its row still takes it out: the person picked that row.
    await user.click(input);
    await user.click(screen.getByRole('option', { name: 'support' }));
    expect(seen).toEqual([[]]);
  });

  it('in the multi-select, Enter adds what the line under the field says it adds', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<><Many seen={seen} options={TENANTS} allowCustom /><button type="button">Next</button></>);
    const input = screen.getByRole('combobox', { name: 'Models' }) as HTMLInputElement;
    await user.type(input, 'acme');
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(screen.getByText('Press Enter to add "acme", or clear it.')).toBeTruthy();
    // A click back into the field opens the list; Enter still adds the text as typed.
    await user.click(input);
    expect(active(input)).toBe('acme');
    await user.keyboard('{Enter}');
    expect(seen.at(-1)).toEqual(['acme']);
    await user.type(input, 'acme{ArrowDown}{Enter}');
    expect(seen.at(-1)).toEqual(['acme', 'acme-eu']);
  });
});
