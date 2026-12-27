// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The parts Connect an agent (Connect.tsx) and New key (screens/keys/NewKey.tsx) share: a line of code with a
// Copy button, a key just made and shown once, and the skills the server carries with the command that installs
// them.
import { useEffect, useState } from 'react';
import type { components } from '../../api/schema';
import { useApi } from '../../lib/useApi';
import { Chip } from '../../ui/Chip';
import { copyByField } from '../../ui/copyByField';
import { Button, EmptyState, ErrorState, Segmented } from '../../ui/kit';
import { type Preset, PRESETS } from './clients';

type SkillList = components['schemas']['SkillList'];

// useCopy copies text when asked: "copied" for 2 seconds after it worked, "failed" when neither the clipboard
// nor the kit's hidden field (a page on plain http, a browser that refused) took the text.
function useCopy(text: string): ['idle' | 'copied' | 'failed', () => void] {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  useEffect(() => {
    if (state !== 'copied') return;
    const t = setTimeout(() => setState('idle'), 2000);
    return () => clearTimeout(t);
  }, [state]);
  const copy = () => {
    const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
    const byField = () => setState(copyByField(text) ? 'copied' : 'failed');
    // With no clipboard the field copies now, inside the click, which is when a browser allows it.
    if (!clipboard?.writeText) byField();
    else clipboard.writeText(text).then(() => setState('copied'), byField);
  };
  return [state, copy];
}

// Copyable is text in a code element with a Copy button; block keeps its lines.
function Copyable({ text, label, block }: { text: string; label: string; block?: boolean }) {
  const [state, copy] = useCopy(text);
  return (
    <div className="ag-copy">
      <div className={block ? 'ag-code block' : 'ag-code'}>
        {block ? <pre className="mono">{text}</pre> : <code className="mono">{text}</code>}
        <Button size="xs" variant="ghost" icon={state === 'copied' ? 'check' : 'copy'} aria-label={`${state === 'copied' ? 'Copied' : 'Copy'} ${label}`} onClick={copy}>
          {state === 'copied' ? 'Copied' : 'Copy'}
        </Button>
      </div>
      {state === 'failed' && <p className="ag-hint">Select the text and copy it.</p>}
    </div>
  );
}

// Skills is the skills the server carries and the command that installs them, starting on the client's preset.
// It draws no box of its own: the section it sits in gives it its place and its gaps.
export function Skills({ preset: first = 'claude' }: { preset?: Preset }) {
  const { data, error, reload } = useApi<SkillList>('/admin/v1/skills');
  const [preset, setPreset] = useState<Preset>(first);
  const command = `bobr skills install --agent ${preset}`;
  let list;
  if (error !== undefined) list = <ErrorState error={error} onRetry={reload} />;
  else if (!data) list = <p className="ag-hint">Loading the skills...</p>;
  else if (!data.skills.length) list = <EmptyState title="This server carries no skills." />;
  else {
    list = (
      <ul className="ag-skills">
        {data.skills.map((s) => (
          <li key={s.name}>
            <div className="ag-skill-h">
              <span className="mono">{s.name}</span>
              <Chip mono title="version">{s.version}</Chip>
            </div>
            <p className="muted">{s.description}</p>
          </li>
        ))}
      </ul>
    );
  }
  return (
    <>
      {list}
      <div className="ag-install">
        <div className="ag-client-h">
          <h4>Install them</h4>
          <Segmented<Preset> label="Agent" value={preset} options={PRESETS.map((p) => ({ value: p, label: p }))} onChange={setPreset} />
        </div>
        <Copyable key={command} text={command} label="the install command" />
        <p className="ag-hint">
          Run it in the project the agent works in, or add <span className="mono">--global</span> for every project.
        </p>
      </div>
      <p className="ag-plain">
        An agent that only has MCP reads a skill with the <span className="mono">skills_list</span> and{' '}
        <span className="mono">skills_show</span> tools.
      </p>
    </>
  );
}

// ShownOnce is a key just made, with a Copy button and the warning that it is not shown again. The
// caller holds the key in its own state only, and drops it on Done.
export function ShownOnce({ value }: { value: string }) {
  return (
    <div className="ag-shown">
      <Copyable text={value} label="the new key" />
      <p className="ag-plain ag-once">bobr shows a key once. Copy it now.</p>
    </div>
  );
}
