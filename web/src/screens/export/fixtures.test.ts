// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiRequest } from '../../api/client';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures as registry } from '../registry/fixtures';
import { fixtures, registryYAML, yamlOf } from './fixtures';

const get = (path: string, accept = 'application/json') => ({ method: 'GET', path, query: new URLSearchParams(), headers: { Accept: accept } }) satisfies ApiRequest;
const read = (accept: string) => fixtureTransport(fixtures)(get('/admin/v1/export', accept));

describe('the demo export', () => {
  it('answers the registry fixture objects as JSON, by kind in the server order', async () => {
    const res = await read('application/json');
    expect(res.status).toBe(200);
    const docs = JSON.parse(res.body) as { kind: string; name: string }[];
    expect([...new Set(docs.map((d) => d.kind))]).toEqual(['settings', 'vendor', 'model', 'group', 'operation', 'override', 'rate_limit']);
    // Each kind holds what the registry pages list, by name.
    for (const kind of ['settings', 'vendor', 'model', 'group', 'operation', 'override', 'rate_limit']) {
      const listed = JSON.parse((await fixtureTransport(registry)(get(`/admin/v1/objects/${kind}`))).body) as { name: string }[];
      expect(docs.filter((d) => d.kind === kind).map((d) => d.name)).toEqual(listed.map((o) => o.name));
    }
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
