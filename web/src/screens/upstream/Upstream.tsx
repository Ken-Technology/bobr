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
import { usePhone } from '../../lib/usePhone';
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

// RuleRow is a row of the project's rules: a kind of change with its rule, or the retirement row (no kind), which
// has no rule to pick.
interface RuleRow { kind?: RuleKind; when: string; note: string }
const RULE_ROWS: RuleRow[] = [
  ...RULE_KINDS.map((k): RuleRow => ({ kind: k.kind, when: k.when, note: k.note })),
  { when: 'A model is retiring, or a vendor no longer lists it', note: 'Calls to a retired model fail, so these always show.' },
];

// counted draws a rule row's last 30 days: each count an inbox tab lists links there, filtered to the kind. Nothing
// while the counts load or for a kind they leave out: the table draws its dash there, and a phone row leaves it out.
function counted(stats: Stats | undefined, kind: string) {
  const s = statParts(stats, kind);
  if (s === NONE) return null;
  return (
    <span className="up-n">
      {typeof s === 'string' ? s : (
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
    </span>
  );
}

const CONFLICT = "Someone else changed the project's settings meanwhile. Change rule again to set it on their latest version.";

export function UpstreamPage() {
  const session = useSession();
  const phone = usePhone();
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
      // "Saved the ...", as every setting that is saved from a small dialog says it (a vendor's rules, the trace link).
      toast(`Saved the rule for ${labelOf(pending.kind).toLowerCase()}: ${RULE_SHORT[pending.rule]}.`);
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

  // The project's rules, a row a kind: when, what bobr does (the three choices, or the rule in words for someone
  // who cannot change it), and what the last 30 days counted. The retirement row has nothing to pick or count.
  // The first column holds a sentence and its note, so it takes the room the other two leave: the choices are as
  // wide as they are, and the counts keep a narrow column, where they wrap link by link.
  const ruleColumns: Column<RuleRow>[] = [
    { key: 'when', header: 'When', cut: false,
      cell: (r) => <><div className="up-when">{r.when}</div><div className="muted up-note">{r.note}</div></> },
    { key: 'does', header: 'What bobr does', phoneLabel: false,
      cell: (r) => {
        const kind = r.kind;
        if (!kind) return <span className="muted">Always in the inbox</span>;
        if (!admin) return RULE_WORDS[ruleOf(rules, kind)];
        return (
          <Segmented
            label={labelOf(kind)}
            value={ruleOf(rules, kind)}
            options={RULES.map((o) => ({ value: o, label: RULE_WORDS[o] }))}
            onChange={(o) => o !== ruleOf(rules, kind) && setPending({ kind, rule: o })}
          />
        );
      } },
    { key: 'n', header: 'Last 30 days', width: '22%',
      cell: (r) => (r.kind ? counted(stats.data, r.kind) : <span className="faint up-skip">Not counted</span>) },
  ];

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
            {/* For someone who may change a rule the header also says how a pick is saved: not at once. */}
            <CardHeader title="What to do when something changes">
              <span className="muted up-hint">The project's rule, for every vendor{admin && '. A pick asks before it is saved.'}</span>
            </CardHeader>
            {/* The short table's phone row is one line, which a rule's three choices do not fit: a phone gets the
                kit's two-line row, with the choices stacked under the kind. */}
            <div className="up-rules-t">
              <DataTable brief={!phone} label="Project rules" rows={RULE_ROWS} rowKey={(r) => r.kind ?? 'retiring'} columns={ruleColumns} />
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
