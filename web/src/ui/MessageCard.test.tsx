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

  it('says so when a message is only spaces and line breaks', () => {
    render(<MessageCard role="assistant" text={' \n\t '} />);
    expect(within(screen.getByRole('article', { name: 'Assistant message' })).getByText('No text')).toBeTruthy();
  });

  it.each([[0], [false], [''], [null], [true]])('draws no meta for %j', (meta) => {
    render(<MessageCard role="user" meta={meta} text="hi" />);
    const head = screen.getByRole('article', { name: 'User message' }).querySelector('.msg-h')!;
    expect(head.querySelector('.msg-meta')).toBeNull();
    expect(head.textContent).toBe('User');
  });

  it('takes an empty name as no name, in the header and in the JSON', () => {
    const { rerender } = render(<MessageCard role="tool" name="" text="shipped" />);
    const card = screen.getByRole('article', { name: 'Tool message' });
    expect(card.querySelector('.msg-h small')).toBeNull();
    rerender(<MessageCard role="tool" name="" format="json" text="shipped" />);
    expect(card.querySelector('pre.msg-code')!.textContent).toBe('{\n  "role": "tool",\n  "content": "shipped"\n}');
    expect(messageJson('tool', '', 'shipped')).toBe(messageJson('tool', undefined, 'shipped'));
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

  it('tells a screen reader it copied, in a polite live region that is there before the press', async () => {
    const user = userEvent.setup();
    render(<MessageCard role="user" text="Where is my order?" />);
    const said = screen.getByRole('article', { name: 'User message' }).querySelector('[aria-live]')!;
    expect(said.getAttribute('aria-live')).toBe('polite');
    expect(said.textContent).toBe('');
    await user.click(screen.getByRole('button', { name: 'Copy message' }));
    await screen.findByRole('button', { name: 'Copied' });
    expect(said.textContent).toBe('Copied');
    await screen.findByRole('button', { name: 'Copy message' }, { timeout: 3000 });
    expect(said.textContent).toBe('');
  });

  it('cuts a long role, name or meta with an ellipsis, so the copy button stays in the card', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/message.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // The name gives way first, then the meta, then the role; each may shrink to nothing.
    expect(css).toContain('.msg-h b{flex:0 1 auto;min-width:0;font-size:13px;font-weight:600;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.msg-h small{flex:0 1000000000000 auto;min-width:0;font-size:12px;color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.msg-meta{display:block;flex:0 1000000 auto;min-width:0;font-size:12px;color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    expect(css).toContain('.msg-copy{flex:none;');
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
