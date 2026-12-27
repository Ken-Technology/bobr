// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { addScreens, allScreens, findScreen } from './screens';

describe('screens', () => {
  it('finds a screen added at run time, and keeps it out of the list the sidebar is checked against', () => {
    expect(findScreen('kit-probe')).toBeUndefined();
    const before = allScreens.length;
    addScreens([{ path: 'kit-probe', render: () => 'probe' }]);
    expect(findScreen('kit-probe')!.render([], new URLSearchParams())).toBe('probe');
    expect(allScreens).toHaveLength(before);
  });

  it("keeps a folder's screen when an added one takes its path", () => {
    const first = allScreens[0];
    addScreens([{ path: first.path, render: () => 'other' }]);
    expect(findScreen(first.path)).toBe(first);
  });
});
