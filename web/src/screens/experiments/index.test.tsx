// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { parseHash } from '../../shell/route';
import { screens } from './index';

// pageName is the name the experiment screen hands its Page for a hash, as the shell routes it.
function pageName(hash: string): string {
  const route = parseHash(hash);
  return (screens[0].render(route.rest, route.query) as ReactElement<{ name: string }>).props.name;
}

describe('experiment screens', () => {
  it('hand Page the name the shell decoded, decoding it no second time', () => {
    expect(pageName('#/experiments/draft-concise')).toBe('draft-concise');
    // The shell turns %25zz into %zz; decoding that again throws a URIError and blanks the app.
    expect(pageName('#/experiments/%25zz')).toBe('%zz');
  });
});
