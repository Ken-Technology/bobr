// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach } from 'vitest';
import { cleanup, configure } from '@testing-library/react';

// A screen's first load (sign-in check, shell, then its requests) can take over the 1 s default on a busy CI runner,
// so findBy and waitFor wait up to 4 s. A passing test is no slower; vite.config.ts gives each test 15 s.
configure({ asyncUtilTimeout: 4000 });

// Node's setImmediate, which the app's types leave out, and the real setTimeout, both kept from before a test swaps
// the timers for fake ones.
declare const setImmediate: (run: () => void) => void;
const nextTurn = setImmediate;
const realTimeout = setTimeout;
// The flag by which React takes a change of state outside act for a mistake of the test.
const react = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean };

// The testing library ends findBy, waitFor and each userEvent call by waiting for a zero-delay timer, with React's
// flag off, before the test goes on. React draws in one turn of the event loop and runs the effects of that draw in
// its next turn, which it asks for with setImmediate; a zero-delay timer is due a millisecond after it is set. So the
// loop reaches React's turn first and the test goes on after the effects, unless the machine is busy and that
// millisecond is over before the loop comes around: then the timer goes first, and a test that reads what an effect
// does right after findBy (a listener it adds, a value it stores, a request it sends) fails at random. This is the
// library's wait with one thing added: it asks for a turn of its own with setImmediate, which runs after any turn
// React had asked for, and when the timer came before that turn it waits for a timer again. The test goes on from a
// timer, as it did, and never before React has had its turn.
configure({
  asyncWrapper: async (cb) => {
    const acting = react.IS_REACT_ACT_ENVIRONMENT;
    react.IS_REACT_ACT_ENVIRONMENT = false;
    try {
      const result: unknown = await cb();
      let turned = false;
      nextTurn(() => {
        turned = true;
      });
      await new Promise((resolve) => setTimeout(resolve, 0));
      while (!turned) await new Promise((resolve) => realTimeout(resolve, 0));
      return result;
    } finally {
      react.IS_REACT_ACT_ENVIRONMENT = acting;
    }
  },
});

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  localStorage.clear();
  document.documentElement.className = '';
  history.replaceState(null, '', '/');
});
