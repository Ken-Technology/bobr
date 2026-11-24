// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';

describe('observability', () => {
  it('holds the place of the observability page, under Settings', async () => {
    renderWithApp({ hash: '#/observability' });

    expect(await screen.findByRole('heading', { name: 'Observability' })).toBeTruthy();
    const empty = screen.getByText('No observability page yet').closest('.empty')!;
    expect(empty.textContent).toContain(
      'Exporters, channels and ingest live in the settings object: read it with bobr get settings project.',
    );
    const side = screen.getByRole('navigation', { name: 'Sections' }).closest('aside')!;
    expect(within(side).getByRole('link', { name: 'Settings' }).getAttribute('aria-current')).toBe('page');
    expect(within(side).queryByRole('link', { name: 'Observability' })).toBeNull();
    expect(within(side).queryAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page')).toHaveLength(1);
  });
});
