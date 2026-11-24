// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';

describe('alerts', () => {
  it('holds the place of the alerts page, with its sidebar entry', async () => {
    renderWithApp({ hash: '#/alerts' });

    expect(await screen.findByRole('heading', { name: 'Alerts' })).toBeTruthy();
    const empty = screen.getByText('No alerts page yet').closest('.empty')!;
    expect(empty.textContent).toContain(
      'Alerts are registry objects: write one with bobr set alert NAME --spec and list them with bobr list alert.',
    );
    const nav = within(screen.getByRole('navigation', { name: 'Sections' }));
    expect(nav.getByRole('link', { name: 'Alerts' }).getAttribute('aria-current')).toBe('page');
  });
});
