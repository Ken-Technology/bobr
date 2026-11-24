// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The registry screens: operations, models, vendors and the project's settings. Settings is not a
// nav entry: the shell keeps it as the sidebar's footer link.
import './registry.css';
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { ModelList, ModelPage } from './Models';
import { OperationPage, type OpTab } from './Operation';
import { OperationList } from './Operations';
import { useRegistry } from './registry';
import { SettingsPage } from './Settings';
import { VendorList } from './Vendors';

// Each screen stays mounted while its path stays the same, so moving between a list and one of
// its objects keeps the registry it has read.
function OperationsScreen({ rest, query }: { rest: string[]; query: URLSearchParams }) {
  const r = useRegistry();
  if (!rest.length) return <OperationList r={r} query={query} />;
  const tab: OpTab = rest[1] === 'route' || rest[1] === 'changes' ? rest[1] : 'overview';
  // Keyed by name: another operation starts with its editor closed.
  return <OperationPage key={rest[0]} r={r} name={rest[0]} tab={tab} />;
}

function ModelsScreen({ rest }: { rest: string[] }) {
  const r = useRegistry();
  return rest.length ? <ModelPage key={rest[0]} r={r} name={rest[0]} /> : <ModelList r={r} />;
}

function VendorsScreen() {
  return <VendorList r={useRegistry()} />;
}

function SettingsScreen() {
  return <SettingsPage r={useRegistry()} />;
}

export const screens: ScreenDef[] = [
  { path: 'operations', render: (rest, query) => <div className="rg"><OperationsScreen rest={rest} query={query} /></div> },
  { path: 'models', render: (rest) => <div className="rg"><ModelsScreen rest={rest} /></div> },
  { path: 'vendors', render: () => <div className="rg"><VendorsScreen /></div> },
  { path: 'settings', render: () => <div className="rg"><SettingsScreen /></div> },
];

export const nav: NavEntry[] = [
  { path: 'operations', label: 'Operations', icon: 'ops', order: 20, bar: true },
  { path: 'models', label: 'Models', icon: 'model', order: 30, bar: true },
  { path: 'vendors', label: 'Vendors', icon: 'vendor', order: 40 },
];
