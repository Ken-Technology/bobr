// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fixtures mode (`pnpm demo`): main.tsx imports this only when Vite runs with --mode fixtures, so
// the production build leaves it out. Each screen folder may add fixtures.ts exporting fixtures.
import { setTransport } from '../api/client';
import { baseFixtures } from './base';
import { thinkingFixtures } from './thinking';
import { type FixtureRoute, fixtureTransport } from './transport';

const modules = import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true });
const screenFixtures = Object.values(modules).flatMap((m) => m.fixtures ?? []);

setTransport(fixtureTransport([...screenFixtures, ...thinkingFixtures(), ...baseFixtures()]));
