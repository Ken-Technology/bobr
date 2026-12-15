// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Integrations, #/observability: the exporters and the ingest. Its channels page,
// #/channels, is a part of Settings > Notifications and lights that tab.
import './observability.css';
import type { ScreenDef } from '../../shell/screens';
import { ChannelsPage } from './ChannelsPage';
import { Observability } from './Observability';

export const screens: ScreenDef[] = [
  { path: 'observability', render: (rest) => <Observability tab={rest[0]} /> },
  { path: 'channels', nav: 'alerts', render: () => <ChannelsPage /> },
];
