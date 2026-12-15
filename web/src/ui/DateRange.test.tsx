// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { custom, type Range, resolve } from '../lib/range';
import { DateRange } from './DateRange';
import { Panel } from './kit';

// StandInDialog draws what DateRange looks for in a Dialog: a role="dialog" box with the class dlg, which
// closes on an Escape nothing inside it stopped.
function StandInDialog({ title, onClose, children }: { title: string; onClose(): void; children: ReactNode }) {
  return (
    <div role="dialog" aria-modal="true" aria-label={title} className="dlg"
      onKeyDown={(e) => {
        if (e.key !== 'Escape' || e.defaultPrevented) return;
        e.stopPropagation();
        onClose();
      }}>
      {children}
    </div>
  );
}

const today = new Date('2026-12-10T15:20:00Z');

function setup(value: Range = resolve('30d', today), props: { max?: string; compare?: boolean } = {}) {
  const onChange = vi.fn();
  const user = userEvent.setup();
  render(<DateRange value={value} onChange={onChange} today={today} {...props} />);
  return { onChange, user };
}

const day = (name: string) => screen.getByRole('button', { name });
const dialog = () => screen.queryByRole('dialog', { name: 'Date range' });

describe('DateRange', () => {
  it('shows the range on its button, and a preset applies at once', async () => {
    const { onChange, user } = setup();
    const open = screen.getByRole('button', { name: /^Last 30 days/ });
    expect(open.textContent).toContain('Nov 11 \u2013 Dec 10');
    expect(open.getAttribute('aria-expanded')).toBe('false');

    await user.click(open);
    expect(dialog()).toBeTruthy();
    expect(open.getAttribute('aria-expanded')).toBe('true');
    const presets = screen.getByRole('group', { name: 'Presets' });
    expect([...presets.querySelectorAll('button')].map((b) => b.firstChild!.textContent))
      .toEqual(['Last 7 days', 'Last 30 days', 'This month', 'Last month', 'This quarter', 'Custom']);
    expect(screen.getByRole('button', { name: /^Last 30 days/, pressed: true })).toBe(document.activeElement);
    expect(screen.getByText(/compared with Oct 12 \u2013 Nov 10, the 30 days before/)).toBeTruthy();

    // A preset is whole: it applies on the click, with no Apply. The button then says what it compares.
    await user.click(screen.getByRole('button', { name: /^Last month/ }));
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenCalledWith(resolve('last-month', today));
    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(open);
  });

  it('keeps Custom open to pick two days, and changes nothing before Apply', async () => {
    const { onChange, user } = setup();
    await user.click(screen.getByRole('button', { name: /^Last 30 days/ }));
    await user.click(screen.getByRole('button', { name: /^Custom/ }));
    expect(dialog()).toBeTruthy();
    expect(screen.getByRole('button', { name: /^Custom/ }).getAttribute('aria-pressed')).toBe('true');
    await user.click(day('Nov 1, 2026'));
    await user.click(day('Nov 15, 2026'));
    expect(onChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onChange).toHaveBeenCalledWith(custom('2026-11-01', '2026-11-15'));
  });

  it('compares this month with the same days of the month before', async () => {
    const { user } = setup(resolve('month', today));
    await user.click(screen.getByRole('button', { name: /^This month/ }));
    expect(screen.getByText(/compared with Nov 1\u201310, the same days of the month before/)).toBeTruthy();
  });

  it('picks two days, in either order, and says what they are compared with', async () => {
    const { onChange, user } = setup();
    await user.click(screen.getByRole('button', { name: /^Last 30 days/ }));

    await user.click(day('Nov 15, 2026'));
    expect(screen.getByText('Pick the last day.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Apply' }).hasAttribute('disabled')).toBe(true);
    expect(screen.getByRole('button', { name: /^Custom/ }).getAttribute('aria-pressed')).toBe('true');
    await user.click(day('Nov 1, 2026'));

    expect(screen.getByText('15 days')).toBeTruthy();
    expect(screen.getByText(/compared with Oct 17\u201331, the 15 days before/)).toBeTruthy();
    expect(day('Nov 8, 2026').getAttribute('aria-pressed')).toBe('true');
    expect(day('Nov 16, 2026').getAttribute('aria-pressed')).toBe('false');
    expect((screen.getByLabelText('From') as HTMLInputElement).value).toBe('Nov 1, 2026');
    expect((screen.getByLabelText('To, included') as HTMLInputElement).value).toBe('Nov 15, 2026');

    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onChange).toHaveBeenCalledWith(custom('2026-11-01', '2026-11-15'));
  });

  it('reads typed days and shows their months', async () => {
    const { onChange, user } = setup();
    await user.click(screen.getByRole('button', { name: /^Last 30 days/ }));
    const from = screen.getByLabelText('From') as HTMLInputElement;
    await user.clear(from);
    await user.type(from, '2026-08-03{Enter}');
    expect(from.value).toBe('Aug 3, 2026');
    expect(screen.getByRole('group', { name: 'December 2026' })).toBeTruthy();

    const to = screen.getByLabelText('To, included') as HTMLInputElement;
    await user.clear(to);
    await user.type(to, 'Aug 20 2026{Enter}');
    expect(screen.getByRole('group', { name: 'August 2026' })).toBeTruthy();
    expect(screen.getByText('18 days')).toBeTruthy();

    await user.clear(to);
    await user.type(to, 'soon{Enter}');
    expect(to.value).toBe('Aug 20, 2026'); // text that is no day goes back
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    expect(onChange).toHaveBeenCalledWith(custom('2026-08-03', '2026-08-20'));
  });

  it('moves by day and week with the arrows, picks with Enter and closes with Escape', async () => {
    const { onChange, user } = setup(custom('2026-12-03', '2026-12-09'));
    const open = screen.getByRole('button', { name: /^Dec 3\u20139/ });
    await user.click(open);
    const stop = day('Dec 9, 2026');
    expect(stop.tabIndex).toBe(0);
    expect(day('Dec 8, 2026').tabIndex).toBe(-1);

    stop.focus();
    await user.keyboard('{ArrowLeft}');
    expect(document.activeElement).toBe(day('Dec 8, 2026'));
    await user.keyboard('{ArrowUp}{ArrowUp}');
    expect(document.activeElement).toBe(day('Nov 24, 2026'));
    await user.keyboard('{Enter}');
    expect(screen.getByText('Pick the last day.')).toBeTruthy();
    await user.keyboard('{ArrowDown}{ArrowRight}{Enter}');
    expect(screen.getByText('9 days')).toBeTruthy();
    expect(screen.getByLabelText<HTMLInputElement>('From').value).toBe('Nov 24, 2026');
    expect(screen.getByLabelText<HTMLInputElement>('To, included').value).toBe('Dec 2, 2026');

    // Across the left edge, the months follow the focus.
    for (let i = 0; i < 5; i++) await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(day('Oct 28, 2026'));
    expect(screen.getByRole('group', { name: 'October 2026' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'December 2026' })).toBeNull();

    await user.keyboard('{Escape}');
    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(open);
    expect(onChange).not.toHaveBeenCalled();
  });

  it('keeps the days after max out of reach', async () => {
    const { user } = setup(custom('2026-12-01', '2026-12-05'), { max: '2026-12-05' });
    await user.click(screen.getByRole('button', { name: /^Dec 1\u20135/ }));
    expect(day('Dec 6, 2026').hasAttribute('disabled')).toBe(true);
    expect(day('Dec 5, 2026').hasAttribute('disabled')).toBe(false);
    expect(screen.getByRole('button', { name: 'Later month' }).hasAttribute('disabled')).toBe(true);

    day('Dec 5, 2026').focus();
    await user.keyboard('{ArrowRight}{ArrowDown}');
    expect(document.activeElement).toBe(day('Dec 5, 2026'));

    const to = screen.getByLabelText<HTMLInputElement>('To, included');
    await user.clear(to);
    await user.type(to, '2026-12-25{Enter}');
    expect(to.value).toBe('Dec 5, 2026');
  });

  it('defaults max to today and steps the months', async () => {
    const { user } = setup();
    await user.click(screen.getByRole('button', { name: /^Last 30 days/ }));
    expect(day('Dec 11, 2026').hasAttribute('disabled')).toBe(true);
    expect(day('Dec 10, 2026').getAttribute('aria-current')).toBe('date');
    await user.click(screen.getByRole('button', { name: 'Earlier month' }));
    expect(screen.getByRole('group', { name: 'October 2026' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'November 2026' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Later month' }));
    expect(screen.getByRole('group', { name: 'December 2026' })).toBeTruthy();
  });

  it('cancels, and closes on a click outside', async () => {
    const { onChange, user } = setup();
    const open = screen.getByRole('button', { name: /^Last 30 days/ });
    await user.click(open);
    await user.click(day('Nov 15, 2026'));
    await user.click(day('Nov 20, 2026'));
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(dialog()).toBeNull();

    await user.click(open);
    expect(screen.getByRole('button', { name: /^Last 30 days/, pressed: true })).toBeTruthy(); // the draft starts over
    await user.click(document.body);
    expect(dialog()).toBeNull();
    expect(onChange).not.toHaveBeenCalled();
  });

  it('closes when the focus tabs out of it, and stays open for a click on its own text', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<><DateRange value={resolve('30d', today)} onChange={onChange} today={today} /><button type="button">Next on the page</button></>);
    await user.click(screen.getByRole('button', { name: /^Last 30 days/ }));
    await user.click(screen.getByText('December 2026', { selector: '.cal-m' }));
    expect(dialog()).toBeTruthy();

    screen.getByRole('button', { name: 'Apply' }).focus();
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Next on the page' }));
    expect(dialog()).toBeNull();
    expect(onChange).not.toHaveBeenCalled();
  });

  it('offers only the presets it is given, and can leave out the comparison', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<DateRange value={resolve('7d', today)} onChange={onChange} today={today} presets={['7d', 'custom']} compare={false} />);
    await user.click(screen.getByRole('button', { name: /^Last 7 days/ }));
    expect(screen.getAllByRole('button', { pressed: true }).length).toBeGreaterThan(0);
    expect([...screen.getByRole('group', { name: 'Presets' }).querySelectorAll('button')].map((b) => b.firstChild!.textContent))
      .toEqual(['Last 7 days', 'Custom']);
    expect(screen.getByText('7 days')).toBeTruthy();
    expect(screen.queryByText(/compared with/)).toBeNull();
    expect(document.querySelector('.cal-d.cmp')).toBeNull();
  });

  it('draws one month under its button when narrow, and scrolls itself into view', async () => {
    const scrolled = vi.fn();
    const before = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrolled;
    try {
      const user = userEvent.setup();
      render(<DateRange value={resolve('30d', today)} onChange={vi.fn()} today={today} narrow />);
      await user.click(screen.getByRole('button', { name: /^Last 30 days/ }));
      const pop = dialog()!;
      expect(pop.className).toBe('drp left narrow');
      expect(pop.querySelectorAll('.cal')).toHaveLength(1);
      expect(screen.getByRole('group', { name: 'December 2026' })).toBeTruthy();
      expect(scrolled).toHaveBeenCalledWith({ block: 'nearest' });
      expect(scrolled.mock.contexts[0]).toBe(pop);
      expect(screen.getByRole('button', { name: /^Last 30 days/, pressed: true })).toBe(document.activeElement);
      // The month before is one step back.
      await user.click(screen.getByRole('button', { name: 'Earlier month' }));
      expect(screen.getByRole('group', { name: 'November 2026' })).toBeTruthy();
    } finally {
      Element.prototype.scrollIntoView = before;
    }
  });

  // Inside a Dialog or a modal Panel the popover draws narrow by itself, so it stays inside the dialog's box,
  // and Escape closes it first, the dialog second. In a Dialog it opens in the dialog's flow.
  for (const [where, className, draw] of [
    ['a Dialog', 'drp left narrow flow', (onClose: () => void) => (
      <StandInDialog title="Send past calls again" onClose={onClose}>
        <DateRange value={resolve('30d', today)} onChange={vi.fn()} today={today} compare={false} />
      </StandInDialog>
    )],
    ['a modal Panel', 'drp left narrow', (onClose: () => void) => (
      <Panel modal title="New dataset" onClose={onClose}>
        <DateRange value={resolve('30d', today)} onChange={vi.fn()} today={today} compare={false} />
      </Panel>
    )],
  ] as const) {
    it(`opens narrow inside ${where}, and Escape closes the popover before the dialog`, async () => {
      const onClose = vi.fn();
      const user = userEvent.setup();
      render(draw(onClose));
      const open = screen.getByRole('button', { name: /^Last 30 days/ });
      await user.click(open);
      const pop = dialog()!;
      // In a Dialog it opens in the flow, so the dialog grows to hold it.
      expect(pop.className).toBe(className);
      expect(pop.querySelectorAll('.cal')).toHaveLength(1);
      await user.keyboard('{Escape}');
      expect(dialog()).toBeNull();
      expect(onClose).not.toHaveBeenCalled();
      expect(document.activeElement).toBe(open);
      await user.keyboard('{Escape}');
      expect(onClose).toHaveBeenCalledTimes(1);
    });
  }

  it('opens wide outside a dialog, as before', async () => {
    const { user } = setup();
    await user.click(screen.getByRole('button', { name: /^Last 30 days/ }));
    expect(dialog()!.classList.contains('narrow')).toBe(false);
    expect(dialog()!.querySelectorAll('.cal')).toHaveLength(2);
  });
});
