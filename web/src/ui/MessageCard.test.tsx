// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MessageCard, messageJson, roleLabel } from './MessageCard';

describe('MessageCard', () => {
  it('names the message by its role and draws its text as text, never as markup', () => {
    render(<MessageCard role="user" text={'Where is my order?\n<b>thanks</b>'} />);
    const card = screen.getByRole('article', { name: 'User message' });
    expect(within(card).getByText('User')).toBeTruthy();
    const body = card.querySelector('.msg-b')!;
    expect(body.textContent).toBe('Where is my order?\n<b>thanks</b>');
    expect(body.querySelector('b')).toBeNull();
  });

  it('shows who sent it and what its caller adds beside the role', () => {
    render(<MessageCard role="tool" name="lookup_order" meta={<span>42 tokens</span>} text="shipped" />);
    const card = screen.getByRole('article', { name: 'Tool message' });
    expect(within(card).getByText('lookup_order').classList.contains('mono')).toBe(true);
    expect(within(card).getByText('42 tokens')).toBeTruthy();
  });

  it('says so when a message has no text', () => {
    render(<MessageCard role="assistant" text="" />);
    expect(within(screen.getByRole('article', { name: 'Assistant message' })).getByText('No text')).toBeTruthy();
  });

  it('draws code in a code block', () => {
    render(<MessageCard role="assistant" format="code" text={'if x:\n    y()'} />);
    const pre = screen.getByRole('article', { name: 'Assistant message' }).querySelector('pre.msg-code')!;
    expect(pre.textContent).toBe('if x:\n    y()');
  });

  it('shows the same message as JSON', () => {
    render(<MessageCard role="assistant" format="json" text="Your order shipped." />);
    const pre = screen.getByRole('article', { name: 'Assistant message' }).querySelector('pre.msg-code')!;
    expect(pre.textContent).toBe('{\n  "role": "assistant",\n  "content": "Your order shipped."\n}');
  });

  it('keeps a JSON body as JSON, and a number or a word as text', () => {
    expect(messageJson('tool', 'lookup_order', '{"id":7,"state":"shipped"}')).toBe(
      '{\n  "role": "tool",\n  "name": "lookup_order",\n  "content": {\n    "id": 7,\n    "state": "shipped"\n  }\n}',
    );
    expect(messageJson('user', undefined, '42')).toBe('{\n  "role": "user",\n  "content": "42"\n}');
    expect(messageJson('user', undefined, '{not json')).toBe('{\n  "role": "user",\n  "content": "{not json"\n}');
  });

  it('copies what it shows, and says it did for two seconds', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<MessageCard role="user" text="Where is my order?" />);
    await user.click(screen.getByRole('button', { name: 'Copy message' }));
    expect(await navigator.clipboard.readText()).toBe('Where is my order?');
    expect(await screen.findByRole('button', { name: 'Copied' })).toBeTruthy();
    rerender(<MessageCard role="user" format="json" text="Where is my order?" />);
    // Within the two seconds the button still reads "Copied".
    await user.click(screen.getByRole('button', { name: 'Copied' }));
    expect(await navigator.clipboard.readText()).toBe(messageJson('user', undefined, 'Where is my order?'));
    expect(await screen.findByRole('button', { name: 'Copy message' }, { timeout: 3000 })).toBeTruthy();
  });

  it('has no copy button where the browser gives the page no clipboard', () => {
    const own = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    try {
      render(<MessageCard role="user" text="hi" />);
      expect(screen.queryByRole('button')).toBeNull();
    } finally {
      if (own) Object.defineProperty(navigator, 'clipboard', own);
      else delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  it('passes its own props to the card and keeps the role out of the markup', () => {
    render(<MessageCard role="user" text="hi" className="first" data-testid="m" />);
    const card = screen.getByTestId('m');
    expect(card.className).toBe('msg first');
    expect(card.getAttribute('role')).toBeNull();
  });

  it('titles a role by its words', () => {
    expect(roleLabel('assistant')).toBe('Assistant');
    expect(roleLabel('tool_result')).toBe('Tool result');
    expect(roleLabel('')).toBe('Message');
  });
});
