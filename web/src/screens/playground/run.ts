// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The playground's state and the body of its one request. schema.ts is generated from
// api/openapi.yaml, so a change to the route's shape fails the typecheck here.
import type { components, paths } from '../../api/schema';
import { declaredOrInferred } from '../prompts/shared/template';
import type { PromptSpec, PromptVariable, ResolvedPrompt } from '../prompts/shared/types';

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
// with empty ones left out. A value that is "" is sent as it is: the gateway counts it as given, so
// the screen leaves out the ones that are to take their default.
export function runBody(columns: ColumnState[], values: Record<string, string>, messages: MessageRow[]): RunRequest {
  return {
    variables: { ...values },
    messages: messages.filter((m) => m.text !== '').map((m) => ({ role: m.role, content: [{ type: 'text', text: m.text }] })),
    columns: columns.map(columnBody),
  };
}

// A column's problem: the field that keeps it from running as shown, and what to do. target is no one field's: the
// column names nothing to call, and either its operation or its model would do.
export interface ColumnProblem { field: 'prompt' | 'version' | 'maxTokens' | 'target'; message: string }

// columnProblem is why a column cannot run as it shows, or undefined when it can. Sent as it is, a
// column with a source and no prompt would run the operation's own prompt, a version column with
// no version would run the production label, and a fractional number would fail the whole run. The server refuses the
// whole run too when a column names no operation and no model; that one is said last, after what a field says itself.
export function columnProblem(c: ColumnState): ColumnProblem | undefined {
  if (c.source !== 'none' && !c.prompt) return { field: 'prompt', message: 'Pick a prompt, or set the source to None' };
  if (c.source === 'version' && !(Number.isInteger(c.version) && c.version! > 0)) return { field: 'version', message: 'Set a version' };
  if (c.maxTokens !== undefined && !(Number.isInteger(c.maxTokens) && c.maxTokens > 0)) {
    return { field: 'maxTokens', message: 'Set a whole number above 0' };
  }
  if (!c.operation && !c.model) return { field: 'target', message: 'Pick an operation or a model first' };
  return undefined;
}

// columnVariables are the variables a column fills. A saved version's come from its template with
// the includes expanded, when the read resolved it, so an include's variables are there too; a
// draft's are its own.
export function columnVariables(c: ColumnState, spec?: PromptSpec, resolved?: ResolvedPrompt): PromptVariable[] {
  if (!spec) return [];
  if (c.source !== 'draft' && resolved) return resolved.variables ?? [];
  return declaredOrInferred(spec);
}

// variablesOf is the union of every column's variables, in column order, each name once (the first
// wins).
export function variablesOf(lists: PromptVariable[][]): PromptVariable[] {
  const seen = new Map<string, PromptVariable>();
  for (const list of lists) {
    for (const v of list) if (!seen.has(v.name)) seen.set(v.name, v);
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
