// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a draft does wrong, as the editor shows it while you type. The server refuses an undeclared
// variable on save; the rest only warns.
import { usedIncludes, usedVariables } from '../prompts/shared/template';
import type { PromptSpec, PromptSummary } from '../prompts/shared/types';

export type Warning = { kind: 'undeclared' | 'unused' | 'include'; text: string };
type Includable = Pick<PromptSummary, 'name' | 'newest_version' | 'labels'>;

// warningsFor lists what the draft does wrong against the prompts it can include.
export function warningsFor(spec: PromptSpec, summaries: Includable[]): Warning[] {
  const out: Warning[] = [];
  const used = usedVariables(spec);
  // An empty variables list is no list: the server then reads every variable as required.
  if (spec.variables?.length) {
    const declared = new Set(spec.variables.map((v) => v.name));
    for (const name of used) if (!declared.has(name)) out.push({ kind: 'undeclared', text: `{{${name}}} is used but not declared` });
    for (const name of declared) if (!used.includes(name)) out.push({ kind: 'unused', text: `${name} is declared but not used` });
  }
  const byName = new Map(summaries.map((s) => [s.name, s]));
  for (const inc of usedIncludes(spec)) {
    const s = byName.get(inc.name);
    if (!s) out.push({ kind: 'include', text: `${inc.text}: prompt ${inc.name} does not exist` });
    else if (inc.version !== undefined) {
      if (inc.version > s.newest_version) out.push({ kind: 'include', text: `${inc.text}: ${inc.name} has no version ${inc.version}` });
    } else {
      const label = inc.label || 'production';
      // hasOwn, not "in": a label such as constructor is not a property every object inherits.
      if (label !== 'latest' && !Object.hasOwn(s.labels, label)) out.push({ kind: 'include', text: `${inc.text}: ${inc.name} has no label ${label}` });
    }
  }
  return out;
}
