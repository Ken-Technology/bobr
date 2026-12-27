// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RadioCards } from './RadioCards';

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
});
