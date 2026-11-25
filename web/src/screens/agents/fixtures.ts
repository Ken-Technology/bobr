// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented skills and a fake key maker for `pnpm demo`. The key has the server's format, "bobr_" and 40
// base62 characters, and is plainly not a real one.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { NAME } from '../registry/registry';

type SkillList = components['schemas']['SkillList'];
type CreateKeyResponse = components['schemas']['CreateKeyResponse'];
type Role4Key = components['schemas']['Role4Key'];

export const DEMO_KEY = 'bobr_DEMOdemoDEMOdemoDEMOdemoDEMOdemoDEMOdemo';

const SKILLS: SkillList = {
  skills: [
    {
      name: 'bobr-model-switch',
      description: 'Move one operation to another model with a reason, watch its next calls, and revert when they fail.',
      version: '0.0.0-demo',
      sha256: '1111111111111111111111111111111111111111111111111111111111111111',
    },
    {
      name: 'bobr-spend-review',
      description: 'Read a month of spend by group and operation, and name the operations that grew the most.',
      version: '0.0.0-demo',
      sha256: '2222222222222222222222222222222222222222222222222222222222222222',
    },
  ],
};

const ROLES: Role4Key[] = ['call', 'read', 'change', 'admin'];

function error(status: number, code: string, message: string) {
  return { status, body: { error: { code, message } } };
}

// agentFixtures answers the skills and key creation; each call starts with no key taken.
export function agentFixtures(): FixtureRoute[] {
  const taken = new Set<string>();
  return [
    { method: 'GET', path: '/admin/v1/skills', reply: () => ({ body: SKILLS }) },
    {
      method: 'POST',
      path: '/admin/v1/keys',
      reply: (req) => {
        const body = JSON.parse(req.body ?? '{}') as { name?: string; role?: Role4Key };
        const name = body.name ?? '';
        if (!req.headers['X-Bobr-Reason']) return error(400, 'invalid', 'a key write needs X-Bobr-Reason');
        if (!NAME.test(name)) return error(400, 'invalid', `invalid key name "${name}"`);
        if (!body.role || !ROLES.includes(body.role)) return error(400, 'invalid', 'role must be call, read, change or admin');
        if (taken.has(name)) return error(409, 'conflict', `key "${name}" already exists`);
        taken.add(name);
        const made: CreateKeyResponse = {
          key: DEMO_KEY,
          api_key: {
            id: `demo-key-${taken.size}`,
            project: 'demo',
            name,
            role: body.role,
            prefix: DEMO_KEY.slice(0, 12),
            created_at: new Date().toISOString(),
          },
        };
        return { status: 201, body: made };
      },
    },
  ];
}

export const fixtures: FixtureRoute[] = agentFixtures();
