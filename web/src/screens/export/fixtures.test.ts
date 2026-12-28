// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiRequest } from '../../api/client';
import { fixtureTransport } from '../../fixtures/transport';
import { budgetFixtures, storedBudgets } from '../budgets/fixtures';
import { suiteObjects } from '../evals/fixtures.data';
import { judgeObjects, rubricObjects } from '../judges/fixtures.data';
import { quotaFixtures } from '../keys/quotaFixtures';
import { fixtures as registry } from '../registry/fixtures';
import { kindCounts } from './Export';
import { fixtures, registryYAML, yamlOf } from './fixtures';

const get = (path: string, accept = 'application/json') => ({ method: 'GET', path, query: new URLSearchParams(), headers: { Accept: accept } }) satisfies ApiRequest;
const read = (accept: string) => fixtureTransport(fixtures)(get('/admin/v1/export', accept));

describe('the demo export', () => {
  it('answers the registry fixture objects as JSON, by kind in the server order', async () => {
    const res = await read('application/json');
    expect(res.status).toBe(200);
    const docs = JSON.parse(res.body) as { kind: string; name: string }[];
    expect([...new Set(docs.map((d) => d.kind))]).toEqual(
      ['settings', 'vendor', 'model', 'prompt', 'prompt_labels', 'group', 'operation', 'override', 'rubric', 'judge', 'suite', 'budget', 'rate_limit']);
    // Each kind holds what the registry pages list, by name.
    for (const kind of ['settings', 'vendor', 'model', 'group', 'operation', 'override', 'rate_limit']) {
      const listed = JSON.parse((await fixtureTransport(registry)(get(`/admin/v1/objects/${kind}`))).body) as { name: string }[];
      expect(docs.filter((d) => d.kind === kind).map((d) => d.name)).toEqual(listed.map((o) => o.name));
    }
  });

  it('holds the prompts, rubrics, judges, suites and budgets the other demo pages show, by name', async () => {
    const docs = JSON.parse((await read('application/json')).body) as { kind: string; name: string; spec: unknown }[];
    const names = (kind: string) => docs.filter((d) => d.kind === kind).map((d) => d.name);
    const sorted = (xs: string[]) => [...xs].sort();
    expect(names('prompt')).toEqual(['billing/invoice-note', 'onboarding/welcome', 'support/reply-system', 'support/tone', 'support/triage']);
    expect(names('prompt_labels')).toEqual(names('prompt'));
    expect(docs.find((d) => d.kind === 'prompt_labels' && d.name === 'support/reply-system')?.spec).toEqual({ labels: { production: 1, staging: 2 } });
    expect(docs.find((d) => d.kind === 'prompt' && d.name === 'support/tone')?.spec).toMatchObject({ type: 'text', text: 'Write in a calm, friendly tone. Keep it short.' });
    expect(names('rubric')).toEqual(sorted(rubricObjects.map((o) => o.name)));
    // The judges fixture is not in name order; the export is.
    expect(judgeObjects.map((o) => o.name)).not.toEqual(names('judge'));
    expect(names('judge')).toEqual(['helpful', 'helpful-pair', 'tone']);
    expect(names('suite')).toEqual(sorted(suiteObjects.map((o) => o.name)));
    expect(names('budget')).toEqual(sorted(Object.keys(storedBudgets())));
  });

  it('holds as many budgets as the Budgets tab counts: a quota is a budget, and is in the file', async () => {
    // The demo's routes: the quotas first, since the budgets and the export read the quotas the latest routes hold.
    const demo = fixtureTransport([...quotaFixtures(), ...budgetFixtures(), ...fixtures]);
    const listed = (JSON.parse((await demo(get('/admin/v1/budgets'))).body) as { budgets: { name: string }[] }).budgets.map((b) => b.name);
    const docs = JSON.parse((await demo(get('/admin/v1/export'))).body) as { kind: string; name: string }[];
    expect(listed.filter((n) => n.startsWith('quota.')).length).toBeGreaterThan(0);
    expect(docs.filter((d) => d.kind === 'budget').map((d) => d.name)).toEqual(listed);
    // The page's count of budgets is the count of these documents (kindCounts).
    expect(new Map(kindCounts(docs as never)).get('budget')).toBe(listed.length);
  });

  it('answers the same documents as a YAML stream otherwise', async () => {
    const res = await read('application/yaml');
    const docs = JSON.parse((await read('application/json')).body) as unknown[];
    expect(res.body.startsWith('kind: settings\nname: project\nspec:\n')).toBe(true);
    expect(res.body).toContain('---\nkind: vendor\nname: fake-a\nspec:\n  adapter: ');
    expect(res.body.split('---\n')).toHaveLength(docs.length);
  });
});

describe('yamlOf', () => {
  it('writes maps with sorted keys, lists as dashes, and quotes what YAML would read otherwise', () => {
    const doc = registryYAML([
      { kind: 'operation', name: 'support.reply', spec: {
        variants: [{ weight: 80, name: 'default' }, { name: 'low', settings: { thinking: 'low' } }],
        owners: ['ana@example.com'], picks: {}, tags: [], max_tokens: 1024, sensitive: true,
        note: 'a: b', on: 'yes', when: '2026-11-20', url: 'https://fake-a.example.com/v1',
      } as never },
      { kind: 'settings', name: 'project', spec: {} },
    ]);
    expect(doc).toBe(
      'kind: operation\nname: support.reply\nspec:\n' +
      '  max_tokens: 1024\n' +
      '  note: "a: b"\n' +
      '  "on": "yes"\n' +
      '  owners:\n    - ana@example.com\n' +
      '  picks: {}\n' +
      '  sensitive: true\n' +
      '  tags: []\n' +
      '  url: https://fake-a.example.com/v1\n' +
      '  variants:\n    - name: default\n      weight: 80\n    - name: low\n      settings:\n        thinking: low\n' +
      '  when: "2026-11-20"\n' +
      '---\nkind: settings\nname: project\nspec: {}\n',
    );
    expect(yamlOf([['a']], 0)).toBe('\n-\n  - a\n');
  });
});
