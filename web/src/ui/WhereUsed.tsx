// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// WhereUsed is the "Used by" card of an object's page: every field of a live object that names it, as the
// server lists them (GET /admin/v1/objects/{kind}/{name}/references), grouped by what holds the field. Each
// holder links to its page where it has one, and a project or group default model says which operations
// take their model from it. Each row ends in how that place uses the object. A group shows its first 14 rows,
// then "Show N more". Styled by styles/whereused.css.
import { Fragment, type ReactElement, type ReactNode, useState } from 'react';
import type { ObjectKind, Reference, ReferenceList } from '../api/types';
import { count } from '../lib/format';
import { useApi } from '../lib/useApi';
import { href } from '../shell/route';
import { type EntityKind, EntityLink } from './EntityLink';
import { filterHref } from './filter';
import { Button, Card, CardHeader } from './kit';
import '../styles/whereused.css';

const SHOWN = 14; // the rows a group shows before "Show N more"

// useReferences reads the references to kind/name; a prompt's name, which holds a slash, goes as one segment.
export function useReferences(kind: string, name: string): { data?: Reference[]; error?: unknown; loading: boolean; reload(): void } {
  const a = useApi<ReferenceList>(`/admin/v1/objects/${kind}/${encodeURIComponent(name)}/references`);
  return { data: a.data?.references, error: a.error, loading: a.loading, reload: a.reload };
}

// GROUPS are the groups in the order the card shows them, each with its key and label.
const GROUPS: [key: string, label: string][] = [
  ['operations', 'Operations'], ['variants', 'Variants'], ['groups', 'Group defaults'], ['project', 'Project settings'],
  ['overrides', 'Overrides'], ['budgets', 'Budgets'], ['rate_limits', 'Rate limits'], ['families', 'Families'],
  ['judges', 'Judges'], ['suites', 'Suites'], ['experiments', 'Experiments'], ['models', 'Models'], ['alerts', 'Alerts'],
];
// GROUP_OF is the group of each kind of holder but an operation.
const GROUP_OF: Partial<Record<string, string>> = {
  group: 'groups', settings: 'project', override: 'overrides', budget: 'budgets', rate_limit: 'rate_limits', family: 'families',
  judge: 'judges', suite: 'suites', experiment: 'experiments', model: 'models', alert: 'alerts',
};

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// groupOf is a reference's group: an operation's variant fields sit under Variants, its own under Operations.
// A kind with no group of its own (a prompt's labels, say) gets one named after it.
function groupOf(r: Reference): string {
  if (r.kind === 'operation') return r.path.startsWith('/variants/') ? 'variants' : 'operations';
  return GROUP_OF[r.kind] ?? r.kind;
}

// referenceGroups puts refs in their groups, in GROUPS order with any other group after them, each group
// keeping the server's order (by id).
export function referenceGroups(refs: Reference[]): { key: string; label: string; refs: Reference[] }[] {
  const by = new Map<string, Reference[]>();
  for (const r of refs) {
    const key = groupOf(r);
    by.set(key, [...(by.get(key) ?? []), r]);
  }
  const rank = (key: string) => {
    const i = GROUPS.findIndex(([k]) => k === key);
    return i < 0 ? GROUPS.length : i;
  };
  return [...by.entries()].sort(([a], [b]) => rank(a) - rank(b)).map(([key, list]) => ({
    key, label: GROUPS.find(([k]) => k === key)?.[1] ?? cap(key.replace(/_/g, ' ')), refs: list,
  }));
}

// PAGE is the EntityLink kind of each holder with a page of its own; a rubric's page is a label's. An
// override, a family, a rate limit, a catalog source and a prompt's labels have none; a suite links to its runs.
const PAGE: Partial<Record<string, EntityKind>> = {
  operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', prompt: 'prompt', budget: 'budget',
  experiment: 'experiment', judge: 'judge', alert: 'alert', rubric: 'label',
};

// Holder is the name of the object that holds a reference, a link where it has a page.
function Holder({ r }: { r: Reference }) {
  const kind = PAGE[r.kind];
  if (kind) return <EntityLink kind={kind} name={r.name} />;
  // A name is in the text's font, as EntityLink draws one: only an id is in the code font.
  if (r.kind === 'settings') return <a className="ent" href={href('settings')}>{r.name}</a>;
  if (r.kind === 'suite') return <a className="ent" href={filterHref('evals', { suite: r.name })}>{r.name}</a>;
  return <span>{r.name}</span>;
}

// USE is how a holder uses the object, by the reference's role, as a short phrase after the holder's name.
const USE: Partial<Record<string, string>> = {
  pick: 'lets callers pick it', vendor_order: 'puts it in its vendor order', group: 'belongs to it',
  budget_model: 'switches to it when spent', budget_switch_to: 'switches to it when spent',
  budget_match: 'counts it in a budget', budget_exclude: 'leaves it out of a budget', budget_exempt: 'exempts it from a budget',
  rate_limit_match: 'counts it in a rate limit', rate_limit_exclude: 'leaves it out of a rate limit',
  family_current: 'has it as its current model', judge_rubric: 'judges by it', route_rate_limit: 'limits its route by it',
  override_operation: 'overrides its settings', override_group: 'overrides its settings',
  experiment_operation: 'tests it in an experiment', suite_operation: 'runs it in a suite',
  suite_dataset: 'runs its cases in a suite', suite_judge: 'scores with it in a suite', admin_only: 'keeps it for admins',
};

// howUsed is a Used by row's phrase: how the holder uses the object ("overrides its settings", "switches to it when
// spent"). A variant's field names its variant, a route its tier, an alert its channel. A role this does not know
// keeps the server's field, capitalised.
export function howUsed(r: Reference): ReactNode {
  const variant = /^variant (\S+) /.exec(r.field)?.[1];
  const of = (words: string) => (variant ? <>{words} in variant <span className="mono">{variant}</span></> : words);
  switch (r.role) {
    case 'model':
      if (r.kind === 'group') return 'default for its operations';
      if (r.kind === 'settings') return 'default for every operation';
      return of('runs it');
    case 'prompt_binding': return of(r.path.endsWith('/prompt/label') ? 'picks its prompt by it' : 'starts its calls from it');
    case 'judge_model': return r.field === 'panel' ? 'has it on its panel' : 'judges with it';
    case 'route': return `routes to it in tier ${r.field.replace(/^route tier /, '')}`;
    case 'alert_channel': return <>notifies channel <span className="mono">{r.field.replace(/^notify channel /, '')}</span></>;
  }
  const words = USE[r.role];
  return words ? of(words) : cap(r.field);
}

// Follows names the operations that take their model from a default: three by name, then how many more.
function Follows({ ops }: { ops: string[] }) {
  const names = ops.map((o) => o.slice(o.indexOf('/') + 1));
  const shown = names.slice(0, 3);
  const more = names.length - shown.length;
  return (
    <p className="wu-fol">
      {shown.map((n, i) => (
        <Fragment key={n}>
          {i > 0 && (i === shown.length - 1 && more === 0 ? ' and ' : ', ')}
          <EntityLink kind="operation" name={n} preview={false} />
        </Fragment>
      ))}
      {more > 0 && ` and ${count(more)} more`}
      {names.length === 1 ? ' takes its model from here.' : ' take their model from here.'}
    </p>
  );
}

// Group is one group's heading and rows: its first SHOWN rows, and a button for the rest.
function Group({ label, refs }: { label: string; refs: Reference[] }) {
  const [all, setAll] = useState(false);
  const rows = all ? refs : refs.slice(0, SHOWN);
  return (
    <section className="wu-grp">
      <h3 className="wu-gh">{label} <span className="wu-c">{count(refs.length)}</span></h3>
      <ul className="wu-rows" role="list" aria-label={label}>
        {rows.map((r) => (
          <li key={r.id} className="wu-row">
            <span className="wu-nm"><Holder r={r} /></span>
            <span className="wu-wh">{howUsed(r)}</span>
            {r.follows?.length ? <Follows ops={r.follows} /> : null}
          </li>
        ))}
      </ul>
      {refs.length > SHOWN && (
        <div className="wu-more">
          <Button size="xs" variant="ghost" onClick={() => setAll(!all)}>{all ? 'Show fewer' : `Show ${count(refs.length - SHOWN)} more`}</Button>
        </div>
      )}
    </section>
  );
}

// WhereUsed is the card: its title (Used by unless the page gives one), how many places name the object and the
// page's action on the right, then the groups. While the list loads it shows its title only.
export function WhereUsed({ kind, name, title = 'Used by', action }: { kind: ObjectKind; name: string; title?: string; action?: ReactNode }): ReactElement {
  const refs = useReferences(kind, name);
  const noun = kind.replace(/_/g, ' ');
  const n = refs.data?.length ?? 0;
  let body: ReactNode = null;
  if (refs.error !== undefined) {
    body = (
      <p className="wu-note wu-retry" role="alert">
        Could not read where this {noun} is used.
        <Button size="xs" onClick={refs.reload}>Try again</Button>
      </p>
    );
  } else if (refs.data && n === 0) {
    body = <p className="wu-note">Nothing uses this {noun}.</p>;
  } else if (refs.data) {
    const groups = referenceGroups(refs.data);
    body = (
      <div className={groups.length > 1 ? 'wu-groups wu-two' : 'wu-groups'}>
        {/* Keyed by the object too, so a group another object's page opened starts closed. */}
        {groups.map((g) => <Group key={`${kind}/${name}/${g.key}`} label={g.label} refs={g.refs} />)}
      </div>
    );
  }
  return (
    <Card className="wu" aria-busy={refs.loading || undefined}>
      <CardHeader title={title}>
        {n > 0 && <span className="muted wu-hint">{count(n)} {n === 1 ? 'place names' : 'places name'} this {noun}</span>}
        {action}
      </CardHeader>
      {body}
    </Card>
  );
}
