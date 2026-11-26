// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The playground's state and the body of its one request. schema.ts is generated from
// api/openapi.yaml, so a change to the route's shape fails the typecheck here.
import type { components, paths } from '../../api/schema';
import { declaredOrInferred } from '../prompts/shared/template';
import type { PromptSpec, PromptVariable } from '../prompts/shared/types';

type Run = paths['/admin/v1/playground/runs']['post'];
export type RunRequest = Run['requestBody']['content']['application/json'];
export type RunResult = Run['responses'][200]['content']['application/json'];
export type ColumnResult = RunResult['columns'][number];
export type ThinkingLevel = components['schemas']['ThinkingLevel'];
export type Role = 'system' | 'user' | 'assistant';

// A column as the screen holds it.
export interface ColumnState {
  source: 'version' | 'label' | 'draft' | 'none'; // none: the operation's own prompt, or no prompt
  prompt: string; // the prompt's name; "" for none
  version?: number;
  label?: string;
  draft?: PromptSpec; // source draft: the edited spec
  baseVersion?: number; // source draft: the version it started from, for SaveVersion
  operation: string; // "" for none
  model: string; // "" for the operation's
  thinking: ThinkingLevel | ''; // "" for the operation's
  maxTokens?: number;
  temperature?: number;
  // No variant on purpose: the body never sends `variant`, so the operation's own split picks one,
  // and Result names the one the answer reports.
}

export interface MessageRow { role: Role; text: string }

// columnBody is one column of the run: only what the column sets.
function columnBody(c: ColumnState): RunRequest['columns'][number] {
  const out: RunRequest['columns'][number] = {};
  if (c.operation) out.operation = c.operation;
  if (c.model) out.model = c.model;
  if (c.source === 'version' && c.prompt) out.prompt = { name: c.prompt, version: c.version };
  if (c.source === 'label' && c.prompt) out.prompt = { name: c.prompt, label: c.label };
  if (c.source === 'draft' && c.prompt) {
    out.prompt = { name: c.prompt };
    out.draft = c.draft;
  }
  if (c.thinking) out.thinking = c.thinking;
  if (c.maxTokens !== undefined) out.max_tokens = c.maxTokens;
  if (c.temperature !== undefined) out.temperature = c.temperature;
  return out;
}

// runBody builds the playground run's body: one column per state, values as given, the messages
// with empty ones left out.
export function runBody(columns: ColumnState[], values: Record<string, string>, messages: MessageRow[]): RunRequest {
  return {
    variables: Object.fromEntries(Object.entries(values).filter(([, v]) => v !== '')),
    messages: messages.filter((m) => m.text !== '').map((m) => ({ role: m.role, content: [{ type: 'text', text: m.text }] })),
    columns: columns.map(columnBody),
  };
}

// variablesOf is the union of every column's variables, in column order, each name once (the first
// wins).
export function variablesOf(specs: (PromptSpec | undefined)[]): PromptVariable[] {
  const seen = new Map<string, PromptVariable>();
  for (const spec of specs) {
    if (!spec) continue;
    for (const v of declaredOrInferred(spec)) if (!seen.has(v.name)) seen.set(v.name, v);
  }
  return [...seen.values()];
}

// variablesFromCapture reads the variables of a captured request, or null when it holds none: the
// text is not JSON, its top-level variables is not an object or is empty, or a value is not a
// string, number or boolean.
export function variablesFromCapture(request: string): Record<string, string> | null {
  let parsed: unknown;
  try {
    parsed = JSON.parse(request);
  } catch {
    return null;
  }
  if (!isObject(parsed) || !isObject(parsed.variables)) return null;
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(parsed.variables)) {
    if (typeof v !== 'string' && typeof v !== 'number' && typeof v !== 'boolean') return null;
    out[k] = String(v);
  }
  return Object.keys(out).length ? out : null;
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}
