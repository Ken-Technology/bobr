// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach } from 'vitest';
import { cleanup, configure } from '@testing-library/react';

// A screen's first load (sign-in check, shell, then its requests) can take over the 1 s default on a busy CI runner,
// so findBy and waitFor wait up to 4 s. A passing test is no slower; vite.config.ts gives each test 15 s.
configure({ asyncUtilTimeout: 4000 });

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  localStorage.clear();
  document.documentElement.className = '';
  history.replaceState(null, '', '/');
});
