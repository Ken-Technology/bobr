// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseRequest, parseResponse } from './capture';

const request = JSON.stringify({
  system: [{ type: 'text', text: 'Answer in one short paragraph.' }],
  messages: [{ role: 'user', content: [{ type: 'text', text: 'Where is my order 1042?\nIt was due on Monday.' }] }],
  max_tokens: 256,
});

const response = JSON.stringify({
  id: 'r1',
  vendor_model: 'b-large',
  content: [{ type: 'thinking', text: 'Look the order up first.' }, { type: 'text', text: 'Let me check.' }],
  tool_calls: [{ id: 'tc1', name: 'lookup_order', arguments: { id: 1042 } }],
  finish_reason: 'tool_calls',
  usage: { input_tokens: 10, output_tokens: 5 },
});

describe('parseRequest', () => {
  it('gives the system text, then each message', () => {
    expect(parseRequest(request)).toEqual({
      turns: [
        { role: 'System', kind: 'text', text: 'Answer in one short paragraph.' },
        { role: 'User', kind: 'text', text: 'Where is my order 1042?\nIt was due on Monday.' },
      ],
    });
  });

  it('reads a role named like a part of every object as that name', () => {
    // A caller writes the role; a plain table would answer constructor with a function.
    const text = JSON.stringify({ messages: [{ role: 'constructor', content: [{ type: 'text', text: 'hi' }] }, { role: 'toString', content: [{ type: 'text', text: 'ho' }] }] });
    expect(parseRequest(text)).toEqual({ turns: [{ role: 'Constructor', kind: 'text', text: 'hi' }, { role: 'ToString', kind: 'text', text: 'ho' }] });
  });

  it('gives a tool call, its result, and an image', () => {
    const text = JSON.stringify({
      messages: [
        { role: 'user', content: [{ type: 'image', image_url: 'https://example.com/a.png' }, { type: 'text', text: 'And this one?' }] },
        { role: 'assistant', tool_calls: [{ id: 'tc1', name: 'lookup_order', arguments: { id: 1042 } }] },
        { role: 'tool', tool_call_id: 'tc1', content: [{ type: 'tool_result', tool_call_id: 'tc1', text: '{"status":"shipped"}' }] },
      ],
    });
    expect(parseRequest(text)).toEqual({
      turns: [
        { role: 'User', kind: 'text', text: '[image]' },
        { role: 'User', kind: 'text', text: 'And this one?' },
        { role: 'Assistant', kind: 'tool_call', name: 'lookup_order', text: '{"id":1042}' },
        { role: 'Tool', kind: 'tool_result', text: '{"status":"shipped"}' },
      ],
    });
  });

  it('shows a response as plain text, since it has no messages', () => {
    expect(parseRequest(response)).toEqual({ raw: response, cut: false });
  });
});

describe('parseResponse', () => {
  it('gives the thinking, then the text, then the tool call', () => {
    expect(parseResponse(response)).toEqual({
      turns: [
        { role: 'Assistant', kind: 'thinking', text: 'Look the order up first.' },
        { role: 'Assistant', kind: 'text', text: 'Let me check.' },
        { role: 'Assistant', kind: 'tool_call', name: 'lookup_order', text: '{"id":1042}' },
      ],
    });
  });

  it('gives no turns for an answer with no content', () => {
    expect(parseResponse(JSON.stringify({ id: 'r2', vendor_model: 'b-large', finish_reason: 'stop' }))).toEqual({ turns: [] });
  });

  it('shows a request as plain text, since it has messages', () => {
    expect(parseResponse(request)).toEqual({ raw: request, cut: false });
  });
});

describe('plain text', () => {
  it('shows text that is not JSON as it is', () => {
    expect(parseRequest('not json at all')).toEqual({ raw: 'not json at all', cut: false });
    expect(parseResponse('{"choices":')).toEqual({ raw: '{"choices":', cut: false });
  });

  it('shows JSON in neither shape as it is', () => {
    expect(parseRequest('{"choices":[]}')).toEqual({ raw: '{"choices":[]}', cut: false });
    expect(parseResponse('{"choices":[]}')).toEqual({ raw: '{"choices":[]}', cut: false });
    expect(parseRequest('{"messages":[{"content":"hi"}]}')).toEqual({ raw: '{"messages":[{"content":"hi"}]}', cut: false });
    expect(parseResponse('[1,2]')).toEqual({ raw: '[1,2]', cut: false });
  });

  it('cuts plain text at 20,000 characters', () => {
    const long = 'x'.repeat(25000);
    const p = parseResponse(long);
    expect(p).toEqual({ raw: 'x'.repeat(20000), cut: true });
  });

  it('never cuts a character in two', () => {
    const p = parseRequest('x'.repeat(19999) + '😀'.repeat(10));
    expect('raw' in p && p.raw.length).toBe(19999);
  });
});
