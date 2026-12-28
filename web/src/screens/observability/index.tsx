// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Integrations > Observability, #/observability: the exporters and the ingest. Its channels
// page, #/channels, is Settings > Notifications > Channels. An address under either that names no page, such as
// #/observability/exporters/x, is the shell's "Nothing here" (shell/claims.ts), as under every page.
import './observability.css';
import type { ScreenDef } from '../../shell/screens';
import { ChannelsPage } from './ChannelsPage';
import { Observability } from './Observability';

export const screens: ScreenDef[] = [
  { path: 'observability', render: (rest, query) => <Observability tab={rest[0]} query={query} /> },
  { path: 'channels', render: (_rest, query) => <ChannelsPage query={query} /> },
];
