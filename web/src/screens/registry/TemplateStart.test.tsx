// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The template step by itself: a sheet named for the new thing, the question and its line, the cards (one of them
// off, with its reason), and no filled button. The three editors that open on it are tested where they live.
import { describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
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
    // The empty form's card is named by its label and described by its second line.
    const own = within(sheet).getByRole('group', { name: 'Start from scratch' });
    expect(within(own).getAllByRole('button').map((b) => [b.querySelector('b')?.textContent, b.querySelector('small')?.textContent]))
      .toEqual([['Empty operation', 'Name it and pick everything yourself.']]);
    expect(within(own).getByRole('button', { name: 'Empty operation' })).toBeTruthy();
  });

  it('draws the icon of the new thing in a square beside the question, as a card draws its own, when it is given one', () => {
    const none = draw();
    expect(none.sheet.querySelector('.stf-intro .tcard-kind')).toBeNull();
    cleanup();
    render(
      <TemplateStart title="New operation" icon="ops" question="What should it do?" lede="A template fills the form." templates={TEMPLATES}
        onPick={vi.fn()} scratch="Empty operation" onScratch={vi.fn()} onClose={vi.fn()} />,
    );
    const intro = screen.getByRole('heading', { level: 3, name: 'What should it do?' }).closest('.stf-intro')!;
    // The square is the first thing of the line, for the eye only: the heading names the step.
    expect([intro.firstElementChild!.className, intro.firstElementChild!.querySelector('svg')?.getAttribute('aria-hidden')]).toEqual(['tcard-kind', 'true']);
    expect(intro.textContent).toBe('What should it do?A template fills the form.');
  });

  it('is as wide as the editor a pick opens: the kit\'s sheet, with the empty card first and the cards two to a row', async () => {
    const { sheet } = draw();
    // The sheet takes no class that widens it: the kit's sheet is one width, the editor's.
    expect(sheet.className.split(' ').filter((c) => c.startsWith('stf'))).toEqual([]);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/template-start.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').replace(/\s+/g, ' ');
    expect(css).not.toMatch(/[{;]width:/);
    // One column of groups, the second (the empty form's) drawn first, and each group's cards two to a row, every
    // row as high as the tallest.
    expect(css).toContain('.stf > .stf-intro + div{grid-template-columns:minmax(0,1fr);gap:22px}');
    expect(css).toContain('.stf > .stf-intro + div > div + div{order:-1}');
    expect(css).toContain('.stf > .stf-intro + div > div > div{grid-template-columns:repeat(2,minmax(0,1fr));grid-auto-rows:1fr}');
    // A phone's cards are one to a row.
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.stf > .stf-intro + div > div > div{grid-template-columns:minmax(0,1fr)}');
    // The rules above reach the kit's grid, its groups and their rows without the kit's own classes.
    const grid = sheet.querySelector('.stf > .stf-intro + div')!;
    expect(grid.classList.contains('tpl')).toBe(true);
    expect([...grid.querySelectorAll(':scope > div + div > div > button')].map((b) => b.querySelector('b')?.textContent)).toEqual(['Empty operation']);
    expect(grid.querySelectorAll(':scope > div > div > button')).toHaveLength(3);
  });

  it('draws a template the project cannot use off, with the reason in place of its hint, and does not pick it', async () => {
    const on = { pick: vi.fn(), scratch: vi.fn(), close: vi.fn() };
    render(
      <TemplateStart title="New operation" question="What should it do?" lede="A template fills the form."
        templates={[...TEMPLATES, { key: 'judge', title: 'Judge', hint: 'Grades an answer.', icon: 'scale', disabled: true, reason: 'Needs a model of type evaluation.' }]}
        onPick={on.pick} scratch="Empty operation" onScratch={on.scratch} onClose={on.close} />,
    );
    const card = screen.getByRole('button', { name: 'Judge' });
    expect(card.getAttribute('aria-disabled')).toBe('true');
    expect(card.querySelector('small')?.textContent).toBe('Needs a model of type evaluation.');
    await userEvent.setup().click(card);
    expect(on.pick).not.toHaveBeenCalled();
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

  it('rings the empty card a step darker than a template, with no fill; the violet ring is for a card that is picked', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/template-start.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // The strong line inside the card's edge, and its icon on the first line, where every card's icon is.
    expect(css).toContain('.stf button.scratch{align-items:flex-start;background:transparent;box-shadow:inset 0 0 0 1px var(--line-strong)}');
    // Under the pointer it keeps its ring: the kit's hover names one class fewer and would not reach it.
    expect(css).toContain('.stf button.scratch:hover{background:var(--hover)}');
    // The ring of a picked card is the kit's own rule, which names the card's state and so outranks the one above.
    const kit = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../../styles/cards.css`, 'utf8');
    expect(kit).toContain('.tcard.scratch.on,.tcard.scratch.on:hover{box-shadow:0 0 0 1.5px var(--violet)}');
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
