// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { useState } from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import { goBack, guardNavigation, onReplaced, parseHash, replaceHash, useRoute } from './route';

// poke draws Where again, as a list that loads or a timer would.
let poke = () => {};

function Where() {
  const r = useRoute();
  const [, setN] = useState(0);
  poke = () => setN((n) => n + 1);
  return <p data-testid="where">{r.path}</p>;
}

const where = () => screen.getByTestId('where').textContent;
const hashOf = (url: string) => url.slice(url.indexOf('#'));

// start moves the app to from, then to to, as links would: two entries of the history the app has been on.
async function start(from: string, to: string) {
  history.replaceState(null, '', '/#/welcome');
  render(<Where />);
  for (const at of [from, to]) {
    act(() => {
      location.hash = at;
    });
    await waitFor(() => expect(where()).toBe(parseHash(at).path));
  }
}

// editorGuard asks as an editor with unsaved changes does: it holds every change back and keeps the
// address, and "Leave the page" lets that one address through with location.replace.
function editorGuard(asked: string[]) {
  let pass: string | null = null;
  let away = '';
  const lift = guardNavigation((to) => {
    if (pass === to) {
      pass = null;
      return false;
    }
    asked.push(hashOf(to));
    away = to;
    return true;
  });
  const leave = () => act(() => {
    pass = away;
    location.replace(away);
  });
  return { lift, leave };
}

describe('route', () => {
  let lift: (() => void) | undefined;
  afterEach(() => lift?.());

  it('reads a path, its rest and its query', () => {
    expect(parseHash('#/calls/abc?status=error')).toMatchObject({ path: 'calls', rest: ['abc'] });
    expect(parseHash('').path).toBe('home');
  });

  it('holds a change of the address back while a guard says so, and no screen draws it', async () => {
    history.replaceState(null, '', '/#/budgets');
    render(<Where />);
    expect(where()).toBe('budgets');
    const asked: string[] = [];
    let hold = true;
    lift = guardNavigation((to) => {
      asked.push(to.slice(to.indexOf('#')));
      return hold;
    });
    act(() => {
      location.hash = '#/spend';
    });
    await waitFor(() => expect(asked).toEqual(['#/spend']));
    // The address goes back with a step of the history, as Back would.
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    expect(where()).toBe('budgets');

    hold = false;
    act(() => {
      location.hash = '#/spend';
    });
    await waitFor(() => expect(where()).toBe('spend'));

    lift();
    act(() => {
      location.hash = '#/calls';
    });
    await waitFor(() => expect(where()).toBe('calls'));
    expect(asked).toEqual(['#/spend', '#/spend']);
  });

  it('lifts only its own guard', () => {
    const first = guardNavigation(() => true);
    lift = guardNavigation(() => false);
    first();
    history.replaceState(null, '', '/#/budgets');
    render(<Where />);
    act(() => {
      location.hash = '#/spend';
    });
    return waitFor(() => expect(where()).toBe('spend'));
  });

  it('asks the newest guard, and lifting it leaves the older one in place', async () => {
    history.replaceState(null, '', '/#/budgets');
    render(<Where />);
    const asked: string[] = [];
    const outer = guardNavigation(() => {
      asked.push('outer');
      return true;
    });
    const inner = guardNavigation(() => {
      asked.push('inner');
      return true;
    });
    lift = () => {
      inner();
      outer();
    };
    act(() => {
      location.hash = '#/spend';
    });
    await waitFor(() => expect(asked).toEqual(['inner']));
    expect(where()).toBe('budgets');

    // An inner editor that closes lifts its own guard; the outer one, still dirty, keeps asking.
    inner();
    act(() => {
      location.hash = '#/calls';
    });
    await waitFor(() => expect(asked).toEqual(['inner', 'outer']));
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    expect(where()).toBe('budgets');
  });
});

describe('route and the browser history', () => {
  let lift: (() => void) | undefined;
  afterEach(() => {
    lift?.();
    lift = undefined;
  });

  it('after Stay on a new address, Back goes where it went before: the history is as it was', async () => {
    await start('#/calls', '#/budgets');
    const asked: string[] = [];
    const guard = editorGuard(asked);
    lift = guard.lift;
    act(() => {
      location.hash = '#/spend';
    });
    await waitFor(() => expect(asked).toEqual(['#/spend']));
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    expect(where()).toBe('budgets');
    // Back leaves #/budgets for #/calls, so the guard asks again, rather than move to a copy of #/budgets.
    act(() => history.back());
    await waitFor(() => expect(asked).toEqual(['#/spend', '#/calls']));
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    lift();
    lift = undefined;
    act(() => history.back());
    await waitFor(() => expect(where()).toBe('calls'));
  });

  it('after Stay on Back, the entry Back went to is still there', async () => {
    await start('#/labels', '#/judges');
    const asked: string[] = [];
    lift = editorGuard(asked).lift;
    act(() => history.back());
    await waitFor(() => expect(asked).toEqual(['#/labels']));
    await waitFor(() => expect(location.hash).toBe('#/judges'));
    expect(where()).toBe('judges');
    lift();
    lift = undefined;
    act(() => history.back());
    await waitFor(() => expect(where()).toBe('labels'));
    act(() => history.forward());
    await waitFor(() => expect(where()).toBe('judges'));
  });

  it('Leave the page after a held-back new address: the history reads as if the change went through', async () => {
    await start('#/alerts', '#/budgets');
    const asked: string[] = [];
    const guard = editorGuard(asked);
    lift = guard.lift;
    act(() => {
      location.hash = '#/spend';
    });
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    guard.leave();
    await waitFor(() => expect(where()).toBe('spend'));
    expect(asked).toEqual(['#/spend']);
    lift();
    lift = undefined;
    act(() => history.back());
    await waitFor(() => expect(where()).toBe('budgets'));
    act(() => history.back());
    await waitFor(() => expect(where()).toBe('alerts'));
  });

  it('Leave the page after a held-back Back: the history reads as if Back went through', async () => {
    await start('#/tenants', '#/cache');
    const asked: string[] = [];
    const guard = editorGuard(asked);
    lift = guard.lift;
    act(() => history.back());
    await waitFor(() => expect(asked).toEqual(['#/tenants']));
    await waitFor(() => expect(location.hash).toBe('#/cache'));
    guard.leave();
    await waitFor(() => expect(where()).toBe('tenants'));
    lift();
    lift = undefined;
    act(() => history.forward());
    await waitFor(() => expect(where()).toBe('cache'));
  });

  it('asks the guard about an address replaced in place that keeps the state it replaced, as WebKit does', async () => {
    await start('#/calls', '#/budgets');
    const asked: string[] = [];
    lift = guardNavigation((to) => {
      asked.push(hashOf(to));
      return false;
    });
    // WebKit's location.replace keeps history.state, so the entry still carries the stamp of the one it
    // replaced. It is a new address all the same, not the end of a step back through the history.
    const from = location.href;
    act(() => {
      history.replaceState(history.state, '', '#/spend');
      window.dispatchEvent(new PopStateEvent('popstate', { state: history.state }));
      window.dispatchEvent(new HashChangeEvent('hashchange', { oldURL: from, newURL: location.href }));
    });
    expect(asked).toEqual(['#/spend']);
    expect(where()).toBe('spend');
  });

  it('draws the page it drew, not the next one, until the guard has answered', async () => {
    history.replaceState(null, '', '/#/budgets');
    render(<Where />);
    const asked: string[] = [];
    lift = editorGuard(asked).lift;
    // A browser changes the address and fires popstate at once; hashchange comes later, as a task of its
    // own. A screen that draws in between (a list that loads, a timer) must still draw #/budgets.
    const from = location.href;
    act(() => {
      history.pushState(null, '', '#/spend');
      window.dispatchEvent(new PopStateEvent('popstate', { state: null }));
    });
    act(() => poke());
    expect(where()).toBe('budgets');
    act(() => {
      window.dispatchEvent(new HashChangeEvent('hashchange', { oldURL: from, newURL: location.href }));
    });
    expect(asked).toEqual(['#/spend']);
    // The address goes back with a step of the history, a task or two later: until then too.
    expect(location.hash).toBe('#/spend');
    act(() => poke());
    expect(where()).toBe('budgets');
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    act(() => poke());
    expect(where()).toBe('budgets');
  });

  it('goBack returns to the entry the page was opened from, and leaves the history as it was', async () => {
    await start('#/home', '#/quickstart');
    const entries = history.length;
    act(() => goBack('#/calls'));
    await waitFor(() => expect(where()).toBe('home'));
    expect(location.hash).toBe('#/home');
    // No new entry: Forward opens what was closed, as after any Back.
    expect(history.length).toBe(entries);
  });

  it('goBack goes to its fallback from an address that was opened from outside the app', async () => {
    // A fresh tab at the address: the entry has no stamp of the app before it.
    history.replaceState(null, '', '/#/quickstart');
    render(<Where />);
    act(() => goBack('#/calls'));
    await waitFor(() => expect(where()).toBe('calls'));
  });

  it('tells its listeners each address replaceHash put in place of another, until they stop listening', async () => {
    await start('#/home', '#/operations/support.reply');
    const heard: string[] = [];
    const stop = onReplaced((from, to) => heard.push(`${from} > ${to}`));
    act(() => replaceHash('#/operations/support.answer'));
    expect(heard).toEqual(['#/operations/support.reply > #/operations/support.answer']);
    stop();
    act(() => replaceHash('#/operations/support.final'));
    expect(heard).toHaveLength(1);
    expect(where()).toBe('operations');
  });

  it('tells them a rename only when the page that replaced the address said so', async () => {
    await start('#/home', '#/alerts/cost-spike');
    const heard: [string, boolean][] = [];
    const stop = onReplaced((_from, to, renamed) => heard.push([to, renamed]));
    // A peek steps to the next alert: another object, at an address one word away.
    act(() => replaceHash('#/alerts/support-errors'));
    // The alert's page was renamed and follows its new name.
    act(() => replaceHash('#/alerts/support-failures', { renamed: true }));
    act(() => replaceHash('#/alerts/support-failures?edit', { renamed: false }));
    stop();
    expect(heard).toEqual([['#/alerts/support-errors', false], ['#/alerts/support-failures', true], ['#/alerts/support-failures?edit', false]]);
  });
});
