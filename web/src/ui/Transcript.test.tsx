// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { components } from '../api/schema';
import { Transcript } from './Transcript';

type TraceTranscript = components['schemas']['TraceTranscript'];
type Step = components['schemas']['TranscriptStep'];

const ROOT = 'b7ad6b7169203331';
const step = (id: string, type: string, name: string, over: Partial<Step> = {}): Step => ({
  span_id: id, parent_span_id: ROOT, depth: 1, type, name, status: 'ok', latency_ms: 300, cost_usd: 0, ...over,
});

// T is examples/traces/agent-run.json's trace as a transcript: a model call, lookup_order (S3), a retrieval, a
// refund that failed, and the gateway call.
const T: TraceTranscript = {
  trace_id: '0af7651916cd43dd8448eb211c80319c', name: 'invoke_agent support-bot', input: 'Where is order 1234?',
  output: 'Order 1234 ships today.', duration_ms: 2000, cost_usd: 0.5,
  steps: [
    step('00f067aa0ba90201', 'generation', 'chat', { latency_ms: 800 }),
    step('00f067aa0ba90202', 'tool', 'execute_tool lookup_order', { tool: 'lookup_order', input: '{"order_id":"1234"}', output: '{"status":"shipped"}' }),
    step('00f067aa0ba90203', 'retrieval', 'retrieval', { depth: 2, parent_span_id: '00f067aa0ba90202' }),
    step('00f067aa0ba90204', 'tool', 'execute_tool refund', { status: 'error', error_type: 'PermissionDenied', latency_ms: 1500 }),
    step('00f067aa0ba90205', 'generation', 'support.reply', { cost_usd: 0.0123 }),
  ],
};

const rows = () => within(screen.getByRole('list', { name: 'Steps' })).getAllByRole('listitem');

describe('transcript', () => {
  it('shows the steps and opens their text', async () => {
    const user = userEvent.setup();
    render(<Transcript transcript={T} />);
    expect(screen.getByText('Where is order 1234?')).toBeTruthy();
    expect(screen.getByText('Order 1234 ships today.')).toBeTruthy();
    const list = rows();
    expect(list).toHaveLength(5);
    expect(list.map((r) => r.style.getPropertyValue('--tr-depth'))).toEqual(['0', '0', '1', '0', '0']);
    expect(within(list[0]).getByText('800 ms')).toBeTruthy();
    expect(within(list[3]).getByText('1.5 s')).toBeTruthy();
    // A step's cost is one record's: four decimals under a dollar, as the step's row in a list writes it.
    expect(within(list[4]).getByText('$0.0123')).toBeTruthy();
    expect(within(list[0]).queryByText(/^\$/)).toBeNull();
    expect(within(list[3]).getByText('error').className).toContain('fail');
    expect(within(list[3]).getByText('PermissionDenied')).toBeTruthy();
    expect(within(list[0]).getByText('ok').className).toContain('ok');
    expect(within(list[1]).getByText('tool')).toBeTruthy();

    const s3 = within(list[1]).getByRole('button');
    expect(s3.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByText('{"order_id":"1234"}')).toBeNull();
    await user.click(s3);
    expect(s3.getAttribute('aria-expanded')).toBe('true');
    expect(within(list[1]).getByText('{"order_id":"1234"}').tagName).toBe('PRE');
    expect(within(list[1]).getByText('{"status":"shipped"}')).toBeTruthy();
    await user.click(within(list[2]).getByRole('button'));
    expect(within(list[2]).getAllByText('No text')).toHaveLength(2);
    expect(screen.queryByText('Turns')).toBeNull();
  });

  it("shows a session's turns", () => {
    render(<Transcript transcript={{
      ...T, trace_id: undefined, session_id: 'sess-42', steps: [],
      turns: [
        { trace_id: T.trace_id!, input: 'Where is order 1234?', output: 'Order 1234 ships today.', status: 'ok', started_at: '2026-11-24T09:00:00Z' },
        { trace_id: '9af7651916cd43dd8448eb211c80319c', status: 'unset', started_at: '2026-11-24T09:06:00Z' },
      ],
    }} />);
    const turns = screen.getAllByText(/^Turn \d$/).map((t) => t.closest('li') as HTMLElement);
    expect(turns.map((t) => within(t).getByText(/^Turn/).textContent)).toEqual(['Turn 1', 'Turn 2']);
    expect(within(turns[0]).getByText('Order 1234 ships today.')).toBeTruthy();
    expect(within(turns[1]).getAllByText('No text')).toHaveLength(2);
    expect(within(turns[1]).getByText('unset')).toBeTruthy();
    expect(screen.getByText('No steps')).toBeTruthy();
  });

  it('notes dropped steps and cut text', () => {
    const { rerender } = render(<Transcript transcript={T} />);
    expect(screen.queryByText(/steps left out/)).toBeNull();
    expect(screen.queryByText('Some text was cut to fit')).toBeNull();
    rerender(<Transcript transcript={{ ...T, steps_dropped: 12, truncated: true }} />);
    expect(screen.getByText('12 steps left out')).toBeTruthy();
    expect(screen.getByText('Some text was cut to fit')).toBeTruthy();
  });

  it('renders text as text', async () => {
    const user = userEvent.setup();
    const evil = '<img src=x onerror=alert(1)>';
    const { container } = render(<Transcript transcript={{ ...T, input: evil, steps: [step('00f067aa0ba90201', 'tool', 'x', { output: evil })] }} />);
    await user.click(within(rows()[0]).getByRole('button'));
    expect(screen.getAllByText(evil)).toHaveLength(2);
    expect(container.querySelector('img')).toBeNull();
  });
});
