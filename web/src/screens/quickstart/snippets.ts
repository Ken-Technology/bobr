// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The quickstart's snippets: one chat call, "Say hello", five ways. Each is text for ui/Snippet, which fills the
// {{name}} slots and marks them: the server's address, the key made in the sheet, a model the project has and,
// when the project has a chat operation, that operation's name. They use only routes bobr has: the OpenAI ones
// call chat completions (there is no /v1/responses, so the Vercel one says .chat), the Anthropic ones /v1/messages.
import type { ApiObject } from '../../api/types';
import type { IconName } from '../../ui/Icon';
import type { SnippetLang } from '../../ui/Snippet';
import { clientIcon } from '../agents/clients';

export type How = 'curl' | 'openai' | 'anthropic' | 'langchain' | 'vercel';

// HOWS are the ways to call, in the order the sheet offers them: a shell, then the four libraries. Each has an icon
// of its own, from the kit's set, so a pill is told from its neighbours before its words are read: the OpenAI SDK
// has the one the Agents list gives that client (agents/clients), LangChain a chain's link, the Vercel AI SDK the
// web's globe. The kit has no vendor marks.
export const HOWS: { value: How; title: string; icon: IconName }[] = [
  { value: 'curl', title: 'curl', icon: 'terminal' },
  { value: 'openai', title: 'OpenAI SDK', icon: clientIcon('openai-sdk') },
  { value: 'anthropic', title: 'Anthropic SDK', icon: 'code' },
  { value: 'langchain', title: 'LangChain', icon: 'link' },
  { value: 'vercel', title: 'Vercel AI SDK', icon: 'globe' },
];

// howOf reads a way from the address (?with=openai): the way it names, or none for anything else, so an address
// someone edited still opens the sheet on its first way.
export function howOf(value: string | null | undefined): How | undefined {
  return HOWS.find((h) => h.value === value)?.value;
}

// Target is what the snippet calls: the operation it names in X-Bobr-Operation, and the model in its body.
export interface Target { operation?: string; model?: string }

// lang is the language the code is written in: ui/Snippet writes each value for it.
type Tab = { value: string; label: string; code: string; filename?: string; lang: SnippetLang };
type Spec = { type?: string; types?: string[]; settings?: { model?: string } };

const specOf = (o: ApiObject) => o.spec as unknown as Spec;

// targetOf picks the target from the project's operations and models, each in the order the server lists them:
// the first live chat operation, and the model it sets, else the first live model that serves chat. A chat call
// to an operation of another type is refused, so only a chat operation is named.
export function targetOf(operations: ApiObject[] = [], models: ApiObject[] = []): Target {
  const op = operations.find((o) => !o.deleted && specOf(o).type === 'chat');
  const model = (op && specOf(op).settings?.model) || models.find((m) => !m.deleted && specOf(m).types?.includes('chat'))?.name;
  return { ...(op ? { operation: op.name } : {}), ...(model ? { model } : {}) };
}

// NO_MODEL stands in the model's slot while the project has no chat model.
export const NO_MODEL = 'your-model';

// snippetValues are the values of the slots: the key only when one was made here.
export function snippetValues(target: Target, origin: string, key?: string): Record<string, string> {
  return { origin, model: target.model ?? NO_MODEL, ...(target.operation ? { operation: target.operation } : {}), ...(key ? { key } : {}) };
}

const ENV_KEY = '$BOBR_KEY';
const text = (...lines: (string | false)[]): string => lines.filter((l): l is string => l !== false).join('\n');
// A Python snippet that reads the key from the environment imports os first.
const pyHead = (env: boolean): string[] => (env ? ['import os', ''] : []);
const pyKey = (env: boolean) => (env ? 'os.environ["BOBR_KEY"]' : '"{{key}}"');
const tsKey = (env: boolean) => (env ? 'process.env.BOBR_KEY' : '"{{key}}"');
const PY_OPERATION = '    default_headers={"X-Bobr-Operation": "{{operation}}"},';
const TS_OPERATION = '  defaultHeaders: { "X-Bobr-Operation": "{{operation}}" },';

function curl(op: boolean, env: boolean): string {
  return text(
    'curl {{origin}}/v1/chat/completions \\',
    `  -H "Authorization: Bearer ${env ? ENV_KEY : '{{key}}'}" \\`,
    '  -H "Content-Type: application/json" \\',
    op && '  -H "X-Bobr-Operation: {{operation}}" \\',
    "  -d '{",
    '    "model": "{{model}}",',
    '    "messages": [{',
    '      "role": "user",',
    '      "content": "Say hello"',
    '    }]',
    "  }'",
  );
}

function openaiPython(op: boolean, env: boolean): string {
  return text(
    ...pyHead(env),
    'from openai import OpenAI',
    '',
    'client = OpenAI(',
    '    base_url="{{origin}}/v1",',
    `    api_key=${pyKey(env)},`,
    op && PY_OPERATION,
    ')',
    'reply = client.chat.completions.create(',
    '    model="{{model}}",',
    '    messages=[{"role": "user", "content": "Say hello"}],',
    ')',
  );
}

function openaiTypeScript(op: boolean, env: boolean): string {
  return text(
    'import OpenAI from "openai";',
    '',
    'const client = new OpenAI({',
    '  baseURL: "{{origin}}/v1",',
    `  apiKey: ${tsKey(env)},`,
    op && TS_OPERATION,
    '});',
    'const reply = await client.chat.completions.create({',
    '  model: "{{model}}",',
    '  messages: [{ role: "user", content: "Say hello" }],',
    '});',
  );
}

// The Anthropic SDK adds /v1/messages itself, so its base URL has no /v1.
function anthropicPython(op: boolean, env: boolean): string {
  return text(
    ...pyHead(env),
    'from anthropic import Anthropic',
    '',
    'client = Anthropic(',
    '    base_url="{{origin}}",',
    `    api_key=${pyKey(env)},`,
    op && PY_OPERATION,
    ')',
    'reply = client.messages.create(',
    '    model="{{model}}",',
    '    max_tokens=256,',
    '    messages=[{"role": "user", "content": "Say hello"}],',
    ')',
  );
}

function anthropicTypeScript(op: boolean, env: boolean): string {
  return text(
    'import Anthropic from "@anthropic-ai/sdk";',
    '',
    'const client = new Anthropic({',
    '  baseURL: "{{origin}}",',
    `  apiKey: ${tsKey(env)},`,
    op && TS_OPERATION,
    '});',
    'const reply = await client.messages.create({',
    '  model: "{{model}}",',
    '  max_tokens: 256,',
    '  messages: [{ role: "user", content: "Say hello" }],',
    '});',
  );
}

function langchain(op: boolean, env: boolean): string {
  return text(
    ...pyHead(env),
    'from langchain_openai import ChatOpenAI',
    '',
    'llm = ChatOpenAI(',
    '    base_url="{{origin}}/v1",',
    `    api_key=${pyKey(env)},`,
    '    model="{{model}}",',
    op && PY_OPERATION,
    ')',
    'reply = llm.invoke("Say hello")',
  );
}

// bobr.chat(...) calls chat completions; bobr(...) alone would call a route bobr does not have.
function vercel(op: boolean, env: boolean): string {
  return text(
    'import { createOpenAI } from "@ai-sdk/openai";',
    'import { generateText } from "ai";',
    '',
    'const bobr = createOpenAI({',
    '  baseURL: "{{origin}}/v1",',
    `  apiKey: ${tsKey(env)},`,
    op && '  headers: { "X-Bobr-Operation": "{{operation}}" },',
    '});',
    'const { text } = await generateText({',
    '  model: bobr.chat("{{model}}"),',
    '  prompt: "Say hello",',
    '});',
  );
}

// snippetTabs is the code for one way to call, a tab per language, for ui/Snippet. Its slots are {{origin}},
// {{key}} and {{model}}, and {{operation}} when the target names an operation (target.model is the value of
// {{model}}, which snippetValues gives; the code itself does not differ by it). With opts.envKey the code reads
// the key from the environment, as $BOBR_KEY, and has no {{key}} slot: for a sheet that made no key. Each tab says
// its language, so whatever fills a slot is written as that language's text and never ends the string it stands in.
export function snippetTabs(how: How, target: Target, opts: { envKey?: boolean } = {}): Tab[] {
  const op = Boolean(target.operation);
  const env = Boolean(opts.envKey);
  const sh = (label: string, code: string): Tab => ({ value: 'sh', label, code, lang: 'sh' });
  const py = (code: string): Tab => ({ value: 'py', label: 'Python', code, lang: 'py' });
  const ts = (code: string): Tab => ({ value: 'ts', label: 'TypeScript', code, lang: 'ts' });
  switch (how) {
    case 'curl':
      return [sh('curl', curl(op, env))];
    case 'openai':
      return [py(openaiPython(op, env)), ts(openaiTypeScript(op, env))];
    case 'anthropic':
      return [py(anthropicPython(op, env)), ts(anthropicTypeScript(op, env))];
    case 'langchain':
      return [py(langchain(op, env))];
    case 'vercel':
      return [ts(vercel(op, env))];
  }
}
