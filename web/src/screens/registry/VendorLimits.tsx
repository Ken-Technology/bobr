// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Set limits from the vendor list: every route entry at the ticked vendors, on every model that routes to one,
// gets the same limits, as whole model specs pinned to the versions read, in one change set.
import { type ReactElement, useState } from 'react';
import type { ApiObject, ChangeSetWriteItem, ModelSpec, RouteVendor } from '../../api/types';
import { howMany, sendWrites, specWrite } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { count } from '../../lib/format';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { LimitsFields } from './LimitsFields';
import { type Registry, specOf } from './registry';
import { type LimitsEdit, limitsLine, limitsProblem, routeVendors, withLimitsAt } from './routeBulk';

const SHOWN = 12; // the Now list shows this many entries, then how many more

// modelsAt is every model whose route has an entry at one of vendors, by name.
export function modelsAt(models: ApiObject[], vendors: string[]): ApiObject[] {
  return models
    .filter((m) => routeVendors(specOf<ModelSpec>(m)).some((v) => vendors.includes(v)))
    .sort((a, b) => a.name.localeCompare(b.name));
}

// vendorLimitWrites puts e on every route entry at one of vendors: one whole spec for each model it changes,
// pinned to the version read, so a model edited meanwhile refuses the whole set. A model whose entries there
// already have these limits is left out, as writing it would change nothing.
export function vendorLimitWrites(models: ApiObject[], vendors: string[], e: LimitsEdit): ChangeSetWriteItem[] {
  return modelsAt(models, vendors).flatMap((m) => {
    const spec = specOf<ModelSpec>(m);
    const after = routeVendors(spec).filter((v) => vendors.includes(v)).reduce((s, v) => withLimitsAt(s, v, e), spec);
    return after === spec ? [] : [specWrite(m, after)];
  });
}

// entriesAt is each route entry of spec at one of vendors, in route order.
const entriesAt = (spec: ModelSpec, vendors: string[]): RouteVendor[] =>
  (spec.route ?? []).flatMap((t) => t.vendors ?? []).filter((e) => vendors.includes(e.vendor));

function LimitsDrawer({ picked, models, onClose, onApplied }: ActionProps<ApiObject> & { models: ApiObject[] }): ReactElement {
  const [edit, setEdit] = useState<LimitsEdit>({});
  const vendors = picked.map((o) => o.name);
  const at = modelsAt(models, vendors);
  const entries = at.flatMap((m) => entriesAt(specOf<ModelSpec>(m), vendors).map((e) => ({ model: m.name, e })));
  const editProblem = limitsProblem(edit);
  const writes = editProblem ? [] : vendorLimitWrites(models, vendors, edit);
  const problem = editProblem ?? (writes.length ? undefined : `Each entry at ${andList(vendors)} already has these limits.`);
  const where = (names: string[]) => `at ${andList(names)} on ${howMany(writes.length, 'model')}`;
  return (
    <BulkDrawer
      title="Set limits"
      noun={howMany(picked.length, 'vendor')}
      problem={problem}
      send={sendWrites(writes, `Set limits ${where(vendors)}`)}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Set limits ${where(vendors.map(code))}.`)}
    >
      <div className="vb-block">
        <p className="vb-l">Now</p>
        <ul className="vb-now" aria-label="Now">
          {entries.slice(0, SHOWN).map(({ model, e }, i) => (
            <li key={i}>
              <span>
                <span className="mono">{model}</span> at <span className="mono">{e.vendor}</span>
                {e.lane && e.lane !== 'sync' && ` on the ${e.lane} lane`}
              </span>
              <span>{limitsLine(e.limits)}</span>
            </li>
          ))}
          {entries.length > SHOWN && <li>and {count(entries.length - SHOWN)} more</li>}
        </ul>
      </div>
      <LimitsFields value={edit} onChange={setEdit} />
      <p className="vb-hint">
        <ChangeLine text={`Each route entry at ${andList(vendors.map(code))} on ${howMany(at.length, 'model')} gets these limits. Entries at other vendors keep theirs.`} />
      </p>
    </BulkDrawer>
  );
}

// vendorLimitsAction is Set limits on the vendor list. It writes models, so a person with the change role has it
// too. The drawer reads the models as they were at the click.
export function vendorLimitsAction(r: Registry): ListAction<ApiObject> {
  return {
    key: 'limits',
    label: 'Set limits',
    icon: 'gauge',
    why: (picked) => {
      if (modelsAt(r.models, picked.map((o) => o.name)).length) return undefined;
      return picked.length === 1 ? `No model routes to ${picked[0].name}` : 'No model routes to these vendors';
    },
    Drawer: (p) => <LimitsDrawer {...p} models={r.models} />,
  };
}
