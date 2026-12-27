// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fixtures mode (`pnpm demo`): main.tsx imports this only when Vite runs with --mode fixtures, so
// the production build leaves it out. Each screen folder may add fixtures.ts exporting fixtures. A route has one
// owner: when another screen's fixture answers a path and calls this one's route itself (the alerts fixture
// answers a query and hands the rest to the analytics one), the folder also exports demo, its routes less the
// ones owned elsewhere, and the demo takes that. So the order the folders load in decides nothing
// (demoStory.test.ts fails when two folders answer one path). The change-set and bulk rename routes write
// through the stores and the renames the screens' fixtures register. No screen folder answers the secrets list.
// It also registers the kit page (web/src/kit/KitPage.tsx).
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

const modules = import.meta.glob<{ fixtures?: FixtureRoute[]; demo?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true });

// demoParts is every route the demo answers, by its owner: a screen's folder, or a file of this one.
export const demoParts: Record<string, FixtureRoute[]> = {
  changeSets: changeSetFixtures,
  renames: renameFixtures,
  ...Object.fromEntries(Object.entries(modules).map(([path, m]) => [path.split('/').at(-2)!, m.demo ?? m.fixtures ?? []])),
  thinking: thinkingFixtures(),
  secrets: secretFixtures(),
  base: baseFixtures(),
};

// demoRoutes is every route the demo answers.
export const demoRoutes: FixtureRoute[] = Object.values(demoParts).flat();

setTransport(fixtureTransport(demoRoutes));

// The kit page exists only here: #/kit shows every group of primitives, #/kit/<slug> one.
addScreens([{ path: 'kit', render: (rest) => createElement(KitPage, { slug: rest[0] }) }]);
