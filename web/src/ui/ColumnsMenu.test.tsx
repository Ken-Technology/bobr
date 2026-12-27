// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ColumnsMenu, LayoutMenu } from './ColumnsMenu';
import { InFilters, Toolbar } from './Toolbar';

afterEach(() => vi.unstubAllGlobals());

const COLS = [
  { key: 'name', label: 'Name', fixed: true },
  { key: 'model', label: 'Model' },
  { key: 'took', label: 'Took' },
  { key: 'cost', label: 'Cost' },
];

describe('ColumnsMenu', () => {
  it('lists every column with a box, ticked when shown; a fixed column is ticked and cannot change', async () => {
    const user = userEvent.setup();
    const onToggle = vi.fn();
    render(<ColumnsMenu columns={COLS} hidden={new Set(['took'])} onToggle={onToggle} onReset={() => undefined} />);
    const button = screen.getByRole('button', { name: 'Columns, 1 hidden' });
    expect(button.className).toBe('ibtn');
    await user.click(button);
    const panel = screen.getByRole('dialog', { name: 'Columns' });
    const boxes = within(panel).getAllByRole('checkbox') as HTMLInputElement[];
    expect(boxes.map((b) => [b.labels![0].textContent, b.checked, b.disabled])).toEqual([
      ['Name', true, true], ['Model', true, false], ['Took', false, false], ['Cost', true, false],
    ]);
    // A short list needs no search.
    expect(within(panel).queryByRole('searchbox')).toBeNull();
    await user.click(within(panel).getByRole('checkbox', { name: 'Took' }));
    expect(onToggle).toHaveBeenCalledWith('took');
    // Toggling leaves the menu open, to change several.
    expect(screen.getByRole('dialog', { name: 'Columns' })).toBeTruthy();
  });

  it('resets, and offers no reset when nothing is hidden', async () => {
    const user = userEvent.setup();
    const onReset = vi.fn();
    const { rerender } = render(<ColumnsMenu columns={COLS} hidden={new Set(['took', 'gone'])} onToggle={() => undefined} onReset={onReset} />);
    // A hidden key that is no column of this table (another table of the same list has it) is not counted.
    await user.click(screen.getByRole('button', { name: 'Columns, 1 hidden' }));
    await user.click(screen.getByRole('button', { name: 'Reset columns' }));
    expect(onReset).toHaveBeenCalledTimes(1);
    // The reset button is about to be disabled, so the focus goes to the first box that can change.
    expect(document.activeElement).toBe(screen.getByRole('checkbox', { name: 'Model' }));
    rerender(<ColumnsMenu columns={COLS} hidden={new Set()} onToggle={() => undefined} onReset={onReset} />);
    expect(screen.getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Reset columns' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('offers Reset by what the caller says changed: columns that start hidden are no choice to undo', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<ColumnsMenu columns={COLS} hidden={new Set(['cost'])} changed={false} onToggle={() => undefined} onReset={() => undefined} />);
    // the button still says what is off
    await user.click(screen.getByRole('button', { name: 'Columns, 1 hidden' }));
    expect((screen.getByRole('button', { name: 'Reset columns' }) as HTMLButtonElement).disabled).toBe(true);
    // every column shown, one of them turned on by the person: that is a choice
    rerender(<ColumnsMenu columns={COLS} hidden={new Set()} changed onToggle={() => undefined} onReset={() => undefined} />);
    expect((screen.getByRole('button', { name: 'Reset columns' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('narrows a long list with a search field, and says when no column matches', async () => {
    const user = userEvent.setup();
    const many = [...COLS, ...['Vendor', 'Tokens', 'Status', 'Started', 'Tenant'].map((label) => ({ key: label.toLowerCase(), label }))];
    render(<ColumnsMenu columns={many} hidden={new Set()} onToggle={() => undefined} onReset={() => undefined} />);
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const search = screen.getByRole('searchbox', { name: 'Search columns' });
    expect(document.activeElement).toBe(search);
    await user.type(search, 'to');
    expect(screen.getAllByRole('checkbox').map((b) => (b as HTMLInputElement).labels![0].textContent)).toEqual(['Took', 'Tokens']);
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(screen.getByRole('checkbox', { name: 'Took' }));
    await user.clear(search);
    await user.type(search, 'zzz');
    expect(screen.getByText('No column matches.')).toBeTruthy();
  });

  it('says so when the table has no columns at all', async () => {
    const user = userEvent.setup();
    render(<ColumnsMenu columns={[]} hidden={new Set()} onToggle={() => undefined} onReset={() => undefined} />);
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const panel = screen.getByRole('dialog', { name: 'Columns' });
    expect(within(panel).getByText('No columns.')).toBeTruthy();
    expect(within(panel).queryByText('No column matches.')).toBeNull();
  });
});

describe('LayoutMenu', () => {
  it('is the row-height button beside the columns: it names the height it has and offers the two', async () => {
    const user = userEvent.setup();
    const onDensity = vi.fn();
    const { rerender } = render(<LayoutMenu density="comfortable" onDensity={onDensity} />);
    const button = screen.getByRole('button', { name: 'Row height: Comfortable' });
    expect([button.className, button.title, button.getAttribute('aria-haspopup')]).toEqual(['ibtn', 'Row height: Comfortable', 'menu']);
    await user.click(button);
    const rows = within(screen.getByRole('menu', { name: 'Row height' })).getAllByRole('menuitemradio');
    expect(rows.map((r) => [r.textContent, r.getAttribute('aria-checked'), r.className])).toEqual([
      ['Comfortable', 'true', 'menu-row on'], ['Compact', 'false', 'menu-row'],
    ]);
    expect(rows[0].querySelector('svg.tick')).not.toBeNull();
    // The open height has the focus, and the arrows move between the two.
    expect(document.activeElement).toBe(rows[0]);
    await user.keyboard('{ArrowDown}{Enter}');
    expect(onDensity).toHaveBeenCalledWith('compact');
    // A pick closes the menu and gives the focus back to the button.
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(button);
    rerender(<LayoutMenu density="compact" onDensity={onDensity} />);
    expect(screen.getByRole('button', { name: 'Row height: Compact' })).toBeTruthy();
  });

  it('hangs from its right edge, as the columns menu beside it', async () => {
    const user = userEvent.setup();
    render(<LayoutMenu density="compact" onDensity={() => undefined} />);
    await user.click(screen.getByRole('button', { name: 'Row height: Compact' }));
    expect(screen.getByRole('menu', { name: 'Row height' }).className).toBe('pop end');
  });

  it('is not drawn on a phone, where every row is the phone row: neither menu, and the toolbar\'s end box is empty', () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    render(
      <Toolbar label="Calls" end={<><ColumnsMenu columns={COLS} hidden={new Set()} onToggle={() => undefined} onReset={() => undefined} /><LayoutMenu density="compact" onDensity={() => undefined} /></>}>
        <button type="button">Add filter</button>
      </Toolbar>,
    );
    const bar = screen.getByRole('toolbar', { name: 'Calls' });
    expect(within(bar).getAllByRole('button').map((b) => b.textContent)).toEqual(['Add filter']);
    expect(bar.querySelector('.tb-r')!.childElementCount).toBe(0);
  });

  it('draws the row height whole in a phone toolbar\'s Filters sheet: its name over a switch of the two heights', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    const user = userEvent.setup();
    const onDensity = vi.fn();
    render(
      <InFilters.Provider value>
        <ColumnsMenu columns={COLS} hidden={new Set()} onToggle={() => undefined} onReset={() => undefined} />
        <LayoutMenu density="compact" onDensity={onDensity} />
      </InFilters.Provider>,
    );
    // The columns menu has nothing to pick on a phone, in the sheet as in the row.
    expect(screen.queryByRole('button', { name: /Columns/ })).toBeNull();
    const heights = screen.getByRole('group', { name: 'Row height' });
    expect(heights.previousElementSibling?.textContent).toBe('Row height');
    expect(within(heights).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual([['Comfortable', 'false'], ['Compact', 'true']]);
    await user.click(within(heights).getByRole('button', { name: 'Comfortable' }));
    expect(onDensity).toHaveBeenCalledWith('comfortable');
  });
});
