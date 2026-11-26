// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented answers for `pnpm demo`: the list of the experiments in the page fixtures, one per state the list
// colors differently, each row built as the server builds it from the same experiment and reports.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { experiments } from './fixtures.page';

type S = components['schemas'];

// summary is one experiment's row as listExperiments writes it (internal/api/ab_history.go): the spec as stored,
// the current phase, and the phase, time, split check, verdict and primary metric of the newest stored report.
function summary({ detail, reports }: (typeof experiments)[string]): S['ExperimentSummary'] {
  const out: S['ExperimentSummary'] = { name: detail.name, version: detail.version, spec: detail.spec };
  const phase = detail.phases.at(-1);
  if (phase) out.phase = phase;
  const newest = reports.at(-1);
  if (newest) {
    out.report_phase = newest.phase;
    out.computed_at = newest.computed_at;
    out.split = newest.split_check.status;
    out.verdict = newest.verdict;
    out.primary = newest.metrics.find((m) => m.metric === detail.spec.primary.metric);
  }
  return out;
}

const EXPERIMENTS: S['ExperimentSummary'][] = Object.values(experiments).map(summary);

export const listFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: '/admin/v1/experiments',
    reply: (req) => {
      const operation = req.query.get('operation');
      const state = req.query.get('state');
      const experiments = EXPERIMENTS.filter(
        (e) => (!operation || e.spec.operation === operation) && (!state || (e.spec.state ?? 'draft') === state),
      );
      return { body: { experiments } satisfies S['ExperimentList'] };
    },
  },
];
