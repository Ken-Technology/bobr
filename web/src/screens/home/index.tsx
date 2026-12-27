// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Home: #/home, the first section and the page an empty address opens.
import type { ScreenDef } from '../../shell/screens';
import { Home } from './Home';
import './home.css';

export const screens: ScreenDef[] = [{ path: 'home', render: () => <Home /> }];
