// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { clientIcon } from '../agents/clients';
import type { ApiObject } from '../../api/types';
import { fillSnippet } from '../../ui/Snippet';
import { type How, howOf, HOWS, snippetTabs, snippetValues, targetOf } from './snippets';

const ALL: How[] = ['curl', 'openai', 'anthropic', 'langchain', 'vercel'];
type Opts = Parameters<typeof snippetTabs>[2];
const every = (target: { operation?: string; model?: string } = {}, opts?: Opts) =>
  ALL.flatMap((how) => snippetTabs(how, target, opts).map((t) => ({ ...t, at: `${how} ${t.label}` })));

const obj = (kind: string, name: string, spec: object, deleted?: boolean) =>
  ({ project: 'demo', kind, name, version: 1, spec, deleted, updated_at: '2026-11-23T10:00:00Z', updated_by: 'ana@example.com' }) as unknown as ApiObject;

// What each snippet must hold, with a key made here and no operation named.
const HOLDS: [How, string, string[]][] = [
  ['curl', 'curl', ['curl {{origin}}/v1/chat/completions \\', '-H "Authorization: Bearer {{key}}" \\', '"model": "{{model}}",']],
  ['openai', 'Python', ['from openai import OpenAI', 'base_url="{{origin}}/v1",', 'api_key="{{key}}",', 'client.chat.completions.create(', 'model="{{model}}",']],
  ['openai', 'TypeScript', ['import OpenAI from "openai";', 'baseURL: "{{origin}}/v1",', 'apiKey: "{{key}}",', 'client.chat.completions.create({', 'model: "{{model}}",']],
  ['anthropic', 'Python', ['from anthropic import Anthropic', 'base_url="{{origin}}",', 'api_key="{{key}}",', 'client.messages.create(', 'max_tokens=256,']],
  ['anthropic', 'TypeScript', ['import Anthropic from "@anthropic-ai/sdk";', 'baseURL: "{{origin}}",', 'apiKey: "{{key}}",', 'client.messages.create({', 'max_tokens: 256,']],
  ['langchain', 'Python', ['from langchain_openai import ChatOpenAI', 'base_url="{{origin}}/v1",', 'api_key="{{key}}",', 'model="{{model}}",', 'llm.invoke("Say hello")']],
  ['vercel', 'TypeScript', ['import { createOpenAI } from "@ai-sdk/openai";', 'baseURL: "{{origin}}/v1",', 'apiKey: "{{key}}",', 'model: bobr.chat("{{model}}"),', 'prompt: "Say hello",']],
];

describe('the quickstart snippets', () => {
  it('names the five ways and gives each its languages', () => {
    expect(HOWS.map((h) => [h.value, h.title])).toEqual([
      ['curl', 'curl'], ['openai', 'OpenAI SDK'], ['anthropic', 'Anthropic SDK'], ['langchain', 'LangChain'], ['vercel', 'Vercel AI SDK'],
    ]);
    // Every way has an icon of its own, never one for the four libraries: the shell's, the OpenAI SDK's as the
    // Agents list draws that client, then one each.
    expect(HOWS.map((h) => h.icon)).toEqual(['terminal', clientIcon('openai-sdk'), 'code', 'link', 'globe']);
    expect(new Set(HOWS.map((h) => h.icon)).size).toBe(HOWS.length);
    expect(ALL.map((how) => snippetTabs(how, {}).map((t) => t.label))).toEqual([['curl'], ['Python', 'TypeScript'], ['Python', 'TypeScript'], ['Python'], ['TypeScript']]);
  });

  it.each(HOLDS)('%s, %s', (how, label, lines) => {
    const tab = snippetTabs(how, {}).find((t) => t.label === label)!;
    for (const line of lines) expect(tab.code, line).toContain(line);
  });

  it('sends one chat call on a route bobr has, with every slot, and names no operation unless the target has one', () => {
    for (const t of every()) {
      for (const slot of ['{{origin}}', '{{key}}', '{{model}}']) expect(t.code, `${t.at} ${slot}`).toContain(slot);
      expect(t.code, t.at).toContain('Say hello');
      expect(t.code, t.at).not.toMatch(/responses|X-Bobr-Operation|\{\{operation\}\}/);
    }
    for (const t of every({ operation: 'support.reply', model: 'large-1' })) expect(t.code, t.at).toMatch(/X-Bobr-Operation"?: "?\{\{operation\}\}/);
  });

  it('reads the key from the environment when none was made here', () => {
    for (const t of every({}, { envKey: true })) {
      expect(t.code, t.at).not.toContain('{{key}}');
      if (t.label === 'curl') expect(t.code).toContain('-H "Authorization: Bearer $BOBR_KEY" \\');
      if (t.label === 'Python') expect(t.code.startsWith('import os\n\n') && t.code.includes('os.environ["BOBR_KEY"]'), t.at).toBe(true);
      if (t.label === 'TypeScript') expect(t.code, t.at).toContain('process.env.BOBR_KEY');
    }
    for (const t of every()) expect(t.code, t.at).not.toMatch(/import os|process\.env|\$BOBR_KEY/);
  });

  it('fills in to a call a shell can run', () => {
    const target = { operation: 'support.reply', model: 'large-1' };
    const values = snippetValues(target, 'http://127.0.0.1:8080', 'bobr_demo_key_shown_once');
    expect(fillSnippet(snippetTabs('curl', target)[0].code, values)).toBe([
      'curl http://127.0.0.1:8080/v1/chat/completions \\',
      '  -H "Authorization: Bearer bobr_demo_key_shown_once" \\',
      '  -H "Content-Type: application/json" \\',
      '  -H "X-Bobr-Operation: support.reply" \\',
      "  -d '{",
      '    "model": "large-1",',
      '    "messages": [{',
      '      "role": "user",',
      '      "content": "Say hello"',
      '    }]',
      "  }'",
    ].join('\n'));
  });

  it('gives the values the slots take: no key without one, and a stand-in model when the project has none', () => {
    expect(snippetValues({ operation: 'support.reply', model: 'large-1' }, 'http://127.0.0.1:8080', 'k'))
      .toEqual({ origin: 'http://127.0.0.1:8080', model: 'large-1', operation: 'support.reply', key: 'k' });
    expect(snippetValues({}, 'http://127.0.0.1:8080')).toEqual({ origin: 'http://127.0.0.1:8080', model: 'your-model' });
  });

  it('targets the first chat operation and its model, else the first chat model', () => {
    const operations = [
      obj('operation', 'docs.embed', { group: 'docs', type: 'embedding', settings: { model: 'embed-1' } }),
      obj('operation', 'old.chat', { group: 'docs', type: 'chat', settings: { model: 'small-1' } }, true),
      obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1' } }),
      obj('operation', 'support.triage', { group: 'support', type: 'chat', settings: { model: 'small-1' } }),
    ];
    const models = [obj('model', 'embed-1', { types: ['embedding'] }), obj('model', 'gone-1', { types: ['chat'] }, true), obj('model', 'small-1', { types: ['chat'] })];
    expect(targetOf(operations, models)).toEqual({ operation: 'support.reply', model: 'large-1' });
    // An operation that sets no model of its own: the request names the first chat model.
    expect(targetOf([obj('operation', 'support.draft', { group: 'support', type: 'chat' })], models)).toEqual({ operation: 'support.draft', model: 'small-1' });
    expect(targetOf([operations[0]], models)).toEqual({ model: 'small-1' });
    expect(targetOf([], [models[0]])).toEqual({});
    expect(targetOf(undefined, undefined)).toEqual({});
  });
});

describe('howOf', () => {
  it('reads a way from the address, and none from anything else', () => {
    expect(HOWS.map((h) => howOf(h.value))).toEqual(HOWS.map((h) => h.value));
    // A name of every object is no way, and neither is an empty or a missing one.
    expect([howOf('constructor'), howOf('CURL'), howOf(''), howOf(null), howOf(undefined)]).toEqual(Array(5).fill(undefined));
  });
});
