// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The families screens' rules: which notices are a family's, which move each belongs to, and
// how a change of the monthly cost and an eval run read.
import { money } from '../../lib/format';
import { valueLine } from '../../lib/valueWords';
import { href } from '../../shell/route';
import type { ApiObject, FamilySpec, FamilyStatus, Follow, Move, Notice } from './types';

// CATALOG_TABS are the catalog screen's scope switch, kept with it. The families list no longer draws it: Families
// is a tab of Models. The name stays for what imports it from here.
export { CATALOG_TABS } from '../catalog/catalog';

// newestFirst orders by created_at, newest first, and by id between rows of the same time.
function newestFirst(a: { id: number; created_at: string }, b: { id: number; created_at: string }): number {
  return Date.parse(b.created_at) - Date.parse(a.created_at) || b.id - a.id;
}

// familyNotices is the family.* notices about the family name: subject family:<name>, or
// family:<name>:<identity> for a waiting or held model. Newest first.
export function familyNotices(all: Notice[], name: string): Notice[] {
  const subject = `family:${name}`;
  return all
    .filter((n) => n.type.startsWith('family.') && (n.subject === subject || n.subject.startsWith(`${subject}:`)))
    .sort(newestFirst);
}

// byMove gives each notice to the move its data.move_id names, when that move is listed; else to
// the newest move made at or before it, and a notice older than every move goes to before. Every
// move has a list, possibly empty. Each list is newest first.
export function byMove(moves: Move[], notices: Notice[]): { before: Notice[]; of: Map<Move['id'], Notice[]> } {
  const sorted = [...moves].sort(newestFirst);
  const of = new Map<Move['id'], Notice[]>(moves.map((m) => [m.id, []]));
  const before: Notice[] = [];
  for (const n of [...notices].sort(newestFirst)) {
    const named = of.get((n.data as { move_id?: unknown } | undefined)?.move_id as Move['id']);
    if (named) {
      named.push(n);
      continue;
    }
    const at = Date.parse(n.created_at);
    const m = sorted.find((m) => Date.parse(m.created_at) <= at);
    if (m) of.get(m.id)!.push(n);
    else before.push(n);
  }
  return { before, of };
}

// signedMoney is money with a "+" before a rise: "+$1.20"; money already writes "-".
export function signedMoney(n: number): string {
  return n > 0 ? `+${money(n)}` : money(n);
}

// changeText is a change of the monthly cost, "+$0.0192 a month", or "unknown".
export function changeText(e?: { delta_monthly_usd?: number | null } | null): string {
  const d = e?.delta_monthly_usd;
  return typeof d === 'number' && Number.isFinite(d) ? `${signedMoney(d)} a month` : 'unknown';
}

// familySpec is a family object's spec.
export function familySpec(o: ApiObject): FamilySpec {
  return o.spec as unknown as FamilySpec;
}

// familyPath is the path of a family route: familyPath('swift', 'status') is
// /admin/v1/families/swift/status.
export function familyPath(name: string, what: 'status' | 'moves' | 'move' | 'revert'): string {
  return `/admin/v1/families/${encodeURIComponent(name)}/${what}`;
}

// objectPath is the path of the family object name.
export function objectPath(name: string): string {
  return `/admin/v1/objects/family/${encodeURIComponent(name)}`;
}

// editRole is the role that changes, moves or reverts a family: admin when it is locked.
export function editRole(spec: FamilySpec): 'change' | 'admin' {
  return spec.locked ? 'admin' : 'change';
}

// followOf is what the switch shows: latest only when follow is latest.
export function followOf(spec: FamilySpec): Follow {
  return spec.follow === 'latest' ? 'latest' : 'off';
}

// familyState is a family's state as its status mark says it: the grey slash while following is off, amber while
// a newer member waits, green while it follows the latest release. A family that follows nothing waits for
// nothing: the server still names the newer member its checks hold, and the page shows it, but the mark does not
// warn about a move nobody asked for. No status string of the API says this (the kit's statusOf reads those), so
// the tone and the words are worked out here, for the list and the family page.
export function familyState(spec: FamilySpec, status?: FamilyStatus): { tone: 'ok' | 'warn' | 'off'; label: string } {
  if (followOf(spec) !== 'latest') return { tone: 'off', label: 'Not following' };
  if (status?.waiting) return { tone: 'warn', label: `Waiting for ${status.waiting.model}` };
  return { tone: 'ok', label: 'Following the latest release' };
}

// evalText is one line for an eval run a move started: "support.reply: done" from its operation
// and its state, else the run in words (valueLine), cut to 80 characters. The state is status when the
// run has one as a string; else failed, done (with the gate's answer) or running.
export function evalText(e: unknown): string {
  if (e && typeof e === 'object') {
    const r = e as Record<string, unknown>;
    let state: string | undefined;
    if (typeof r.status === 'string') state = r.status;
    else if (typeof r.error === 'string' && r.error) state = `failed: ${r.error}`;
    else if (r.done === true) state = typeof r.gate === 'string' && r.gate ? `done, gate ${r.gate}` : 'done';
    else if (r.done === false) state = 'running';
    if (typeof r.operation === 'string' && state) return `${r.operation}: ${state}`;
  }
  return valueLine(e, 80);
}

// catalogHref is the catalog page of an identity: acme/swift-3 is #/catalog/acme/swift-3.
export function catalogHref(identity: string): string {
  return href('catalog', ...identity.split('/'));
}

// catalogFamilyHref is the catalog filtered to one catalog family.
export function catalogFamilyHref(family: string): string {
  return `#/catalog?${new URLSearchParams({ family })}`;
}
