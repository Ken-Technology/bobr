// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The tenants screens: #/tenants lists them, #/tenants/<tenant> opens one. The shell decodes each
// path segment, so rest[0] is the tenant as calls name it.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { TenantDetail } from './TenantDetail';
import { Tenants } from './Tenants';
import './tenants.css';

export const screens: ScreenDef[] = [
  { path: 'tenants', render: (rest) => <div className="tn">{rest.length ? <TenantDetail key={rest[0]} tenant={rest[0]} /> : <Tenants />}</div> },
];

export const nav: NavEntry[] = [{ path: 'tenants', label: 'Tenants', icon: 'users', order: 42 }];
