// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Fixtures answer the app's API requests in the browser, for tests and for `pnpm demo`.
// Nothing in src/fixtures reaches the production bundle.
import type { ApiRequest, Transport } from '../api/client';
import { emptied, emptyDemo, everywhere, namesOf, writtenAt } from './empty';

// FixtureReply is a route's answer: body is sent as JSON; text, when set, is the body as it is (a
// YAML or CSV answer).
export interface FixtureReply { status?: number; body?: unknown; text?: string }

export interface FixtureRoute {
  method: string; // "GET"
  path: string | RegExp; // the exact path, or a pattern tested against it
  reply: (req: ApiRequest, match: RegExpMatchArray | null) => FixtureReply | Promise<FixtureReply>;
}

// Writes are what a person changed under ?fixture=empty: by the path written, the names and ids the answers held.
type Writes = Map<string, Set<string>>;

// returned are the names and ids of a write's answer: its own, those of the objects it holds ({ api_key: {} },
// { object: {}, change: {} }) and those of the rows of its lists.
function returned(body: unknown): string[] {
  const inside = Array.isArray(body) ? body : typeof body === 'object' && body !== null ? Object.values(body).flat() : [];
  return [body, ...inside].filter((v) => typeof v === 'object').flatMap(namesOf);
}

// writtenIn is what the writes left in the collection a GET of path lists: undefined when none wrote there.
// A write is in the collection when its path is path or goes on below it, so POST /admin/v1/keys and
// DELETE /admin/v1/keys/key-3 are in /admin/v1/keys, and PUT /admin/v1/objects/vendor/x is in
// /admin/v1/objects/vendor. The names are those the writes answered, and the name each wrote at: x.
function writtenIn(writes: Writes, path: string): Set<string> | undefined {
  let found: Set<string> | undefined;
  for (const [at, names] of writes) {
    if (at !== path && !at.startsWith(`${path}/`)) continue;
    found ??= new Set();
    for (const name of names) found.add(name);
    const [below] = at.slice(path.length + 1).split('/');
    if (below) found.add(decodeURIComponent(below));
  }
  return found;
}

// writtenAnywhere is what the writes left in every collection, for the one list that is of them all (the audit
// log): the names and ids their answers held. undefined when nothing was written.
function writtenAnywhere(writes: Writes): Set<string> | undefined {
  return writes.size ? new Set([...writes.values()].flatMap((names) => [...names])) : undefined;
}

// fixtureTransport answers each request from the first route that matches it; no match is a 404. Under
// ?fixture=empty it answers every list with no rows (./empty), until a write: the list of the collection that
// was written then holds what was written, and nothing the demo started with, for as long as the page lives.
// The audit log holds the changes of what was written in any collection. A write is any other method than GET
// that answers 2xx and is no dry run.
export function fixtureTransport(routes: FixtureRoute[]): Transport {
  const writes: Writes = new Map();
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
      let body = out.body;
      if (status >= 200 && status < 300 && emptyDemo()) {
        const path = req.path.split('?')[0];
        // A GET that answered JSON answers it with no rows but the written ones: for the ledger, the calls of
        // the keys that were written; for the audit log, the changes of anything that was written.
        if (req.method === 'GET' && out.text === undefined && body !== undefined) {
          body = emptied(req.path, body, everywhere(path) ? writtenAnywhere(writes) : writtenIn(writes, writtenAt(path)));
        } else if (req.method !== 'GET' && req.query.get('dry_run') !== 'true') {
          const names = writes.get(path) ?? new Set<string>();
          writes.set(path, names);
          for (const name of returned(out.body)) names.add(name);
        }
      }
      return { status, body: out.text ?? (body === undefined ? '' : JSON.stringify(body)) };
    }
    return {
      status: 404,
      body: JSON.stringify({ error: { code: 'not_found', message: `${req.method} ${req.path} has no fixture` } }),
    };
  };
}
