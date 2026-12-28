// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Integrations > Observability, #/observability: the exporters and the ingest. Its channels
// page, #/channels, is Settings > Notifications > Channels. An address under either that names no page, such as
// #/observability/exporters/x, says so (NothingHere.tsx).
import './observability.css';
import type { ScreenDef } from '../../shell/screens';
import { ChannelsPage } from './ChannelsPage';
import { NothingHere } from './NothingHere';
import { Observability } from './Observability';

const TABS = ['exporters', 'ingest'];
const isTab = (rest: string[]) => rest.length === 0 || (rest.length === 1 && TABS.includes(rest[0]));

export const screens: ScreenDef[] = [
  { path: 'observability', render: (rest, query) => (isTab(rest) ? <Observability tab={rest[0]} query={query} /> : <NothingHere />) },
  { path: 'channels', render: (rest, query) => (rest.length ? <NothingHere /> : <ChannelsPage query={query} />) },
];
