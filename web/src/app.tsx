// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { SessionProvider, useSession } from './session/session';
import { SignIn } from './session/SignIn';
import { Shell } from './shell/Shell';
import { ToastHost } from './ui/Toast';

// App shows a blank canvas while it learns who is signed in, then the sign-in screen or the shell. The
// toasts are drawn over either.
export function App() {
  return (
    <SessionProvider>
      <Gate />
      <ToastHost />
    </SessionProvider>
  );
}

function Gate() {
  const s = useSession();
  if (s.status === 'loading') return null;
  return s.status === 'signed-in' ? <Shell /> : <SignIn />;
}
