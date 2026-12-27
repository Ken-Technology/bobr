// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The get-started steps: what each read says is done, the fact a done step shows and where a step leads.
// Pure, so Home only draws what stepsOf returns.
import type { APIKey, ApiObject, CallList, ModelSpec, VendorSpec } from '../../api/types';
import { ago, count } from '../../lib/format';
import { href } from '../../shell/route';
import type { ChecklistStep } from '../../ui/Checklist';
import type { BudgetList } from '../budgets/budgets';
import type { RunList } from '../evals/evals';
import { agentKeys } from '../keys/spenders';
import { CONNECT, QUICKSTART } from './links';

// What the row read. A list is undefined when its read failed or was not made (the keys, for a person who
// is no admin): its step is left out.
export interface StartReads { vendors?: ApiObject[]; models?: ApiObject[]; calls?: CallList; keys?: APIKey[]; budgets?: BudgetList; runs?: RunList }

const many = (n: number, one: string) => `${count(n)} ${one}${n === 1 ? '' : 's'}`;

// stepsOf is the steps in order. A fact is the size of the list its step read, so it agrees with that list's
// page; a step that read one row says when the newest was. A step has no third line (no action): its card is
// its name and one sentence.
export function stepsOf(r: StartReads, now: Date): ChecklistStep[] {
  const steps: ChecklistStep[] = [];
  if (r.vendors) {
    steps.push({ key: 'vendor', title: 'Add a vendor key', hint: 'Paste a key from a model vendor.', href: href('vendors'),
      done: r.vendors.some((v) => !!(v.spec as unknown as VendorSpec).key_ref), fact: many(r.vendors.length, 'vendor') });
  }
  if (r.models) {
    steps.push({ key: 'model', title: 'Add a model', hint: 'Pick models and their vendors.', href: href('models'),
      done: r.models.some((m) => ((m.spec as unknown as ModelSpec).route ?? []).some((t) => (t.vendors ?? []).length > 0)), fact: many(r.models.length, 'model') });
  }
  if (r.calls) {
    const last = r.calls.calls[0];
    steps.push({ key: 'call', title: 'Send your first call', hint: 'Copy a snippet, watch the call arrive.', href: last ? href('calls') : QUICKSTART,
      done: !!last, fact: last?.started_at ? `Last call ${ago(last.started_at, now)}` : undefined });
  }
  if (r.keys) {
    // The step is done once an agent someone connected has called: a key made for a client. The project's own
    // admin key is none: every request of the app is signed with it, so the server marks it used a minute after
    // sign-in. The fact is how many agents the Agents tab lists (keys/spenders agentKeys), which also lists a key
    // with a role and no client: Home never says "1 agent" over a tab that counts 2.
    const called = r.keys.some((k) => !k.revoked_at && !!k.client && !!k.last_used_at);
    steps.push({ key: 'agent', title: 'Connect an agent', hint: 'Give an agent its own key and quota.', href: called ? href('agents') : CONNECT,
      done: called, fact: many(agentKeys(r.keys).length, 'agent') });
  }
  if (r.budgets) {
    // A quota is a row of this list (quota.caller.<name>), so an agent's quota counts as a budget.
    steps.push({ key: 'budget', title: 'Set a budget', hint: 'Cap what an agent or operation spends.', href: href('budgets'),
      done: r.budgets.budgets.length > 0, fact: many(r.budgets.budgets.length, 'budget') });
  }
  if (r.runs) {
    const last = r.runs.runs[0];
    steps.push({ key: 'eval', title: 'Run your first eval', hint: 'Score answers before a model change.', href: href('evals'),
      done: !!last, fact: last ? `Last run ${ago(last.created_at, now)}` : undefined });
  }
  return steps;
}
