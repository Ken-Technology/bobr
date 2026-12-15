// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fixtures answer the app's API requests in the browser, for tests and for `pnpm demo`.
// Nothing in src/fixtures reaches the production bundle.
import type { ApiRequest, Transport } from '../api/client';

// FixtureReply is a route's answer: body is sent as JSON; text, when set, is the body as it is (a
// YAML or CSV answer).
export interface FixtureReply { status?: number; body?: unknown; text?: string }

export interface FixtureRoute {
  method: string; // "GET"
  path: string | RegExp; // the exact path, or a pattern tested against it
  reply: (req: ApiRequest, match: RegExpMatchArray | null) => FixtureReply | Promise<FixtureReply>;
}

// fixtureTransport answers each request from the first route that matches it; no match is a 404.
export function fixtureTransport(routes: FixtureRoute[]): Transport {
  return async (req) => {
    for (const r of routes) {
      if (r.method !== req.method) continue;
      let match: RegExpMatchArray | null = null;
      if (typeof r.path === 'string') {
        if (r.path !== req.path) continue;
      } else {
        match = req.path.match(r.path);
        if (!match) continue;
      }
      const out = await r.reply(req, match);
      return { status: out.status ?? 200, body: out.text ?? (out.body === undefined ? '' : JSON.stringify(out.body)) };
    }
    return {
      status: 404,
      body: JSON.stringify({ error: { code: 'not_found', message: `${req.method} ${req.path} has no fixture` } }),
    };
  };
}
