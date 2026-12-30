// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented skills for `pnpm demo`. The keys the screen makes go to the Keys screen's fixture store, so a key made
// here is listed there.
//
// A caller's numbers are read from two routes: the spend report (the lists' spend and calls, an agent's chart of
// its days and of its operations) and the query (an agent's tiles, its failed attempts by vendor, the lists' error
// rates). Both add up the rows of the demo's ledger (src/fixtures/ledger.ts), so a caller's page, its line in a
// list and a chart opened from either show the same calls, dollars and errors, and this folder answers neither.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { fixtures as alerts } from '../alerts/fixtures';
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

// callerQuery is POST /admin/v1/query as the demo answers it, for a test that installs its own routes: the route
// that owns the query (the alerts', which answers an alert's chart and hands any other query to the analytics').
// It is not one of this folder's routes.
export const callerQuery: FixtureRoute = alerts.find((r) => r.method === 'POST' && r.path === '/admin/v1/query')!;

// agentFixtures answers the skills, and the keys from a new key store: each call starts with the seeded keys only.
export function agentFixtures(): FixtureRoute[] {
  return [skills, ...keyFixtures()];
}

// The demo's key routes are the Keys screen's, one store for both screens, and its query route the alerts'.
export const fixtures: FixtureRoute[] = [skills];
