// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import '@fontsource/inter/latin-400.css';
import '@fontsource/inter/latin-500.css';
import '@fontsource/inter/latin-600.css';
import '@fontsource/geist-mono/latin-400.css';
import '@fontsource/geist-mono/latin-500.css';
import './styles/tokens.css';
import './styles/kit.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './app';

async function start() {
  // Only `pnpm demo` (vite --mode fixtures) answers from fixtures; the production build drops this branch.
  if (import.meta.env.MODE === 'fixtures') await import('./fixtures/install');
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
}

void start();
