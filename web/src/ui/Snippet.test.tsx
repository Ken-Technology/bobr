// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { copyByField, fillSnippet, Snippet } from './Snippet';
import kitSource from './kit.tsx?raw';
import snippetSource from './Snippet.tsx?raw';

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

  it('names a tab and its panel by the tab\'s place, so a value with a space in it gives one id', () => {
    render(<Snippet label="Config" tabs={[{ value: 'a b', label: 'First', code: 'one' }, { value: 'c d', label: 'Second', code: 'two' }]} value="c d" />);
    const tab = screen.getByRole('tab', { name: 'Second' });
    const panel = screen.getByRole('tabpanel', { name: 'Second' });
    expect(tab.getAttribute('aria-controls')).toBe(panel.id);
    expect(panel.getAttribute('aria-labelledby')).toBe(tab.id);
    expect(panel.id).toMatch(/-1$/);
    expect(`${tab.id}${panel.id}`).not.toMatch(/\s/);
    expect(screen.getByRole('tab', { name: 'First' }).id).not.toBe(tab.id);
  });

  describe('its copy button', () => {
    const clipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const setClipboard = (value: unknown) => Object.defineProperty(navigator, 'clipboard', { value, configurable: true });
    const exec = (document as { execCommand?: unknown }).execCommand;
    afterEach(() => {
      vi.useRealTimers();
      if (clipboard) Object.defineProperty(navigator, 'clipboard', clipboard);
      else delete (navigator as { clipboard?: unknown }).clipboard;
      (document as { execCommand?: unknown }).execCommand = exec;
    });

    it('goes back to Copy code when another tab shows, by a pick here or by its caller', async () => {
      const user = userEvent.setup();
      const { rerender } = render(<Snippet label="Send a call" tabs={TABS} values={VALUES} />);
      await user.click(screen.getByRole('tab', { name: 'Python' }));
      await user.click(screen.getByRole('button', { name: 'Copy code' }));
      expect(await screen.findByRole('button', { name: 'Copied' })).toBeTruthy();
      // The clipboard holds the Python code, so over the TypeScript code the button does not say Copied.
      await user.click(screen.getByRole('tab', { name: 'TypeScript' }));
      expect(screen.getByRole('button', { name: 'Copy code' })).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Copied' })).toBeNull();
      // Back on Python inside the 2 seconds it stays reset.
      await user.click(screen.getByRole('tab', { name: 'Python' }));
      expect(screen.getByRole('button', { name: 'Copy code' })).toBeTruthy();

      rerender(<Snippet label="Send a call" tabs={TABS} values={VALUES} value="curl" />);
      await user.click(screen.getByRole('button', { name: 'Copy code' }));
      expect(await screen.findByRole('button', { name: 'Copied' })).toBeTruthy();
      rerender(<Snippet label="Send a call" tabs={TABS} values={VALUES} value="ts" />);
      expect(screen.getByRole('button', { name: 'Copy code' })).toBeTruthy();
    });

    it('copies through a hidden field where the page has no clipboard, as on plain http', () => {
      setClipboard(undefined);
      let selected: string | undefined;
      const execCommand = vi.fn(() => {
        const field = document.activeElement as HTMLTextAreaElement;
        selected = field.value.slice(field.selectionStart, field.selectionEnd);
        return true;
      });
      (document as { execCommand?: unknown }).execCommand = execCommand;
      render(<Snippet label="Send a call" tabs={[TABS[1]]} values={VALUES} />);
      const button = screen.getByRole('button', { name: 'Copy code' });
      button.focus();
      fireEvent.click(button);
      expect(execCommand.mock.calls).toEqual([['copy']]);
      expect(selected).toBe('client = OpenAI(base_url="http://127.0.0.1:8080/v1")');
      expect(button.getAttribute('aria-label')).toBe('Copied');
      // The field is gone and the focus is back on the button.
      expect(document.querySelector('textarea')).toBeNull();
      expect(document.activeElement).toBe(button);
    });

    it('falls back to the hidden field when the browser refuses the clipboard', async () => {
      setClipboard({ writeText: vi.fn(() => Promise.reject(new Error('denied'))) });
      const execCommand = vi.fn(() => true);
      (document as { execCommand?: unknown }).execCommand = execCommand;
      render(<Snippet label="Send a call" tabs={TABS} values={VALUES} />);
      fireEvent.click(screen.getByRole('button', { name: 'Copy code' }));
      expect(await screen.findByRole('button', { name: 'Copied' })).toBeTruthy();
      expect(execCommand).toHaveBeenCalledTimes(1);
    });

    it('says Copy failed for 1.5 seconds when neither way copies', async () => {
      vi.useFakeTimers();
      for (const execCommand of [undefined, vi.fn(() => false), vi.fn(() => { throw new Error('no'); })]) {
        setClipboard({ writeText: vi.fn(() => Promise.reject(new Error('denied'))) });
        (document as { execCommand?: unknown }).execCommand = execCommand;
        const { unmount } = render(<Snippet label="Send a call" tabs={TABS} values={VALUES} />);
        const button = screen.getByRole('button', { name: 'Copy code' });
        await act(async () => {
          fireEvent.click(button);
        });
        expect([button.title, button.getAttribute('aria-label')]).toEqual(['Copy failed', 'Copy failed']);
        act(() => {
          vi.advanceTimersByTime(1499);
        });
        expect(button.title).toBe('Copy failed');
        act(() => {
          vi.advanceTimersByTime(1);
        });
        expect([button.title, button.getAttribute('aria-label')]).toEqual(['Copy code', 'Copy code']);
        unmount();
      }
    });
  });

  it('marks code that is shown once: a chip beside the copy button, which the button is described by', () => {
    render(<Snippet label="Send a call" tabs={[TABS[0]]} values={VALUES} once />);
    const group = screen.getByRole('group', { name: 'Send a call' });
    const chip = within(group).getByText('Shown once');
    expect(chip.className).toBe('chip warn sm snip-once');
    const copy = within(group).getByRole('button', { name: 'Copy code' });
    expect(chip.nextElementSibling).toBe(copy);
    expect(copy.getAttribute('aria-describedby')).toBe(chip.id);
    // once alone marks no value: every filled value is drawn as before.
    expect([...group.querySelectorAll('mark')].map((m) => m.className)).toEqual(['', '']);
  });

  it('marks the one value that is shown once in amber when once names it, as the design\'s key step does', () => {
    render(<Snippet label="Send a call" tabs={[TABS[0]]} values={VALUES} once="key" />);
    const group = screen.getByRole('group', { name: 'Send a call' });
    expect(within(group).getByText('Shown once')).toBeTruthy();
    expect([...group.querySelectorAll('mark')].map((m) => [m.textContent, m.className])).toEqual([['http://127.0.0.1:8080', ''], ['BOBR_KEY', 'once']]);
    // What is copied is the same text.
    expect(group.querySelector('pre')!.textContent).toContain('Bearer BOBR_KEY');
  });

  it('draws no chip without once', () => {
    render(<Snippet label="Send a call" tabs={[TABS[0]]} values={VALUES} />);
    expect(screen.queryByText('Shown once')).toBeNull();
    expect(screen.getByRole('button', { name: 'Copy code' }).hasAttribute('aria-describedby')).toBe(false);
  });

  it('shares one copyByField with the kit\'s id chip: neither file keeps a copy of its own', () => {
    expect(typeof copyByField).toBe('function');
    for (const source of [kitSource, snippetSource]) {
      expect(source).not.toMatch(/function copyByField/);
      expect(source).toMatch(/from '\.\/copyByField'/);
    }
    // Both call sites of the kit's id chip use it: with no clipboard, and when the clipboard refuses.
    expect(kitSource.match(/copyByField\(value\)/g)).toHaveLength(2);
  });

  it('fills text the same way for a caller', () => {
    expect(fillSnippet('a {{x}} b {{y}} {{x}}', { x: '1' })).toBe('a 1 b {{y}} 1');
    expect(fillSnippet('{{constructor}}')).toBe('{{constructor}}');
  });
});
