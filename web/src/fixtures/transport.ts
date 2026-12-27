// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fixtures answer the app's API requests in the browser, for tests and for `pnpm demo`.
// Nothing in src/fixtures reaches the production bundle.
import type { ApiRequest, Transport } from '../api/client';
import { emptied, emptyDemo } from './empty';

// FixtureReply is a route's answer: body is sent as JSON; text, when set, is the body as it is (a
// YAML or CSV answer).
export interface FixtureReply { status?: number; body?: unknown; text?: string }

export interface FixtureRoute {
  method: string; // "GET"
  path: string | RegExp; // the exact path, or a pattern tested against it
  reply: (req: ApiRequest, match: RegExpMatchArray | null) => FixtureReply | Promise<FixtureReply>;
}

// fixtureTransport answers each request from the first route that matches it; no match is a 404. Under
// ?fixture=empty it answers every list with no rows (./empty).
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
      const status = out.status ?? 200;
      // ?fixture=empty: a GET that answered JSON answers it with no rows (./empty).
      const body = req.method === 'GET' && status >= 200 && status < 300 && out.text === undefined && out.body !== undefined && emptyDemo()
        ? emptied(req.path, out.body)
        : out.body;
      return { status, body: out.text ?? (body === undefined ? '' : JSON.stringify(body)) };
    }
    return {
      status: 404,
      body: JSON.stringify({ error: { code: 'not_found', message: `${req.method} ${req.path} has no fixture` } }),
    };
  };
}
