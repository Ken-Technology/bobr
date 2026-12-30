// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import type { ApiObject, Change, ChangeSet } from '../api/types';
import { renderHook } from '@testing-library/react';
import { aloneRename, backWords, formerNameProblem, formerOwner, formerWords, isPageNotice, leaveNotice, NO_RESULT, renamedBack, renamedBackSaid, renamedSaid, renamedWords, renameLine, usePageNotice } from './renames';

const change = (kind: string, name: string, renamed_from?: string): Change => ({
  id: 1, project: 'demo', kind, name, version: 2, before: {}, after: {}, reason: '', actor: 'ana@example.com', actor_kind: 'user',
  created_at: '2026-12-15T10:00:00Z', ...(renamed_from ? { renamed_from } : {}),
}) as Change;
const SET = { id: 900, project: 'demo', title: 'Rename model small-2 to small-3', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 3, created_at: '2026-12-15T10:00:00Z' } as ChangeSet;

describe('rename words', () => {
  it('names the old name of a rename, and says when the object took that name again', () => {
    expect(renameLine(change('operation', 'support.triage', 'support.classify'))).toBe('Renamed from `support.classify`.');
    expect(renameLine(change('operation', 'support.classify', 'support.classify'))).toBe('Renamed, and later renamed back.');
    expect(renameLine(change('operation', 'support.classify'))).toBeUndefined();
  });

  it('finds the name an undo gave back to an object, and nothing when it renamed nothing of it', () => {
    const res = { changes: [change('operation', 'support.reply'), change('model', 'small-2', 'small-3')] };
    expect(renamedBack(res, 'model', 'small-3')).toBe('small-2');
    expect(renamedBack(res, 'operation', 'small-3')).toBeUndefined();
    expect(renamedBack(res, 'model', 'small-2')).toBeUndefined();
  });

  it('finds the object that once had a name', () => {
    const objects = [{ name: 'small-2', former_names: ['small-0', 'small-1'] }, { name: 'large-1' }] as ApiObject[];
    expect(formerOwner(objects, 'small-1')?.name).toBe('small-2');
    expect(formerOwner(objects, 'large-0')).toBeUndefined();
  });

  it('says what a rename did, and where to undo one made alone', () => {
    expect(renamedWords('model', 'small-2', 'small-3', { changes: [], change_set: SET }, 'under History'))
      .toBe('Renamed model `small-2` to `small-3`. Calls to `small-2` still run here.');
    expect(renamedWords('operation', 'search.rerank', 'search.rank', { changes: [], change_set: null }, 'on the Changes tab'))
      .toBe('Renamed operation `search.rerank` to `search.rank`. Calls to `search.rerank` still run here. To undo it, revert the rename on the Changes tab.');
    expect(renamedWords('vendor', 'fake-j', 'fake-k', { changes: [] }, 'under History'))
      .toBe('Renamed vendor `fake-j` to `fake-k`. To undo it, revert the rename under History.');
    expect(backWords('operation', 'support.triage', 'support.classify')).toBe('Renamed operation `support.triage` back to `support.classify`.');
    expect(formerWords('operation', 'lead.fit', 'lead.score')).toBe('Operation `lead.fit` is now called `lead.score`. Calls to `lead.fit` still run here.');
    expect(formerWords('vendor', 'fake-j', 'fake-k')).toBe('Vendor `fake-j` is now called `fake-k`.');
  });

  it('says a rename in one sentence that names the object with its article, the same for every kind', () => {
    expect(renamedSaid('model', 'small-2', 'small-3')).toBe('Renamed the model `small-2` to `small-3`.');
    expect(renamedSaid('vendor', 'fake-j', 'fake-k')).toBe('Renamed the vendor `fake-j` to `fake-k`.');
    expect(renamedSaid('operation', 'search.rerank', 'search.rank')).toBe('Renamed the operation `search.rerank` to `search.rank`.');
    expect(renamedBackSaid('model', 'small-3', 'small-2')).toBe('Renamed the model `small-3` back to `small-2`.');
  });

  it('finds the one change of a rename made alone, and none in a set or in another write', () => {
    const renamed = { ...change('vendor', 'fake-k', 'fake-j'), id: 7 };
    expect(aloneRename({ changes: [renamed] })).toBe(renamed);
    expect(aloneRename({ changes: [renamed], change_set: null })).toBe(renamed);
    expect(aloneRename({ changes: [renamed], change_set: SET })).toBeUndefined();
    expect(aloneRename({ changes: [renamed, change('operation', 'support.reply')] })).toBeUndefined();
    expect(aloneRename({ changes: [change('vendor', 'fake-k')] })).toBeUndefined();
    // A dry run's change has no id: nothing was stored to revert.
    expect(aloneRename({ changes: [{ ...renamed, id: 0 }] })).toBeUndefined();
    expect(aloneRename({ changes: [] })).toBeUndefined();
  });

  it("words a refusal for another object's former name, and no other refusal", () => {
    expect(formerNameProblem(new ApiError(409, 'conflict', 'key ci is a former name of key ci-2, and its calls count there; pick another name')))
      .toBe('Key ci is a former name of key ci-2, and its calls count there. Choose another name.');
    expect(formerNameProblem(new ApiError(409, 'conflict', 'model small-0 is a former name of model small-1, and calls to it run there; pick another name')))
      .toBe('Model small-0 is a former name of model small-1, and calls to it run there. Choose another name.');
    expect(formerNameProblem(new ApiError(409, 'conflict', 'key "ci" exists'))).toBeUndefined();
    expect(formerNameProblem(new Error('offline'))).toBeUndefined();
  });
});

describe('the line a page leaves for the next', () => {
  it('is taken once by the page it was left for, and its result says it is a page\'s line', () => {
    const res = { changes: [change('model', 'small-3', 'small-2')] };
    leaveNotice('model', 'small-3', { message: 'Renamed model `small-2` to `small-3`.', result: res });
    const page = renderHook(() => usePageNotice('model', 'small-3'));
    expect(page.result.current[0]).toEqual({ message: 'Renamed model `small-2` to `small-3`.', result: res });
    expect(page.result.current[0]!.result).toBe(res);
    expect(isPageNotice(res)).toBe(true);
    expect(renderHook(() => usePageNotice('model', 'small-3')).result.current[0]).toBeUndefined();
    // An answer no page left is a list's: a plain confirmation.
    expect(isPageNotice({ changes: [change('model', 'small-3')] })).toBe(false);
    expect(isPageNotice(NO_RESULT)).toBe(false);
  });

  it('gives each line with nothing to undo a result of its own, so the same sentence left twice is two lines', () => {
    const message = formerWords('model', 'small-2', 'small-3');
    leaveNotice('model', 'small-3', { message, result: NO_RESULT });
    const first = renderHook(() => usePageNotice('model', 'small-3')).result.current[0]!;
    leaveNotice('model', 'small-3', { message, result: NO_RESULT });
    const second = renderHook(() => usePageNotice('model', 'small-3')).result.current[0]!;
    expect(first.result).toEqual(NO_RESULT);
    expect(first.result).not.toBe(NO_RESULT);
    expect(second.result).not.toBe(first.result);
    expect(isPageNotice(first.result) && isPageNotice(second.result)).toBe(true);
  });
});
