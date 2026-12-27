// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The quickstart's address: #/quickstart draws the sheet "Send your first call" over the Calls list, with the
// Calls tab lit. Closing it returns the person to where they opened it: Home, whose first-call step links here,
// or Calls or Traces, whose "Send a call" links do (their header and their empty list). The history holds the
// origin, the entry before this one, and closing goes back to it; an address opened from outside the app has
// none, and closing it leaves the person on Calls.
import { goBack } from '../../shell/route';
import type { ScreenDef } from '../../shell/screens';
import { Calls } from '../calls/Calls';
import { QuickstartSheet } from './Quickstart';

// The list behind the sheet has no filter. One object for every draw, so the list never reads it as a new address.
const NO_QUERY = new URLSearchParams();

export const screens: ScreenDef[] = [
  {
    path: 'quickstart',
    nav: 'calls',
    render: () => (
      <>
        <Calls query={NO_QUERY} />
        <QuickstartSheet onClose={() => goBack('#/calls')} />
      </>
    ),
  },
];
