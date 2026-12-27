// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { messageJson } from '../../ui/MessageCard';
import { messagesOf, StepFrame, StepSection, stepTabOf, TextSection } from './CallParts';
import type { Turn } from './capture';

const TURNS: Turn[] = [
  { role: 'User', kind: 'text', text: 'Where is order 1234?' },
  { role: 'Assistant', kind: 'thinking', text: 'The id is in the question.' },
  { role: 'Assistant', kind: 'tool_call', name: 'lookup_order', text: '{"order_id":"1234"}' },
  { role: 'Tool', kind: 'tool_result', text: '{"status":"shipped"}' },
];

function frame(props: Partial<Parameters<typeof StepFrame>[0]> = {}) {
  return (
    <StepFrame icon="calls" title="support.reply" idChip="0194a3c0" meta={<span>1.2 s</span>} {...props}>
      <TextSection tab="input" parsed={{ turns: TURNS }} />
      <TextSection tab="output" parsed={{ raw: 'plain answer', cut: true }} />
      <StepSection tab="attributes" title="Attributes"><p>the facts</p></StepSection>
      <StepSection tab="feedback" title="Feedback"><p>the scores</p></StepSection>
    </StepFrame>
  );
}
const isOpen = (name: string) => screen.getByRole('button', { name }).getAttribute('aria-expanded') === 'true';
const tab = (name: string) => screen.getByRole('tab', { name });

describe('StepFrame', () => {
  it('names the step, shows its chips, and opens Input and Output with Attributes and Feedback folded', () => {
    render(frame());
    expect(screen.getByRole('heading', { name: 'support.reply', level: 2 })).toBeTruthy();
    expect(screen.getByText('1.2 s')).toBeTruthy();
    expect(within(screen.getByRole('tablist', { name: 'Step' })).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Input', 'Output', 'Attributes', 'Feedback']);
    expect(['Input', 'Output', 'Attributes', 'Feedback'].map(isOpen)).toEqual([true, true, false, false]);
    expect(tab('Input').getAttribute('aria-selected')).toBe('true');
  });

  it('a tab opens its section, becomes the picked one and tells the caller', async () => {
    const onTab = vi.fn();
    const user = userEvent.setup();
    render(frame({ onTab }));
    await user.click(tab('Attributes'));
    expect(isOpen('Attributes')).toBe(true);
    expect(tab('Attributes').getAttribute('aria-selected')).toBe('true');
    expect(onTab).toHaveBeenCalledWith('attributes');
    // A section folds by its own title too, whatever the tab says.
    await user.click(screen.getByRole('button', { name: 'Attributes' }));
    expect(isOpen('Attributes')).toBe(false);
    await user.click(tab('Attributes'));
    expect(isOpen('Attributes')).toBe(true);
  });

  it('brings the section of a pressed tab into view by scrolling the box that holds the step, and no other', async () => {
    // jsdom lays nothing out: Feedback is said to sit 500px down the box.
    const rect = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function top(this: Element) {
      return { top: this.getAttribute('data-step') === 'feedback' ? 500 : 0 } as DOMRect;
    });
    try {
      const user = userEvent.setup();
      render(<div data-testid="page" style={{ overflowY: 'auto' }}><div data-testid="box" style={{ overflowY: 'auto', paddingTop: 16 }}>{frame()}</div></div>);
      const box = screen.getByTestId('box');
      await user.click(tab('Feedback'));
      expect(isOpen('Feedback')).toBe(true);
      // Under the box's padding, where the tabs stay.
      expect(box.scrollTop).toBe(484);
      // The picked tab again: its section may have been scrolled away since.
      box.scrollTop = 0;
      await user.click(tab('Feedback'));
      expect(box.scrollTop).toBe(484);
      expect(screen.getByTestId('page').scrollTop).toBe(0);
    } finally {
      rect.mockRestore();
    }
  });

  it('opens the sections its caller lists, and always the one the tab names', () => {
    const { unmount } = render(frame({ open: ['input', 'output', 'attributes', 'feedback'] }));
    expect(['Input', 'Output', 'Attributes', 'Feedback'].map(isOpen)).toEqual([true, true, true, true]);
    unmount();
    render(frame({ tab: 'feedback' }));
    expect(isOpen('Feedback')).toBe(true);
    expect(tab('Feedback').getAttribute('aria-selected')).toBe('true');
  });

  it('shows the tab its caller holds, and opens a section when that tab changes', async () => {
    const onTab = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(frame({ tab: 'input', onTab }));
    await user.click(tab('Feedback'));
    expect(onTab).toHaveBeenCalledWith('feedback');
    // The caller did not change tab, so Input stays the picked one.
    expect(tab('Input').getAttribute('aria-selected')).toBe('true');
    rerender(frame({ tab: 'attributes', onTab }));
    expect(tab('Attributes').getAttribute('aria-selected')).toBe('true');
    expect(isOpen('Attributes')).toBe(true);
  });

  it('draws no header line when its caller has a title of its own', () => {
    render(frame({ header: false }));
    expect(screen.queryByRole('heading', { name: 'support.reply' })).toBeNull();
    expect(screen.getByText('1.2 s')).toBeTruthy();
  });

  it('puts what leads the step before the tabs', () => {
    render(frame({ lead: <p>refund not allowed</p> }));
    const lead = screen.getByText('refund not allowed');
    expect(lead.compareDocumentPosition(screen.getByRole('tablist', { name: 'Step' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe('TextSection', () => {
  it('draws each message as a card, a tool call and its result as sent, and thinking folded', () => {
    render(<TextSection tab="input" parsed={{ turns: TURNS }} />);
    const input = screen.getByRole('region', { name: 'Input' });
    expect(within(input).getByText('Where is order 1234?').closest('article')!.getAttribute('aria-label')).toBe('User message');
    expect(within(input).getByText('The id is in the question.').closest('details')).toBeTruthy();
    const call = within(input).getByText('lookup_order').closest('article')!;
    expect(within(call).getByText('Tool call')).toBeTruthy();
    expect(call.querySelector('pre.msg-code')!.textContent).toBe('{"order_id":"1234"}');
    expect(within(input).getByText('Tool result').closest('article')!.querySelector('pre.msg-code')!.textContent).toBe('{"status":"shipped"}');
  });

  it('switches its messages to JSON and back', async () => {
    const user = userEvent.setup();
    render(<TextSection tab="input" parsed={{ turns: TURNS }} />);
    const format = screen.getByRole('group', { name: 'Input format' });
    expect(within(format).getByRole('button', { name: 'Rendered' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(format).getByRole('button', { name: 'JSON' }));
    const first = screen.getAllByRole('article')[0];
    expect(first.querySelector('pre.msg-code')!.textContent).toBe(messageJson('User', undefined, 'Where is order 1234?'));
    await user.click(within(format).getByRole('button', { name: 'Rendered' }));
    expect(screen.getByText('Where is order 1234?').tagName).not.toBe('PRE');
  });

  it('shows text it cannot read exactly as it was sent, says when it was cut, and offers no format', () => {
    render(<TextSection tab="output" parsed={{ raw: 'plain answer', cut: true }} note="Cut to fit 1 MiB" />);
    expect(screen.getByText('plain answer').tagName).toBe('PRE');
    expect(screen.getByText('Cut at 20,000 characters.')).toBeTruthy();
    expect(screen.getByText('Cut to fit 1 MiB')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Output format' })).toBeNull();
  });

  it("draws a span's own value as rows, never as JSON, and its messages as cards", async () => {
    const user = userEvent.setup();
    const value = { query: 'refund', messages: [{ role: 'user', content: 'Refund order 1234' }, { role: 'assistant', content: { ok: true } }] };
    render(<TextSection tab="input" value={value} />);
    const input = screen.getByRole('region', { name: 'Input' });
    expect(within(input).getByText('query', { selector: 'dt' }).nextElementSibling!.textContent).toBe('refund');
    expect(within(input).getByText('Refund order 1234').closest('article')!.getAttribute('aria-label')).toBe('User message');
    expect(within(input).queryByText('messages', { selector: 'dt' })).toBeNull();
    await user.click(within(input).getByRole('button', { name: 'JSON' }));
    expect(within(input).getAllByRole('article')).toHaveLength(1);
    expect(input.querySelector('pre.msg-code')!.textContent).toBe(messageJson('input', undefined, JSON.stringify(value)));
  });

  it('holds a busy placeholder while the text loads, and says so when there is none', () => {
    const { rerender } = render(<TextSection tab="input" wait />);
    expect(screen.getByLabelText('Loading').getAttribute('aria-busy')).toBe('true');
    rerender(<TextSection tab="input" />);
    expect(screen.getByText('No input text.')).toBeTruthy();
    rerender(<TextSection tab="output" parsed={{ turns: [] }} />);
    expect(screen.getByText('Empty.')).toBeTruthy();
  });
});

describe('the step helpers', () => {
  it('reads a tab from an address', () => {
    expect(['output', 'attributes', 'feedback', 'input', 'steps', '', null, undefined].map(stepTabOf))
      .toEqual(['output', 'attributes', 'feedback', 'input', 'input', 'input', 'input', 'input']);
  });

  it('finds the messages of a span value', () => {
    expect(messagesOf([{ role: 'user', content: 'hi' }])).toEqual({ turns: [{ role: 'user', kind: 'text', name: undefined, text: 'hi' }] });
    expect(messagesOf({ n: 1, messages: [{ role: 'tool', name: 'lookup_order', content: [1, 2] }] }))
      .toEqual({ turns: [{ role: 'tool', kind: 'text', name: 'lookup_order', text: '[1,2]' }], rest: { n: 1 } });
    expect(messagesOf({ order_id: '1234' })).toBeUndefined();
    expect(messagesOf({ list: [] })).toBeUndefined();
    expect(messagesOf('text')).toBeUndefined();
    expect(messagesOf(null)).toBeUndefined();
  });
});
