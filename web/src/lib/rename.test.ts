// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import { type ApiRequest, setTransport } from '../api/client';
import { fixtureTransport } from '../fixtures/transport';
import { KEEPS_ANSWERING, renamePath, sendRename } from './rename';

let calls: ApiRequest[] = [];
beforeEach(() => {
  calls = [];
  const answer = fixtureTransport([{
    method: 'POST', path: /\/rename$/,
    reply: () => ({ body: { change_set: null, changes: [], warnings: [], key: { id: 'key_7', name: 'ci-runner' } } }),
  }]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
});

describe('renamePath', () => {
  it("names each kind's rename route, the name encoded", () => {
    expect(renamePath({ kind: 'operation', name: 'support.reply' })).toBe('/admin/v1/objects/operation/support.reply/rename');
    expect(renamePath({ kind: 'prompt', name: 'support/reply-system' })).toBe('/admin/v1/objects/prompt/support%2Freply-system/rename');
    expect(renamePath({ kind: 'dataset', name: 'support-golden' })).toBe('/admin/v1/eval/datasets/support-golden/rename');
    expect(renamePath({ kind: 'key', id: 'key_7', name: 'ci-bot' })).toBe('/admin/v1/keys/key_7/rename');
  });
});

describe('sendRename', () => {
  it('posts the new name with the dry run and the note, and answers as a bulk result', async () => {
    const send = sendRename({ kind: 'model', name: 'small-2' }, 'small-3');
    const dry = await send({ dryRun: true });
    expect(calls[0].method).toBe('POST');
    expect(calls[0].path).toBe('/admin/v1/objects/model/small-2/rename');
    expect(JSON.parse(calls[0].body!)).toEqual({ to: 'small-3' });
    expect(calls[0].query.get('dry_run')).toBe('true');
    expect(dry).toEqual({ change_set: null, changes: [], warnings: [] });
    await send({ dryRun: false, reason: 'clearer name' });
    expect(calls[1].query.get('dry_run')).toBeNull();
    expect(calls[1].headers['X-Bobr-Reason']).toBe('clearer name');
  });

  it('keeps the old name answering for operations, models and prompts only', () => {
    expect([...KEEPS_ANSWERING].sort()).toEqual(['model', 'operation', 'prompt']);
  });
});
