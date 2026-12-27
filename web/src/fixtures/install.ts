// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fixtures mode (`pnpm demo`): main.tsx imports this only when Vite runs with --mode fixtures, so
// the production build leaves it out. Each screen folder may add fixtures.ts exporting fixtures. The
// change-set and bulk rename routes come first: they write through the stores and the renames the
// screens' fixtures register. The secrets list comes last but one: no screen folder answers it. It also
// registers the kit page (web/src/kit/KitPage.tsx).
import { createElement } from 'react';
import { setTransport } from '../api/client';
import { KitPage } from '../kit/KitPage';
import { addScreens } from '../shell/screens';
import { baseFixtures } from './base';
import { changeSetFixtures } from './changeSets';
import { renameFixtures } from './renames';
import { secretFixtures } from './secrets';
import { thinkingFixtures } from './thinking';
import { type FixtureRoute, fixtureTransport } from './transport';

const modules = import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true });
const screenFixtures = Object.values(modules).flatMap((m) => m.fixtures ?? []);

// demoRoutes is every route the demo answers. A route has one owner (demoStory.test.ts), so their order decides nothing.
export const demoRoutes: FixtureRoute[] = [...changeSetFixtures, ...renameFixtures, ...screenFixtures, ...thinkingFixtures(), ...secretFixtures(), ...baseFixtures()];

setTransport(fixtureTransport(demoRoutes));

// The kit page exists only here: #/kit shows every group of primitives, #/kit/<slug> one.
addScreens([{ path: 'kit', render: (rest) => createElement(KitPage, { slug: rest[0] }) }]);
