// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { costDecimals } from '../lib/format';
import { Chip, CostChip, DurationChip, TokensChip } from './Chip';
import { Icon } from './Icon';
import { statusOf } from './status';

describe('Chip', () => {
  it('is a neutral box by default, with an icon before its text when one is named', () => {
    const { container } = render(<Chip icon="clock">820 ms</Chip>);
    const chip = container.firstElementChild!;
    expect([chip.tagName, chip.className, chip.textContent]).toEqual(['SPAN', 'chip', '820 ms']);
    expect(chip.firstElementChild!.getAttribute('class')).toBe('i s12');
  });

  it('takes a tone, the code font, and the caller\'s class and attributes', () => {
    render(<Chip tone="warn" mono className="mine" title="why">stale</Chip>);
    const chip = screen.getByText('stale');
    expect([chip.className, chip.title]).toEqual(['chip warn mono mine', 'why']);
    expect(chip.querySelector('svg')).toBeNull();
  });
});

describe('Chip, the tones of a status', () => {
  it('is green for what runs, as for what passes, and takes a status\'s tone as statusOf answers it', async () => {
    render(<><Chip tone="run">Catching up</Chip><Chip tone="none">Equivalent</Chip><Chip tone="off">Paused</Chip><Chip tone={statusOf('worse').tone}>Worse</Chip></>);
    expect(screen.getByText('Catching up').className).toBe('chip run');
    // the empty ring and the slash of a status mark have no color: a neutral chip
    expect(screen.getByText('Equivalent').className).toBe('chip');
    expect(screen.getByText('Paused').className).toBe('chip');
    expect(screen.getByText('Worse').className).toBe('chip fail');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/chip.css`, 'utf8');
    // tokens only: the green pair of the passing chip, which is the green of running too
    expect(css).toContain('.chip.run{background:var(--green-bg);color:var(--green)}');
    expect(css).toContain('.chip.ok{background:var(--green-bg);color:var(--green)}');
    expect(css).toContain('.chip.ok svg,.chip.run svg,.chip.warn svg,.chip.fail svg{color:inherit}');
  });
});

describe('Chip, small, outlined and linked', () => {
  it('is 20px for a tree row when small, and a hairline tag when outlined', () => {
    render(<><Chip size="sm" icon="clock">210 ms</Chip><Chip size="sm" outline>retried</Chip><Chip outline>beta</Chip></>);
    expect(screen.getByText('210 ms').className).toBe('chip sm');
    expect(screen.getByText('retried').className).toBe('chip sm ol');
    expect(screen.getByText('beta').className).toBe('chip ol');
  });

  it("says a failing step's reason in red and one that only warns in amber", () => {
    render(<><Chip size="sm" tone="fail">timeout</Chip><Chip size="sm" tone="warn">retried</Chip></>);
    expect(screen.getByText('timeout').className).toBe('chip fail sm');
    expect(screen.getByText('retried').className).toBe('chip warn sm');
  });

  it('is one link, the whole chip, when it has an address', () => {
    render(<Chip href="#/keys" outline icon="bot">support-bot</Chip>);
    const tag = screen.getByRole('link', { name: 'support-bot' });
    expect([tag.tagName, tag.className, tag.getAttribute('href')]).toEqual(['A', 'chip ol', '#/keys']);
    expect(tag.querySelector('svg')).not.toBeNull();
  });

  it('is outlined only when asked: the tag of a linked record asks, and a fact of the row that also leads somewhere keeps its fill', () => {
    render(<><Chip href="#/channels" outline icon="send">ops-hook</Chip><Chip href="#/channels" outline size="sm">+1</Chip><Chip href="#/access" size="sm">Change</Chip><Chip href="#/calls?status=error" tone="fail">3 failed</Chip></>);
    // A record's tag (a channel, the count of those that did not fit) is the outlined chip EntityLink's tag is.
    expect(screen.getByRole('link', { name: 'ops-hook' }).className).toBe('chip ol');
    expect(screen.getByRole('link', { name: '+1' }).className).toBe('chip sm ol');
    // A value of the row (a role, a status by its color) is a soft chip, link or not: no ring it did not ask for.
    expect(screen.getByRole('link', { name: 'Change' }).className).toBe('chip sm');
    expect(screen.getByRole('link', { name: '3 failed' }).className).toBe('chip fail');
  });

  it('draws the small and the outlined chip as the mock does', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/chip.css`, 'utf8');
    expect(css).toContain('.chip.sm{height:20px;padding:0 6px;border-radius:5px;font-size:12px}');
    expect(css).toContain('.chip.ol{background:transparent;box-shadow:inset 0 0 0 1px var(--line)}');
    expect(css).toContain('.chips.one{flex-wrap:nowrap;min-width:0}');
  });
});

describe('the measure chips', () => {
  it('says which way the tokens went when asked: in or out, after the number', () => {
    render(<><TokensChip n={1204} dir="in" /><TokensChip n={1} dir="out" size="sm" /><TokensChip n={88} /></>);
    const [into, out, plain] = [...document.querySelectorAll('.chip')];
    // A person reads "1.2k in"; a screen reader and the tooltip get the unit too.
    expect([into.textContent, into.getAttribute('title')]).toEqual(['1.2k tokens in', '1,204 tokens in']);
    expect(into.querySelector('.chip-sr')!.textContent).toBe(' tokens');
    expect([...into.childNodes].filter((n) => n.nodeType === 3).map((n) => n.textContent).join('')).toBe('1.2k in');
    expect([out.textContent, out.getAttribute('title'), out.className]).toEqual(['1 token out', '1 token out', 'chip sm']);
    // Without a direction it is as it was.
    expect([plain.textContent, plain.getAttribute('title')]).toEqual(['88 tokens', '88 tokens']);
  });


  it("is red when the time is a failed step's, and small in a tree row", () => {
    render(<><DurationChip ms={402} fail size="sm" /><TokensChip n={3290} size="sm" /><CostChip usd={0.0042} size="sm" /></>);
    expect(screen.getByText('402 ms').className).toBe('chip fail sm');
    expect(screen.getByText('3.3k').className).toBe('chip sm');
    expect(screen.getByText('$0.0042').className).toBe('chip sm');
  });

  it('writes a duration with the clock, red only from the slow mark up', () => {
    const { rerender } = render(<DurationChip ms={820} />);
    expect(screen.getByText('820 ms').className).toBe('chip');
    expect(screen.getByText('820 ms').querySelector('svg')).not.toBeNull();
    rerender(<DurationChip ms={820} slowMs={5000} />);
    expect(screen.getByText('820 ms').className).toBe('chip');
    rerender(<DurationChip ms={5500} slowMs={5000} />);
    expect(screen.getByText('5.5 s').className).toBe('chip fail');
  });

  it('writes tokens short, and says the whole count and the unit to a pointer and a screen reader', () => {
    render(<TokensChip n={1204} />);
    const chip = screen.getByText('1.2k');
    expect([chip.className, chip.title, chip.textContent]).toEqual(['chip', '1,204 tokens', '1.2k tokens']);
    expect(chip.querySelector('.chip-sr')!.textContent).toBe(' tokens');
    expect(chip.querySelector('svg')).not.toBeNull();
  });

  it('says one token, not one tokens', () => {
    render(<TokensChip n={1} />);
    const chip = screen.getByText('1');
    expect([chip.title, chip.textContent]).toEqual(['1 token', '1 token']);
  });

  it('writes a cost as money after the cost icon, as a duration has its clock, red when it is the row\'s problem', () => {
    // paths is an icon as the page draws it, to tell one icon from another.
    const paths = (name: 'coin' | 'clock') => {
      const { container, unmount } = render(<Icon name={name} size={12} />);
      const html = container.querySelector('svg')!.innerHTML;
      unmount();
      return html;
    };
    const [coin, clock] = [paths('coin'), paths('clock')];
    expect(coin).not.toBe(clock);
    const { rerender } = render(<><CostChip usd={0.0042} /><DurationChip ms={820} /></>);
    const chip = screen.getByText('$0.0042');
    expect(chip.className).toBe('chip');
    // The icon is the kit's coin, 12px, before the amount: a measure chip says what it measures.
    const icon = chip.firstElementChild!;
    expect([icon.tagName, icon.getAttribute('class'), icon.innerHTML]).toEqual(['svg', 'i s12', coin]);
    expect(screen.getByText('820 ms').firstElementChild!.innerHTML).toBe(clock);
    rerender(<CostChip usd={18.5} fail />);
    expect(screen.getByText('$18.50').className).toBe('chip fail');
    expect(screen.getByText('$18.50').querySelector('svg')).not.toBeNull();
  });

  it('is the one cost chip of the kit page: every amount in a chip there stands after the coin', async () => {
    const { kit } = await import('./rows.kit');
    const coin = render(<Icon name="coin" size={12} />).container.querySelector('svg')!.innerHTML;
    cleanup();
    const costs: [string, string | undefined][] = [];
    for (const entry of kit) {
      const { container, unmount } = render(<>{entry.render()}</>);
      for (const chip of container.querySelectorAll('.chip')) {
        if (/^<?\$\d/.test(chip.textContent ?? '')) costs.push([`${entry.title}: ${chip.textContent}`, chip.querySelector(':scope > svg')?.innerHTML]);
      }
      unmount();
    }
    // The page draws costs (a hover card's, the measure chips', a column's), and none is a plain box with an amount.
    expect(costs.length).toBeGreaterThan(5);
    expect(costs.filter(([, icon]) => icon !== coin).map(([what]) => what)).toEqual([]);
  });

  it('writes the costs of a column at one precision when told the column\'s decimals', () => {
    // A column says how many decimals its amounts share (costDecimals in lib/format.ts): with an amount under a
    // dollar in it, every chip has that amount's decimals, so the digits line up at the column's right edge.
    const usd = [0.03, 0.0042, 0.012];
    const digits = costDecimals(usd);
    render(<>{usd.map((v) => <CostChip key={v} usd={v} digits={digits} />)}<CostChip usd={0.03} /></>);
    expect([...document.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual(['$0.0300', '$0.0042', '$0.0120', '$0.0300']);
    // A chip of a column has digits of one width, so the decimal points are under one another; a chip alone is as it was.
    expect([...document.querySelectorAll('.chip')].map((c) => c.className)).toEqual(['chip nums', 'chip nums', 'chip nums', 'chip']);
  });

  it("takes a tooltip for a cost: the whole amount of one the column's decimals cut", () => {
    const { container } = render(<><CostChip usd={0.000059} digits={4} title="$0.000059" /><CostChip usd={0.01} digits={4} /></>);
    const [cut, whole] = [...container.querySelectorAll('.chip')];
    expect(cut.getAttribute('title')).toBe('$0.000059');
    // The chip itself has it: nothing wraps the chip, so it stands in a row of chips as any other.
    expect(cut.parentElement).toBe(container);
    expect(whole.hasAttribute('title')).toBe(false);
  });

  it('never writes a column\'s cost with more than four decimals: an amount under $0.0001 reads as under it, whole in the tooltip', () => {
    // One embedding call of $0.000051 in a column: four decimals down it, not six with zeros after every amount.
    const usd = [0.0114, 0.6804, 0.000051, 0];
    const digits = costDecimals(usd);
    render(<>{usd.map((v) => <CostChip key={v} usd={v} digits={digits} />)}<CostChip usd={0.000051} /></>);
    const chips = [...document.querySelectorAll('.chip')];
    expect(chips.map((c) => c.textContent)).toEqual(['$0.0114', '$0.6804', '<$0.0001', '$0.0000', '<$0.0001']);
    // Only a chip that does not say its amount has a tooltip, and it holds the amount as money writes it. A chip
    // with no column beside it is written by the same rule, so a record reads the same alone and in its row.
    expect(chips.map((c) => c.getAttribute('title'))).toEqual([null, null, '$0.000051', null, '$0.000051']);
    expect(chips.map((c) => c.className)).toEqual(['chip nums', 'chip nums', 'chip nums', 'chip nums', 'chip']);
  });

  it('writes a column of amounts of a dollar or more with two decimals, and one with an amount under a dollar with four', () => {
    const usd = [1.68, 12, 1];
    render(<>{usd.map((v) => <CostChip key={v} usd={v} digits={costDecimals(usd)} />)}</>);
    expect([...document.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual(['$1.68', '$12.00', '$1.00']);
    expect([...document.querySelectorAll('.chip')].map((c) => c.getAttribute('title'))).toEqual([null, null, null]);
    cleanup();
    const mixed = [12, 0.68];
    render(<>{mixed.map((v) => <CostChip key={v} usd={v} digits={costDecimals(mixed)} />)}</>);
    expect([...document.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual(['$12.0000', '$0.6800']);
  });

  it('takes a warn tone on a duration and a cost as it takes the failing one, and failing wins', () => {
    const { rerender } = render(<><DurationChip ms={4200} warn /><CostChip usd={18.5} warn /></>);
    expect(screen.getByText('4.2 s').className).toBe('chip warn');
    expect(screen.getByText('$18.50').className).toBe('chip warn');
    rerender(<><DurationChip ms={4200} warn fail /><CostChip usd={18.5} warn fail /></>);
    expect(screen.getByText('4.2 s').className).toBe('chip fail');
    expect(screen.getByText('$18.50').className).toBe('chip fail');
    // the slow mark is failing too: a warning does not soften it
    rerender(<DurationChip ms={5500} slowMs={5000} warn />);
    expect(screen.getByText('5.5 s').className).toBe('chip fail');
  });
});
