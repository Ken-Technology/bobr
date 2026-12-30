// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { messagesOf, StepFrame, StepHolder, StepSection, stepTabOf, TextSection } from './CallParts';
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
      <StepSection tab="attributes" title="Attributes" count={4}><p>the facts</p></StepSection>
      <StepSection tab="feedback" title="Feedback" count={0}><p>the scores</p></StepSection>
    </StepFrame>
  );
}
// The tabs are real tabs: one panel shows at a time. A tab's name starts with its panel's and may end with a
// count: "Input 3".
const strip = () => screen.getByRole('tablist', { name: 'Step sections' });
const tab = (name: string) => within(strip()).getByRole('tab', { name: new RegExp(`^${name}( \\d+)?$`) });
const tabs = () => within(strip()).getAllByRole('tab').map((t) => t.textContent);
const picked = () => within(strip()).getAllByRole('tab').filter((t) => t.getAttribute('aria-selected') === 'true').map((t) => t.textContent);
const shown = () => screen.getAllByRole('tabpanel').map((p) => p.getAttribute('data-step'));

describe('StepFrame', () => {
  it('names the step, shows its chips, and opens on Input with a count in each tab that has one', () => {
    render(frame());
    expect(screen.getByRole('heading', { name: 'support.reply', level: 2 })).toBeTruthy();
    expect(screen.getByText('1.2 s')).toBeTruthy();
    // Every tab says how much its panel holds, as its caller counted it. Input holds three cards (the thinking
    // is folded away); Output is text the parser could not read, so it has no messages to count; a tab that
    // holds nothing to count has no number.
    expect(tabs()).toEqual(['Input 3', 'Output', 'Attributes 4', 'Feedback']);
    expect([shown(), picked()]).toEqual([['input'], ['Input 3']]);
  });

  it('shows the panel of the picked tab alone, untitled, and keeps the others mounted', async () => {
    const onTab = vi.fn();
    const user = userEvent.setup();
    render(frame({ onTab }));
    // No row of links down one page, and no section under a tab with the tab's name.
    expect(screen.queryByRole('navigation', { name: 'Step sections' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Input' })).toBeNull();
    // What it holds and its format switch sit on a line over it.
    expect(within(screen.getByRole('tabpanel')).getByText('3 messages')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'JSON' }));
    await user.click(tab('Attributes'));
    expect([shown(), picked()]).toEqual([['attributes'], ['Attributes 4']]);
    expect(onTab).toHaveBeenLastCalledWith('attributes');
    expect(screen.getByRole('tabpanel').getAttribute('aria-labelledby')).toBe(tab('Attributes').id);
    expect(screen.queryByRole('heading', { name: 'Attributes' })).toBeNull();
    // Input was not drawn again: its format is the one that was picked.
    await user.click(tab('Input'));
    expect(screen.getByRole('button', { name: 'JSON' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('shows the tab its caller holds, and moves by the arrow keys', async () => {
    const onTab = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(frame({ tab: 'output', onTab }));
    expect(shown()).toEqual(['output']);
    tab('Output').focus();
    await user.keyboard('{ArrowRight}');
    expect(onTab).toHaveBeenCalledWith('attributes');
    expect(shown()).toEqual(['output']);   // the caller did not change it
    rerender(frame({ tab: 'attributes', onTab }));
    expect(shown()).toEqual(['attributes']);
  });

  it('is one tab stop: the arrow keys move through the four tabs', async () => {
    const user = userEvent.setup();
    render(frame());
    const all = within(strip()).getAllByRole('tab');
    expect(all.map((t) => t.tabIndex)).toEqual([0, -1, -1, -1]);
    all[0].focus();
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(all[1]);
    expect(shown()).toEqual(['output']);
  });

  it('draws no header line when its caller has a title of its own', () => {
    render(frame({ header: false }));
    expect(screen.queryByRole('heading', { name: 'support.reply' })).toBeNull();
    expect(screen.getByText('1.2 s')).toBeTruthy();
  });

  it('counts what each panel holds in its tab, and says it in words over the messages', async () => {
    const user = userEvent.setup();
    render(
      <StepFrame icon="calls" title="chat">
        <TextSection tab="input" value={[{ role: 'system', content: 'Be brief.' }, { role: 'user', content: 'hi' }]} />
        <TextSection tab="output" value={[{ role: 'assistant', content: 'hello' }]} />
        <StepSection tab="attributes" title="Attributes" count={12}><p>the facts</p></StepSection>
        <StepSection tab="feedback" title="Feedback" count={0}><p>the scores</p></StepSection>
      </StepFrame>,
    );
    expect(tabs()).toEqual(['Input 2', 'Output 1', 'Attributes 12', 'Feedback']);
    expect(within(screen.getByRole('tabpanel')).getByText('2 messages').classList.contains('sd-n')).toBe(true);
    await user.click(tab('Output'));
    expect(within(screen.getByRole('tabpanel')).getByText('1 message')).toBeTruthy();
    // A panel with a count and no words for it, and no tools, has no line over what it holds.
    await user.click(tab('Attributes'));
    expect(screen.getByRole('tabpanel').querySelector('.sd-panel-h')).toBeNull();
    expect(screen.getByRole('tabpanel').textContent).toBe('the facts');
  });

  it('draws its tags on a line of their own under the chips, and shortens nothing it copies', async () => {
    // userEvent gives the page a clipboard to read back.
    const user = userEvent.setup();
    render(frame({ idChip: '0194a3c0-5e1d-7a00-8000-000000000171', idLabel: 'call id', tags: <a href="#/operations/support.reply">support.reply</a> }));
    const tags = screen.getByRole('link', { name: 'support.reply' }).closest('.sd-tags')!;
    expect(tags.compareDocumentPosition(screen.getByText('1.2 s')) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
    // The chip is cut by its box (calls.css); the id it copies is whole.
    await user.click(screen.getByRole('button', { name: 'Copy the call id 0194a3c0-5e1d-7a00-8000-000000000171' }));
    expect(await navigator.clipboard.readText()).toBe('0194a3c0-5e1d-7a00-8000-000000000171');
  });

  it('takes the name, the chips and the lead its holder knows, in place of its own', () => {
    render(
      <StepHolder.Provider value={{ icon: 'model', title: 'chat large-1', idChip: '00f067aa0ba90205', meta: <span>2.2 s</span>, tags: <span>support.reply</span>, lead: <p>2 attempts</p>, actions: <a href="#/calls/1">Open call</a> }}>
        {frame({ lead: <p>No text was kept</p> })}
      </StepHolder.Provider>,
    );
    expect(screen.getByRole('heading', { name: 'chat large-1', level: 2 })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'support.reply' })).toBeNull();
    expect(screen.getByText('2.2 s')).toBeTruthy();
    expect(screen.queryByText('1.2 s')).toBeNull();
    expect(screen.getByRole('link', { name: 'Open call' })).toBeTruthy();
    // The holder's lead comes first; the step's own stays.
    const mine = screen.getByText('No text was kept');
    expect(screen.getByText('2 attempts').compareDocumentPosition(mine) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('puts what leads the step before the tabs', () => {
    render(frame({ lead: <p>refund not allowed</p> }));
    const lead = screen.getByText('refund not allowed');
    expect(lead.compareDocumentPosition(strip()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe('StepSection alone', () => {
  it('folds under its own title, with its count beside it', async () => {
    const user = userEvent.setup();
    render(<StepSection tab="attributes" title="Attributes" count={4}><p>the facts</p></StepSection>);
    const section = screen.getByRole('region', { name: 'Attributes' });
    expect(within(section).getByText('4').classList.contains('sd-n')).toBe(true);
    const fold = within(section).getByRole('button', { name: 'Attributes' });
    const before = fold.getAttribute('aria-expanded');
    await user.click(fold);
    expect(fold.getAttribute('aria-expanded')).not.toBe(before);
  });
});

describe('TextSection', () => {
  it('draws each message as a card, a tool call and its result as rows, and thinking folded', () => {
    render(<TextSection tab="input" parsed={{ turns: TURNS }} />);
    const input = screen.getByRole('region', { name: 'Input' });
    expect(within(input).getByText('Where is order 1234?').closest('article')!.getAttribute('aria-label')).toBe('User message');
    // Thinking is folded away: the kit's fold, closed, with its text in the body it hides.
    const thinking = within(input).getByRole('region', { name: 'Thinking' });
    expect(input.querySelector('details')).toBeNull();
    expect(within(thinking).getByRole('button', { name: 'Thinking' }).getAttribute('aria-expanded')).toBe('false');
    expect(within(thinking).getByText('The id is in the question.').closest('.fsec-body')!.hasAttribute('hidden')).toBe(true);
    const call = within(input).getByText('lookup_order').closest('article')!;
    expect(within(call).getByText('Tool call')).toBeTruthy();
    // Rendered never shows a line of JSON: the arguments and the result are rows of keys and values.
    expect(within(call).getByText('order_id', { selector: 'dt' }).nextElementSibling!.textContent).toBe('1234');
    const result = within(input).getByText('Tool result').closest('article')!;
    expect(within(result).getByText('status', { selector: 'dt' }).nextElementSibling!.textContent).toBe('shipped');
    expect(input.querySelector('pre')).toBeNull();
    expect(input.textContent).not.toMatch(/[{}]|":/);
  });

  it('switches its messages to the JSON that was sent, and back', async () => {
    const user = userEvent.setup();
    render(<TextSection tab="input" parsed={{ turns: TURNS }} />);
    const format = screen.getByRole('group', { name: 'Input format' });
    expect(within(format).getByRole('button', { name: 'Rendered' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(format).getByRole('button', { name: 'JSON' }));
    const cards = screen.getAllByRole('article').map((a) => JSON.parse(a.querySelector('pre.msg-code')!.textContent!) as unknown);
    // Lowercase roles and the keys a call carries; no display label, no envelope.
    expect(cards).toEqual([
      { role: 'user', content: 'Where is order 1234?' },
      { role: 'assistant', content: [{ type: 'thinking', text: 'The id is in the question.' }] },
      { role: 'assistant', tool_calls: [{ name: 'lookup_order', arguments: { order_id: '1234' } }] },
      { role: 'tool', content: { status: 'shipped' } },
    ]);
    await user.click(within(format).getByRole('button', { name: 'Rendered' }));
    expect(screen.getByText('Where is order 1234?').tagName).not.toBe('PRE');
  });

  it('shows the request as it was sent on the JSON side when its caller has it', async () => {
    const user = userEvent.setup();
    const sent = '{"system":[{"type":"text","text":"Be brief."}],"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"temperature":0}';
    render(<TextSection tab="input" parsed={{ turns: [{ role: 'System', kind: 'text', text: 'Be brief.' }, { role: 'User', kind: 'text', text: 'hi' }] }} sent={sent} />);
    await user.click(screen.getByRole('button', { name: 'JSON' }));
    const cards = screen.getAllByRole('article');
    expect(cards).toHaveLength(1);
    expect(JSON.parse(cards[0].querySelector('pre.msg-code')!.textContent!)).toEqual(JSON.parse(sent));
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
    // One block: the value itself, with its own keys and nothing around it.
    expect(within(input).getAllByRole('article')).toHaveLength(1);
    expect(JSON.parse(input.querySelector('pre.msg-code')!.textContent!)).toEqual(value);
  });

  it("keeps every key of a span's message, and reads a null content as no text", () => {
    const value = [
      { role: 'assistant', content: null, tool_calls: [{ id: 't1', type: 'function', function: { name: 'lookup_order', arguments: '{"order_id":"1234"}' } }] },
      { role: 'tool', tool_call_id: 't1', content: '{"status":"shipped"}' },
      { role: 'assistant', content: 'It shipped.', finish_reason: 'stop' },
    ];
    render(<TextSection tab="input" value={value} />);
    const [asked, tool, answer] = screen.getAllByRole('article');
    expect(within(asked).getByText('No text')).toBeTruthy();
    expect(within(asked).queryByText('null')).toBeNull();
    // The tool call the message carried, its arguments read as rows.
    expect(within(asked).getByText('lookup_order')).toBeTruthy();
    expect(within(asked).getByText('order_id', { selector: 'dt' }).nextElementSibling!.textContent).toBe('1234');
    expect(within(tool).getByText('tool_call_id', { selector: 'dt' }).nextElementSibling!.textContent).toBe('t1');
    expect(within(tool).getByText('status', { selector: 'dt' }).nextElementSibling!.textContent).toBe('shipped');
    expect(within(answer).getByText('finish_reason', { selector: 'dt' }).nextElementSibling!.textContent).toBe('stop');
  });

  it("titles a tool's arguments and result in words, not by their attribute keys", () => {
    const { unmount } = render(<TextSection tab="input" tool="lookup_order" value={{ 'gen_ai.tool.call.arguments': { order_id: '1234' } }} />);
    let card = screen.getByRole('article', { name: 'Tool message' });
    expect(within(card).getByText('lookup_order')).toBeTruthy();
    expect(within(card).getByText('Arguments')).toBeTruthy();
    expect(within(card).getByText('order_id', { selector: 'dt' }).nextElementSibling!.textContent).toBe('1234');
    expect(screen.queryByText('gen_ai.tool.call.arguments')).toBeNull();
    unmount();
    render(<TextSection tab="output" tool="lookup_order" value={{ 'gen_ai.tool.call.result': { status: 'shipped' } }} />);
    card = screen.getByRole('article', { name: 'Tool message' });
    expect(within(card).getByText('Result')).toBeTruthy();
    expect(screen.queryByText('gen_ai.tool.call.result')).toBeNull();
  });

  it("reads a step's one value under the section's own name, and several keys as words", () => {
    const { unmount } = render(<TextSection tab="input" value={{ 'input.value': 'Where is order 1234?' }} />);
    expect(screen.getByRole('article', { name: 'Input message' }).textContent).toContain('Where is order 1234?');
    expect(screen.queryByText('input.value')).toBeNull();
    unmount();
    render(<TextSection tab="output" value={{ status_message: 'refund not allowed', exceptions: [{ type: 'PermissionDenied' }], 'acme.trace.note': 'x' }} />);
    const output = screen.getByRole('region', { name: 'Output' });
    expect(within(output).getByText('Status message', { selector: 'dt' }).nextElementSibling!.textContent).toBe('refund not allowed');
    expect(within(output).getByText('Exceptions', { selector: 'dt' })).toBeTruthy();
    // A key the screen has no word for is shown as it was sent.
    expect(within(output).getByText('acme.trace.note', { selector: 'dt' })).toBeTruthy();
  });

  it('prints a bare value as it is on the JSON side, and offers no JSON for plain text', async () => {
    const user = userEvent.setup();
    const { unmount } = render(<TextSection tab="output" value={{ count: 0, ok: false }} />);
    await user.click(screen.getByRole('button', { name: 'JSON' }));
    expect(JSON.parse(screen.getByRole('article').querySelector('pre.msg-code')!.textContent!)).toEqual({ count: 0, ok: false });
    unmount();
    render(<TextSection tab="output" value="plain answer" />);
    expect(screen.getByText('plain answer')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Output format' })).toBeNull();
  });

  it('copies the whole section as the JSON it holds', async () => {
    const user = userEvent.setup();
    const value = { 'gen_ai.tool.call.arguments': { order_id: '1234' } };
    render(<TextSection tab="input" tool="lookup_order" value={value} />);
    await user.click(screen.getByRole('button', { name: 'Copy input' }));
    expect(JSON.parse(await navigator.clipboard.readText())).toEqual(value);
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();
  });

  it('leaves out of the rendered rows the error the step says over its tabs, and keeps it in the JSON and the copy', async () => {
    const user = userEvent.setup();
    const value = { status_message: 'refund not allowed', exceptions: [{ type: 'PermissionDenied', message: 'refund not allowed', stacktrace: 'at refund.py:42' }], note: 'refund not allowed' };
    const { rerender } = render(<TextSection tab="output" value={value} said="refund not allowed" />);
    expect(screen.queryByText('Status message')).toBeNull();
    expect(screen.queryByText('message')).toBeNull();
    // What the banner does not say stays: the exception's type and trace, and a key of the app's own.
    expect(screen.getByText('PermissionDenied')).toBeTruthy();
    expect(screen.getByText('at refund.py:42')).toBeTruthy();
    expect(screen.getAllByText('refund not allowed')).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'JSON' }));
    expect(document.querySelector('.sd-panel, .sd-sec')!.textContent).toContain('"status_message"');
    await user.click(screen.getByRole('button', { name: 'Copy output' }));
    expect(JSON.parse(await navigator.clipboard.readText())).toEqual(value);
    // An output that held the error alone has nothing more to show.
    await user.click(screen.getByRole('button', { name: 'Rendered' }));
    rerender(<TextSection tab="output" value={{ status_message: 'refund not allowed' }} said="refund not allowed" />);
    expect(screen.getByText('No output text.')).toBeTruthy();
    // A message of its own is not the banner's: it shows.
    rerender(<TextSection tab="output" value={{ status_message: 'try again later' }} said="refund not allowed" />);
    expect(screen.getByText('try again later')).toBeTruthy();
  });

  it('holds a busy placeholder while the text loads, and says so when there is none', () => {
    const { rerender } = render(<TextSection tab="input" wait />);
    expect(screen.getByLabelText('Loading').getAttribute('aria-busy')).toBe('true');
    rerender(<TextSection tab="input" />);
    expect(screen.getByText('No input text.')).toBeTruthy();
    // A read that failed says so once, where its error is: the section does not claim there is no text.
    rerender(<TextSection tab="input" empty="Not loaded." />);
    expect(screen.queryByText('No input text.')).toBeNull();
    expect(screen.getByText('Not loaded.')).toBeTruthy();
    // The note that says why, given whole, takes the place of the text.
    rerender(<TextSection tab="input" empty={<div>Not stored</div>} />);
    expect(screen.getByText('Not stored').closest('.sd-empty')).toBeNull();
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
    const hi = { role: 'user', content: 'hi' };
    expect(messagesOf([hi])).toEqual({ turns: [{ role: 'user', kind: 'text', name: undefined, text: 'hi', raw: hi }] });
    const tool = { role: 'tool', name: 'lookup_order', content: [1, 2] };
    expect(messagesOf({ n: 1, messages: [tool] }))
      .toEqual({ turns: [{ role: 'tool', kind: 'text', name: 'lookup_order', text: '[1,2]', raw: tool }], rest: { n: 1 } });
    // A message with no content has no text; it is not the word "null".
    expect(messagesOf([{ role: 'assistant', content: null }])!.turns[0].text).toBe('');
    expect(messagesOf({ order_id: '1234' })).toBeUndefined();
    expect(messagesOf({ list: [] })).toBeUndefined();
    expect(messagesOf('text')).toBeUndefined();
    expect(messagesOf(null)).toBeUndefined();
  });
});
