// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The registry screens: operations, models, vendors and the project's settings, each a tab of its
// section in web/src/shell/sections.ts.
import './registry.css';
import type { ScreenDef } from '../../shell/screens';
import { AccessPage } from './Access';
import { ModelList, ModelPage } from './Models';
import { OperationPage, type OpTab } from './Operation';
import { OperationList } from './Operations';
import { useRegistry } from './registry';
import { SettingsPage } from './Settings';
import { VendorPage } from './VendorPage';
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

function ModelsScreen({ rest, query }: { rest: string[]; query: URLSearchParams }) {
  const r = useRegistry();
  return rest.length ? <ModelPage key={rest[0]} r={r} name={rest[0]} /> : <ModelList r={r} query={query} />;
}

function VendorsScreen({ rest, query }: { rest: string[]; query: URLSearchParams }) {
  const r = useRegistry();
  return rest.length ? <VendorPage key={rest[0]} r={r} name={rest[0]} /> : <VendorList r={r} query={query} />;
}

function SettingsScreen() {
  return <SettingsPage r={useRegistry()} />;
}

function AccessScreen() {
  return <AccessPage r={useRegistry()} />;
}

export const screens: ScreenDef[] = [
  { path: 'operations', render: (rest, query) => <div className="rg"><OperationsScreen rest={rest} query={query} /></div> },
  { path: 'models', render: (rest, query) => <div className="rg"><ModelsScreen rest={rest} query={query} /></div> },
  { path: 'vendors', render: (rest, query) => <div className="rg"><VendorsScreen rest={rest} query={query} /></div> },
  { path: 'settings', render: () => <div className="rg"><SettingsScreen /></div> },
  { path: 'access', render: () => <div className="rg"><AccessScreen /></div> },
];
