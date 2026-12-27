// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { fillSnippet, Snippet } from './Snippet';

const CURL = 'curl {{base_url}}/v1/chat/completions -H "Authorization: Bearer {{key}}" -d \'{"model":"{{model}}"}\'';
const TABS = [
  { value: 'curl', label: 'curl', code: CURL },
  { value: 'python', label: 'Python', code: 'client = OpenAI(base_url="{{base_url}}/v1")', filename: 'quickstart.py' },
  { value: 'ts', label: 'TypeScript', code: 'const client = new OpenAI({ baseURL: "{{base_url}}/v1" });' },
];
const VALUES = { base_url: 'http://127.0.0.1:8080', key: 'BOBR_KEY' };

describe('Snippet', () => {
  it('fills in the values it holds, marks them, and leaves a name it does not hold as written', () => {
    render(<Snippet label="Send a call" tabs={[TABS[0]]} values={VALUES} />);
    // The header says "curl" too, the tab's label, so the code is found by its element.
    const pre = screen.getByRole('group', { name: 'Send a call' }).querySelector('pre')!;
    expect(pre.textContent).toBe(
      'curl http://127.0.0.1:8080/v1/chat/completions -H "Authorization: Bearer BOBR_KEY" -d \'{"model":"{{model}}"}\'',
    );
    expect([...pre.querySelectorAll('mark')].map((m) => m.textContent)).toEqual(['http://127.0.0.1:8080', 'BOBR_KEY']);
  });

  it('draws code as text, never as markup', () => {
    render(<Snippet label="Config" tabs={[{ value: 'a', label: 'a', code: '<b>{{x}}</b>' }]} values={{ x: '<i>y</i>' }} />);
    const group = screen.getByRole('group', { name: 'Config' });
    expect(group.querySelector('pre')!.textContent).toBe('<b><i>y</i></b>');
    expect(group.querySelector('pre b, pre i')).toBeNull();
  });

  it('shows one tab at a time, picked by click or by the arrow keys, as that tab\'s panel', async () => {
    const user = userEvent.setup();
    render(<Snippet label="Send a call" tabs={TABS} values={VALUES} />);
    const tabs = within(screen.getByRole('tablist', { name: 'Send a call' })).getAllByRole('tab');
    expect(tabs.map((t) => t.textContent)).toEqual(['curl', 'Python', 'TypeScript']);
    expect(tabs[0].getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('tabpanel', { name: 'curl' }).textContent).toContain('curl http://127.0.0.1:8080');
    await user.click(tabs[1]);
    expect(screen.getByRole('tabpanel', { name: 'Python' }).textContent).toBe('client = OpenAI(base_url="http://127.0.0.1:8080/v1")');
    expect(screen.getByText('quickstart.py')).toBeTruthy();
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('tabpanel', { name: 'TypeScript' })).toBeTruthy();
    expect(screen.queryByText('quickstart.py')).toBeNull();
  });

  it('has no tab strip for one tab, and names the code by its file or its label', () => {
    const { rerender } = render(<Snippet label="Config" tabs={[{ value: 'mcp', label: 'Claude Code', code: 'x', filename: '.mcp.json' }]} />);
    expect(screen.queryByRole('tablist')).toBeNull();
    expect(screen.getByText('.mcp.json')).toBeTruthy();
    rerender(<Snippet label="Config" tabs={[{ value: 'mcp', label: 'Claude Code', code: 'x' }]} />);
    expect(screen.getByText('Claude Code')).toBeTruthy();
  });

  it('lets its caller keep the picked tab', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<Snippet label="Send a call" tabs={TABS} value="python" onChange={onChange} />);
    expect(screen.getByRole('tab', { name: 'Python' }).getAttribute('aria-selected')).toBe('true');
    await user.click(screen.getByRole('tab', { name: 'TypeScript' }));
    expect(onChange).toHaveBeenCalledWith('ts');
    // The caller did not change value, so Python stays.
    expect(screen.getByRole('tab', { name: 'Python' }).getAttribute('aria-selected')).toBe('true');
    rerender(<Snippet label="Send a call" tabs={TABS} value="ts" onChange={onChange} />);
    expect(screen.getByRole('tab', { name: 'TypeScript' }).getAttribute('aria-selected')).toBe('true');
  });

  it('keeps the picked tab itself and still tells its caller', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Snippet label="Send a call" tabs={TABS} onChange={onChange} />);
    await user.click(screen.getByRole('tab', { name: 'Python' }));
    expect(onChange).toHaveBeenCalledWith('python');
    expect(screen.getByRole('tab', { name: 'Python' }).getAttribute('aria-selected')).toBe('true');
  });

  it('copies the filled code of the tab that shows, and says it did for 2 seconds', async () => {
    const user = userEvent.setup();
    render(<Snippet label="Send a call" tabs={TABS} values={VALUES} />);
    await user.click(screen.getByRole('tab', { name: 'Python' }));
    await user.click(screen.getByRole('button', { name: 'Copy code' }));
    expect(await navigator.clipboard.readText()).toBe('client = OpenAI(base_url="http://127.0.0.1:8080/v1")');
    expect(await screen.findByRole('button', { name: 'Copied' })).toBeTruthy();
    expect(await screen.findByRole('button', { name: 'Copy code' }, { timeout: 3000 })).toBeTruthy();
  });

  it('has no copy button where the browser has no clipboard', () => {
    const own = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    try {
      render(<Snippet label="Send a call" tabs={TABS} values={VALUES} />);
      expect(screen.queryByRole('button', { name: 'Copy code' })).toBeNull();
    } finally {
      if (own) Object.defineProperty(navigator, 'clipboard', own);
      else delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  it('fills text the same way for a caller', () => {
    expect(fillSnippet('a {{x}} b {{y}} {{x}}', { x: '1' })).toBe('a 1 b {{y}} 1');
    expect(fillSnippet('{{constructor}}')).toBe('{{constructor}}');
  });
});
