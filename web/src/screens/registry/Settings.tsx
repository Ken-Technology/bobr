// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Settings > General page, whose form is ../settings/General.tsx (the members are on Access), and the rows
// and words that show a Settings object, which the operation page uses too.
import { Fragment, type ReactNode } from 'react';
import type { Settings as SettingsT } from '../../api/types';
import { count } from '../../lib/format';
import { valueLine } from '../../lib/valueWords';
import { EntityLink } from '../../ui/EntityLink';
import { NOT_SET } from '../../ui/form';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { type CachePolicy, cacheText } from './CacheFields';
import { GeneralSettings } from '../settings/General';
import { type Effective, type Registry, type SettingKey, SETTING_KEYS, type Source } from './registry';

export type PromptRef = NonNullable<SettingsT['prompt']>;

export const FROM_LABEL: Record<string, string> = { variant: 'from variant', group: 'from group', project: 'from project' };

// FromNote says where a value comes from, right after it: "from group support" with the group linked to its
// operations, "from project", "from variant". With operation it says "from the operation" too; without, a value the
// operation sets itself needs no note.
export function FromNote({ source, group, operation }: { source: Source; group?: string; operation?: boolean }) {
  if (source === 'operation' && !operation) return null;
  return (
    <span className="rg-from">
      {source === 'group' && group
        ? <>from group <EntityLink kind="group" name={group} preview={false} /></>
        : source === 'operation' ? 'from the operation' : FROM_LABEL[source]}
    </span>
  );
}

// breakable lets a prompt's name break after each / and before its @ on a narrow screen, and nowhere else:
// "support/<wbr>reply-system<wbr>@production".
export function breakable(text: string): ReactNode {
  return text.split(/(?<=\/)|(?=@)/).map((part, i) => <Fragment key={i}>{i > 0 && <wbr />}{part}</Fragment>);
}

// SETTING_LABEL names each setting in words.
export const SETTING_LABEL: Record<SettingKey, string> = {
  model: 'Model', vendors: 'Vendors', thinking: 'Thinking', max_tokens: 'Max tokens', temperature: 'Temperature',
  prompt: 'Prompt', cache: 'Cache', capture: 'Capture', eval_gate: 'Eval gate',
};

// settingText writes a setting's value to read: a string as it is, a list of names joined, a max_tokens with
// commas ("1,024"), a prompt as the server names it ("support/reply-system@production", "support/tone@v2"; no
// label and no version is production), anything else (an object, a number, a boolean) in words (valueLine).
export function settingText(key: SettingKey, v: unknown): string {
  if (typeof v === 'string') return v;
  if (key === 'prompt' && typeof v === 'object' && v !== null && typeof (v as PromptRef).name === 'string') {
    const p = v as PromptRef;
    return `${p.name}@${p.version ? `v${p.version}` : p.label || 'production'}`;
  }
  if (Array.isArray(v) && v.every((x) => typeof x === 'string')) return v.join(', ');
  if (key === 'max_tokens' && typeof v === 'number') return count(v);
  return valueLine(v);
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// GATE_WORDS are the eval gate's values in words, as the settings form says them.
const GATE_WORDS: Record<string, string> = { required: 'Required', advisory: 'Advisory', off: 'Off' };

// settingWords is one setting in words, as the operation page and the project's defaults say it: names in mono, the
// thinking level and the eval gate as the form's lists name them, the cache block as a sentence, capture On or Off.
// A value of a shape the server does not store falls back to settingText.
export function settingWords(k: SettingKey, v: unknown): ReactNode {
  if (k === 'model' || k === 'prompt') return <span className="mono">{breakable(settingText(k, v))}</span>;
  if (k === 'vendors' && Array.isArray(v)) return <span className="mono">{v.join(', ')}</span>;
  if (k === 'thinking' && typeof v === 'string') return LEVEL_WORDS[v] ?? v;
  if (k === 'cache' && v && typeof v === 'object') return cap(cacheText(v as CachePolicy));
  if (k === 'capture' && typeof v === 'boolean') return v ? 'On' : 'Off';
  if (k === 'eval_gate' && typeof v === 'string') return GATE_WORDS[v] ?? v;
  if (k === 'temperature' && typeof v === 'number') return String(v);
  return settingText(k, v);
}

// SettingsRows lists every Settings field in words (settingWords): its value, or "Not set", and, when given
// effective values, the level each one comes from, after it. An eval_gate no level sets is off.
export function SettingsRows({ settings, effective, group }: {
  settings?: SettingsT; effective?: Partial<Record<SettingKey, Effective>>; group?: string;
}) {
  return (
    <dl className="kv rg-set">
      {SETTING_KEYS.map((k) => {
        const e = effective ? effective[k] : settings?.[k] !== undefined ? { value: settings[k], source: 'operation' as const } : undefined;
        return (
          <div key={k} className="rg-kvr">
            <dt>{SETTING_LABEL[k]}</dt>
            <dd className={e ? undefined : 'faint'}>
              {e ? settingWords(k, e.value) : k === 'eval_gate' ? `${NOT_SET}: off` : NOT_SET}
              {e && effective && <FromNote source={e.source} group={group} />}
            </dd>
          </div>
        );
      })}
    </dl>
  );
}

// SettingsPage is Settings > General, #/settings: the project's settings as one form on the page, drawn by
// ../settings/General.tsx.
export function SettingsPage({ r }: { r: Registry }) {
  return <GeneralSettings r={r} />;
}
