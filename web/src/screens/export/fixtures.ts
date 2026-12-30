// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// GET /admin/v1/export for `pnpm demo`, read from the demo's fixtures (the registry's, and the prompts',
// rubrics', judges', suites' and budgets') so the counts and the file match the demo's other pages. Only
// fixtures mode imports this file; the production bundle leaves it out.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, ExportDocument, ObjectKind } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { storedBudgets } from '../budgets/fixtures';
import { suiteObjects } from '../evals/fixtures.data';
import { judgeObjects, rubricObjects } from '../judges/fixtures.data';
import { quotaBudgets } from '../keys/quotaFixtures';
import { promptDocuments } from '../prompts/fixtures';
import { fixtures as registry } from '../registry/fixtures';
import { KIND_WORDS } from './Export';

// list is the registry fixture's GET /admin/v1/objects/<kind>.
const list = registry.find((r) => r.method === 'GET' && r.path instanceof RegExp && '/admin/v1/objects/model'.match(r.path) !== null)!;

// OTHERS are the kinds the registry fixture does not hold, from the fixtures of the pages that show them, read at
// each request so a demo edit shows.
const OTHERS: Partial<Record<ObjectKind, () => { name: string; spec: unknown }[]>> = {
  prompt: () => promptDocuments().prompts,
  prompt_labels: () => promptDocuments().labels,
  rubric: () => rubricObjects,
  judge: () => judgeObjects,
  suite: () => suiteObjects,
  // Every budget the Budgets tab lists: the ones an admin wrote and the quotas, which the server stores as budgets
  // named quota.<field>.<name> and exports with the rest.
  budget: () => [...Object.entries(storedBudgets()).map(([name, b]) => ({ name, spec: b.spec })), ...quotaBudgets().map((q) => ({ name: q.name, spec: q.spec }))],
};

const byName = (a: { name: string }, b: { name: string }) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

// exportDocuments are the demo's objects as the server exports them: by kind in its order, then by name. The
// registry fixture holds most kinds; OTHERS the rest.
export async function exportDocuments(req: ApiRequest): Promise<ExportDocument[]> {
  const docs: ExportDocument[] = [];
  for (const kind of Object.keys(KIND_WORDS) as ObjectKind[]) {
    const other = OTHERS[kind];
    if (other) {
      for (const o of [...other()].sort(byName)) docs.push({ kind, name: o.name, spec: o.spec as ExportDocument['spec'] });
      continue;
    }
    const path = `/admin/v1/objects/${kind}`;
    const m = path.match(list.path as RegExp);
    if (!m) continue; // a kind the fixture's route does not answer
    const out = await list.reply({ ...req, path }, m);
    for (const o of (out.body ?? []) as ApiObject[]) docs.push({ kind, name: o.name, spec: o.spec });
  }
  return docs;
}

// A string YAML could read as something else (a number, true, null, a date) or that holds a character
// with a meaning there is written quoted, as JSON writes it, which YAML reads the same.
const PLAIN = /^[A-Za-z_/][A-Za-z0-9_ ./@:+-]*$/;
const RESERVED = /^(true|false|yes|no|on|off|null|y|n)$/i;

function scalar(v: unknown): string {
  if (v === null || v === undefined) return 'null';
  if (typeof v !== 'string') return String(v);
  return PLAIN.test(v) && !RESERVED.test(v) && !/: |:$| $/.test(v) ? v : JSON.stringify(v);
}

const isMap = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);

// yamlOf writes value as what follows its "key:": " value" on the same line, or its lines under it, each
// indent spaces in. Maps are key: value lines with their keys sorted, as the server writes them; lists are
// "- " lines.
export function yamlOf(value: unknown, indent: number): string {
  const pad = ' '.repeat(indent);
  if (Array.isArray(value)) {
    if (!value.length) return ' []\n';
    return '\n' + value.map((x) => {
      const body = yamlOf(x, indent + 2);
      // A map's first key goes on the dash's line.
      return isMap(x) && body.startsWith('\n') ? `${pad}- ${body.slice(indent + 3)}` : `${pad}-${body}`;
    }).join('');
  }
  if (isMap(value)) {
    const keys = Object.keys(value).sort();
    if (!keys.length) return ' {}\n';
    return '\n' + keys.map((k) => `${pad}${scalar(k)}:${yamlOf(value[k], indent + 2)}`).join('');
  }
  return ` ${scalar(value)}\n`;
}

// registryYAML writes documents as the YAML stream bobr export writes: kind, name and spec each, "---" between them.
export function registryYAML(docs: ExportDocument[]): string {
  return docs.map((d) => `kind: ${d.kind}\nname: ${scalar(d.name)}\nspec:${yamlOf(d.spec, 2)}`).join('---\n');
}

export const fixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/export',
    reply: async (req) => {
      const docs = await exportDocuments(req);
      return (req.headers['Accept'] ?? '').includes('application/json') ? { body: docs } : { text: registryYAML(docs) };
    },
  },
];
