// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

/// <reference types="vitest/config" />
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// The config runs in Node; the app's types leave Node's out, so name the one global it reads.
declare const process: { env: Record<string, string | undefined> };

// BOBR_URL=http://127.0.0.1:<port> pnpm dev runs the app against a real bobr.
const target = process.env.BOBR_URL;
const proxy = target
  ? Object.fromEntries(['/admin', '/auth', '/healthz'].map((p) => [p, { target, changeOrigin: false }]))
  : undefined;

export default defineConfig({
  plugins: [react()],
  build: {
    outDir: 'static/app',
    emptyOutDir: true,
    // Fonts and icons stay files, so the CSP needs no data: fonts.
    assetsInlineLimit: 0,
  },
  server: { proxy },
  test: {
    environment: 'jsdom',
    setupFiles: ['src/test/setup.ts'],
    // Room for a 4 s findBy (src/test/setup.ts) on a busy CI runner.
    testTimeout: 15000,
  },
});
