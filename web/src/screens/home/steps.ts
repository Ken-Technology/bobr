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
// is no admin): its step is left out. calls is the newest call; passed is the newest one that went through, read
// when the newest did not, and alone when the row is hidden.
export interface StartReads { vendors?: ApiObject[]; models?: ApiObject[]; calls?: CallList; passed?: CallList; keys?: APIKey[]; budgets?: BudgetList; runs?: RunList }

const many = (n: number, one: string) => `${count(n)} ${one}${n === 1 ? '' : 's'}`;

// connectedAgents is what Home calls an agent: a live key someone made for a client, of the keys the Agents tab lists
// (keys/spenders agentKeys). That tab also holds each key with a role above call, the project's own admin key among
// them, which nobody connected. The step Connect an agent and the Agents table (summary.ts agentRows) both read it.
export function connectedAgents(keys: APIKey[] | undefined): APIKey[] {
  return agentKeys(keys).filter((k) => !!k.client);
}

// passedCall is the newest call that went through, of what the row read; undefined when none did.
export function passedCall(r: StartReads): CallList['calls'][number] | undefined {
  return [...(r.calls?.calls ?? []), ...(r.passed?.calls ?? [])].find((c) => c.status === 'ok');
}

// stepsOf is the steps in order. A fact is the size of the list its step read, so it agrees with that list's
// page; a step that read one row says when the newest was. A step has no third line (no action): its card is
// its name and one sentence.
export function stepsOf(r: StartReads, now: Date): ChecklistStep[] {
  const steps: ChecklistStep[] = [];
  const passed = passedCall(r);
  if (r.vendors) {
    // Done once a vendor can take calls: it has a key, or a call went through at it. The API does not say that a
    // vendor needs no key: one with no key_ref is sent none, whether it wants one or not.
    steps.push({ key: 'vendor', title: 'Add a vendor key', hint: 'Paste a key from a model vendor.', href: href('vendors'),
      done: r.vendors.some((v) => !!(v.spec as unknown as VendorSpec).key_ref || v.name === passed?.vendor), fact: many(r.vendors.length, 'vendor') });
  }
  if (r.models) {
    steps.push({ key: 'model', title: 'Add a model', hint: 'Pick models and their vendors.', href: href('models'),
      done: r.models.some((m) => ((m.spec as unknown as ModelSpec).route ?? []).some((t) => (t.vendors ?? []).length > 0)), fact: many(r.models.length, 'model') });
  }
  if (r.calls) {
    // Done once a call went through: a refused or failed one is a call to send again.
    const last = r.calls.calls[0];
    steps.push({ key: 'call', title: 'Send your first call', hint: 'Copy a snippet, watch the call arrive.', href: passed ? href('calls') : QUICKSTART,
      done: !!passed, fact: last?.started_at ? `Last call ${ago(last.started_at, now)}` : undefined });
  }
  if (r.keys) {
    // The step is done once an agent someone connected has called. The project's own admin key is none: every
    // request of the app is signed with it, so the server marks it used a minute after sign-in. The fact is how many
    // agents Home's table lists.
    const agents = connectedAgents(r.keys);
    const called = agents.some((k) => !!k.last_used_at);
    steps.push({ key: 'agent', title: 'Connect an agent', hint: 'Give an agent its own key and quota.', href: called ? href('agents') : CONNECT,
      done: called, fact: many(agents.length, 'agent') });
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
