// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RadioCards } from './RadioCards';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

type Kind = 'webhook' | 'slack' | 'email';

function Harness({ onChange, first }: { onChange?(v: Kind): void; first?: Kind }) {
  const [value, setValue] = useState<Kind | undefined>(first);
  return (
    <RadioCards<Kind>
      label="Where to send it"
      value={value}
      onChange={(v) => {
        setValue(v);
        onChange?.(v);
      }}
      options={[
        { value: 'webhook', title: 'Webhook', hint: 'Posts to a URL of yours.', icon: 'bell', body: <input aria-label="URL" /> },
        { value: 'slack', title: 'Slack', hint: 'A message in a channel.', body: <input aria-label="Channel" /> },
        { value: 'email', title: 'Email', hint: 'One message per alert.', disabled: 'An admin has to set a mail server first.' },
      ]}
    />
  );
}

describe('RadioCards', () => {
  it('is a group of radios, each named by its title and described by its hint, with none picked at first', () => {
    render(<Harness />);
    const radios = within(screen.getByRole('radiogroup', { name: 'Where to send it' })).getAllByRole('radio') as HTMLInputElement[];
    expect(radios.map((r) => r.getAttribute('aria-labelledby') && document.getElementById(r.getAttribute('aria-labelledby')!)!.textContent)).toEqual(['Webhook', 'Slack', 'Email']);
    expect(radios.map((r) => r.checked)).toEqual([false, false, false]);
    const webhook = screen.getByRole('radio', { name: 'Webhook' });
    expect(document.getElementById(webhook.getAttribute('aria-describedby')!)!.textContent).toBe('Posts to a URL of yours.');
    // Only the option that has an icon draws one.
    expect(webhook.closest('.rcard')!.querySelector('svg')).toBeTruthy();
    expect(screen.getByRole('radio', { name: 'Slack' }).closest('.rcard')!.querySelector('svg')).toBeNull();
  });

  it('rings the picked card and opens its own fields inside it, and no other card\'s', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Harness onChange={onChange} />);
    expect(screen.queryByRole('textbox')).toBeNull();
    await user.click(screen.getByRole('radio', { name: 'Slack' }));
    expect(onChange).toHaveBeenCalledWith('slack');
    expect(screen.getByRole('textbox', { name: 'Channel' })).toBeTruthy();
    expect(screen.queryByRole('textbox', { name: 'URL' })).toBeNull();
    expect(screen.getByRole('radio', { name: 'Slack' }).closest('.rcard')!.classList.contains('on')).toBe(true);
    expect(screen.getByRole('radio', { name: 'Webhook' }).closest('.rcard')!.classList.contains('on')).toBe(false);
  });

  it('is picked by a press on its text, and a press in its fields does not pick again', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Harness onChange={onChange} />);
    await user.click(screen.getByText('Posts to a URL of yours.'));
    expect(onChange).toHaveBeenCalledTimes(1);
    // The fields are beside the label, not inside it.
    expect(screen.getByRole('textbox', { name: 'URL' }).closest('label')).toBeNull();
    await user.type(screen.getByRole('textbox', { name: 'URL' }), 'https://example.com/hook');
    expect(onChange).toHaveBeenCalledTimes(1);
    expect((screen.getByRole('textbox', { name: 'URL' }) as HTMLInputElement).value).toBe('https://example.com/hook');
  });

  it('moves and picks with the arrow keys, past a card that is off', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Harness onChange={onChange} first="webhook" />);
    screen.getByRole('radio', { name: 'Webhook' }).focus();
    await user.keyboard('{ArrowDown}');
    expect(onChange).toHaveBeenLastCalledWith('slack');
    await user.keyboard('{ArrowDown}');
    expect(onChange).toHaveBeenLastCalledWith('webhook');
  });

  it('turns off a card that cannot be picked and says why', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Harness onChange={onChange} />);
    const email = screen.getByRole('radio', { name: 'Email' }) as HTMLInputElement;
    expect(email.disabled).toBe(true);
    expect(document.getElementById(email.getAttribute('aria-describedby')!)!.textContent).toBe('An admin has to set a mail server first.');
    expect(screen.queryByText('One message per alert.')).toBeNull();
    expect(email.closest('.rcard')!.classList.contains('off')).toBe(true);
    await user.click(screen.getByText('An admin has to set a mail server first.'));
    expect(onChange).not.toHaveBeenCalled();
  });

  it('names a radio whose value has a space in it', () => {
    render(<RadioCards label="Kind" value="a b" onChange={() => undefined} options={[{ value: 'a b', title: 'Two words', hint: 'A hint.' }]} />);
    const radio = screen.getByRole('radio', { name: 'Two words' });
    expect(document.getElementById(radio.getAttribute('aria-describedby')!)!.textContent).toBe('A hint.');
  });

  it('keeps two groups on a page apart', async () => {
    const user = userEvent.setup();
    render(<><Harness first="webhook" /><Harness first="webhook" /></>);
    const [a, b] = screen.getAllByRole('radiogroup');
    await user.click(within(a).getByRole('radio', { name: 'Slack' }));
    expect((within(a).getByRole('radio', { name: 'Slack' }) as HTMLInputElement).checked).toBe(true);
    expect((within(b).getByRole('radio', { name: 'Webhook' }) as HTMLInputElement).checked).toBe(true);
  });
  it('is a stack of cards unless its caller asks for a row', () => {
    render(<Harness />);
    expect(screen.getByRole('radiogroup', { name: 'Where to send it' }).className).toBe('rcards');
  });

  it('lays its cards in one row when asked, and is picked the same way', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(
      <RadioCards label="How do you call?" layout="row" value="curl" onChange={onChange}
        options={[{ value: 'curl', title: 'curl' }, { value: 'sdk', title: 'An SDK', hint: 'Python or TypeScript.' }, { value: 'agent', title: 'An agent' }]} />,
    );
    const group = screen.getByRole('radiogroup', { name: 'How do you call?' });
    expect(group.className).toBe('rcards rcards-row');
    expect(within(group).getAllByRole('radio').map((r) => (r as HTMLInputElement).checked)).toEqual([true, false, false]);
    await user.click(screen.getByText('An SDK'));
    expect(onChange).toHaveBeenCalledWith('sdk');
  });

  describe('as pills', () => {
    const WAYS = [
      { value: 'curl', title: 'curl', icon: 'terminal' as const, hint: 'One command in a terminal.', body: <p>The curl command</p> },
      { value: 'sdk', title: 'An SDK', icon: 'code' as const, body: <p>The SDK lines</p> },
      { value: 'agent', title: 'An agent', disabled: 'Connect an agent first.' },
    ];
    function Pills({ onChange }: { onChange?(v: string): void }) {
      const [value, setValue] = useState('curl');
      return <RadioCards label="How you call" layout="row" pill value={value} options={WAYS} onChange={(v) => { setValue(v); onChange?.(v); }} />;
    }

    it('draws each choice as a pill of its icon and its label, with no radio dot, and marks the chosen one', async () => {
      render(<Pills />);
      const group = screen.getByRole('radiogroup', { name: 'How you call' });
      expect(group.className).toBe('rcards rcards-row rcards-pill');
      const pills = [...group.querySelectorAll('.rcard')];
      expect(pills.map((p) => p.className)).toEqual(['rcard on', 'rcard', 'rcard off']);
      // The icon and the label are what is drawn; the hint stays the radio's description, for a screen reader only.
      expect(pills[0].querySelector('svg')).not.toBeNull();
      expect(pills[0].querySelector('b')!.textContent).toBe('curl');
      const curl = within(group).getByRole('radio', { name: 'curl' });
      const hint = document.getElementById(curl.getAttribute('aria-describedby')!)!;
      expect([hint.textContent, hint.className]).toEqual(['One command in a terminal.', 'sr']);
      const css = await sheet('cards.css');
      // The radio is still there for the keyboard and a screen reader, drawn as nothing: no dot.
      expect(css).toContain('.rcards-pill .rcard-h input{position:absolute;width:1px;height:1px;margin:-1px;box-shadow:none;clip-path:inset(50%)}');
      // The chosen pill is the mock's pick: a violet ring and a violet icon, on the surface.
      expect(css).toContain('.rcards-pill > .rcard.on{box-shadow:inset 0 0 0 1.5px var(--violet);color:var(--text)}');
      expect(css).toContain('.rcards-pill > .rcard.on .rcard-h > svg{color:var(--violet)}');
      // With the keyboard on it the pill shows the focus ring the hidden radio cannot.
      expect(css).toContain('.rcards-pill > .rcard:has(input:focus-visible){outline:2px solid var(--focus);outline-offset:2px}');
    });

    it('is picked by a press and by the arrow keys, past a pill that is off, which says why', async () => {
      const onChange = vi.fn();
      const user = userEvent.setup();
      render(<Pills onChange={onChange} />);
      await user.click(screen.getByText('An SDK'));
      expect(onChange).toHaveBeenLastCalledWith('sdk');
      expect((screen.getByRole('radio', { name: 'An SDK' }) as HTMLInputElement).checked).toBe(true);
      await user.keyboard('{ArrowRight}');
      expect(onChange).toHaveBeenLastCalledWith('curl');
      const off = screen.getByRole('radio', { name: 'An agent' }) as HTMLInputElement;
      expect(off.disabled).toBe(true);
      expect(document.getElementById(off.getAttribute('aria-describedby')!)!.textContent).toBe('Connect an agent first.');
      // A pill has no line for the reason, so a pointer reads it in the tooltip.
      expect(off.closest('.rcard')!.getAttribute('title')).toBe('Connect an agent first.');
    });

    it('opens the chosen pill\'s own fields under the row of pills, not inside the pill', async () => {
      const user = userEvent.setup();
      render(<Pills />);
      const group = screen.getByRole('radiogroup', { name: 'How you call' });
      const body = () => group.querySelector(':scope > .rcard-b');
      expect(body()!.textContent).toBe('The curl command');
      expect(group.querySelector('.rcard .rcard-b')).toBeNull();
      expect(group.lastElementChild).toBe(body());
      await user.click(screen.getByText('An SDK'));
      expect(body()!.textContent).toBe('The SDK lines');
    });

    it('keeps the cards as they were without it', () => {
      render(<RadioCards label="How you call" layout="row" value="curl" options={WAYS} onChange={() => undefined} />);
      const group = screen.getByRole('radiogroup', { name: 'How you call' });
      expect(group.className).toBe('rcards rcards-row');
      expect(group.querySelector('.rcard .rcard-b')!.textContent).toBe('The curl command');
      expect(group.querySelector('.rcard small')!.className).toBe('');
    });
  });
});
