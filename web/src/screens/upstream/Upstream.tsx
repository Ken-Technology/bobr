// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Upstream changes: what bobr does with each kind of change it finds upstream, for the project and
// per vendor, and says when no vendor follows catalog prices. The project's rules live on the settings object
// (catalog.upstream), a vendor's on the vendor.
import { Fragment, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ApiObject, SettingsSpec, VendorSpec } from '../../api/types';
import { NONE } from '../../lib/format';
import { editRole, headerProblem, useObjects, writeObject } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { ConfirmDialog } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, Segmented } from '../../ui/kit';
import { toast } from '../../ui/Toast';
import { specOf } from '../registry/registry';
import { inboxHref } from '../inbox/links';
import { followsCatalogPrices, noPriceWhy } from '../registry/VendorsBulk';
import { type Rule, type RuleKind, RULE_KINDS, RULE_SHORT, RULE_WORDS, RULES, ruleOf, ruleSentence, withProjectRule } from './rules';
import { SourcesCard } from './Sources';
import { SEP, STATS, type Stats, statParts } from './sources';
import { VendorRulesDialog } from './VendorRules';

const labelOf = (kind: RuleKind) => RULE_KINDS.find((k) => k.kind === kind)!.label;

// Counted draws a rule row's last 30 days: each count an inbox tab lists links there, filtered to the kind. The dash
// (loading) is faint. A phone hides the table's head, so the cell names its column there.
function Counted({ stats, kind }: { stats: Stats | undefined; kind: string }) {
  const s = statParts(stats, kind);
  return (
    <>
      <span className="up-lbl">Last 30 days: </span>
      {s === NONE ? <span className="faint">{NONE}</span> : typeof s === 'string' ? s : (
        <>
          {s.seen}:{' '}
          {s.parts.map((p, i) => (
            <Fragment key={p.text}>
              {i > 0 && SEP}
              {p.state ? <a className="link" href={inboxHref({ state: p.state, kind })}>{p.text}</a> : p.text}
            </Fragment>
          ))}
        </>
      )}
    </>
  );
}

const CONFLICT = "Someone else changed the project's settings meanwhile. Change rule again to set it on their latest version.";

export function UpstreamPage() {
  const session = useSession();
  const admin = can(session, editRole('settings'));
  const vendorAdmin = can(session, editRole('vendor'));
  const settings = useObjects('settings');
  const vendors = useObjects('vendor');
  const stats = useApi<Stats>(STATS);
  const project = settings.data?.find((o) => o.name === 'project');
  const spec = specOf<SettingsSpec>(project);
  const rules = spec.catalog?.upstream;
  // noneFollows: the project has vendors and no catalog price can reach any of them, whatever the rules say.
  const vendorSpecs = (vendors.data ?? []).map((v) => specOf<VendorSpec>(v));
  const noneFollows = vendorSpecs.length > 0 && !vendorSpecs.some((v) => followsCatalogPrices(v, ruleOf(rules, 'price_change')));
  const anyBound = vendorSpecs.some((v) => v.catalog);
  const [pending, setPending] = useState<{ kind: RuleKind; rule: Rule }>();
  // editing is the vendor's name, so the dialog gets the vendor as the list reads it now: after a reload, its
  // latest version.
  const [editing, setEditing] = useState<string>();
  const editingVendor = editing === undefined ? undefined : vendors.data?.find((v) => v.name === editing);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const close = () => {
    setPending(undefined);
    setError(undefined);
  };
  const save = async (note: string) => {
    if (!pending || busy) return;
    const problem = note ? headerProblem(note) : undefined;
    if (problem) return setError(problem);
    setBusy(true);
    setError(undefined);
    try {
      // No settings object yet: version 0 creates it.
      await writeObject('settings', 'project', withProjectRule(spec, pending.kind, pending.rule),
        { expectedVersion: project?.version ?? 0, reason: note || undefined });
      toast(`Changed the rule for ${labelOf(pending.kind).toLowerCase()} to ${RULE_SHORT[pending.rule]}.`);
      close();
    } catch (e) {
      // conflict is a version conflict: the reload gives the next try the new version and spec. A 409
      // check_failed is a refusal its message explains.
      const stale = e instanceof ApiError && e.status === 409 && e.code === 'conflict';
      setError(stale ? CONFLICT : (e as Error).message);
      settings.reload();
    } finally {
      setBusy(false);
    }
  };

  const columns: Column<ApiObject>[] = [
    { key: 'vendor', header: 'Vendor', cell: (v) => <EntityLink kind="vendor" name={v.name} preview={false} /> },
    ...RULE_KINDS.map((k): Column<ApiObject> => ({
      key: k.kind,
      header: k.label,
      cell: (v) => {
        const spec = specOf<VendorSpec>(v);
        const none = k.kind === 'price_change' ? noPriceWhy(spec) : undefined;
        // A vendor bobr never writes a price for differs from the project's rule, so it reads in the text color. With no
        // catalog settings it is never asked either: its price changes are ignored.
        if (none) return <span className="up-own" title={none.why}>{spec.catalog ? none.short : 'Ignored: no catalog price'}</span>;
        const own = spec.upstream?.[k.kind];
        if (own) return <span className="up-own">{RULE_WORDS[own]}</span>;
        const project = RULE_WORDS[ruleOf(rules, k.kind)];
        return <span className="faint" title={`The project's rule: ${project}`}>Same as project</span>;
      },
    })),
  ];
  if (vendorAdmin) {
    columns.push({
      key: 'edit', header: '', align: 'right', phoneAside: true,
      cell: (v) => <Button size="sm" variant="ghost" aria-label={`Edit rules for ${v.name}`} onClick={() => setEditing(v.name)}>Edit</Button>,
    });
  }

  const failed = settings.error ?? vendors.error;
  let body = null;
  if (failed) {
    body = <ErrorState error={failed} onRetry={() => { settings.reload(); vendors.reload(); }} />;
  } else if (settings.data && vendors.data) {
    body = (
      <div className="scroll">
        <div className="content up-stack">
          <p className="up-lede">
            bobr checks each vendor's model list and the public catalogs, and spots changes made outside it. For each kind of
            change, pick what happens. Retirements always show, and a price you set by hand is never changed without asking.
          </p>
          <Card>
            <CardHeader title="What to do when something changes"><span className="muted up-hint">The project's rule, for every vendor</span></CardHeader>
            <div className="up-wrap">
              <table className="up-rules">
                <thead><tr><th scope="col">When</th><th scope="col">What bobr does</th><th scope="col" className="up-n">Last 30 days</th></tr></thead>
                <tbody>
                  {RULE_KINDS.map((k) => (
                    <tr key={k.kind}>
                      <th scope="row"><div>{k.when}</div><div className="muted up-note">{k.note}</div></th>
                      <td>
                        {admin ? (
                          <Segmented
                            label={k.label}
                            value={ruleOf(rules, k.kind)}
                            options={RULES.map((r) => ({ value: r, label: RULE_WORDS[r] }))}
                            onChange={(r) => r !== ruleOf(rules, k.kind) && setPending({ kind: k.kind, rule: r })}
                          />
                        ) : RULE_WORDS[ruleOf(rules, k.kind)]}
                      </td>
                      <td className="muted up-n"><Counted stats={stats.data} kind={k.kind} /></td>
                    </tr>
                  ))}
                  <tr>
                    <th scope="row">
                      <div>A model is retiring, or a vendor no longer lists it</div>
                      <div className="muted up-note">Calls to a retired model fail, so these always show.</div>
                    </th>
                    <td className="muted">Always in the inbox</td>
                    <td className="up-n up-skip"><span className="faint">Not counted</span></td>
                  </tr>
                </tbody>
              </table>
            </div>
            {noneFollows && (
              <div className="up-foot" role="note">
                {anyBound ? (
                  <>
                    No vendor follows catalog prices: each vendor bound to the catalog has its prices set by hand or ignores price
                    changes. To follow them, tick vendors on <a className="link" href={href('vendors')}>Vendors</a> and pick Price setting.
                  </>
                ) : (
                  <>
                    No vendor follows catalog prices: none is bound to the catalog. To follow them, give a vendor a catalog provider
                    in its form on <a className="link" href={href('vendors')}>Vendors</a>.
                  </>
                )}
              </div>
            )}
            <div className="up-foot">
              Everything bobr applies by itself is listed in the inbox under{' '}
              <a className="link" href={`${href('inbox')}?state=auto_applied`}>Applied automatically</a>, with an undo.
            </div>
          </Card>
          <Card>
            <CardHeader title="Per vendor"><span className="muted up-hint">A vendor's own rule wins over the project's</span></CardHeader>
            <DataTable label="Vendor rules" rows={vendors.data} rowKey={(v) => v.name} columns={columns}
              empty={(
                <EmptyState className="sm" icon="vendor" title="No vendors yet"
                  action={<Button size="sm" href={href('vendors')}>{vendorAdmin ? 'Add a vendor' : 'Open Vendors'}</Button>}>
                  A vendor can have its own rule for each kind of change.
                </EmptyState>
              )} />
          </Card>
          <SourcesCard canCheck={can(session, 'change')} noVendors={vendors.data.length === 0} />
        </div>
      </div>
    );
  }

  return (
    <>
      <SectionHeader tab="upstream" />
      {body}
      {pending && (
        <ConfirmDialog
          title={`Change the rule for ${labelOf(pending.kind).toLowerCase()}`}
          confirmLabel="Change rule"
          note
          busy={busy}
          error={error}
          onConfirm={save}
          onClose={close}
        >
          <p>{ruleSentence(pending.kind, pending.rule)}</p>
          {pending.kind === 'price_change' && <p className="muted">A price set by hand still asks.</p>}
          <p className="muted">Today: {RULE_WORDS[ruleOf(rules, pending.kind)]}. This is the project's rule; a vendor's own rule still wins.</p>
        </ConfirmDialog>
      )}
      {editingVendor && (
        <VendorRulesDialog vendor={editingVendor} project={rules} onStale={vendors.reload} onClose={() => setEditing(undefined)} />
      )}
    </>
  );
}
