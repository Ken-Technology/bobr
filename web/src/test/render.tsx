// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { act, render } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { App } from '../app';
import { type ApiRequest, setTransport } from '../api/client';
import { baseFixtures } from '../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';

interface RenderOptions { routes?: FixtureRoute[]; hash?: string; search?: string }

// renderWithApp sets the address (search, then hash, default "#/spend"), clears both storages,
// answers requests from routes and then the base fixtures, recording each in calls, and renders the app.
export function renderWithApp(opts: RenderOptions = {}): { calls: ApiRequest[]; user: UserEvent } {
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

// renderSettled is renderWithApp inside act. act draws each answer and runs the requests it starts
// (the session, then the screen's own), round after round until none is left, so the test sees the
// loaded screen however slow the machine is, with no findBy timeout to race. It is for fixtures that
// answer without a timer: a reply held behind one is still pending when it returns.
export async function renderSettled(opts: RenderOptions = {}): Promise<ReturnType<typeof renderWithApp>> {
  let app: ReturnType<typeof renderWithApp> | undefined;
  await act(async () => {
    app = renderWithApp(opts);
  });
  return app!;
}
