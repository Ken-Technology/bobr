// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the form inputs promise the forms written against them: which props reach the input and which the
// root, how a Field's error marks them, and that an Escape they do not use still reaches the panel around
// them.
import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Field, Panel } from './kit';
import { Combobox, MultiSelect } from './Combobox';
import { DateField } from './DateField';
import { DateRange } from './DateRange';
import { resolve } from '../lib/range';

const OPTIONS = [{ value: 'small-1' }, { value: 'large-1' }];
const today = new Date('2026-12-15T12:00:00Z');

describe('the form inputs and their props', () => {
  it('names the input by aria-label or aria-labelledby outside a Field, and gives other props to the root', () => {
    const { container } = render(
      <>
        <Combobox aria-label="Model" className="wide" data-testid="one" value={null} options={OPTIONS} onChange={vi.fn()} />
        <span id="vendors">Vendors</span>
        <MultiSelect aria-labelledby="vendors" className="tall" title="Vendors to try" value={[]} options={OPTIONS} onChange={vi.fn()} />
      </>,
    );
    expect(screen.getByRole('combobox', { name: 'Model' }).tagName).toBe('INPUT');
    const one = screen.getByTestId('one');
    expect(one.className).toBe('combo wide');
    expect(one.hasAttribute('aria-label')).toBe(false);
    expect(screen.getByRole('combobox', { name: 'Vendors' }).tagName).toBe('INPUT');
    const many = container.querySelector('.tall')!;
    expect(many.className).toBe('combo tall');
    expect(many.getAttribute('title')).toBe('Vendors to try');
    expect(many.hasAttribute('aria-labelledby')).toBe(false);
  });

  it('marks the input invalid and outlines the box when its Field has an error', () => {
    const { container } = render(
      <>
        <Field label="Model" error="Pick a model."><Combobox value={null} options={OPTIONS} onChange={vi.fn()} /></Field>
        <Field label="Vendors" error="Pick a vendor."><MultiSelect value={[]} options={OPTIONS} onChange={vi.fn()} /></Field>
      </>,
    );
    const one = screen.getByRole('combobox', { name: 'Model' });
    expect(one.getAttribute('aria-invalid')).toBe('true');
    expect(one.getAttribute('aria-describedby')).toBe(screen.getByText('Pick a model.').id);
    expect(screen.getByRole('combobox', { name: 'Vendors' }).getAttribute('aria-invalid')).toBe('true');
    expect(container.querySelector('.combo-box.bad')).not.toBeNull();
    expect(container.querySelector('.combo-multi.bad')).not.toBeNull();
  });

  it('gives a DateField other props and keeps its input class', () => {
    render(<Field label="Starts on"><DateField className="short" name="since" value="2026-12-01" onChange={vi.fn()} /></Field>);
    const input = screen.getByLabelText('Starts on') as HTMLInputElement;
    expect(input.type).toBe('date');
    expect(input.className).toBe('input short');
    expect(input.name).toBe('since');
  });
});

describe('an Escape the input does not use', () => {
  it('reaches a modal panel once the combobox list is closed', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(
      <Panel modal title="Edit route" onClose={onClose}>
        <Field label="Model"><Combobox value="small-1" options={OPTIONS} onChange={vi.fn()} /></Field>
      </Panel>,
    );
    await user.click(screen.getByRole('combobox', { name: 'Model' }));
    expect(screen.getByRole('listbox')).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(onClose).not.toHaveBeenCalled();
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('reaches a modal panel from a closed date range', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(
      <Panel modal title="New dataset" onClose={onClose}>
        <DateRange value={resolve('30d', today)} onChange={vi.fn()} today={today} />
      </Panel>,
    );
    screen.getByRole('button', { name: /^Last 30 days/ }).focus();
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
