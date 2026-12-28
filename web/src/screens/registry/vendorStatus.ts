// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A vendor's status, on the Vendors list and in a vendor's header: how bobr's last check of the vendor's model
// list went. It is the one state bobr holds about a vendor (GET /admin/v1/catalog/sources, the vendors source,
// as Settings > Upstream changes reads it), read with what the gateway knows of its keys (a billing hold) and the
// inbox of its last change, so one mark says the vendor's whole state and the row and the header say why it is not
// green. The tone is the kit's (ui/status.ts): this file gives the status statusOf reads, or the tone itself where
// no status string says it, and the words a person reads with the icon.
import { ago, count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import type { StatusTone } from '../../ui/status';
import type { VendorHold } from '../capacity/capacity';
import { SOURCES, type Source, type VendorList, vendorState } from '../upstream/sources';
import { holdFor } from './Load';

export interface VendorStatus {
  value: string | undefined; // what statusOf reads: 'ok', 'failed', or undefined for no status
  label: string | undefined; // the icon's name on the list, the whole sentence; undefined leaves the kit's "No status"
  word: string; // the short words beside the icon in a vendor's header; '' draws no mark there
  tone?: StatusTone; // the mark's tone when the checks alone do not say it (a refused key, a change that waits)
  why?: string; // why the mark is not green, for the row to say after the vendor's name; '' when it has no reason to give
  inbox?: boolean; // the reason is a change that waits in the inbox: the row's words open it there
}

// VendorMore is what a vendor's status reads beyond the check of its model list: the billing holds on the keys bobr
// uses for it (GET /admin/v1/capacity; any vendor's, the function keeps those of vendor, else of the check's), and
// the kind of the last change bobr saw there while it waits for a person ("Price change", vendorSeen.ts).
export interface VendorMore { vendor?: string; holds?: VendorHold[]; waiting?: string }

// vendorStatus reads one vendor's state, the worst first, so the mark never says a green "Checked" over a refused
// account: the operator key held (red: calls skip the vendor), the model list check failing (red), tenants' own keys
// held (amber: those tenants' calls skip it), a change that waits for a person (amber), then how the last check
// went. loaded says the checks were read: a vendor in none of them has no list to check. why is the reason in a few
// words for a row: the row says a state once, after the vendor's name, so a change that waits is said there too and
// not beside its time. A vendor with a worse state and a change that waits says both: the worse one is the reason,
// the label ends on the wait, and the row says the wait beside the change (inbox is then not set). A hold that has
// ended is no hold: the list is open longer than a hold lasts.
export function vendorStatus(check: VendorList | undefined, loaded: boolean, now = new Date(), more: VendorMore = {}): VendorStatus {
  const vendor = more.vendor ?? check?.vendor;
  const holds = (more.holds ?? []).filter((h) => h.vendor === vendor && Date.parse(h.held_until) > now.getTime());
  const waits = more.waiting ? `${more.waiting} needs you` : undefined;
  // also is the wait as a label of another state ends on it.
  const also = waits ? ` ${waits}, in the inbox.` : '';
  const operator = holds.find((h) => h.key_id === '');
  if (operator) {
    const word = operator.reason === 'billing' ? 'Account has no money' : 'Held by bobr';
    const said = operator.reason === 'billing'
      ? `${operator.vendor} said its account has no money ${ago(operator.set_at, now)}.`
      : `bobr held it (${operator.reason}) ${ago(operator.set_at, now)}.`;
    return { value: 'failed', tone: 'fail', label: `${said} Calls skip it ${holdFor(operator, now)}.${also}`, word, why: word };
  }
  const text = check ? vendorState(check, now).text : undefined;
  if (check && check.failures > 0) return { value: 'failed', tone: 'fail', label: `${text}${also}`, word: 'Model list check failing', why: 'Model list check failing' };
  if (holds.length) {
    // billing is the only reason the server writes; a hold for another says held, as the operator key's does.
    const money = holds.every((h) => h.reason === 'billing');
    const one = holds.length === 1;
    const word = `${one ? '1 tenant key' : `${count(holds.length)} tenant keys`} ${money ? (one ? 'has no money' : 'have no money') : (one ? 'is held' : 'are held')}`;
    return { value: undefined, tone: 'warn', label: `${word}: their calls skip this vendor.${also}`, word, why: word };
  }
  if (waits) return { value: undefined, tone: 'warn', label: `${waits}, in the inbox.`, word: waits, why: waits, inbox: true };
  if (!check) return { value: undefined, label: loaded ? 'No model list to check' : undefined, word: '', why: '' };
  return { value: check.last_ok_at ? 'ok' : undefined, label: text, word: text ?? '', why: '' };
}

// useVendorChecks reads the vendors source's state of each vendor's list. While it reads, or when it fails,
// of() gives nothing and loaded is false.
export function useVendorChecks(): { of(vendor: string): VendorList | undefined; loaded: boolean } {
  const sources = useApi<{ sources: Source[] }>(SOURCES);
  const lists = sources.data?.sources.find((s) => s.kind === 'vendors')?.vendors;
  return { of: (vendor) => lists?.find((v) => v.vendor === vendor), loaded: sources.data !== undefined };
}
