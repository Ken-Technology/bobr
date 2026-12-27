// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// VendorRulesDialog edits one vendor's own upstream rules. Each kind is the project's rule (the vendor sets none)
// or one of the three; Save writes the vendor with only the rules it sets. vendor is the list's copy, so after
// onStale reloads the list, a second Save writes on the latest version. Price changes is the vendor's price setting
// as the vendor page sets it, By hand included; a vendor with no catalog block has none to set, and its stored rule
// is kept.
import { useState } from 'react';
import { ApiError } from '../../api/client';
import type { ApiObject, VendorSpec } from '../../api/types';
import { headerProblem, writeObject } from '../../lib/objects';
import { Dialog, Select } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { toast } from '../../ui/Toast';
import { specOf } from '../registry/registry';
import { noPriceWhy, priceSettingOf, priceSettingOptions, type VendorPriceChoice, withPriceSetting } from '../registry/VendorsBulk';
import { type Rule, type Rules, RULE_KINDS, RULE_WORDS, RULES, ruleOf, withVendorRules } from './rules';

const CONFLICT = 'Someone else changed this vendor since you opened it. Save again to set these rules on its latest version.';

export function VendorRulesDialog({ vendor, project, onStale, onClose }: {
  vendor: ApiObject;
  project: Rules | undefined;
  onStale(): void;
  onClose(): void;
}) {
  const spec = specOf<VendorSpec>(vendor);
  const none = spec.catalog ? undefined : noPriceWhy(spec);
  const [rules, setRules] = useState<Rules>(spec.upstream ?? {});
  const [price, setPrice] = useState<VendorPriceChoice>(priceSettingOf(spec));
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [noteError, setNoteError] = useState<string>();
  const save = async () => {
    if (busy) return;
    const reason = note.trim();
    const problem = reason ? headerProblem(reason) : undefined;
    setNoteError(problem);
    if (problem) return;
    setBusy(true);
    setError(undefined);
    try {
      // A write that changes nothing (the server's no_change) closes too. rules.price_change is the stored one: for a
      // bound vendor, Price changes sets price, through withPriceSetting.
      const next = withVendorRules(spec, rules);
      await writeObject('vendor', vendor.name, none ? next : withPriceSetting(next, price || 'project'),
        { expectedVersion: vendor.version, reason: reason || undefined });
      toast(`Saved the rules of the vendor ${vendor.name}.`);
      onClose();
    } catch (e) {
      // conflict is a version conflict here; a 409 check_failed is a refusal its message explains.
      const stale = e instanceof ApiError && e.status === 409 && e.code === 'conflict';
      setError(stale ? CONFLICT : (e as Error).message);
      if (stale) onStale();
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      title={`Rules for ${vendor.name}`}
      onClose={onClose}
      size="sm"
      aria-busy={busy || undefined}
      actions={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" held={busy} onClick={save}>Save</Button></>}
    >
      <div className="dlg-text"><p>A rule set here wins over the project's for <span className="mono">{vendor.name}</span>.</p></div>
      {RULE_KINDS.map((k) => {
        if (k.kind === 'price_change') {
          return none ? (
            <p key={k.kind} className="muted">{k.label}: nothing to set. {none.why}</p>
          ) : (
            <Field key={k.kind} label={k.label}>
              <Select<VendorPriceChoice> value={price} options={priceSettingOptions(ruleOf(project, k.kind))} onChange={setPrice} />
            </Field>
          );
        }
        return (
          <Field key={k.kind} label={k.label}>
            <Select<Rule | ''>
              value={rules[k.kind] ?? ''}
              options={[
                { value: '', label: `Project's rule (${RULE_WORDS[ruleOf(project, k.kind)]})` },
                ...RULES.map((r) => ({ value: r, label: RULE_WORDS[r] })),
              ]}
              onChange={(v) => setRules({ ...rules, [k.kind]: v || undefined })}
            />
          </Field>
        );
      })}
      <NoteField value={note} onChange={setNote} error={noteError} onEnter={save} />
      {error && <div className="dlg-err" role="alert">{error}</div>}
    </Dialog>
  );
}
