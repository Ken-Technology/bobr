// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TemplateGrid } from './TemplateGrid';

const TEMPLATES = [
  { key: 'chat', title: 'Chat reply', hint: 'Answers a person in a few sentences.', icon: 'prompt' as const },
  { key: 'classify', title: 'Classifier', hint: 'Picks one label, with no thinking.' },
];

describe('TemplateGrid', () => {
  it('is a group under its heading, of buttons each named by its title and described by its hint', () => {
    render(<TemplateGrid label="Start from a template" templates={TEMPLATES} onPick={() => undefined} />);
    const group = screen.getByRole('group', { name: 'Start from a template' });
    expect(within(group).getByRole('heading', { name: 'Start from a template' })).toBeTruthy();
    expect(within(group).getAllByRole('button')).toHaveLength(2);
    const classifier = screen.getByRole('button', { name: 'Classifier' });
    expect(document.getElementById(classifier.getAttribute('aria-describedby')!)!.textContent).toBe('Picks one label, with no thinking.');
    // A template with an icon draws it in a tile; one without draws none.
    expect(screen.getByRole('button', { name: 'Chat reply' }).querySelector('.tcard-kind svg')).toBeTruthy();
    expect(classifier.querySelector('.tcard-kind')).toBeNull();
    // With no "from scratch" the templates take the whole width.
    expect(group.parentElement!.className).toBe('tpl only');
  });

  it('tells its caller which template was picked, by click and by the keyboard', async () => {
    const onPick = vi.fn();
    const user = userEvent.setup();
    render(<TemplateGrid label="Start from a template" templates={TEMPLATES} onPick={onPick} />);
    await user.click(screen.getByRole('button', { name: 'Classifier' }));
    expect(onPick).toHaveBeenLastCalledWith('classify');
    screen.getByRole('button', { name: 'Chat reply' }).focus();
    await user.keyboard('{Enter}');
    expect(onPick).toHaveBeenLastCalledWith('chat');
  });

  it('draws a template that cannot be used faint, with the reason as its second line, and does not pick it', async () => {
    const onPick = vi.fn();
    const user = userEvent.setup();
    render(<TemplateGrid label="Start from a template" onPick={onPick} templates={[
      ...TEMPLATES,
      { key: 'judge', title: 'Judge', hint: 'Scores an answer from 1 to 5.', icon: 'check' as const, disabled: true, reason: 'No model of this project lists the type evaluation.' },
    ]} />);
    const card = screen.getByRole('button', { name: 'Judge' });
    // it keeps the focus and its name, so the reason is heard; it is said to be off, never the disabled attribute
    expect([card.className, card.getAttribute('aria-disabled'), card.hasAttribute('disabled')]).toEqual(['tcard off', 'true', false]);
    expect(document.getElementById(card.getAttribute('aria-describedby')!)!.textContent).toBe('No model of this project lists the type evaluation.');
    expect(within(card).queryByText('Scores an answer from 1 to 5.')).toBeNull();
    await user.click(card);
    card.focus();
    await user.keyboard('{Enter}');
    await user.keyboard(' ');
    expect(onPick).not.toHaveBeenCalled();
    // the others are as they were
    expect(screen.getByRole('button', { name: 'Classifier' }).getAttribute('aria-disabled')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Classifier' }));
    expect(onPick).toHaveBeenCalledWith('classify');
    // disabled with no reason keeps its hint
    render(<TemplateGrid label="More" onPick={onPick} templates={[{ key: 'x', title: 'Later', hint: 'Not yet.', disabled: true }]} />);
    const later = screen.getByRole('button', { name: 'Later' });
    expect(document.getElementById(later.getAttribute('aria-describedby')!)!.textContent).toBe('Not yet.');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.tcard.off{cursor:default}');
    // the icon and the title are faint; the reason is read at its full color
    expect(css).toContain('.tcard.off .tcard-kind,.tcard.off .tcard-t b{opacity:.5}');
    expect(css).toContain('.tcard.off:hover{background:var(--surface);box-shadow:var(--sh-card)}');
  });

  it('gives the scratch card a second line and an icon of its own when asked, and the plus alone otherwise', () => {
    const { rerender } = render(<TemplateGrid label="Start from a template" templates={TEMPLATES} onPick={() => undefined}
      scratch={{ label: 'Empty operation', hint: 'Every field as bobr starts it.', icon: 'ops' as const, onPick: () => undefined }} />);
    const card = screen.getByRole('button', { name: 'Empty operation' });
    expect(document.getElementById(card.getAttribute('aria-describedby')!)!.textContent).toBe('Every field as bobr starts it.');
    const drawn = card.querySelector('.tcard-kind svg')!.innerHTML;
    rerender(<TemplateGrid label="Start from a template" templates={TEMPLATES} onPick={() => undefined} scratch={{ label: 'Empty operation', onPick: () => undefined }} />);
    const plain = screen.getByRole('button', { name: 'Empty operation' });
    expect(plain.getAttribute('aria-describedby')).toBeNull();
    expect(plain.querySelector('small')).toBeNull();
    // the icon asked for is not the plus
    expect(plain.querySelector('.tcard-kind svg')!.innerHTML).not.toBe(drawn);
  });

  it('names a template whose key has a space in it', () => {
    render(<TemplateGrid label="Start from a template" templates={[{ key: 'chat reply', title: 'Chat reply', hint: 'Answers a person.' }]} onPick={() => undefined} />);
    const card = screen.getByRole('button', { name: 'Chat reply' });
    expect(document.getElementById(card.getAttribute('aria-describedby')!)!.textContent).toBe('Answers a person.');
  });

  it('puts "from scratch" in a column of its own, after the templates, only when asked', async () => {
    const onPick = vi.fn();
    const scratch = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<TemplateGrid label="Start from a template" templates={TEMPLATES} onPick={onPick} />);
    expect(screen.queryByRole('group', { name: 'Start from scratch' })).toBeNull();
    rerender(<TemplateGrid label="Start from a template" templates={TEMPLATES} onPick={onPick} scratch={{ label: 'Empty operation', onPick: scratch }} />);
    const own = screen.getByRole('group', { name: 'Start from scratch' });
    expect(own.parentElement!.className).toBe('tpl');
    const card = within(own).getByRole('button', { name: 'Empty operation' });
    expect(card.classList.contains('scratch')).toBe(true);
    const all = screen.getAllByRole('button');
    expect(all[all.length - 1]).toBe(card);
    await user.click(card);
    expect(scratch).toHaveBeenCalledTimes(1);
    expect(onPick).not.toHaveBeenCalled();
  });
});
