// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The template language of prompts, scanned the same way as the server's core.ScanTemplate:
//
//   - "{{ name }}" is a variable: A-Z, a-z, 0-9 and _, with optional spaces (U+0020 only) inside the braces.
//   - "{{> prompt/name}}", "{{> prompt/name@label}}" and "{{> prompt/name@v3}}" include another prompt.
//   - Anything else, an unclosed "{{" included, is plain text.
//
// Every character that means something here is ASCII, so scanning UTF-16 code units finds the same
// tokens as the server's scan of UTF-8 bytes.
import type { PromptSpec, PromptVariable } from './types';

export type Token =
  | { kind: 'text'; text: string }
  | { kind: 'variable'; text: string; name: string }
  | { kind: 'include'; text: string; name: string; label?: string; version?: number };
type Include = Extract<Token, { kind: 'include' }>;

const VARIABLE = /[A-Za-z0-9_]/;
const PROMPT_NAME = /[a-z0-9._/-]/;
const LABEL = /[a-z0-9_-]/;
const SEGMENT = /^[a-z0-9][a-z0-9._-]{0,127}$/;
const MAX_VERSION = 9223372036854775807n; // the server reads a version as an int64

function run(s: string, j: number, chars: RegExp): number {
  while (j < s.length && chars.test(s[j])) j++;
  return j;
}

function spaces(s: string, j: number): number {
  while (s[j] === ' ') j++;
  return j;
}

const closes = (s: string, j: number) => s[j] === '}' && s[j + 1] === '}';

// validPromptName: 1 to 256 characters, no "..", segments a server object name each.
function validPromptName(name: string): boolean {
  return name.length > 0 && name.length <= 256 && !name.includes('..') && name.split('/').every((seg) => SEGMENT.test(seg));
}

// validLabel: 1 to 64 characters of a-z, 0-9, _ and -, not "latest" and not "v" and only digits.
export function validLabel(s: string): boolean {
  return /^[a-z0-9_-]{1,64}$/.test(s) && s !== 'latest' && !/^v[0-9]+$/.test(s);
}

// version reads "v" and a whole number from 1 with no leading zero.
function version(s: string): number | undefined {
  if (!/^v[1-9][0-9]*$/.test(s) || BigInt(s.slice(1)) > MAX_VERSION) return undefined;
  return Number(s.slice(1));
}

// variableAt reads "{{", spaces, a name, spaces and "}}" at s[i:]: the token and the index after it.
function variableAt(s: string, i: number): [Token, number] | undefined {
  const start = spaces(s, i + 2);
  const end = run(s, start, VARIABLE);
  if (end === start) return undefined;
  const j = spaces(s, end);
  if (!closes(s, j)) return undefined;
  return [{ kind: 'variable', text: s.slice(i, j + 2), name: s.slice(start, end) }, j + 2];
}

// includeAt reads "{{", spaces, ">", spaces, a prompt name with an optional "@label" or "@v<N>",
// spaces and "}}" at s[i:].
function includeAt(s: string, i: number): [Token, number] | undefined {
  let j = spaces(s, i + 2);
  if (s[j] !== '>') return undefined;
  const start = spaces(s, j + 1);
  j = run(s, start, PROMPT_NAME);
  const tok: Include = { kind: 'include', text: '', name: s.slice(start, j) };
  if (!validPromptName(tok.name)) return undefined;
  if (s[j] === '@') {
    const at = j + 1;
    j = run(s, at, LABEL);
    const after = s.slice(at, j);
    const v = version(after);
    if (v !== undefined) tok.version = v;
    else if (validLabel(after) || after === 'latest') tok.label = after;
    else return undefined;
  }
  j = spaces(s, j);
  if (!closes(s, j)) return undefined;
  tok.text = s.slice(i, j + 2);
  return [tok, j + 2];
}

// scanTemplate scans s once, left to right. Joining every token's text gives s back; consecutive
// plain text is one token.
export function scanTemplate(s: string): Token[] {
  const out: Token[] = [];
  let text = 0; // where the pending plain text starts
  let i = 0;
  while (i < s.length) {
    if (s[i] !== '{' || s[i + 1] !== '{') {
      i++;
      continue;
    }
    const found = variableAt(s, i) ?? includeAt(s, i);
    if (!found) {
      i++;
      continue;
    }
    if (text < i) out.push({ kind: 'text', text: s.slice(text, i) });
    out.push(found[0]);
    i = text = found[1];
  }
  if (text < s.length) out.push({ kind: 'text', text: s.slice(text) });
  return out;
}

// templates are a spec's templates: the text of a text prompt, else every message's content.
function templates(spec: PromptSpec): string[] {
  return [spec.text ?? '', ...(spec.messages ?? []).map((m) => m.content ?? '')];
}

// usedVariables are the names of the variables the templates use, in order of first use, each once.
export function usedVariables(spec: PromptSpec): string[] {
  const names = new Set<string>();
  for (const t of templates(spec)) {
    for (const tok of scanTemplate(t)) if (tok.kind === 'variable') names.add(tok.name);
  }
  return [...names];
}

// usedIncludes are the include tokens of the templates, in order, each once.
export function usedIncludes(spec: PromptSpec): Include[] {
  const seen = new Map<string, Include>();
  for (const t of templates(spec)) {
    for (const tok of scanTemplate(t)) {
      if (tok.kind !== 'include') continue;
      const key = `${tok.name}@${tok.label ?? ''}@${tok.version ?? ''}`;
      if (!seen.has(key)) seen.set(key, tok);
    }
  }
  return [...seen.values()];
}

// declaredOrInferred are a prompt's variables: its variables list when it has one, else every
// variable its templates use, each required.
export function declaredOrInferred(spec: PromptSpec): PromptVariable[] {
  if (spec.variables?.length) return spec.variables;
  return usedVariables(spec).map((name) => ({ name, required: true }));
}

// needWord is whether a call has to give a variable, in the one word every screen that lists variables says: the
// prompt's page, the editor's switch and the Variables list. A variable is required unless it says it is not.
export const needWord = (v: Pick<PromptVariable, 'required'>): 'Required' | 'Optional' => (v.required === false ? 'Optional' : 'Required');

// render fills each variable of template with its value, for tests and previews. It applies no
// default; a variable with no value stays as written. A value is never scanned again.
export function render(template: string, values: Record<string, string>): string {
  return scanTemplate(template)
    .map((t) => (t.kind === 'variable' && Object.hasOwn(values, t.name) ? values[t.name] : t.text))
    .join('');
}
