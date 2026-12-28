// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { kit } from './parts.kit';

const entry = (start: string) => kit.find((e) => e.title.startsWith(start))!;
function Entry({ start }: { start: string }) {
  return <>{entry(start).render()}</>;
}

describe('the kit page\'s parts', () => {
  it('has a specimen for each part, and each draws', () => {
    expect(kit.map((e) => e.title.split(':')[0])).toEqual([
      'PageHeader on a phone', 'Sheet on a phone', 'RadioCards as pills', 'MoreMenu', 'Meter', 'BlockHead',
      'SearchField with the menu of filter keys', 'BulkDrawer', 'A table cell that is only a mark',
    ]);
    for (const e of kit) {
      const { container, unmount } = render(<Entry start={e.title} />);
      expect(container.querySelector('.kit-it'), e.title).not.toBeNull();
      unmount();
    }
  });

  it('shows a header with a long title beside its More button, and its icon', () => {
    const { container } = render(<Entry start="PageHeader on a phone" />);
    const bar = screen.getByRole('heading', { level: 1, name: 'claude-code-ana-example-com-workstation' }).parentElement!;
    expect(bar.querySelector(':scope > svg')).not.toBeNull();
    expect(within(bar).getByRole('button', { name: 'More' })).toBeTruthy();
    expect(container.querySelectorAll('.hdr')).toHaveLength(4);
    // The last one has outline buttons beside a menu of the page's own: one More, the page's.
    const own = [...container.querySelectorAll('.hdr')].at(-1)!;
    expect(within(own as HTMLElement).getAllByRole('button', { name: /^More/ })).toHaveLength(1);
  });

  it('shows the pills, the menus with and without icons, the meters and the headings', async () => {
    const user = userEvent.setup();
    const pills = render(<Entry start="RadioCards as pills" />);
    expect(screen.getByRole('radiogroup', { name: 'How you call' }).className).toBe('rcards rcards-row rcards-pill');
    pills.unmount();
    const menus = render(<Entry start="MoreMenu" />);
    await user.click(screen.getByRole('button', { name: 'More, some icons' }));
    expect(screen.getAllByRole('menuitem').map((r) => r.firstElementChild!.getAttribute('class'))).toEqual(['i s14', 'more-noi', 'more-noi', 'more-noi']);
    menus.unmount();
    const meters = render(<Entry start="Meter" />);
    expect(screen.getAllByRole('meter').map((m) => m.querySelector('.mtr-fill')!.className.replace(/^mtr-fill ?/, ''))).toEqual(['', 'warn', 'fail', '', '', 'ok', 'ok']);
    expect(screen.getByRole('meter', { name: 'ci-deploy quota used' }).querySelector<HTMLElement>('.mtr-fill')!.style.width).toBe('100%');
    meters.unmount();
    render(<Entry start="BlockHead" />);
    expect(screen.getByRole('link', { name: 'See all Agents' }).getAttribute('href')).toBe('#/agents');
    expect(screen.getByRole('heading', { level: 3, name: 'What it may do' })).toBeTruthy();
  });

  it('writes a picked key into the search field', async () => {
    const user = userEvent.setup();
    render(<Entry start="SearchField" />);
    await user.click(screen.getAllByRole('button', { name: 'Filter by a field' })[0]);
    await user.click(screen.getByRole('menuitem', { name: /Status/ }));
    expect((screen.getByRole('textbox', { name: 'Search agents' }) as HTMLInputElement).value).toBe('status:');
  });

  it('opens the bulk drawer as a sheet, by its count and by its one row\'s name', async () => {
    const user = userEvent.setup();
    render(<Entry start="BulkDrawer" />);
    await user.click(screen.getByRole('button', { name: 'Move 3 operations' }));
    const many = screen.getByRole('dialog', { name: 'Move to group · 3 operations' });
    expect(many.className).toContain('sht');
    await user.click(within(many).getByRole('button', { name: 'Cancel' }));
    await user.click(screen.getByRole('button', { name: 'Move support.reply' }));
    expect(screen.getByRole('dialog', { name: 'Move to group · support.reply' })).toBeTruthy();
  });

  it('shows a table whose marks carry their words: a flag, a term and a stale chip', () => {
    render(<Entry start="A table cell that is only a mark" />);
    const table = screen.getByRole('table', { name: 'Calls' });
    const row = (name: string) => within(table).getByRole('rowheader', { name }).closest('tr')!;
    // The lock is text in its cell, and its sentence is its description.
    const lock = within(row('support.reply')).getByText('Not stored');
    expect(lock.className).toBe('flag-w');
    expect(document.getElementById(lock.closest('.term')!.getAttribute('aria-describedby')!)!.textContent).toBe('Its operation is sensitive, so bobr keeps no text of the call.');
    // A press on the stale chip says what ran, with no pointer over it.
    const stale = within(row('agents.plan')).getByText('stale');
    fireEvent.click(stale);
    expect(within(row('agents.plan')).getAllByRole('tooltip').map((t) => t.textContent)).toContain('Picked large-1; small-1 ran.');
    expect(within(row('agents.plan')).getByText('flex').className).toBe('term');
  });
});
