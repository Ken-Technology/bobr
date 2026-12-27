// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A vendor's status, on the Vendors list and in a vendor's header: how bobr's last check of the vendor's model
// list went. It is the one state bobr holds about a vendor (GET /admin/v1/catalog/sources, the vendors source,
// as Settings > Upstream changes reads it). The tone is the kit's (ui/status.ts): this file gives the status
// statusOf reads, and the words a person reads with the icon.
import { useApi } from '../../lib/useApi';
import { SOURCES, type Source, type VendorList, vendorState } from '../upstream/sources';

export interface VendorStatus {
  value: string | undefined; // what statusOf reads: 'ok', 'failed', or undefined for no status
  label: string | undefined; // the icon's name on the list, the whole sentence; undefined leaves the kit's "No status"
  word: string; // the short words beside the icon in a vendor's header; '' draws no mark there
}

// vendorStatus reads one vendor's check. loaded says the checks were read: a vendor in none of them has no list to check.
export function vendorStatus(check: VendorList | undefined, loaded: boolean, now = new Date()): VendorStatus {
  if (!check) return { value: undefined, label: loaded ? 'No model list to check' : undefined, word: '' };
  const text = vendorState(check, now).text;
  if (check.failures > 0) return { value: 'failed', label: text, word: 'Model list check failing' };
  return { value: check.last_ok_at ? 'ok' : undefined, label: text, word: text };
}

// useVendorChecks reads the vendors source's state of each vendor's list. While it reads, or when it fails,
// of() gives nothing and loaded is false.
export function useVendorChecks(): { of(vendor: string): VendorList | undefined; loaded: boolean } {
  const sources = useApi<{ sources: Source[] }>(SOURCES);
  const lists = sources.data?.sources.find((s) => s.kind === 'vendors')?.vendors;
  return { of: (vendor) => lists?.find((v) => v.vendor === vendor), loaded: sources.data !== undefined };
}
