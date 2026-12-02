// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented skills for `pnpm demo`. The keys the screen makes go to the Keys screen's fixture store, so a key
// made here is listed there.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { DEMO_KEY, keyFixtures } from '../keys/fixtures';

export { DEMO_KEY };

type SkillList = components['schemas']['SkillList'];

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

const skills: FixtureRoute = { method: 'GET', path: '/admin/v1/skills', reply: () => ({ body: SKILLS }) };

// agentFixtures answers the skills, and the keys from a new key store: each call starts with the seeded keys only.
export function agentFixtures(): FixtureRoute[] {
  return [skills, ...keyFixtures()];
}

// The demo's key routes are the Keys screen's, one store for both screens.
export const fixtures: FixtureRoute[] = [skills];
