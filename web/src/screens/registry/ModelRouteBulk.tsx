// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Models list's route actions: Change vendors (add one, remove one, or make calls try one first or last) and
// Set limits at one vendor. Each writes the whole spec of every model it changes, pinned to the version read, as one
// change set after the server's dry run.
import { type ReactNode, useState } from 'react';
import type { ApiObject, ModelSpec } from '../../api/types';
import { howMany, sendWrites, specWrite } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import { count } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { Select } from '../../ui/form';
import { Field, Icon } from '../../ui/kit';
import { Choice, type ChoiceOption } from './bulkFields';
import { LimitsFields } from './LimitsFields';
import { type Registry, routeText, specOf } from './registry';
import {
  type LimitsEdit, limitsLine, limitsProblem, liveVendors, routeVendors, withLimitsAt, withVendorAdded, withVendorMoved, withVendorRemoved,
} from './routeBulk';
import './route-bulk.css';

type What = 'add' | 'remove' | 'order';
type End = 'first' | 'last';

const SHOWN = 12;
const sorted = (names: string[]) => [...new Set(names)].sort();
const asOptions = (names: string[]) => names.map((v) => ({ value: v, label: v }));

// names are the first 12 of a list of names, each in backticks, then how many more.
const names = (all: string[]) => andList([
  ...all.slice(0, SHOWN).map(code), ...(all.length > SHOWN ? [`${count(all.length - SHOWN)} more`] : []),
]);

// NowList shows what each ticked model has now: the first 12, then how many more.
function NowList({ items }: { items: { name: string; now: ReactNode }[] }) {
  return (
    <div className="mb-picked">
      <span className="mb-label">Now</span>
      <ul className="rb-now">
        {items.slice(0, SHOWN).map((x) => <li key={x.name}><span className="mono">{x.name}</span><span className="muted">{x.now}</span></li>)}
        {items.length > SHOWN && <li className="muted">and {count(items.length - SHOWN)} more</li>}
      </ul>
    </div>
  );
}

// leftAsIs says which ticked models a change leaves alone, and why: "`small-2` sends no calls to `fake-c`, so it is
// left as is." one and more are the reason for one model and for several.
function leftAsIs(os: ApiObject[], one: string, more: string): string[] {
  if (!os.length) return [];
  const single = os.length === 1;
  return [`${names(os.map((o) => o.name))} ${single ? one : more}, so ${single ? 'it is' : 'they are'} left as is.`];
}

function Hints({ lines }: { lines: string[] }) {
  return <>{lines.map((l) => <p key={l} className="mb-hint"><ChangeLine text={l} /></p>)}</>;
}

const WHAT: ChoiceOption<What>[] = [
  { value: 'add', label: 'Add a vendor', hint: 'Add one more place calls can go. It joins the first tier.' },
  { value: 'remove', label: 'Remove a vendor', hint: 'Calls stop going there. Each model keeps the rest of its route.' },
  { value: 'order', label: 'Change the order', hint: 'Pick which vendor calls try first, or last.' },
];

const ENDS: ChoiceOption<End>[] = [
  { value: 'first', label: 'First', hint: 'A tier of its own at the top: calls go to it before any other vendor of the route.' },
  { value: 'last', label: 'Last', hint: 'A tier of its own at the bottom: calls go to it only when every vendor before it fails or is at its limit.' },
];

function VendorsDrawer({ picked, onClose, onApplied, r }: ActionProps<ApiObject> & { r: Registry }) {
  const [what, setWhat] = useState<What>('add');
  const [vendor, setVendor] = useState('');
  const [end, setEnd] = useState<End>('first');
  // ids are the vendor model ids typed for the vendor to add, by model; a model not in it starts as its own name.
  const [ids, setIds] = useState<Record<string, string>>({});
  const pick = (v: string) => {
    setVendor(v);
    setIds({});
  };
  const v = code(vendor);
  const idOf = (o: ApiObject) => lookup(ids, o.name) ?? o.name;
  const change = (o: ApiObject, m: ModelSpec): ModelSpec => (!vendor ? m
    : what === 'add' ? withVendorAdded(m, vendor, idOf(o).trim())
    : what === 'remove' ? withVendorRemoved(m, vendor)
    : withVendorMoved(m, vendor, end));
  const rows = picked.map((o) => {
    const m = specOf<ModelSpec>(o);
    return { o, m, after: change(o, m) };
  });
  const touched = rows.filter((x) => x.after !== x.m);
  const left = rows.filter((x) => x.after === x.m);
  const choices = sorted(what === 'add'
    ? r.vendors.map((o) => o.name)
    : rows.flatMap((x) => (what === 'remove' ? routeVendors(x.m) : liveVendors(x.m))));
  // A removal that leaves a model no vendor for live calls holds the review; one that leaves it one gets a warning.
  const stranded = what === 'remove' ? touched.filter((x) => !liveVendors(x.after).length).map((x) => x.o.name) : [];
  const thin = what === 'remove' ? touched.filter((x) => liveVendors(x.m).length > 1 && liveVendors(x.after).length === 1) : [];

  const problem = !vendor ? 'Pick a vendor.'
    : what === 'add' && touched.some((x) => !idOf(x.o).trim()) ? `Give each model its id at ${vendor}.`
    : !touched.length ? (what === 'add' ? `Each of these models already sends calls to ${vendor}.`
      : what === 'order' ? `Each of these models already tries ${vendor} ${end}, or sends no calls to it.`
      : `None of these models has ${vendor} in its route.`)
    : stranded.length ? `${andList(stranded)} would have no vendor left for calls. Untick ${stranded.length === 1 ? 'it' : 'them'}, or add another vendor first.`
    : undefined;
  const lacks = left.filter((x) => !liveVendors(x.m).includes(vendor)).map((x) => x.o);
  const hints = !vendor ? []
    : what === 'add' ? leftAsIs(left.map((x) => x.o), `already sends calls to ${v}`, `already send calls to ${v}`)
    : what === 'remove' ? leftAsIs(left.map((x) => x.o), `has no ${v} in its route`, `have no ${v} in their routes`)
    : [
      ...leftAsIs(lacks, `sends no calls to ${v}`, `send no calls to ${v}`),
      ...leftAsIs(left.map((x) => x.o).filter((o) => !lacks.includes(o)), `already tries ${v} ${end}`, `already try ${v} ${end}`),
    ];
  const warn = thin.length === 1
    ? `With one vendor left, a call to ${code(thin[0].o.name)} fails when ${code(liveVendors(thin[0].after)[0])} is down or at its limit: bobr has no second place to send it.`
    : `With one vendor left each, calls to ${names(thin.map((x) => x.o.name))} fail when that vendor is down or at its limit: bobr has no second place to send them.`;

  const n = howMany(touched.length, 'model');
  const title = what === 'add' ? `Add ${vendor} to ${n}` : what === 'remove' ? `Remove ${vendor} from ${n}` : `Try ${vendor} ${end} on ${n}`;
  const done = (k: string) => (what === 'add' ? `Added ${v} to ${k}.`
    : what === 'remove' ? `Removed ${v} from ${k}.` : `Calls to ${k} now try ${v} ${end}.`);
  return (
    <BulkDrawer title="Change vendors" noun={howMany(picked.length, 'model')} problem={problem} onClose={onClose}
      send={sendWrites(touched.map((x) => specWrite(x.o, x.after)), title)}
      onApplied={(res) => onApplied(res, done(howMany(res.changes.length, 'model')))}>
      <NowList items={rows.map((x) => ({ name: x.o.name, now: <span className="mono">{routeText(x.m.route) || 'No route'}</span> }))} />
      <Choice label="What to change" value={what} options={WHAT} onChange={(w) => {
        setWhat(w);
        pick('');
      }} />
      <Field label={what === 'add' ? 'Vendor to add' : what === 'remove' ? 'Vendor to remove' : 'Vendor to move'}>
        <Select value={vendor} options={asOptions(choices)} onChange={pick} placeholder="Pick a vendor" />
      </Field>
      {what === 'order' && <Choice label="Where calls try it" value={end} onChange={(e) => setEnd(e)} options={ENDS} />}
      {what === 'add' && vendor && touched.length > 0 && (
        <div className="rb-ids">
          <p className="mb-hint"><ChangeLine text={`Each model's id at ${v}: the name ${v} knows it by.`} /></p>
          {touched.map((x) => (
            <Field key={x.o.name} label={`Id of ${x.o.name} at ${vendor}`}>
              <input className="input mono" value={idOf(x.o)} onChange={(e) => {
                const id = e.target.value;
                setIds((was) => ({ ...was, [x.o.name]: id }));
              }} />
            </Field>
          ))}
        </div>
      )}
      <Hints lines={hints} />
      {thin.length > 0 && <p className="note warn"><Icon name="warn" size={14} /><span><ChangeLine text={warn} /></span></p>}
    </BulkDrawer>
  );
}

function LimitsDrawer({ picked, onClose, onApplied }: ActionProps<ApiObject>) {
  const choices = sorted(picked.flatMap((o) => routeVendors(specOf<ModelSpec>(o))));
  const [vendor, setVendor] = useState(choices.length === 1 ? choices[0] : '');
  const [edit, setEdit] = useState<LimitsEdit>({});
  const v = code(vendor);
  const at = picked.filter((o) => routeVendors(specOf<ModelSpec>(o)).includes(vendor));
  const away = vendor ? picked.filter((o) => !at.includes(o)) : [];
  const editProblem = vendor ? limitsProblem(edit) : 'Pick a vendor.';
  const rows = at.map((o) => {
    const m = specOf<ModelSpec>(o);
    return { o, m, after: editProblem ? m : withLimitsAt(m, vendor, edit) };
  });
  const touched = rows.filter((x) => x.after !== x.m);
  const same = editProblem ? [] : rows.filter((x) => x.after === x.m).map((x) => x.o);
  const problem = editProblem ?? (touched.length ? undefined : `Each of these models already has these limits at ${vendor}.`);
  const limitsOf = (m: ModelSpec) => m.route.flatMap((t) => t.vendors ?? []).find((e) => e.vendor === vendor)?.limits;
  const title = `Set the limits at ${vendor} on ${howMany(touched.length, 'model')}`;
  return (
    <BulkDrawer title="Set limits" noun={howMany(picked.length, 'model')} problem={problem} onClose={onClose}
      send={sendWrites(touched.map((x) => specWrite(x.o, x.after)), title)}
      onApplied={(res) => onApplied(res, `Set the limits at ${v} on ${howMany(res.changes.length, 'model')}.`)}>
      <Field label="Vendor">
        <Select value={vendor} options={asOptions(choices)} onChange={setVendor} placeholder="Pick a vendor" />
      </Field>
      {vendor && <NowList items={rows.map((x) => ({ name: x.o.name, now: limitsLine(limitsOf(x.m)) }))} />}
      <Hints lines={[
        ...leftAsIs(away, `has no ${v} in its route`, `have no ${v} in their routes`),
        ...(touched.length ? leftAsIs(same, `already has these limits at ${v}`, `already have these limits at ${v}`) : []),
      ]} />
      <LimitsFields value={edit} onChange={setEdit} />
      <p className="mb-hint">Each model gets these limits at the vendor on its own, on every entry of the vendor in its route. No limit sends calls as fast as the vendor takes them.</p>
    </BulkDrawer>
  );
}

// vendorsAction is the bar's Change vendors. Its drawer offers every vendor of r to add.
export function vendorsAction(r: Registry): ListAction<ApiObject> {
  function Drawer(p: ActionProps<ApiObject>) {
    return <VendorsDrawer {...p} r={r} />;
  }
  return { key: 'vendors', label: 'Change vendors', icon: 'vendor', Drawer };
}

// limitsAction is the bar's Set limits.
export const limitsAction: ListAction<ApiObject> = { key: 'limits', label: 'Set limits', icon: 'gauge', Drawer: LimitsDrawer };
