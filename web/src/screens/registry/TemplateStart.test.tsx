// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The template step by itself: a sheet named for the new thing, the question and its line, the cards, and no filled
// button. The three editors that open on it are tested where they live.
import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TemplateStart } from './TemplateStart';

const TEMPLATES = [
  { key: 'chat', title: 'Chat reply', hint: 'A model answers a message, with fallbacks.', icon: 'prompt' as const },
  { key: 'rerank', title: 'Rerank', hint: 'Orders results by how well they answer.', icon: 'filter' as const },
];

function draw() {
  const on = { pick: vi.fn(), scratch: vi.fn(), close: vi.fn() };
  render(
    <TemplateStart title="New operation" question="What should it do?" lede="A template fills the form." templates={TEMPLATES}
      onPick={on.pick} scratch="Empty operation" onScratch={on.scratch} onClose={on.close} />,
  );
  return { on, user: userEvent.setup(), sheet: screen.getByRole('dialog', { name: 'New operation' }) };
}

describe('TemplateStart', () => {
  it('is a sheet named for the new thing, with the question, its line and the cards', () => {
    const { sheet } = draw();
    expect(sheet.classList.contains('sht')).toBe(true);
    expect(sheet.querySelector('.sht-t')?.textContent).toBe('New operation');
    expect(within(sheet).getByRole('heading', { level: 3, name: 'What should it do?' })).toBeTruthy();
    expect(within(sheet).getByText('A template fills the form.')).toBeTruthy();
    const templates = within(sheet).getByRole('group', { name: 'Start from a template' });
    expect(within(templates).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual(['Chat reply', 'Rerank']);
    const own = within(sheet).getByRole('group', { name: 'Start from scratch' });
    expect(within(own).getAllByRole('button').map((b) => b.textContent)).toEqual(['Empty operation']);
  });

  it('has Cancel and Close and no filled button: a card is the way on', async () => {
    const { sheet, on, user } = draw();
    expect(sheet.querySelector('.btn.pri')).toBeNull();
    expect(within(sheet).getByRole('button', { name: 'Close' })).toBeTruthy();
    // It holds no field, so the focus is on its title, inside the sheet.
    expect(sheet.contains(document.activeElement)).toBe(true);
    await user.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    expect(on.close).toHaveBeenCalledTimes(1);
  });

  it('answers a card with its key, and the scratch card with its own press', async () => {
    const { sheet, on, user } = draw();
    await user.click(within(sheet).getByRole('button', { name: 'Rerank' }));
    expect(on.pick).toHaveBeenCalledWith('rerank');
    await user.click(within(sheet).getByRole('button', { name: 'Empty operation' }));
    expect(on.scratch).toHaveBeenCalledTimes(1);
    expect(on.close).not.toHaveBeenCalled();
  });
});
