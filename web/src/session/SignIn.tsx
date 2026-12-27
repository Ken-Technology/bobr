// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type FormEvent, useState } from 'react';
import { useTheme } from '../shell/theme';
import { Button, Card, Field, Mark } from '../ui/kit';
import { useSession } from './session';

// SignIn is the only screen before signing in: single sign-on in oidc mode, an API key in key mode. It
// reads the theme, so the page follows the device when its setting changes, as the app does once signed in.
export function SignIn() {
  const s = useSession();
  useTheme();
  return (
    <main className="signin">
      <Card className="signin-card">
        <div className="signin-brand">
          <Mark size={28} />
          <span className="word">bobr</span>
        </div>
        <h1>Sign in</h1>
        <p className="signin-lead">
          {s.mode === 'oidc' ? 'Use your work account.' : 'Paste an API key with the read role or higher.'}
        </p>
        {s.message && <div className="signin-msg" role="alert">{s.message}</div>}
        {s.mode === 'oidc' ? (
          <a className="btn pri" href="/auth/login">Continue with single sign-on</a>
        ) : (
          <KeyForm />
        )}
      </Card>
    </main>
  );
}

function KeyForm() {
  const { signInWithKey } = useSession();
  const [key, setKey] = useState('');
  const [keep, setKeep] = useState(false);
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      await signInWithKey(key, keep);
    } finally {
      setBusy(false);
    }
  };

  return (
    <form onSubmit={submit}>
      <Field label="API key">
        <input
          className="input mono"
          type="password"
          name="key"
          autoComplete="off"
          spellCheck={false}
          autoFocus
          value={key}
          onChange={(e) => setKey(e.target.value)}
        />
      </Field>
      <label className="check">
        <input type="checkbox" checked={keep} onChange={(e) => setKeep(e.target.checked)} />
        Keep me signed in on this device
      </label>
      <Button type="submit" variant="primary" disabled={busy}>Sign in</Button>
    </form>
  );
}
