// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The experiment screens' fixtures for `pnpm demo`, one file per app task.
import type { FixtureRoute } from '../../fixtures/transport';
import { historyFixtures } from './fixtures.history';
import { listFixtures } from './fixtures.list';
import { pageFixtures } from './fixtures.page';

export const fixtures: FixtureRoute[] = [...listFixtures, ...pageFixtures, ...historyFixtures];
