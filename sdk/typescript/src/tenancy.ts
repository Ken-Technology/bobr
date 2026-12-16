// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Tenancy: the header form of a call's privacy requirement, and the admin helpers for tenant keys and stored picks.
import { BobrError } from "./errors.js";
import type { PrivacyNeed } from "./types.js";

// A region the SDK sends: 1 to 64 characters of a-z, 0-9 and -, starting with a letter or digit. A comma or = in a
// label would change the header's meaning; bobr checks the rest.
const regionLabel = /^[a-z0-9][a-z0-9-]{0,63}$/;

// privacyHeader is the header form of p: zdr, no-training, then region=<label> for each region in the order given,
// joined by ", "; "" when p requires nothing. A bad region throws invalid before anything is sent.
export function privacyHeader(p?: PrivacyNeed): string {
  if (!p) return "";
  const items: string[] = [];
  if (p.zdr) items.push("zdr");
  if (p.noTraining) items.push("no-training");
  for (const r of p.regions ?? []) {
    if (typeof r !== "string" || !regionLabel.test(r)) {
      throw new BobrError("invalid", `privacy region ${JSON.stringify(r)} must be lowercase letters, digits and dashes`, 0);
    }
    items.push(`region=${r}`);
  }
  return items.join(", ");
}

// Every admin write may carry a note (X-Bobr-Reason), and may name who it acts for and ask for a dry run.
export interface AuditOptions {
  reason?: string; // the change's note, sent as X-Bobr-Reason; optional
  onBehalfOf?: string; // sent as X-Bobr-On-Behalf-Of
  dryRun?: boolean; // sent as ?dry_run=true: bobr checks the write and stores nothing
}

// fallback: the operator's key serves when this one fails. exclusive: the tenant's key or an error.
export type TenantKeyMode = "fallback" | "exclusive";

// A tenant's key for one vendor, as bobr lists it. It never holds the key: hint is its last 4 characters.
export interface TenantKey {
  id: string;
  tenant: string;
  vendor: string;
  hint: string;
  verified: string; // ok or unverified
  mode: string; // fallback or exclusive
  privacy?: { zdr?: string; no_training?: string; regions?: string[]; evidence?: string };
  created_at: string;
  created_by: string;
  revoked_at?: string;
  health?: { last_ok_at?: string; last_error_at?: string; last_error_kind?: string; calls_30d: number };
}

// bobr's answer to a set, a mode change or a revoke: change is null when nothing changed.
export interface TenantKeyWrite {
  tenant_key: TenantKey;
  change: Record<string, unknown> | null;
}

export interface TenantKeyList {
  keys: TenantKey[];
  next_cursor: string;
}

// A stored pick: a model for a tenant, an entity or both, on an operation or a group.
export interface StoredPick {
  operation?: string;
  group?: string;
  tenant?: string;
  entity?: string;
  model: string;
  set_at?: string;
  set_by?: string;
}

export interface PickList {
  picks: StoredPick[];
  next_cursor: string;
}

// AdminSend is how the helpers reach bobr: one request with the client's key, never retried and
// never sent to a vendor. It answers bobr's JSON, or throws a BobrError (R4).
export type AdminSend = (method: string, path: string, query: Record<string, string | undefined>, body?: unknown, audit?: AuditOptions) => Promise<unknown>;

// segment is a tenant or a vendor as one path segment, escaped: a tenant may hold / or spaces. An empty name, "." or
// ".." throws invalid before anything is sent: fetch drops a dot segment from the path, so the request would reach
// another route (/admin/v1/tenants/../keys/<id> is /admin/v1/keys/<id>, an API key). Escaping the dots does not help:
// the URL standard reads %2e%2e as "..".
function segment(what: "tenant" | "vendor", name: string): string {
  if (typeof name !== "string" || name === "" || name === "." || name === "..") {
    throw new BobrError("invalid", `${what} must not be empty, . or ..`, 0);
  }
  return encodeURIComponent(name);
}

// keyPath is the route of a tenant's key for one vendor.
function keyPath(tenant: string, vendor: string): string {
  return `/admin/v1/tenants/${segment("tenant", tenant)}/keys/${segment("vendor", vendor)}`;
}

// A write's audit options; a caller with none sends no note.
function audit(o: AuditOptions | undefined): AuditOptions {
  return { reason: o?.reason ?? "", onBehalfOf: o?.onBehalfOf, dryRun: o?.dryRun };
}

// pickScope is the operation or group a pick write names, and refuses anything but exactly one.
function pickScope(p: { operation?: string; group?: string } | undefined): { operation?: string; group?: string } {
  const operation = p?.operation || undefined;
  const group = p?.group || undefined;
  if (!operation === !group) throw new BobrError("invalid", "set exactly one of operation and group", 0);
  return { operation, group };
}

// TenantKeys sets, lists and revokes tenants' own vendor keys. A key goes only in the body of the one request that
// sets it: the SDK keeps no copy and never puts it in an error.
export class TenantKeys {
  constructor(private readonly send: AdminSend) {}

  // set stores the tenant's key for a vendor: PUT /admin/v1/tenants/<tenant>/keys/<vendor>. Setting a tenant key
  // needs the admin role or the tenant_keys grant; bobr checks it.
  async set(tenant: string, vendor: string, opts: AuditOptions & { key: string; verify?: boolean; mode?: TenantKeyMode;
    privacy?: { zdr?: "account"; noTraining?: "account"; regions?: string[]; evidence?: string } }): Promise<TenantKeyWrite> {
    const path = keyPath(tenant, vendor);
    const body: Record<string, unknown> = { key: opts?.key };
    if (opts?.verify !== undefined) body.verify = opts.verify;
    if (opts?.mode !== undefined) body.mode = opts.mode;
    const p = opts?.privacy;
    if (p) {
      const claims: Record<string, unknown> = {};
      if (p.zdr !== undefined) claims.zdr = p.zdr;
      if (p.noTraining !== undefined) claims.no_training = p.noTraining;
      if (p.regions !== undefined) claims.regions = p.regions;
      if (p.evidence !== undefined) claims.evidence = p.evidence;
      body.privacy = claims;
    }
    try {
      return (await this.send("PUT", path, {}, body, audit(opts))) as TenantKeyWrite;
    } catch (e) {
      // bobr never echoes a key; a proxy in front of it might. The key stays out of the error either way.
      const key = opts?.key;
      if (e instanceof BobrError && typeof key === "string" && key !== "" && e.message.includes(key)) {
        throw new BobrError(e.code, e.message.replaceAll(key, "<the key>"), e.status, { retryAfterMs: e.retryAfterMs, callId: e.callId, retryable: e.retryable });
      }
      throw e;
    }
  }

  // setMode changes the live key's mode in place: PATCH /admin/v1/tenants/<tenant>/keys/<vendor>.
  async setMode(tenant: string, vendor: string, mode: TenantKeyMode, opts: AuditOptions): Promise<TenantKeyWrite> {
    if (mode !== "fallback" && mode !== "exclusive") throw new BobrError("invalid", "mode must be fallback or exclusive", 0);
    return (await this.send("PATCH", keyPath(tenant, vendor), {}, { mode }, audit(opts))) as TenantKeyWrite;
  }

  // list answers one page of live keys: one tenant's, or with no tenant every tenant's of the project.
  async list(tenant?: string, opts: { vendor?: string; limit?: number; cursor?: string } = {}): Promise<TenantKeyList> {
    const path = tenant ? `/admin/v1/tenants/${segment("tenant", tenant)}/keys` : "/admin/v1/tenant-keys";
    const query = { vendor: opts.vendor, limit: opts.limit === undefined ? undefined : String(opts.limit), cursor: opts.cursor };
    return (await this.send("GET", path, query)) as TenantKeyList;
  }

  // revoke revokes the tenant's live key for a vendor: DELETE /admin/v1/tenants/<tenant>/keys/<vendor>.
  async revoke(tenant: string, vendor: string, opts: AuditOptions): Promise<TenantKeyWrite> {
    return (await this.send("DELETE", keyPath(tenant, vendor), {}, undefined, audit(opts))) as TenantKeyWrite;
  }
}

// Picks stores, lists and deletes picks: a model from an operation's or a group's allow-list, for a tenant, an
// entity or both. A stored pick never fails a call: one that is no longer allowed is ignored.
export class Picks {
  constructor(private readonly send: AdminSend) {}

  // set stores a pick: PUT /admin/v1/picks.
  async set(p: AuditOptions & { operation?: string; group?: string; tenant?: string; entity?: string; model: string }): Promise<unknown> {
    const scope = pickScope(p);
    const body: Record<string, unknown> = { ...scope };
    if (p.tenant) body.tenant = p.tenant;
    if (p.entity) body.entity = p.entity;
    if (p.model) body.model = p.model;
    return this.send("PUT", "/admin/v1/picks", {}, body, audit(p));
  }

  // list answers one page of stored picks: GET /admin/v1/picks.
  async list(q: { tenant?: string; entity?: string; operation?: string; group?: string; limit?: number; cursor?: string } = {}): Promise<PickList> {
    const query = {
      tenant: q.tenant, entity: q.entity, operation: q.operation, group: q.group,
      limit: q.limit === undefined ? undefined : String(q.limit), cursor: q.cursor,
    };
    return (await this.send("GET", "/admin/v1/picks", query)) as PickList;
  }

  // delete deletes one stored pick: DELETE /admin/v1/picks with its scope in the query.
  async delete(p: AuditOptions & { operation?: string; group?: string; tenant?: string; entity?: string }): Promise<unknown> {
    const scope = pickScope(p);
    return this.send("DELETE", "/admin/v1/picks", { ...scope, tenant: p.tenant || undefined, entity: p.entity || undefined }, undefined, audit(p));
  }
}
