// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's where-used (GET /admin/v1/objects/{kind}/{name}/references): every field of the fixture objects
// that names one object, with the id, path, field words and role internal/refs Find gives it, sorted by id. It
// knows every field the server reads but rate limits (their scopes and the route entries that name one), alerts,
// a judge's rubric and a suite's dataset. Only fixtures and tests import this file.
import type { Reference } from '../api/types';

// FixtureObjects are the specs the demo holds, by kind, then by name.
export type FixtureObjects = Map<string, Map<string, unknown>>;

type Spec = Record<string, unknown>;
type Block = {
  model?: string; vendors?: string[]; prompt?: { name?: string; label?: string } | null; picks?: { models?: { model?: string }[] } | null;
} | undefined;

const byName = (a: [string, unknown], b: [string, unknown]) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0);

export function findReferences(objs: FixtureObjects, kind: string, name: string): Reference[] {
  const out: Reference[] = [];
  const add = (holder: string, holderName: string, path: string, field: string, role: string, follows?: string[]) => {
    out.push({
      id: `${holder}/${holderName}#${path}`, kind: holder as Reference['kind'], name: holderName, path, field, role,
      ...(follows?.length ? { follows } : {}),
    });
  };
  // modelName: a model-name field names a model or a family of that name.
  const modelName = (v: unknown) => v === name && (kind === 'model' || kind === 'family');
  // is: value names the target as an object of kind k.
  const is = (k: string, v: unknown) => kind === k && v === name;
  // each calls fn with every object of kind k, in name order.
  const each = (k: string, fn: (n: string, s: Spec) => void) => {
    for (const [n, s] of [...(objs.get(k) ?? [])].sort(byName)) fn(n, (s ?? {}) as Spec);
  };
  const settingsOf = (s: unknown) => (s as Spec | undefined)?.settings as Block;

  // follows lists the operations that take their model from a default, as internal/refs does: for a group, each
  // of its operations that sets no model; for the project, each that sets none and whose group sets none or does
  // not exist.
  const groupModel = new Map([...(objs.get('group') ?? [])].map(([g, s]) => [g, settingsOf(s)?.model ?? '']));
  const follows = (holder: string): string[] => [...(objs.get('operation') ?? [])]
    .filter(([, s]) => !settingsOf(s)?.model)
    .filter(([, s]) => {
      const g = String((s as Spec | undefined)?.group ?? '');
      return holder === 'settings' ? !groupModel.get(g) : holder === `group/${g}` && groupModel.has(g);
    })
    .map(([op]) => `operation/${op}`)
    .sort();

  // block lists the fields of one settings block at pointer base; words go before each field's words.
  const block = (holder: string, holderName: string, base: string, words: string, b: Block) => {
    if (!b) return;
    if (modelName(b.model)) {
      const who = holder === 'settings' ? 'settings' : holder === 'group' ? `group/${holderName}` : '';
      add(holder, holderName, `${base}/model`, `${words}model`, 'model', who ? follows(who) : undefined);
    }
    (b.vendors ?? []).forEach((v, i) => {
      if (is('vendor', v)) add(holder, holderName, `${base}/vendors/${i}`, `${words}vendor order`, 'vendor_order');
    });
    // A prompt's labels are named only by a pinned label: latest names none.
    if (b.prompt && b.prompt.name === name) {
      if (kind === 'prompt') add(holder, holderName, `${base}/prompt/name`, `${words}prompt`, 'prompt_binding');
      else if (kind === 'prompt_labels' && b.prompt.label && b.prompt.label !== 'latest') {
        add(holder, holderName, `${base}/prompt/label`, `${words}prompt label`, 'prompt_binding');
      }
    }
    (b.picks?.models ?? []).forEach((m, i) => {
      if (modelName(m.model)) add(holder, holderName, `${base}/picks/models/${i}/model`, `${words}picks`, 'pick');
    });
  };
  // scope lists the values of one match or exclude scope at pointer at that name the target, one dimension at a time.
  const scope = (holder: string, n: string, at: string, words: string, role: string, sc: unknown) => {
    const dims: [key: string, words: string, names: (v: unknown) => boolean][] = [
      ['vendor', 'vendors', (v) => is('vendor', v)], ['model', 'models', modelName],
      ['group', 'groups', (v) => is('group', v)], ['operation', 'operations', (v) => is('operation', v)],
    ];
    for (const [key, w, names] of dims) {
      (((sc as Spec | undefined)?.[key] ?? []) as string[]).forEach((v, i) => {
        if (names(v)) add(holder, n, `${at}/${key}/${i}`, `${words} ${w}`, role);
      });
    }
  };

  // The settings object's admin_only list names operations and groups.
  each('settings', (n, s) => {
    block('settings', n, '/defaults', 'default ', s.defaults as Block);
    ((s.admin_only ?? []) as string[]).forEach((v, i) => {
      if (is('operation', v) || is('group', v)) add('settings', n, `/admin_only/${i}`, 'admin only', 'admin_only');
    });
  });
  each('group', (n, s) => block('group', n, '/settings', '', s.settings as Block));
  each('operation', (n, s) => {
    block('operation', n, '/settings', '', s.settings as Block);
    ((s.variants ?? []) as { name: string; settings?: Block }[]).forEach((v, i) => block('operation', n, `/variants/${i}/settings`, `variant ${v.name} `, v.settings));
    if (is('group', s.group)) add('operation', n, '/group', 'group', 'group');
    if (modelName(s.budget_model)) add('operation', n, '/budget_model', 'budget model', 'budget_model');
  });
  each('override', (n, s) => {
    block('override', n, '/settings', '', s.settings as Block);
    if (is('operation', s.operation)) add('override', n, '/operation', 'operation', 'override_operation');
    if (is('group', s.group)) add('override', n, '/group', 'group', 'override_group');
  });
  // Each route entry's vendor.
  each('model', (n, s) => ((s.route ?? []) as { vendors?: { vendor?: string }[] }[]).forEach((tier, i) => (tier.vendors ?? []).forEach((rv, j) => {
    if (is('vendor', rv.vendor)) add('model', n, `/route/${i}/vendors/${j}/vendor`, `route tier ${i + 1}`, 'route');
  })));
  each('budget', (n, s) => {
    scope('budget', n, '/match', 'match', 'budget_match', s.match);
    scope('budget', n, '/exclude', 'exclude', 'budget_exclude', s.exclude);
    if (modelName(s.switch_to)) add('budget', n, '/switch_to', 'switch to', 'budget_switch_to');
    ((s.exempt ?? []) as { models?: string[] }[]).forEach((e, i) => (e.models ?? []).forEach((m, j) => {
      if (modelName(m)) add('budget', n, `/exempt/${i}/models/${j}`, 'exempt models', 'budget_exempt');
    }));
  });
  // A family's current is a model, never another family.
  each('family', (n, s) => {
    if (kind === 'model' && s.current === name) add('family', n, '/current', 'current model', 'family_current');
  });
  each('judge', (n, s) => {
    if (modelName(s.model)) add('judge', n, '/model', 'judge model', 'judge_model');
    ((s.panel ?? []) as string[]).forEach((m, i) => {
      if (modelName(m)) add('judge', n, `/panel/${i}`, 'panel', 'judge_model');
    });
  });
  each('suite', (n, s) => {
    if (is('operation', s.operation)) add('suite', n, '/operation', 'operation', 'suite_operation');
    ((s.scorers ?? []) as { name: string; judge?: string }[]).forEach((sc, i) => {
      if (is('judge', sc.judge)) add('suite', n, `/scorers/${i}/judge`, `scorer ${sc.name} judge`, 'suite_judge');
    });
  });
  each('experiment', (n, s) => {
    if (is('operation', s.operation)) add('experiment', n, '/operation', 'operation', 'experiment_operation');
  });
  return out.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}
