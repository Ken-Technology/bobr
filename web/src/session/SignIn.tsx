// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type FormEvent, type ReactNode, useState } from 'react';
import { money, percent } from '../lib/format';
import { type Theme, useTheme } from '../shell/theme';
import { Chip, CostChip, DurationChip } from '../ui/Chip';
import { StatusMark } from '../ui/StatusIcon';
import { Button, Field, Icon, type IconName, Mark, Segmented } from '../ui/kit';
import { useSession } from './session';
import './signin.css';

// The quota of the third point's example: what is used, of the limit.
const USED = 4050;
const LIMIT = 5000;

// SignIn is the only screen before signing in. At the left it says what bobr is, each point with a row as the app
// draws it; at the right is the sign-in: single sign-on in oidc mode, an API key in key mode. On a phone the sign-in
// is first, and each row is one line: the two rows too long for it leave out a chip (hide-phone). Its theme switch reads the theme, so the page follows the device when its setting changes, as the app
// does once signed in.
export function SignIn() {
  const s = useSession();
  return (
    <main className="auth">
      <div className="auth-about">
        <Brand size={28} />
        <h1>One place for every AI call</h1>
        <ul className="auth-pts">
          <Point icon="fallback" title="Route and fall back">
            <Example>
              <StatusMark value="error" />
              <Chip icon="model" mono outline>large-1</Chip>
              <span>on</span>
              <Chip icon="vendor">fake-a</Chip>
              <Chip tone="fail">timeout</Chip>
            </Example>
            <Example>
              <StatusMark value="ok" />
              <span>fell back to</span>
              <Chip icon="vendor">fake-b</Chip>
              <DurationChip ms={1200} />
            </Example>
          </Point>
          <Point icon="trace" title="See every call and trace">
            <Example>
              <Kind icon="bot" />
              <span>invoke_agent support-bot</span>
              <span className="hide-phone"><DurationChip ms={3700} size="sm" /></span>
              <CostChip usd={0.03} size="sm" />
            </Example>
            <Example step>
              <Kind icon="model" />
              <span>chat <span className="mono">large-1</span></span>
              <DurationChip ms={1200} size="sm" />
              <CostChip usd={0.01} size="sm" />
            </Example>
            <Example step>
              <Kind icon="tool" />
              <span>execute_tool <span className="mono">lookup_order</span></span>
              <DurationChip ms={210} size="sm" />
            </Example>
          </Point>
          <Point icon="budget" title="Budgets that hold">
            <Example>
              <span>support-bot</span>
              <span className="auth-bar"><i style={{ width: percent(USED / LIMIT) }} /></span>
              <span>{money(USED)} of {money(LIMIT)}</span>
              <Chip tone="warn" size="sm" className="hide-phone">{percent(USED / LIMIT)}</Chip>
            </Example>
          </Point>
        </ul>
      </div>
      <div className="auth-side">
        <ThemeSwitch />
        <div className="auth-card">
          <Brand size={24} />
          <h2>Sign in</h2>
          <p className="auth-lead">
            {s.mode === 'oidc' ? 'Use your work account.' : 'Paste an API key with the read role or higher.'}
          </p>
          {s.message && <div className="auth-msg" role="alert">{s.message}</div>}
          {s.mode === 'oidc' ? (
            <a className="btn pri" href="/auth/login">Continue with single sign-on</a>
          ) : (
            <KeyForm />
          )}
          <p className="auth-foot">Signing in to <span className="mono">{location.origin}</span></p>
        </div>
      </div>
    </main>
  );
}

// Brand is the mark and the name. The sheet shows the one of the left half at desktop width and the one of the
// card on a phone.
function Brand({ size }: { size: number }) {
  return (
    <div className="auth-brand">
      <Mark size={size} />
      <span className="auth-word">bobr</span>
    </div>
  );
}

// Point is one thing bobr does: its title, and under it its example rows.
function Point({ icon, title, children }: { icon: IconName; title: string; children: ReactNode }) {
  return (
    <li className="auth-pt">
      <b><Icon name={icon} size={16} />{title}</b>
      {children}
    </li>
  );
}

// Example is a row as the app draws one, with invented names. It is a picture, so a screen reader skips it. step is
// a row under another, as a step of a trace is.
function Example({ step, children }: { step?: boolean; children: ReactNode }) {
  return <div className={step ? 'auth-ex auth-in' : 'auth-ex'} aria-hidden="true">{children}</div>;
}

// Kind is the box a trace row starts with: what the step is, as an icon.
function Kind({ icon }: { icon: IconName }) {
  return <span className="auth-kind"><Icon name={icon} size={12} /></span>;
}

// ThemeSwitch is the app's theme switch as two icons: a person can pick the theme before signing in.
function ThemeSwitch() {
  const [theme, setTheme] = useTheme();
  return (
    <Segmented<Theme>
      className="auth-theme"
      label="Theme"
      iconOnly
      value={theme}
      onChange={setTheme}
      options={[
        { value: 'light', title: 'Light theme', label: <Icon name="sun" size={14} /> },
        { value: 'dark', title: 'Dark theme', label: <Icon name="moon" size={14} /> },
      ]}
    />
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
