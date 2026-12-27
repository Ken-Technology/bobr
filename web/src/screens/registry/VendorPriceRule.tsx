// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// VendorPriceRule is the vendor page's price setting: what bobr does when this vendor changes a price (its own
// upstream rule, else the project's), a dialog to change it, and how many of its price changes wait in the inbox.
// A vendor bobr never writes a price for (no catalog block, or prices set by hand: newPrice in
// internal/modelcat/pass_facts.go) reads Nothing happens and why, whatever rule it stores. The dialog sets the price
// setting through withPriceSetting, as the vendor list's Price setting does.
import { type ReactElement, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ApiObject, SettingsSpec, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { editRole, headerProblem, writeObject } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Dialog, Select } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { toast } from '../../ui/Toast';
import { INBOX } from '../inbox/count';
import { inboxHref } from '../inbox/links';
import type { InboxList } from '../inbox/types';
import { type Rule, RULE_WORDS, ruleOf, ruleSentence } from '../upstream/rules';
import { type Registry, specOf } from './registry';
import { noPriceWhy, priceSettingOf, priceSettingOptions, type VendorPriceChoice, withPriceSetting } from './VendorsBulk';

// WAITING is the open price changes, every vendor's: the list has no vendor filter, so the block counts its own.
const WAITING = { kind: 'price_change', limit: 200 };

const CONFLICT = 'Someone else changed this vendor since you opened it. Save again to set this rule on its latest version.';
const NOTHING = 'Nothing happens';
const BACK = 'Pick a rule under Change to follow catalog prices again.';
const BIND = 'To follow catalog prices, press Edit and set Provider under Catalog.';
const MANUAL_ONE = 'bobr never writes a catalog price for this vendor and asks nothing when its prices change: they stay as people set them.';

export function VendorPriceRule({ r, vendor }: { r: Registry; vendor: ApiObject }): ReactElement {
  const admin = can(useSession(), editRole('vendor'));
  const spec = specOf<VendorSpec>(vendor);
  const own = spec.upstream?.price_change;
  const none = noPriceWhy(spec);
  const project = ruleOf(specOf<SettingsSpec>(r.settings).catalog?.upstream, 'price_change');
  const [editing, setEditing] = useState(false);
  const inbox = useApi<InboxList>(INBOX, WAITING);
  const waiting = (inbox.data?.items ?? []).filter((it) => it.vendor === vendor.name).length;
  return (
    <div className="rg-rule">
      <div className="rg-rule-h">
        <span>
          When {vendor.name} changes a price: <b>{none ? NOTHING : RULE_WORDS[own ?? project]}</b>
          {!none && !own && <span className="muted"> (the project's rule)</span>}
        </span>
        {/* The outlined button an operation's page changes its model with: one control for one act. */}
        {admin && spec.catalog && <Button size="xs" onClick={() => setEditing(true)}>Change</Button>}
      </div>
      <div className="muted">
        {none ? `${none.why}${admin ? ` ${spec.catalog ? BACK : BIND}` : ''} ` : 'A price set by hand is never changed without asking. '}
        <a className="link" href={href('upstream')}>All rules</a>
      </div>
      {waiting > 0 && (
        <div>
          <a className="link" href={inboxHref({ group: 'models', kind: 'price_change' })}>
            {waiting === 1 ? '1 price change waits' : `${count(waiting)} price changes wait`} in the inbox
          </a>
        </div>
      )}
      {editing && <PriceRuleDialog vendor={vendor} project={project} reload={r.reload} onClose={() => setEditing(false)} />}
    </div>
  );
}

// PriceRuleDialog sets the vendor's price setting: its own price_change rule, the project's (no rule of its own) or
// By hand (catalog.prices manual), through withPriceSetting; the vendor's other rules stay as they are. It opens only
// for a vendor with a catalog block. vendor is the registry's copy: reload reads it again after a save, and after a
// version conflict, so a second Save writes on the latest version. A save ends with a toast, as every write does;
// the dialog has no review step (it sets one field, and says what the pick does under it), so its button is Save.
function PriceRuleDialog({ vendor, project, reload, onClose }: { vendor: ApiObject; project: Rule; reload(): void; onClose(): void }) {
  const spec = specOf<VendorSpec>(vendor);
  const [choice, setChoice] = useState<VendorPriceChoice>(priceSettingOf(spec));
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [noteError, setNoteError] = useState<string>();
  const label = `When ${vendor.name} changes a price`;
  const save = async () => {
    if (busy) return;
    const reason = note.trim();
    const problem = reason ? headerProblem(reason) : undefined;
    setNoteError(problem);
    if (problem) return;
    setBusy(true);
    setError(undefined);
    try {
      // A write that changes nothing (the server's no_change) closes too.
      await writeObject('vendor', vendor.name, withPriceSetting(spec, choice || 'project'),
        { expectedVersion: vendor.version, reason: reason || undefined });
      reload();
      onClose();
      toast(`Saved the price rule of ${vendor.name}.`);
    } catch (e) {
      // conflict is a version conflict here; a 409 check_failed is a refusal its message explains.
      const stale = e instanceof ApiError && e.status === 409 && e.code === 'conflict';
      setError(stale ? CONFLICT : (e as Error).message);
      if (stale) reload();
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={<>Price changes at <span className="mono">{vendor.name}</span></>}
      onClose={onClose}
      size="sm"
      aria-busy={busy || undefined}
      actions={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" held={busy} onClick={save}>Save</Button></>}
    >
      <Field label={label}>
        <Select<VendorPriceChoice> value={choice} options={priceSettingOptions(project)} onChange={setChoice} />
      </Field>
      <div className="dlg-text">
        {choice === 'manual' ? <p>{MANUAL_ONE}</p> : (
          <>
            <p>{ruleSentence('price_change', choice || project)}</p>
            <p className="muted">A price set by hand still asks.</p>
          </>
        )}
      </div>
      <NoteField value={note} onChange={setNote} error={noteError} onEnter={save} />
      {error && <div className="dlg-err" role="alert">{error}</div>}
    </Dialog>
  );
}
