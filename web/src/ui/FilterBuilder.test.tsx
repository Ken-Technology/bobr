// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { FilterBuilder, type FilterField } from './FilterBuilder';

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
const code = (dialog: HTMLElement) => dialog.querySelector('.fb-code')?.textContent;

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
    expect(button.parentElement?.className).toBe('fb-wrap pk-hide');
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
    expect([...pick(dialog, 'Operator').options].map((o) => o.textContent)).toEqual(['is', '>', '>=', '<', '<=']);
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

  it('clears every term at once', async () => {
    const user = userEvent.setup();
    render(<Bound start="status:ok cost:>1" />);
    await user.click(screen.getByRole('button', { name: 'Clear all' }));
    expect(text()).toBe('');
    expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  });

  it('keeps the panel inside the window: from the right edge of the button, or of a phone', async () => {
    // jsdom measures nothing, so the test says where the button is and how wide the panel and the window are.
    const at = { button: 0, window: 1280 };
    const box = (left: number, width: number) => ({ left, width, right: left + width }) as DOMRect;
    const rects = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      return this.className.startsWith('fb-pop') ? box(at.button, 440) : this.className.startsWith('fb-wrap') ? box(at.button, 110) : box(0, 0);
    });
    const width = vi.spyOn(document.documentElement, 'clientWidth', 'get').mockImplementation(() => at.window);
    const user = userEvent.setup();
    render(<Bound />);
    const opened = async (button: number, window: number) => {
      Object.assign(at, { button, window });
      const dialog = await open(user);
      const where = [dialog.className, dialog.style.left];
      await user.keyboard('{Escape}');
      return where;
    };
    expect(await opened(300, 1280)).toEqual(['fb-pop', '']); // room at the right
    expect(await opened(1100, 1280)).toEqual(['fb-pop end', '']); // 1100 + 440 passes 1280, and 1210 - 440 is inside
    expect(await opened(250, 390)).toEqual(['fb-pop', '-238px']); // neither edge fits: 12px inside the window
    rects.mockRestore();
    width.mockRestore();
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
});
