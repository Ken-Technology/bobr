// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented datasets for `pnpm demo`: the example cases of support.reply and the labelled examples of
// the rubric helpful.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';

type Dataset = components['schemas']['Dataset'];

const datasets: Dataset[] = [
  {
    name: 'labels.helpful', kind: 'labels', rubric: 'helpful', description: 'Labelled replies of support.reply',
    created_at: '2026-11-02T09:00:00Z', cases: 34, dev: 15, holdout: 19,
  },
  {
    name: 'support-gold', kind: 'cases', operation: 'support.reply', description: 'Invented support questions',
    created_at: '2026-11-01T09:00:00Z', cases: 40, dev: 34, holdout: 6,
  },
];

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/eval/datasets', reply: () => ({ body: { datasets } }) },
];
