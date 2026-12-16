// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// VendorPriceRule is the vendor page's price setting: what bobr does when this vendor changes a price (its own
// upstream rule, else the project's), a dialog to change it, and how many of its price changes wait in the inbox.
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
import { INBOX } from '../inbox/count';
import { inboxHref } from '../inbox/links';
import type { InboxList } from '../inbox/types';
import { type Rule, RULE_WORDS, RULES, ruleOf, ruleSentence, withVendorRules } from '../upstream/rules';
import { type Registry, specOf } from './registry';

// WAITING is the open price changes, every vendor's: the list has no vendor filter, so the block counts its own.
const WAITING = { kind: 'price_change', limit: 200 };

const CONFLICT = 'Someone else changed this vendor since you opened it. Save again to set this rule on its latest version.';

export function VendorPriceRule({ r, vendor }: { r: Registry; vendor: ApiObject }): ReactElement {
  const admin = can(useSession(), editRole('vendor'));
  const own = specOf<VendorSpec>(vendor).upstream?.price_change;
  const project = ruleOf(specOf<SettingsSpec>(r.settings).catalog?.upstream, 'price_change');
  const [editing, setEditing] = useState(false);
  const inbox = useApi<InboxList>(INBOX, WAITING);
  const waiting = (inbox.data?.items ?? []).filter((it) => it.vendor === vendor.name).length;
  return (
    <div className="rg-rule">
      <div className="rg-rule-h">
        <span>
          When <span className="mono">{vendor.name}</span> changes a price: <b>{RULE_WORDS[own ?? project]}</b>
          {!own && <span className="muted"> (the project's rule)</span>}
        </span>
        {admin && <Button size="xs" variant="ghost" onClick={() => setEditing(true)}>Change</Button>}
      </div>
      <div className="muted">
        A price set by hand is never changed without asking. <a className="link" href={href('upstream')}>All rules</a>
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

// PriceRuleDialog sets the vendor's own price_change rule, or removes it to follow the project's; the vendor's
// other rules stay as they are. vendor is the registry's copy: reload reads it again after a save, and after a
// version conflict, so a second Save writes on the latest version.
function PriceRuleDialog({ vendor, project, reload, onClose }: { vendor: ApiObject; project: Rule; reload(): void; onClose(): void }) {
  const spec = specOf<VendorSpec>(vendor);
  const [rule, setRule] = useState<Rule | ''>(spec.upstream?.price_change ?? '');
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
      await writeObject('vendor', vendor.name, withVendorRules(spec, { ...spec.upstream, price_change: rule || undefined }),
        { expectedVersion: vendor.version, reason: reason || undefined });
      reload();
      onClose();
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
        <Select<Rule | ''>
          value={rule}
          options={[{ value: '', label: `Project's rule (${RULE_WORDS[project]})` }, ...RULES.map((x) => ({ value: x, label: RULE_WORDS[x] }))]}
          onChange={setRule}
        />
      </Field>
      <div className="dlg-text">
        <p>{ruleSentence('price_change', rule || project)}</p>
        <p className="muted">A price set by hand still asks.</p>
      </div>
      <NoteField value={note} onChange={setNote} error={noteError} onEnter={save} />
      {error && <div className="dlg-err" role="alert">{error}</div>}
    </Dialog>
  );
}
