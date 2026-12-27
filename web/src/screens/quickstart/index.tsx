// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The quickstart's address: #/quickstart draws the sheet "Send your first call" over the page it was opened from.
// Opened from Home, whose first-call step links here, Home stays behind it and stays lit in the sidebar. Opened
// from anywhere else (the "Send a call" links of Calls and Traces), or from the address alone, the Calls list is
// behind it with the Calls tab lit.
//
// Closing it returns the person to where they opened it: the history holds the origin, the entry before this one,
// and closing goes back to it. An address opened from outside the app has none: closing puts Calls in the place of
// the sheet's entry, so Back never opens the sheet again.
//
// The way picked is in the address (?with=openai), put in place of the entry, so a reload keeps it and Back still
// leaves the sheet.
import { type ReactElement, useEffect } from 'react';
import { cameFrom, closeSheet, goBack, href, parseHash, replaceHash } from '../../shell/route';
import type { ScreenDef } from '../../shell/screens';
import { Calls } from '../calls/Calls';
import { Home } from '../home/Home';
import { QuickstartSheet } from './Quickstart';
import { type How, howOf } from './snippets';

// The list behind the sheet has no filter. One object for every draw, so the list never reads it as a new address.
const NO_QUERY = new URLSearchParams();

// The router knows the origin only while the entry is new (shell/route cameFrom). The entry keeps it in its own
// state under FROM, so a reload, and Back from the call the sheet opened, still draw the page it was opened from.
const FROM = 'bobrQuickstartFrom';

// origin is the address the sheet was opened from, undefined when it was opened from the address alone.
function origin(): string | undefined {
  const state: unknown = history.state;
  const kept = state && typeof state === 'object' ? (state as Record<string, unknown>)[FROM] : undefined;
  return typeof kept === 'string' ? kept : cameFrom();
}

// behind is the page under the sheet, by its tab: Home when the sheet was opened from Home, else Calls.
function behind(): 'home' | 'calls' {
  const from = origin();
  return from !== undefined && parseHash(new URL(from, location.href).hash).path === 'home' ? 'home' : 'calls';
}

// close goes back to the page the sheet was opened from, and to Calls, in the sheet's place, when the address alone
// opened it. The router's closeSheet does both while it knows the origin itself; after a reload only the entry does.
function close(): void {
  const from = origin();
  if (from !== undefined && cameFrom() === undefined) goBack(href('calls'));
  else closeSheet(from === undefined ? href('calls') : new URL(from, location.href).hash);
}

function Quickstart({ query }: { query: URLSearchParams }): ReactElement {
  // Kept once, when the entry is new: every later draw of this entry reads it from the entry.
  useEffect(() => {
    const from = origin();
    const state: unknown = history.state;
    if (from !== undefined) history.replaceState({ ...(state && typeof state === 'object' ? state : {}), [FROM]: from }, '');
  }, []);
  const pick = (how: How) => replaceHash(`${href('quickstart')}?with=${how}`);
  return <QuickstartSheet onClose={close} how={howOf(query.get('with'))} onHow={pick} home={behind() === 'home'} />;
}

export const screens: ScreenDef[] = [
  {
    path: 'quickstart',
    // The tab the sidebar lights is the page behind the sheet, asked at each draw of the shell.
    nav: behind,
    // And the shell keeps that page as it is under the sheet: a Home the sheet was opened from is not drawn anew
    // and reads nothing again while the sheet is open. Home reads again itself when the sheet closes (home/Home.tsx).
    // The page comes first here, as its own screen draws it.
    over: behind,
    render: (_rest, query) => (
      <>
        {behind() === 'home' ? <Home /> : <Calls query={NO_QUERY} />}
        <Quickstart query={query} />
      </>
    ),
  },
];
