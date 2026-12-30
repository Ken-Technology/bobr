// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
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

  it('cuts a long role, name or meta with an ellipsis and never drops one, so the copy button stays in the card', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/message.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // With a 46-character role in a 380px card the name and the meta were 0px wide: gone, with no ellipsis.
    // Each part's least width is its floor, or its own width when that is less; none may shrink to nothing.
    expect(css).toContain('.msg-cut{display:block;flex:0 1 auto;min-width:auto}');
    expect(css).toContain('.msg-cut::before{max-width:56px;white-space:nowrap}');
    expect(css).toContain('.msg-cut-r::before{max-width:72px}');
    expect(css).toMatch(/\.msg-cut > \*\{display:block;width:0;min-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;/);
    expect(css).not.toMatch(/\.msg-cut[^{]*\{[^}]*min-width:0/);
    // The name gives way first, then the meta, then the role.
    expect(css).toMatch(/\.msg-cut-n\{flex-shrink:1000000;/);
    expect(css).toMatch(/\.msg-cut-m\{flex-shrink:1000;/);
    expect(css).toContain('.msg-copy{flex:none;');
    // The stylesheet measures each part from data-t, and a pointer reads the whole text in its tooltip.
    render(<MessageCard role="tool_result_from_the_returns_warehouse_service" name="lookup_order" meta={<span>1,204 tokens</span>} text="shipped" />);
    const head = screen.getByRole('article').querySelector('.msg-h')!;
    expect([...head.querySelectorAll('.msg-cut')].map((el) => [el.firstElementChild!.tagName, el.getAttribute('data-t')])).toEqual([
      ['B', 'Tool result from the returns warehouse service'], ['SMALL', 'lookup_order'], ['SPAN', '1,204 tokens'],
    ]);
    expect((within(head as HTMLElement).getByText('lookup_order').parentElement as HTMLElement).title).toBe('lookup_order');
  });

  it('starts its body at the card\'s own edge, under the role\'s tile', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/message.css`, 'utf8');
    expect(css).toContain('.msg-b{margin:0;padding:0 12px 12px;');
    expect(css).toContain('pre.msg-code{margin:2px 12px 12px;');
  });

  it('copies by a field nobody sees where the browser gives the page no clipboard, as on plain http', async () => {
    const own = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const exec = (document as { execCommand?: unknown }).execCommand;
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    const copied: string[] = [];
    (document as { execCommand?: unknown }).execCommand = vi.fn(() => {
      copied.push((document.activeElement as HTMLTextAreaElement).value);
      return true;
    });
    try {
      render(<MessageCard role="user" text="Where is my order?" />);
      const button = screen.getByRole('button', { name: 'Copy message' });
      button.focus();
      fireEvent.click(button);
      expect(copied).toEqual(['Where is my order?']);
      expect(await screen.findByRole('button', { name: 'Copied' })).toBeTruthy();
      expect(document.querySelector('textarea')).toBeNull();
    } finally {
      if (own) Object.defineProperty(navigator, 'clipboard', own);
      else delete (navigator as { clipboard?: unknown }).clipboard;
      (document as { execCommand?: unknown }).execCommand = exec;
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

describe('MessageCard with the value as it was sent', () => {
  const sent = {
    role: 'assistant', content: null, finish_reason: 'tool_calls',
    tool_calls: [{ id: 'call_1', type: 'function', function: { name: 'lookup_order', arguments: '{"order_id":"48213","express":true}' } }],
  };

  it('shows exactly that value on the JSON side: no envelope, no display label for a role', () => {
    // The JSON side read {"role":"Assistant",...} for a turn, and {"role":"input","content":{...}} for a tool's own input.
    const { rerender } = render(<MessageCard role="Assistant" name="lookup_order" text="" format="json" raw={sent} />);
    const pre = () => screen.getByRole('article').querySelector('pre.msg-code')!.textContent;
    expect(pre()).toBe(JSON.stringify(sent, null, 2));
    expect(JSON.parse(pre()!)).toEqual(sent);
    rerender(<MessageCard role="input" text="" format="json" raw={{ order_id: '48213' }} />);
    expect(pre()).toBe('{\n  "order_id": "48213"\n}');
    // A bare number or false stays what it is, not a string.
    rerender(<MessageCard role="output" text="" format="json" raw={0} />);
    expect(pre()).toBe('0');
    rerender(<MessageCard role="output" text="" format="json" raw={false} />);
    expect(pre()).toBe('false');
    rerender(<MessageCard role="output" text="" format="json" raw={[{ role: 'user', content: 'hi' }]} />);
    expect(JSON.parse(pre()!)).toEqual([{ role: 'user', content: 'hi' }]);
  });

  it('copies exactly that value from the JSON side, and the text from the rendered side', async () => {
    const user = userEvent.setup();
    const message = { role: 'user', content: 'Where is my order?', user_id: 'u-7' };
    const { rerender } = render(<MessageCard role="user" text="Where is my order?" format="json" raw={message} />);
    await user.click(screen.getByRole('button', { name: 'Copy message' }));
    expect(await navigator.clipboard.readText()).toBe(JSON.stringify(message, null, 2));
    rerender(<MessageCard role="user" text="Where is my order?" raw={message} />);
    await user.click(await screen.findByRole('button', { name: /Cop/ }));
    expect(await navigator.clipboard.readText()).toBe('Where is my order?');
  });

  it('copies the value from the rendered side too when the message has no text of its own', async () => {
    const user = userEvent.setup();
    render(<MessageCard role="assistant" text={null} raw={sent} />);
    await user.click(screen.getByRole('button', { name: 'Copy message' }));
    expect(JSON.parse(await navigator.clipboard.readText())).toEqual(sent);
  });

  it('draws a null content as "No text", not as the word null', () => {
    render(<MessageCard role="assistant" text={null} raw={sent} />);
    const card = screen.getByRole('article', { name: 'Assistant message' });
    expect(within(card).getByText('No text')).toBeTruthy();
    expect(card.textContent).not.toContain('null');
  });

  it("draws the message's other keys under its text as rows, and a tool call's arguments as rows of their own", () => {
    // tool_calls, tool_call_id and finish_reason were dropped from the rendered side.
    render(<MessageCard role="assistant" text={null} raw={sent} />);
    const extra = screen.getByRole('article').querySelector('.msg-x')!;
    const value = (key: string) => within(extra as HTMLElement).getByText(key, { selector: 'dt' }).nextElementSibling!.textContent;
    expect(value('finish_reason')).toBe('tool_calls');
    expect(value('name')).toBe('lookup_order');
    expect(value('order_id')).toBe('48213');
    expect(value('express')).toBe('yes');
    // Nothing of it is JSON for a person.
    expect(extra.textContent).not.toMatch(/[{}]|":/);
    // The role, the name and the content are the card's own: they are not repeated as rows.
    expect(within(extra as HTMLElement).queryByText('role', { selector: 'dt' })).toBeNull();
    expect(within(extra as HTMLElement).queryByText('content', { selector: 'dt' })).toBeNull();
  });

  it("keeps a tool result's id beside its text", () => {
    render(<MessageCard role="tool" text="shipped" raw={{ role: 'tool', tool_call_id: 'call_1', content: 'shipped' }} />);
    const card = screen.getByRole('article', { name: 'Tool message' });
    expect(card.querySelector('.msg-b')!.textContent).toBe('shipped');
    expect(within(card).getByText('tool_call_id', { selector: 'dt' }).nextElementSibling!.textContent).toBe('call_1');
  });

  it('draws no rows for a message with nothing more, or a value that is no message', () => {
    const { rerender } = render(<MessageCard role="user" text="hi" raw={{ role: 'user', content: 'hi' }} />);
    expect(screen.getByRole('article').querySelector('.msg-x')).toBeNull();
    rerender(<MessageCard role="input" text="hi" raw={{ order_id: '48213' }} />);
    expect(screen.getByRole('article').querySelector('.msg-x')).toBeNull();
  });

  it('takes the rows from extra when the caller has them', () => {
    render(<MessageCard role="assistant" text="Done." extra={{ finish_reason: 'stop' }} />);
    const extra = screen.getByRole('article').querySelector('.msg-x')!;
    expect(within(extra as HTMLElement).getByText('finish_reason').nextElementSibling!.textContent).toBe('stop');
  });
});

describe('MessageCard and JSON text on the rendered side', () => {
  it("draws text that is a JSON object as rows: a tool call's arguments, a tool's result", () => {
    // A tool call's arguments were one unindented line of code in the rendered view.
    render(<MessageCard role="assistant" name="lookup_order" text={'{"order_id":"48213","lines":[{"sku":"a-1","qty":2}]}'} />);
    const body = screen.getByRole('article').querySelector('.msg-b')!;
    expect(body.querySelector('pre')).toBeNull();
    expect(within(body as HTMLElement).getByText('order_id', { selector: 'dt' }).nextElementSibling!.textContent).toBe('48213');
    expect(within(body as HTMLElement).getByText('sku', { selector: 'dt' }).nextElementSibling!.textContent).toBe('a-1');
    expect(body.textContent).not.toMatch(/[{}]|":/);
  });

  it('keeps text that is no JSON object as text: a sentence, a number, a word in quotes, broken JSON', () => {
    for (const text of ['order 7, please', '42', '"shipped"', '{not json', 'null']) {
      const { unmount } = render(<MessageCard role="tool" text={text} />);
      const body = screen.getByRole('article').querySelector('.msg-b')!;
      expect(body.textContent, text).toBe(text);
      expect(body.querySelector('.vrows'), text).toBeNull();
      unmount();
    }
  });

  it('keeps code exactly as sent, and copies the text as sent from the rows too', async () => {
    const user = userEvent.setup();
    const text = '{"order_id":"48213"}';
    const { rerender } = render(<MessageCard role="assistant" format="code" text={text} />);
    expect(screen.getByRole('article').querySelector('pre.msg-code')!.textContent).toBe(text);
    rerender(<MessageCard role="assistant" text={text} />);
    await user.click(screen.getByRole('button', { name: 'Copy message' }));
    expect(await navigator.clipboard.readText()).toBe(text);
  });
});

describe('MessageCard folded to one line', () => {
  it('shows the role and the start of its text, and opens to the whole card and back', async () => {
    const user = userEvent.setup();
    render(<MessageCard role="system" fold text={'You are the support agent for an online shop.\nBe brief.'} />);
    const card = screen.getByRole('article', { name: 'System message' });
    expect(card.className).toBe('msg one');
    const open = within(card).getByRole('button', { name: 'Show the whole System message' });
    expect(open.getAttribute('aria-expanded')).toBe('false');
    expect(card.querySelector('.msg-line')!.textContent).toContain('You are the support agent');
    expect(within(card).getByRole('button', { name: 'Copy message' })).toBeTruthy();
    await user.click(open);
    expect(card.className).toBe('msg');
    expect(card.querySelector('.msg-b')!.textContent).toBe('You are the support agent for an online shop.\nBe brief.');
    await user.click(within(card).getByRole('button', { name: 'Show less of the System message' }));
    expect(card.className).toBe('msg one');
  });

  it('keeps the focus on the control that replaces the pressed one, opened and folded by keyboard', async () => {
    const user = userEvent.setup();
    render(<><button type="button">Before</button><MessageCard role="system" fold text={'You are the support agent.\nBe brief.'} /></>);
    await user.tab();
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Show the whole System message' }));
    await user.keyboard('{Enter}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Show less of the System message' }));
    await user.keyboard('{Enter}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Show the whole System message' }));
    await user.keyboard(' ');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Show less of the System message' }));
  });

  it('does not take the focus from somewhere else when the card opens', () => {
    render(<><button type="button">Before</button><MessageCard role="system" fold text="Be brief." /></>);
    const before = screen.getByRole('button', { name: 'Before' });
    before.focus();
    // A press that leaves the focus where it was, as in a browser that gives a pressed button none.
    act(() => screen.getByRole('button', { name: 'Show the whole System message' }).click());
    expect(screen.getByRole('button', { name: 'Show less of the System message' })).toBeTruthy();
    expect(document.activeElement).toBe(before);
  });

  it('is never folded on the JSON side', () => {
    render(<MessageCard role="system" fold format="json" text="Be brief." />);
    expect(screen.getByRole('article').querySelector('pre.msg-code')).toBeTruthy();
  });
});
