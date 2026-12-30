// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../fixtures/transport';
import { renderWithApp } from '../test/render';
import { forgetFolds, useFolds } from './folds';

describe('useFolds', () => {
  const ANA = { project: 'demo', who: 'ana@example.com' };
  const BO = { project: 'demo', who: 'bo@example.com' };
  const ANA_KEY = 'bobr-folds:demo:ana%40example.com';
  const BO_KEY = 'bobr-folds:demo:bo%40example.com';
  const folds = () => Object.fromEntries(Object.keys(localStorage).filter((k) => k.startsWith('bobr-folds:')).sort().map((k) => [k, localStorage.getItem(k)]));

  it('keeps the folded groups per project and person, as Recently viewed keeps its pages', () => {
    const { result } = renderHook(() => useFolds('operations', ANA));
    expect([...result.current[0]]).toEqual([]);
    act(() => result.current[1]('support', true));
    expect([...result.current[0]]).toEqual(['support']);
    expect(folds()).toEqual({ [ANA_KEY]: '{"operations":["support"]}' });
    // A second table of the list, mounted later, folds the same groups; another list of the same person does not.
    expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual(['support']);
    const other = renderHook(() => useFolds('agents', ANA));
    expect([...other.result.current[0]]).toEqual([]);
    act(() => other.result.current[1]('claude-code', true));
    expect(folds()).toEqual({ [ANA_KEY]: '{"operations":["support"],"agents":["claude-code"]}' });
    // The next person on the browser, and the same person in another project, start with nothing folded.
    expect([...renderHook(() => useFolds('operations', BO)).result.current[0]]).toEqual([]);
    expect([...renderHook(() => useFolds('operations', { project: 'other', who: ANA.who })).result.current[0]]).toEqual([]);
  });

  it('takes its key out of the browser when the last group is opened again', () => {
    const { result } = renderHook(() => useFolds('operations', ANA));
    act(() => result.current[1]('support', true));
    act(() => result.current[1]('search', true));
    act(() => result.current[1]('support', false));
    expect(folds()).toEqual({ [ANA_KEY]: '{"operations":["search"]}' });
    act(() => result.current[1]('search', false));
    expect([...result.current[0]]).toEqual([]);
    // The key holds the person's name: nothing folded leaves nothing behind.
    expect(folds()).toEqual({});
  });

  it('removes what the old key held on the first read, and folds nothing from it', () => {
    localStorage.setItem('bobr-folds:operations', '["support"]');
    localStorage.setItem('bobr-folds:other-list', '["search"]');
    const { result } = renderHook(() => useFolds('operations', ANA));
    expect([...result.current[0]]).toEqual([]);
    // Only this list's: the old entry of another list goes when that list is read.
    expect(folds()).toEqual({ 'bobr-folds:other-list': '["search"]' });
  });

  it('drops a stored group the list no longer has on the next write, when the write names the list\'s groups', () => {
    localStorage.setItem(ANA_KEY, '{"operations":["gone","support"],"agents":["old-agent"]}');
    const { result } = renderHook(() => useFolds('operations', ANA));
    // A read drops nothing: the group may only be out of what the list shows now.
    expect([...result.current[0]]).toEqual(['gone', 'support']);
    // Nor does a write that does not say which groups the list has.
    act(() => result.current[1]('search', true));
    expect(folds()).toEqual({ [ANA_KEY]: '{"agents":["old-agent"],"operations":["gone","support","search"]}' });
    // One that does drops the names not among them, of this list alone.
    act(() => result.current[1]('agents', true, ['agents', 'search', 'support']));
    expect([...result.current[0]]).toEqual(['support', 'search', 'agents']);
    expect(folds()).toEqual({ [ANA_KEY]: '{"agents":["old-agent"],"operations":["support","search","agents"]}' });
    act(() => result.current[1]('agents', false, ['agents']));
    expect(folds()).toEqual({ [ANA_KEY]: '{"agents":["old-agent"]}' });
  });

  it('forgets one person\'s folds in one project and leaves every other', () => {
    localStorage.setItem(BO_KEY, '{"operations":["search"]}');
    localStorage.setItem('bobr-folds:other:ana%40example.com', '{"operations":["agents"]}');
    const { result } = renderHook(() => useFolds('operations', ANA));
    act(() => result.current[1]('support', true));
    forgetFolds(ANA.project, ANA.who);
    expect(folds()).toEqual({ [BO_KEY]: '{"operations":["search"]}', 'bobr-folds:other:ana%40example.com': '{"operations":["agents"]}' });
    expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual([]);
  });

  it('keeps nothing in the browser when it is not told whose the folds are: they last as long as the table', () => {
    const { result, unmount } = renderHook(() => useFolds('operations'));
    act(() => result.current[1]('support', true));
    act(() => result.current[1]('search', true));
    act(() => result.current[1]('support', false, ['search', 'support']));
    expect([...result.current[0]]).toEqual(['search']);
    expect(folds()).toEqual({});
    unmount();
    expect([...renderHook(() => useFolds('operations')).result.current[0]]).toEqual([]);
  });

  it('folds nothing and keeps nothing for a list with no id', () => {
    const { result } = renderHook(() => useFolds(undefined, ANA));
    act(() => result.current[1]('support', true));
    expect([...result.current[0]]).toEqual([]);
    expect(folds()).toEqual({});
  });

  it('reads what it did not write as nothing folded, and a list id like constructor as only an id', () => {
    for (const raw of ['["support"]', '"support"', '{"operations":"support"}', '{"operations":{"support":true}}', '{not json', 'null']) {
      localStorage.setItem(ANA_KEY, raw);
      expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual([]);
    }
    localStorage.setItem(ANA_KEY, '{"operations":["support",7,null]}');
    expect([...renderHook(() => useFolds('operations', ANA)).result.current[0]]).toEqual(['support']);
    expect([...renderHook(() => useFolds('constructor', ANA)).result.current[0]]).toEqual([]);
  });

  it('are the signer\'s own in the app, and go from the browser when that person signs out', async () => {
    // A registry of two groups, as the Operations list reads it.
    const object = (kind: string, name: string, spec: unknown) => ({ project: 'demo', kind, name, version: 1, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com' });
    const registry: Record<string, unknown[]> = {
      operation: [object('operation', 'search.embed', { group: 'search', type: 'embedding' }), object('operation', 'support.reply', { group: 'support', type: 'chat' })],
      group: [object('group', 'search', {}), object('group', 'support', {})],
    };
    const objects: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: registry[m![1]] ?? [] }) };
    const { user } = renderWithApp({ hash: '#/operations', routes: [objects] });
    // What the app left before folds had an owner, and what another person folded on this browser.
    localStorage.setItem('bobr-folds:operations', '["support"]');
    localStorage.setItem(BO_KEY, '{"operations":["search"]}');
    const table = await screen.findByRole('table', { name: 'Operations' });
    const open = await within(table).findAllByRole('button', { expanded: true });
    // Neither folds a group for Ana, and the old entry is gone once the list was read.
    expect(within(table).queryAllByRole('button', { expanded: false })).toEqual([]);
    await waitFor(() => expect(Object.keys(folds())).toEqual([BO_KEY]));
    await user.click(open[0]);
    await waitFor(() => expect(within(table).getAllByRole('button', { expanded: false })).toHaveLength(1));
    expect(Object.keys(folds())).toEqual([ANA_KEY, BO_KEY]);
    expect(JSON.parse(localStorage.getItem(ANA_KEY)!)).toEqual({ operations: [expect.any(String)] });
    await user.click(await screen.findByRole('button', { name: 'Account' }));
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }));
    expect(await screen.findByRole('link', { name: 'Continue with single sign-on' })).toBeTruthy();
    expect(localStorage.getItem(ANA_KEY)).toBeNull();
    expect(localStorage.getItem(BO_KEY)).toBe('{"operations":["search"]}');
  });
});
