// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The experiment screens' fixtures for `pnpm demo`, one file per app task. The form's routes come first: its list
// adds the drafts it created to the list's answer.
import type { FixtureRoute } from '../../fixtures/transport';
import { formFixtures } from './fixtures.form';
import { historyFixtures } from './fixtures.history';
import { listFixtures } from './fixtures.list';
import { pageFixtures } from './fixtures.page';

export const fixtures: FixtureRoute[] = [...formFixtures, ...listFixtures, ...pageFixtures, ...historyFixtures];
