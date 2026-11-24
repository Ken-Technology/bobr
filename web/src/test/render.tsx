// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { App } from '../app';
import { type ApiRequest, setTransport } from '../api/client';
import { baseFixtures } from '../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';

// renderWithApp sets the address (search, then hash, default "#/spend"), clears both storages,
// answers requests from routes and then the base fixtures, recording each in calls, and renders the app.
export function renderWithApp(opts: { routes?: FixtureRoute[]; hash?: string; search?: string } = {}): { calls: ApiRequest[]; user: UserEvent } {
  const search = opts.search ? (opts.search.startsWith('?') ? opts.search : `?${opts.search}`) : '';
  const hash = opts.hash ? (opts.hash.startsWith('#') ? opts.hash : `#${opts.hash}`) : '#/spend';
  history.replaceState(null, '', `/${search}${hash}`);
  sessionStorage.clear();
  localStorage.clear();
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([...(opts.routes ?? []), ...baseFixtures()]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  const user = userEvent.setup();
  render(<App />);
  return { calls, user };
}
