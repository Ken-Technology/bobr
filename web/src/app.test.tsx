// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, screen } from '@testing-library/react';
import { renderWithApp } from './test/render';
import { toast } from './ui/Toast';

// The app draws no screen here, as in the shell's own tests.
vi.mock('./shell/screens', async (importOriginal) => ({ ...(await importOriginal<typeof import('./shell/screens')>()), findScreen: () => undefined }));

describe('the app', () => {
  it('has one place for toasts, empty until one is shown', async () => {
    renderWithApp();
    await screen.findByRole('navigation', { name: 'Sections' });
    const hosts = document.querySelectorAll('.toasts');
    expect(hosts).toHaveLength(1);
    expect(hosts[0].childElementCount).toBe(0);
    expect(hosts[0].getAttribute('role')).toBeNull();
    act(() => toast('Alert created'));
    expect(hosts[0].textContent).toBe('Alert created');
    expect(screen.getByRole('status').textContent).toBe('Alert created');
  });
});
