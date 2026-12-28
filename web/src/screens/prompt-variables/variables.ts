// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Prompt variables in words, and as CSV.
import { csvText } from '../../lib/download';
import { count } from '../../lib/format';
import { href } from '../../shell/route';
import { needWord } from '../prompts/shared/template';
import type { PromptVariableIn, PromptVariableUse } from '../prompts/shared/types';

export type { PromptVariableList, PromptVariableUse } from '../prompts/shared/types';

// many is n of a noun, plural unless n is 1: "1 prompt", "7 variables".
export const many = (n: number, noun: string) => `${count(n)} ${noun}${n === 1 ? '' : 's'}`;

// promptText and promptHref name one version of a prompt and link to it: "support/reply-system v3".
export const promptText = (p: { prompt: string; version: number }) => `${p.prompt} v${p.version}`;
export const promptHref = (p: { prompt: string; version: number }) => `${href('prompts', p.prompt)}?version=${p.version}`;

// optionalWords says how many of the prompts that use v leave it optional, inside a sentence (the peek's line under
// the name): "optional" when every one does, "optional in 2 of 3" when some do, and nothing when every one requires it.
export function optionalWords(v: PromptVariableUse): string | undefined {
  const n = v.prompts.length - requiredIn(v);
  if (n === 0) return undefined;
  return n === v.prompts.length ? 'optional' : `optional in ${count(n)} of ${count(v.prompts.length)}`;
}

// needWords is the list's Required cell: the word the prompt's page and the editor say of a variable (needWord)
// when every prompt that uses v agrees, else in how many of them it is optional: "Optional in 2 of 3".
export function needWords(v: PromptVariableUse): string {
  const n = v.prompts.length - requiredIn(v);
  if (n === 0 || n === v.prompts.length) return needWord({ required: n === 0 });
  return `${needWord({ required: false })} in ${count(n)} of ${count(v.prompts.length)}`;
}

// requiredIn is how many of the prompts that use v require it.
export const requiredIn = (v: PromptVariableUse) => v.prompts.filter((p) => p.required).length;

// defaultOf is v's default when the prompts that give one agree, else differs: each default with its prompt.
export function defaultOf(v: PromptVariableUse): { text?: string; differs?: string } {
  const given = v.prompts.filter((p): p is PromptVariableIn & { default: string } => p.default !== undefined && p.default !== '');
  const distinct = [...new Set(given.map((p) => p.default))];
  if (distinct.length === 0) return {};
  if (distinct.length === 1) return { text: distinct[0] };
  return { differs: given.map((p) => `${p.default} in ${promptText(p)}`).join('; ') };
}

// descriptionOf is v's distinct non-empty descriptions, joined by "; ".
export function descriptionOf(v: PromptVariableUse): string {
  return [...new Set(v.prompts.map((p) => p.description ?? '').filter((d) => d !== ''))].join('; ');
}

// variablesCsv is one line per variable and prompt, after a header line.
export function variablesCsv(vars: PromptVariableUse[]): string {
  const rows = [['variable', 'prompt', 'version', 'required', 'default', 'description']];
  for (const v of vars) {
    for (const p of v.prompts) rows.push([v.name, p.prompt, String(p.version), p.required ? 'yes' : 'no', p.default ?? '', p.description ?? '']);
  }
  return csvText(rows);
}
