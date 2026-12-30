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

  it('draws "Start from scratch" first on a phone, where it would else come after every card', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // The one column of a phone holds the templates, a screen or more of them: the empty form leads.
    expect(phone).toContain('.tpl > .tpl-col + .tpl-col{order:-1}');
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toContain('order:-1');
  });

  it('rings the card that is picked: the one whose sheet is open over the grid', async () => {
    const { rerender } = render(<TemplateGrid label="Start from a client" onPick={() => undefined}
      templates={[{ ...TEMPLATES[0], on: true }, TEMPLATES[1]]} scratch={{ label: 'Just a key', onPick: () => undefined }} />);
    const picked = screen.getByRole('button', { name: 'Chat reply' });
    expect([picked.className, picked.getAttribute('aria-current')]).toEqual(['tcard on', 'true']);
    const other = screen.getByRole('button', { name: 'Classifier' });
    expect([other.className, other.hasAttribute('aria-current')]).toEqual(['tcard', false]);
    expect(screen.getByRole('button', { name: 'Just a key' }).className).toBe('tcard scratch');
    // The card for an empty form is picked the same way.
    rerender(<TemplateGrid label="Start from a client" onPick={() => undefined} templates={TEMPLATES} scratch={{ label: 'Just a key', onPick: () => undefined, on: true }} />);
    const scratch = screen.getByRole('button', { name: 'Just a key' });
    expect([scratch.className, scratch.getAttribute('aria-current')]).toEqual(['tcard scratch on', 'true']);
    expect(screen.getByRole('button', { name: 'Chat reply' }).className).toBe('tcard');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // Violet says picked. The ring stays under the pointer, on a template and on the card for an empty form alike.
    expect(css).toContain('.tcard.on,.tcard.on:hover,.tcard.scratch.on,.tcard.scratch.on:hover{box-shadow:0 0 0 1.5px var(--violet)}');
    expect(css.indexOf('.tcard.on,')).toBeGreaterThan(css.indexOf('.tcard.off:hover{'));
  });

  it('draws the card for an empty form with its neighbours\' border at rest: a ring only when it is picked', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // "Just a key", "Empty operation" and "Custom rule" had a ring of --line-strong, four steps darker than the
    // cards beside them, and read as the picked one. The card's own rules now say where its text sits and how its
    // icon's tile is drawn, and nothing about its edge, its fill or its hover: those are every card's.
    const own = [...css.matchAll(/([^{}]*\.tcard\.scratch[^{}]*)\{([^}]*)\}/g)].filter((m) => !m[1].includes('.on'));
    // Its icon is level with the icons of the cards beside it: the card starts its parts at the top, as every
    // card does (centred in the card's least height, the icon stood 6px lower, and 10px with its hint). A label
    // with no hint under it sits beside the middle of the icon, in a box as tall as the icon.
    expect(own.map((m) => `${m[1].trim()}{${m[2]}}`)).toEqual(['.tcard.scratch .tcard-t{justify-content:center;min-height:36px}', '.tcard.scratch .tcard-kind{background:transparent}']);
    expect(/\.tcard\{([^}]*)\}/.exec(css)![1]).toContain('align-items:flex-start');
    expect(/\.tcard-kind\{([^}]*)\}/.exec(css)![1]).toContain('height:36px');
    expect(css).toContain('.tcard{display:flex;align-items:flex-start;gap:12px;min-width:0;min-height:76px;padding:14px;border:0;border-radius:10px;background:var(--surface);box-shadow:var(--sh-card);');
    expect(css).toContain('.tcard:hover{background:var(--focus-tint);box-shadow:0 0 0 1px var(--line-strong),var(--sh-card)}');
    // No card of the grid is outlined in the color of an input's outline at rest.
    expect(/\.tcard[^{}:]*\{[^}]*line-strong/.test(css)).toBe(false);
  });

  it('ends a template that leaves the page in the kit\'s arrow, from its flag, and no other card', async () => {
    render(<TemplateGrid label="Start from a template" onPick={() => undefined} scratch={{ label: 'Custom rule', onPick: () => undefined }}
      templates={[
        { key: 'error-rate', title: 'Error rate spike', hint: 'The share of failed calls passes a percent.' },
        { key: 'budget', title: 'A budget near its limit', hint: 'Set on the budget itself. Opens Spend, Budgets', leaves: true },
      ]} />);
    const [stays, leaves] = within(screen.getByRole('group', { name: 'Start from a template' })).getAllByRole('button');
    // The arrow is the kit's icon at the card's end, for the eye: the hint says in words where the card goes.
    const arrow = leaves.querySelector('.tcard-go svg')!;
    expect(arrow.getAttribute('aria-hidden')).toBe('true');
    expect(leaves.lastElementChild!.className).toBe('tcard-go');
    expect(leaves.textContent).toBe('A budget near its limitSet on the budget itself. Opens Spend, Budgets');
    expect(stays.querySelector('.tcard-go')).toBeNull();
    expect(screen.getByRole('button', { name: 'Custom rule' }).querySelector('.tcard-go')).toBeNull();
    // The words keep the room: the arrow takes its own width at the card's end, on the title's line.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.tcard-go{display:inline-flex;align-items:center;flex:none;height:19px;margin-left:auto;color:var(--muted)}');
  });
});
