// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Reading a call's captured text. Each string is the JSON of bobr's canonical request (system
// parts, then messages with content parts, tool calls and tool call ids) or response (content parts
// and tool calls). Anything else is shown as it is, cut at LIMIT characters, so the viewer never
// breaks on a shape it does not know.

import { lookup } from '../../lib/lookup';

export interface Turn {
  role: string; // "System", "User", "Assistant", "Tool"
  kind: 'text' | 'thinking' | 'tool_call' | 'tool_result';
  text: string; // a tool call's arguments as JSON text
  name?: string; // a tool call's name
}
export type Parsed = { turns: Turn[] } | { raw: string; cut: boolean };

export const LIMIT = 20000;

const ROLES: Record<string, string> = { system: 'System', user: 'User', assistant: 'Assistant', tool: 'Tool' };

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);

function json(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

// plain is text as it is, cut at LIMIT characters without splitting a character in two.
function plain(text: string): Parsed {
  if (text.length <= LIMIT) return { raw: text, cut: false };
  const end = /[\uD800-\uDBFF]/.test(text[LIMIT - 1]) ? LIMIT - 1 : LIMIT;
  return { raw: text.slice(0, end), cut: true };
}

function roleName(role: string): string {
  return lookup(ROLES, role) ?? (role ? role[0].toUpperCase() + role.slice(1) : 'Unknown');
}

const asText = (v: unknown): string => (v === undefined ? '' : typeof v === 'string' ? v : JSON.stringify(v));

// partTurns is a turn per content part, or undefined when parts is not a list of parts.
function partTurns(role: string, parts: unknown): Turn[] | undefined {
  if (parts === undefined || parts === null) return [];
  if (!Array.isArray(parts)) return undefined;
  const out: Turn[] = [];
  for (const p of parts) {
    if (!isObj(p) || typeof p.type !== 'string') return undefined;
    const text = typeof p.text === 'string' ? p.text : '';
    switch (p.type) {
      case 'text':
        out.push({ role, kind: 'text', text });
        break;
      case 'image':
        out.push({ role, kind: 'text', text: '[image]' });
        break;
      case 'thinking':
        if (text) out.push({ role, kind: 'thinking', text });
        break;
      case 'tool_result':
        out.push({ role, kind: 'tool_result', text: text || asText(p.raw) });
        break;
      default:
        out.push({ role, kind: 'text', text: `[${p.type}]` });
    }
  }
  return out;
}

// callTurns is a turn per tool call, or undefined when calls is not a list of tool calls.
function callTurns(role: string, calls: unknown): Turn[] | undefined {
  if (calls === undefined || calls === null) return [];
  if (!Array.isArray(calls)) return undefined;
  const out: Turn[] = [];
  for (const c of calls) {
    if (!isObj(c) || typeof c.name !== 'string') return undefined;
    out.push({ role, kind: 'tool_call', name: c.name, text: asText(c.arguments) });
  }
  return out;
}

export function parseRequest(text: string): Parsed {
  const v = json(text);
  if (!isObj(v) || !Array.isArray(v.messages)) return plain(text);
  const turns = partTurns('System', v.system);
  if (!turns) return plain(text);
  for (const m of v.messages) {
    if (!isObj(m) || typeof m.role !== 'string') return plain(text);
    const role = roleName(m.role);
    const parts = partTurns(role, m.content);
    const calls = callTurns(role, m.tool_calls);
    if (!parts || !calls) return plain(text);
    turns.push(...parts, ...calls);
  }
  return { turns };
}

export function parseResponse(text: string): Parsed {
  const v = json(text);
  if (!isObj(v) || 'messages' in v || !(Array.isArray(v.content) || Array.isArray(v.tool_calls) || typeof v.finish_reason === 'string')) {
    return plain(text);
  }
  const parts = partTurns('Assistant', v.content);
  const calls = callTurns('Assistant', v.tool_calls);
  if (!parts || !calls) return plain(text);
  return { turns: [...parts, ...calls] };
}
