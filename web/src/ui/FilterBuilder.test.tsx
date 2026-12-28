// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { duration, money } from '../lib/format';
import type { Filter } from './filter';
import { FilterBuilder, type FilterField } from './FilterBuilder';
import { Panel } from './kit';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function look(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/filterbuilder.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const fields: FilterField[] = [
  { key: 'status', label: 'status', values: ['ok', 'error'], words: { ok: 'OK', error: 'Failed' }, negatable: true },
  { key: 'cost', label: 'cost', number: true },
  { key: 'vendor', label: 'vendor', many: true },
  { key: 'operation', label: 'operation', ops: ['eq', 'prefix'], negatable: true },
  { key: 'model', label: 'model' },
  { key: 'tier', label: 'tier', check: (v) => (/^[0-3]$/.test(v) ? undefined : 'tier is 0 to 3.') },
];

// Bound is a screen that keeps the filter text, as a hash query would.
function Bound({ start = '', onChange, label }: { start?: string; onChange?: (text: string) => void; label?: string }) {
  const [text, setText] = useState(start);
  return (
    <>
      <FilterBuilder fields={fields} value={text} label={label} onChange={(t) => { setText(t); onChange?.(t); }} />
      <p data-testid="text">{text}</p>
    </>
  );
}

type User = ReturnType<typeof userEvent.setup>;
const text = () => screen.getByTestId('text').textContent;
const chips = () => [...document.querySelectorAll('.fchip')].map((c) => c.textContent);
const pick = (dialog: HTMLElement, name: string) => within(dialog).getByRole('combobox', { name }) as HTMLSelectElement;
const code = (dialog: HTMLElement) => dialog.querySelector('.fbld-code')?.textContent;

async function open(user: User, name = 'Add filter'): Promise<HTMLElement> {
  await user.click(screen.getByRole('button', { name }));
  return screen.getByRole('dialog', { name });
}

describe('FilterBuilder', () => {
  it('adds a picked value as a term, shows it as a chip and closes', async () => {
    const user = userEvent.setup();
    render(<Bound />);
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
    const button = screen.getByRole('button', { name: 'Add filter' });
    expect(button.getAttribute('aria-expanded')).toBe('false');
    const dialog = await open(user);
    expect(button.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(pick(dialog, 'Field'));
    expect([...pick(dialog, 'Field').options].map((o) => o.textContent)).toEqual(['status', 'cost', 'vendor', 'operation', 'model', 'tier']);
    expect([...pick(dialog, 'Value').options].map((o) => o.textContent)).toEqual(['OK', 'Failed']);
    expect(code(dialog)).toBe('status:ok');
    await user.selectOptions(pick(dialog, 'Value'), 'error');
    expect(code(dialog)).toBe('status:error');
    await user.click(within(dialog).getByRole('button', { name: 'Add' }));
    expect(text()).toBe('status:error');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(chips()).toEqual(['status is Failed']);
    expect(document.querySelector('.tb-chips')?.className).toBe('tb-chips pk-hide');
    expect(button.parentElement?.className).toBe('fbld-wrap pk-hide');
  });

  it('writes is not, a comparison, a prefix and a value with a space', async () => {
    const user = userEvent.setup();
    render(<Bound />);
    let dialog = await open(user);
    expect([...pick(dialog, 'Operator').options].map((o) => o.textContent)).toEqual(['is', 'is not']);
    await user.selectOptions(pick(dialog, 'Operator'), 'not-eq');
    await user.click(within(dialog).getByRole('button', { name: 'Add' }));
    expect(text()).toBe('-status:ok');

    dialog = await open(user);
    await user.selectOptions(pick(dialog, 'Field'), 'cost');
    expect([...pick(dialog, 'Operator').options].map((o) => o.textContent)).toEqual(['is', '>', '≥', '<', '≤']);
    await user.selectOptions(pick(dialog, 'Operator'), 'gt');
    await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), '0.01{Enter}');
    expect(text()).toBe('-status:ok cost:>0.01');

    dialog = await open(user);
    await user.selectOptions(pick(dialog, 'Field'), 'operation');
    expect([...pick(dialog, 'Operator').options].map((o) => o.textContent)).toEqual(['is', 'is not', 'starts with', 'does not start with']);
    await user.selectOptions(pick(dialog, 'Operator'), 'not-prefix');
    await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), 'support.{Enter}');
    expect(text()).toBe('-status:ok cost:>0.01 -operation:support.*');

    dialog = await open(user);
    await user.selectOptions(pick(dialog, 'Field'), 'model');
    await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), 'small 1{Enter}');
    expect(text()).toBe('-status:ok cost:>0.01 -operation:support.* model:"small 1"');
    expect(chips()).toEqual(['status is not OK', 'cost > 0.01', 'operation does not start with support.', 'model is small 1']);
  });

  it('refuses a value that is no number, and one the field refuses, with the reason', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Bound onChange={onChange} />);
    const dialog = await open(user);
    const add = within(dialog).getByRole('button', { name: 'Add' }) as HTMLButtonElement;
    await user.selectOptions(pick(dialog, 'Field'), 'cost');
    expect(add.disabled).toBe(true); // no value yet
    expect(code(dialog)).toBe('cost:');
    const value = within(dialog).getByRole('textbox', { name: 'Value' });
    await user.type(value, 'abc{Enter}');
    const alert = within(dialog).getByRole('alert');
    expect(alert.textContent).toBe('cost takes a number.');
    expect(value.getAttribute('aria-invalid')).toBe('true');
    expect(value.getAttribute('aria-describedby')).toBe(alert.id);
    expect(add.disabled).toBe(true);

    await user.selectOptions(pick(dialog, 'Field'), 'tier');
    expect(within(dialog).queryByRole('alert')).toBeNull(); // a new field starts empty
    await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), '9{Enter}');
    expect(within(dialog).getByRole('alert').textContent).toBe('tier is 0 to 3.');
    expect(onChange).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog', { name: 'Add filter' })).toBe(dialog);
  });

  it('joins a second value of a field that takes several, and replaces the value of one that takes one', async () => {
    const user = userEvent.setup();
    render(<Bound start="vendor:fake-a model:small-1" />);
    const add = async (field: string, value: string) => {
      const dialog = await open(user);
      await user.selectOptions(pick(dialog, 'Field'), field);
      await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), `${value}{Enter}`);
    };
    await add('vendor', 'fake-b');
    expect(text()).toBe('vendor:fake-a,fake-b model:small-1');
    await add('vendor', 'fake-a');
    expect(text()).toBe('vendor:fake-a,fake-b model:small-1');
    await add('model', 'large-1');
    expect(text()).toBe('vendor:fake-a,fake-b model:large-1');
    expect(chips()).toEqual(['vendor is fake-a or fake-b', 'model is large-1']);
  });

  it('shows a term it cannot name as typed, and removes one chip at a time', async () => {
    const user = userEvent.setup();
    render(<Bound start={'status:error op:support.reply tenant:"open refund'} />);
    const group = screen.getByRole('group', { name: 'Filters' });
    expect(chips()).toEqual(['status is Failed', 'op:support.reply', 'tenant:"open refund']);
    expect(group.querySelectorAll('code').length).toBe(2);
    await user.click(within(group).getByRole('button', { name: 'Remove filter: op:support.reply' }));
    expect(text()).toBe('status:error tenant:"open refund');
    await user.click(within(group).getByRole('button', { name: 'Remove filter: status is Failed' }));
    expect(text()).toBe('tenant:"open refund');
    expect(screen.queryByRole('button', { name: 'Clear all' })).toBeNull(); // one chip left
  });

  // The fields as a screen passes them: sentence-case labels, a number written as its column writes it, and
  // the value a person most often wants first.
  const shown: FilterField[] = [
    { key: 'status', label: 'Status', values: ['ok', 'error'], words: { ok: 'OK', error: 'Failed' }, first: 'error', negatable: true },
    { key: 'duration', label: 'Duration', number: true, first: '1000', format: (v) => duration(Number(v)) },
    { key: 'cost', label: 'Cost', number: true, format: (v) => money(Number(v)) },
    { key: 'tier', label: 'Tier', values: ['0', '1'], format: (v) => `Tier ${v}` },
    { key: 'text', label: 'Text', typed: true },
  ];
  function Shown({ start = '', inSearch }: { start?: string; inSearch?: (f: Filter, at: number) => boolean }) {
    const [value, setValue] = useState(start);
    return (
      <>
        <FilterBuilder fields={shown} value={value} onChange={setValue} inSearch={inSearch} />
        <p data-testid="text">{value}</p>
      </>
    );
  }

  it('reads a chip as label, sign and the value as its column writes it', async () => {
    const user = userEvent.setup();
    render(<Shown start="duration:>=3000 cost:>0.01 cost:<=2 -status:ok tier:1" />);
    expect(chips()).toEqual(['Duration ≥ 3.0\u00a0s', 'Cost > $0.01', 'Cost ≤ $2.00', 'Status is not OK', 'Tier is Tier 1']);
    const chip = document.querySelector('.fchip')!;
    expect([...chip.children].slice(0, 3).map((c) => [c.className, c.textContent])).toEqual([['fchip-k', 'Duration'], ['fchip-o', '≥'], ['', '3.0\u00a0s']]);
    // The text keeps the number: the chip only writes it for a person.
    await user.click(screen.getByRole('button', { name: 'Remove filter: Duration ≥ 3.0\u00a0s' }));
    expect(text()).toBe('cost:>0.01 cost:<=2 -status:ok tier:1');
  });

  it('never draws NaN: a value the field\'s format cannot read is shown as typed', () => {
    // A number field typed by hand with a word, alone or beside a number.
    const { unmount } = render(<Shown start="duration:abc cost:x,2 duration:3000" />);
    expect(chips()).toEqual(['Duration is abc', 'Cost is x or $2.00', 'Duration is 3.0\u00a0s']);
    expect(screen.getByRole('button', { name: 'Remove filter: Duration is abc' })).toBeTruthy();
    expect(document.body.textContent).not.toContain('NaN');
    unmount();
    // A field that is no number, with a format that reads one or that throws: as typed too, its word when it has one.
    const odd: FilterField[] = [
      { key: 'age', label: 'Age', format: (v) => `${Number(v)} d` },
      { key: 'day', label: 'Day', format: (v) => new Date(v).toDateString() },
      { key: 'size', label: 'Size', words: { xl: 'Extra large' }, format: (v) => { throw new Error(`no size ${v}`); } },
      { key: 'note', label: 'Note', format: () => '' },
    ];
    render(<FilterBuilder fields={odd} value="age:7 age:old day:soon size:xl note:x" onChange={() => undefined} />);
    expect(chips()).toEqual(['Age is 7 d', 'Age is old', 'Day is soon', 'Size is Extra large', 'Note is x']);
  });

  it('shows the labels as given, and offers a list of values as the chip writes them', async () => {
    const user = userEvent.setup();
    render(<Shown />);
    const dialog = await open(user);
    // A field that is only typed (or written by the search field) is not offered.
    expect([...pick(dialog, 'Field').options].map((o) => o.textContent)).toEqual(['Status', 'Duration', 'Cost', 'Tier']);
    await user.selectOptions(pick(dialog, 'Field'), 'tier');
    expect([...pick(dialog, 'Value').options].map((o) => [o.value, o.textContent])).toEqual([['0', 'Tier 0'], ['1', 'Tier 1']]);
    await user.selectOptions(pick(dialog, 'Field'), 'cost');
    await user.type(within(dialog).getByRole('textbox', { name: 'Value' }), 'x');
    expect(within(dialog).getByRole('alert').textContent).toBe('Cost takes a number.');
  });

  it('offers the values of a field that also takes a typed one as suggestions under its text box', async () => {
    const user = userEvent.setup();
    const suggested: FilterField[] = [
      { key: 'suite', label: 'Suite', values: ['support-quality', 'support-smoke'], free: true, check: (v) => (/\s/.test(v) ? `"${v}" is not a suite name.` : undefined) },
      { key: 'tier', label: 'Tier', values: ['0', '1'], words: { 0: 'Tier 0', 1: 'Tier 1' }, free: true, first: '1' },
      { key: 'status', label: 'Status', values: ['ok', 'error'] },
    ];
    function Free() {
      const [value, setValue] = useState('');
      return <><FilterBuilder fields={suggested} value={value} onChange={setValue} /><p data-testid="text">{value}</p></>;
    }
    render(<Free />);
    const box = (dialog: HTMLElement) => within(dialog).getByLabelText('Value') as HTMLInputElement;
    const offered = (input: HTMLInputElement) => [...document.getElementById(input.getAttribute('list') ?? '')!.querySelectorAll('option')]
      .map((o) => [o.value, o.getAttribute('label') ?? '']);
    let dialog = await open(user);
    // A text box, empty, with the field's values as the list it suggests: none is picked for the person.
    expect([box(dialog).tagName, box(dialog).value]).toEqual(['INPUT', '']);
    expect(document.getElementById(box(dialog).getAttribute('list')!)!.tagName).toBe('DATALIST');
    // Nothing turns the box's own list off: a plain box keeps autocomplete off, as before.
    expect(box(dialog).getAttribute('autocomplete')).toBeNull();
    expect(offered(box(dialog))).toEqual([['support-quality', ''], ['support-smoke', '']]);
    expect(within(dialog).getByRole('button', { name: 'Add' })).toHaveProperty('disabled', true);
    // A name the list does not hold is taken as typed.
    await user.type(box(dialog), 'old-suite{Enter}');
    expect(text()).toBe('suite:old-suite');
    expect(chips()).toEqual(['Suite is old-suite']);
    // One of the list is taken the same way, and the field's own check still refuses what is no value of it.
    dialog = await open(user);
    await user.type(box(dialog), 'no such suite');
    expect(within(dialog).getByRole('alert').textContent).toBe('"no such suite" is not a suite name.');
    expect(within(dialog).getByRole('button', { name: 'Add' })).toHaveProperty('disabled', true);
    await user.clear(box(dialog));
    await user.type(box(dialog), 'support-smoke{Enter}');
    expect(text()).toBe('suite:support-smoke');
    // A suggestion says its word beside its value, and the box starts on the field's first value.
    dialog = await open(user);
    await user.selectOptions(pick(dialog, 'Field'), 'tier');
    expect(box(dialog).value).toBe('1');
    expect(offered(box(dialog))).toEqual([['0', 'Tier 0'], ['1', 'Tier 1']]);
    // A field with values and no free text is still a pick from its list, with no suggestions beside it.
    await user.selectOptions(pick(dialog, 'Field'), 'status');
    expect(box(dialog).tagName).toBe('SELECT');
    expect(dialog.querySelector('datalist')).toBeNull();
  });

  it("opens on a field's first value: the failed ones, not the first of the list", async () => {
    const user = userEvent.setup();
    render(<Shown />);
    let dialog = await open(user);
    expect(pick(dialog, 'Value').value).toBe('error');
    expect(code(dialog)).toBe('status:error');
    await user.click(within(dialog).getByRole('button', { name: 'Add' }));
    expect(text()).toBe('status:error');
    // A field that is typed starts with its first value in the box, to change or to keep.
    dialog = await open(user);
    await user.selectOptions(pick(dialog, 'Field'), 'duration');
    const value = within(dialog).getByRole('textbox', { name: 'Value' }) as HTMLInputElement;
    expect(value.value).toBe('1000');
    await user.selectOptions(pick(dialog, 'Operator'), 'gte');
    expect(code(dialog)).toBe('duration:>=1000');
    await user.type(value, '{Enter}');
    expect(text()).toBe('status:error duration:>=1000');
    // Opened again, it starts from the first value again, not from what was typed.
    dialog = await open(user);
    expect((within(dialog).getByRole('textbox', { name: 'Value' }) as HTMLInputElement).value).toBe('1000');
    // A first value that is not in the list is no pick: the list's own first is.
    await user.keyboard('{Escape}');
  });

  it('names the chip of a key that is only typed, and keeps a key it does not know as typed', () => {
    render(<Shown start={'text:"order 1042" type:tool'} />);
    expect(chips()).toEqual(['Text is order 1042', 'type:tool']);
  });

  it('draws no chip for the term the search field shows, and Clear all leaves that term', async () => {
    const user = userEvent.setup();
    const inSearch = (f: Filter) => f.key === 'text';
    render(<Shown start={'status:error text:"order 1042" cost:>0.01'} inSearch={inSearch} />);
    expect(chips()).toEqual(['Status is Failed', 'Cost > $0.01']);
    // A chip is removed by its place in the text, whatever is not drawn before it.
    await user.click(screen.getByRole('button', { name: 'Remove filter: Cost > $0.01' }));
    expect(text()).toBe('status:error text:"order 1042"');
    expect(screen.queryByRole('button', { name: 'Clear all' })).toBeNull(); // one chip left
  });

  it('tells inSearch the term\'s place in the text, so a page hides one term and not every term of its shape', async () => {
    const user = userEvent.setup();
    const seen: [string, number][] = [];
    const inSearch = (f: Filter, at: number) => {
      seen.push([f.values[0], at]);
      return at === 1;
    };
    render(<Shown start={'status:error text:refund text:"order 1042"'} inSearch={inSearch} />);
    expect(seen.slice(0, 3)).toEqual([['error', 0], ['refund', 1], ['order 1042', 2]]);
    expect(chips()).toEqual(['Status is Failed', 'Text is order 1042']);
    // Clear all takes the second one too: only the term at the place the field shows stays.
    await user.click(screen.getByRole('button', { name: 'Clear all' }));
    expect(text()).toBe('text:refund');
  });

  it('clears the chips and keeps what the search field holds', async () => {
    const user = userEvent.setup();
    render(<Shown start={'status:error text:"order 1042" cost:>0.01'} inSearch={(f) => f.key === 'text'} />);
    await user.click(screen.getByRole('button', { name: 'Clear all' }));
    expect(text()).toBe('text:"order 1042"');
    // Nothing left to show: no empty row of chips.
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  });

  it('clears every term at once', async () => {
    const user = userEvent.setup();
    render(<Bound start="status:ok cost:>1" />);
    await user.click(screen.getByRole('button', { name: 'Clear all' }));
    expect(text()).toBe('');
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  });

  it('keeps the panel inside the window: from the right edge of the button, or of a phone', async () => {
    // jsdom measures nothing, so the test says where the button is and how wide the panel and the window are.
    const at = { button: 0, window: 1280, panel: 360 };
    const box = (left: number, width: number) => ({ left, width, right: left + width }) as DOMRect;
    const rects = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      return this.className.startsWith('fbld-pop') ? box(at.button, at.panel) : this.className.startsWith('fbld-wrap') ? box(at.button, 110) : box(0, 0);
    });
    const width = vi.spyOn(document.documentElement, 'clientWidth', 'get').mockImplementation(() => at.window);
    const user = userEvent.setup();
    render(<Bound />);
    const opened = async (button: number, window: number, panel = 360) => {
      Object.assign(at, { button, window, panel });
      const dialog = await open(user);
      const where = [dialog.className, dialog.style.left];
      await user.keyboard('{Escape}');
      return where;
    };
    expect(await opened(300, 1280)).toEqual(['fbld-pop', '']); // room at the right
    expect(await opened(1100, 1280)).toEqual(['fbld-pop end', '']); // 1100 + 360 passes 1280, and 1210 - 360 is inside
    expect(await opened(250, 390)).toEqual(['fbld-pop', '-242px']); // neither edge fits: 8px inside the window
    expect(await opened(16, 320, 304)).toEqual(['fbld-pop', '-8px']); // a narrow phone: the panel is the window less 16px

    // A window that changes size moves the open panel: a phone turned on its side and back.
    Object.assign(at, { button: 1100, window: 1280, panel: 360 });
    const dialog = await open(user);
    expect([dialog.className, dialog.style.left]).toEqual(['fbld-pop end', '']);
    Object.assign(at, { button: 250, window: 390 });
    fireEvent(window, new Event('resize'));
    expect([dialog.className, dialog.style.left]).toEqual(['fbld-pop', '-242px']);
    Object.assign(at, { button: 300, window: 1280 });
    fireEvent(window, new Event('resize'));
    expect([dialog.className, dialog.style.left]).toEqual(['fbld-pop', '']);
    await user.keyboard('{Escape}');
    rects.mockRestore();
    width.mockRestore();
  });

  it('keeps the panel inside the box that scrolls or clips around it: a peek\'s body, a sheet\'s form', async () => {
    // A peek's body from 600px to 1000px in a 1280px window. jsdom measures nothing, so the test says where things are.
    const at = { button: 620, panel: 360, top: 200, height: 0, box: { left: 600, right: 1000, top: 100, bottom: 500 } };
    const rects = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.classList.contains('box')) return new DOMRect(at.box.left, at.box.top, at.box.right - at.box.left, at.box.bottom - at.box.top);
      if (this.className.startsWith('fbld-pop')) return new DOMRect(at.button, at.top + 36, at.panel, at.height);
      return this.className.startsWith('fbld-wrap') ? new DOMRect(at.button, at.top, 110, 30) : new DOMRect();
    });
    const sizes = [
      vi.spyOn(document.documentElement, 'clientWidth', 'get').mockImplementation(() => 1280),
      vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(function (this: HTMLElement) { return this.classList.contains('box') ? at.box.right - at.box.left : 0; }),
      vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(function (this: HTMLElement) { return this.classList.contains('box') ? at.box.bottom - at.box.top : 0; }),
      vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) { return this.className.startsWith('fbld-pop') ? at.height : 0; }),
    ];
    const user = userEvent.setup();
    render(<div className="box" style={{ overflow: 'auto' }}><Bound /></div>);
    const opened = async (change: Partial<typeof at>) => {
      Object.assign(at, change);
      const dialog = await open(user);
      const where = [dialog.className, dialog.style.left, dialog.style.maxWidth, dialog.style.bottom];
      await user.keyboard('{Escape}');
      return where;
    };
    // The window has room at the right of the button (620 + 360 is inside 1280), and so has the box (980 of 1000).
    expect(await opened({ button: 620 })).toEqual(['fbld-pop', '', '384px', '']);
    // 700 + 360 passes the box's side at 1000, which the window's 1280 hid: the panel hangs from the button's
    // right edge, and where that leaves the box at the left, 8px inside it.
    expect(await opened({ button: 870 })).toEqual(['fbld-pop end', '', '384px', '']);
    expect(await opened({ button: 700 })).toEqual(['fbld-pop', '-92px', '384px', '']);
    // A panel wider than the box (the builder's 458px in a 452px peek) is as wide as the box less 8px a side.
    expect(await opened({ button: 620, panel: 458 })).toEqual(['fbld-pop', '-12px', '384px', '']);
    // Near the box's foot, with more room above the button than under it, it opens above the button.
    expect(await opened({ button: 620, panel: 360, top: 440, height: 110 })).toEqual(['fbld-pop', '', '384px', 'calc(100% + 6px)']);
    // Under the box's top it opens down, as it does where it fits.
    expect(await opened({ top: 110 })).toEqual(['fbld-pop', '', '384px', '']);
    expect(await opened({ top: 200 })).toEqual(['fbld-pop', '', '384px', '']);
    rects.mockRestore();
    for (const s of sizes) s.mockRestore();
  });

  it('gives the panel no width of its own and no side while nothing around it clips', async () => {
    const user = userEvent.setup();
    render(<Bound />);
    const dialog = await open(user);
    expect([dialog.className, dialog.getAttribute('style')]).toEqual(['fbld-pop', null]);
  });

  it('closes on Escape, which a panel around it does not see, and on a press outside', async () => {
    const user = userEvent.setup();
    const seen: boolean[] = [];
    const spy = (e: KeyboardEvent) => { if (e.key === 'Escape') seen.push(e.defaultPrevented); };
    document.addEventListener('keydown', spy);
    render(<Bound label="Filter" />);
    const button = screen.getByRole('button', { name: 'Filter' });
    await open(user, 'Filter');
    await user.keyboard('{Escape}');
    document.removeEventListener('keydown', spy);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(seen.includes(false)).toBe(false); // Panel skips an Escape that was already used, if it hears it at all

    await open(user, 'Filter');
    await user.click(screen.getByTestId('text'));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes on Escape wherever the focus is, and a panel around it stays open', async () => {
    const user = userEvent.setup();
    const onClose = vi.fn();
    render(<Panel title="Calls" onClose={onClose}><Bound start="status:ok" /></Panel>);
    const button = screen.getByRole('button', { name: 'Add filter' });
    const dialog = await open(user);
    // A press on the panel's own text takes the focus off its fields and leaves it open.
    await user.click(dialog.querySelector('.fbld-code')!);
    expect(dialog.contains(document.activeElement)).toBe(false);
    expect(screen.getByRole('dialog', { name: 'Add filter' })).toBe(dialog);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Add filter' })).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(onClose).not.toHaveBeenCalled();
    // With the builder closed the key is the panel's again.
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('leaves an Escape that something else used', async () => {
    const user = userEvent.setup();
    render(<Bound />);
    await open(user);
    const used = (e: KeyboardEvent) => e.preventDefault();
    window.addEventListener('keydown', used, true);
    await user.keyboard('{Escape}');
    window.removeEventListener('keydown', used, true);
    expect(screen.getByRole('dialog', { name: 'Add filter' })).toBeTruthy();
  });

  it('closes when the focus leaves the panel and its button', async () => {
    const user = userEvent.setup();
    render(<Bound start="status:ok cost:>1" />);
    const button = screen.getByRole('button', { name: 'Add filter' });
    const dialog = await open(user);
    await user.tab({ shift: true }); // back to the button: still open
    expect(document.activeElement).toBe(button);
    expect(screen.getByRole('dialog', { name: 'Add filter' })).toBe(dialog);
    await user.tab(); // Field
    await user.tab(); // Operator
    await user.tab(); // Value
    await user.tab(); // Add
    expect(dialog.contains(document.activeElement)).toBe(true);
    await user.tab(); // the first chip's remove button
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Remove filter: status is OK' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('moves the focus to the next chip after a remove, and to Add filter after the last one and after Clear all', async () => {
    const user = userEvent.setup();
    render(<Bound start="status:ok cost:>1 model:large-1" />);
    const button = screen.getByRole('button', { name: 'Add filter' });
    const remove = (name: string) => screen.getByRole('button', { name: `Remove filter: ${name}` });
    remove('status is OK').focus();
    await user.keyboard('{Enter}');
    expect(text()).toBe('cost:>1 model:large-1');
    expect(document.activeElement).toBe(remove('cost > 1'));
    remove('model is large-1').focus();
    await user.keyboard('{Enter}');
    expect(text()).toBe('cost:>1');
    expect(document.activeElement).toBe(button); // no chip after the last one
    remove('cost > 1').focus();
    await user.keyboard('{Enter}');
    expect(text()).toBe('');
    expect(document.activeElement).toBe(button);
  });

  it('moves the focus to Add filter after Clear all', async () => {
    const user = userEvent.setup();
    render(<Bound start="status:ok cost:>1" />);
    screen.getByRole('button', { name: 'Clear all' }).focus();
    await user.keyboard('{Enter}');
    expect(text()).toBe('');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add filter' }));
  });

  it('leaves the focus where a person put it when the filter changes later', async () => {
    const user = userEvent.setup();
    // A screen that refuses the change: the text stays, and so does the focus.
    function Fixed() {
      const [text, setText] = useState('status:ok cost:>1');
      return (
        <>
          <FilterBuilder fields={fields} value={text} onChange={() => {}} />
          <input aria-label="Search" onChange={() => setText('status:ok')} />
        </>
      );
    }
    render(<Fixed />);
    await user.click(screen.getByRole('button', { name: 'Remove filter: status is OK' }));
    const search = screen.getByRole('textbox', { name: 'Search' });
    await user.type(search, 'x');
    expect(chips()).toEqual(['status is OK']);
    expect(document.activeElement).toBe(search);
  });

  it('says Add filter on a phone as on a wide screen: the button is its icon and its label, and no count', async () => {
    render(<Bound start="status:error model:large-1" />);
    const button = screen.getByRole('button', { name: 'Add filter' });
    expect([...button.children].map((c) => `${c.tagName.toLowerCase()}.${c.getAttribute('class') ?? ''}`.replace(/\s.*/, ''))).toEqual(['svg.i', 'span.fbld-l']);
    expect(button.querySelector('.fbld-l')!.textContent).toBe('Add filter');
    const css = await look();
    // No rule hides the label or draws a count, on a phone or anywhere: the chips under the toolbar are the count.
    expect(css).not.toMatch(/fbld-l|fbld-n/);
    // Where the button goes in a phone's toolbar is the toolbar's to say (toolbar.css), not this sheet's.
    expect(css).not.toContain('.tb > .fbld-wrap{order');
  });

  it('draws Add as an outline button, so a page keeps one filled button', async () => {
    const user = userEvent.setup();
    render(<Bound />);
    const dialog = await open(user);
    expect(within(dialog).getByRole('button', { name: 'Add' }).className).toBe('btn out');
  });

  it("shows a chip's whole value in its title", () => {
    render(<Bound start={'model:"a very long model name that a phone cuts" op:support.reply'} />);
    const [named, typed] = [...document.querySelectorAll('.fchip')];
    expect(named.querySelector('b')?.title).toBe('a very long model name that a phone cuts');
    expect(typed.querySelector('code')?.title).toBe('Shown as typed: op:support.reply');
  });

  it('names the chips after its label, so two builders on a page differ', () => {
    render(
      <>
        <FilterBuilder fields={fields} value="status:ok" onChange={() => {}} />
        <FilterBuilder fields={fields} value="cost:>1" onChange={() => {}} label="Add span filter" />
      </>,
    );
    expect(within(screen.getByRole('group', { name: 'Filters' })).getByText('status')).toBeTruthy();
    expect(within(screen.getByRole('group', { name: 'Filters: Add span filter' })).getByText('cost')).toBeTruthy();
  });

  it('keeps the panel one width, with a long value inside its field', async () => {
    const sheet = await look();
    // One width whatever is typed: a typed value scrolls in its field, and the line that shows the filter as
    // text wraps inside the panel.
    expect(sheet).toMatch(/\.fbld-pop\{[^}]*;width:min\(458px,calc\(100vw - 16px\)\)/);
    // Field, operator, value and Add share one line, as wide as the mock's: 132, 92 and 140 at least.
    expect(sheet).toContain('.fbld .fbld-k{flex:0 0 132px}');
    expect(sheet).toContain('.fbld .fbld-o{flex:1 1 92px}');
    expect(sheet).toContain('.fbld .fbld-v{flex:1 1 140px}');
    expect(sheet).not.toContain('max-content');
    expect(sheet).toMatch(/\.fbld-code\{[^}]*overflow-wrap:anywhere/);
    expect(sheet).toContain('.fbld .input{width:auto;min-width:0}');
  });

  it('rings a refused value red, focused or not', async () => {
    const sheet = await look();
    expect(sheet).toContain('.fbld .input[aria-invalid="true"]{box-shadow:inset 0 0 0 1.5px var(--red)}');
  });

  it('has classes of its own: the route bar owns fb', async () => {
    const sheet = await look();
    expect(sheet).not.toMatch(/\.fb\b/);
    expect(sheet).not.toContain('.fb-');
  });
});
