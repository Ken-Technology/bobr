// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The parts the ways to make a key share (Connect an agent, New key and the quickstart's key step): a key just
// made and shown once, and the skills the server carries with the command that installs them.
import { useState } from 'react';
import type { components } from '../../api/schema';
import { useApi } from '../../lib/useApi';
import { Chip } from '../../ui/Chip';
import { copyByField } from '../../ui/copyByField';
import { EmptyState, ErrorState, Field, Icon, IconButton } from '../../ui/kit';
import { RadioCards } from '../../ui/RadioCards';
import { Snippet } from '../../ui/Snippet';
import { toast } from '../../ui/Toast';
import { type Preset, presetClient, PRESETS } from './clients';
import './agents.css';

type SkillList = components['schemas']['SkillList'];

const SKILL_DOCS = {
  label: 'How skills reach an agent', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/surfaces/skills.md#how-skills-reach-an-agent', newTab: true,
};

// Skills is the skills the server carries and the command that installs them, starting on the client's preset. The
// agent is picked as the quickstart picks how you call, with the kit's pills, from the agents the command knows: that
// list is not the grid's, and the line beside the heading says whose it is. It draws no box of its own: the section it
// sits in gives it its place and its gaps.
export function Skills({ preset: first = 'claude' }: { preset?: Preset }) {
  const { data, error, reload } = useApi<SkillList>('/admin/v1/skills');
  const [preset, setPreset] = useState<Preset>(first);
  const command = `bobr skills install --agent ${preset}`;
  let list;
  if (error !== undefined) list = <ErrorState error={error} onRetry={reload} />;
  else if (!data) list = <p className="ag-hint">Loading the skills...</p>;
  else if (!data.skills.length) list = (
    <EmptyState title="This server carries no skills" link={SKILL_DOCS}>A server carries the skills of its own version of bobr.</EmptyState>
  );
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
          <span className="muted">The agents <span className="mono">bobr skills install</span> knows.</span>
        </div>
        <RadioCards<Preset> label="Agent" layout="row" pill value={preset} onChange={setPreset} options={PRESETS.map((p) => ({ value: p, ...presetClient(p) }))} />
        {/* One tab, so the snippet draws no strip: "Shell" is the line over the command, as in the config. */}
        <Snippet label="Install command" tabs={[{ value: preset, label: 'Shell', code: command }]} />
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

// copyKey copies a key just made and says in a toast whether it did. Where the page has no clipboard (plain http)
// or the browser refused it, the kit's hidden field copies.
export async function copyKey(value: string): Promise<void> {
  let ok = false;
  try {
    await navigator.clipboard.writeText(value);
    ok = true;
  } catch {
    ok = copyByField(value);
  }
  // One toast call per sentence, each a literal: Toast.wording.test.ts reads them.
  if (ok) toast('Copied the key.');
  else toast({ message: 'Could not copy the key. Select it in the field and copy it.', tone: 'fail' });
}

// ShownOnce is a key just made: a read-only field that selects itself, a Copy button and the warning that it is
// not shown again. It is the one way the app shows a new key outside the code that holds it.
// The caller holds the key in its own state only, and drops it when its surface closes. button false leaves the
// Copy button out, for a caller that draws its own over the field (the key step's done card, with copyKey).
// field false leaves the field and its button out and keeps the warning, for a surface that shows the key in a
// place of its own: Connect an agent fills it into the command to copy, so the key is on the screen once.
// Whatever made the key still copies it (the key step's Copy key).
export function ShownOnce({ value, button = true, field = true }: { value: string; button?: boolean; field?: boolean }) {
  return (
    <div className="ag-shown">
      {field && (
        <div className="ag-shown-row">
          <Field label="Key">
            <input className="input mono" readOnly value={value} spellCheck={false} onFocus={(e) => e.currentTarget.select()} />
          </Field>
          {button && <IconButton icon="copy" label="Copy key" onClick={() => void copyKey(value)} />}
        </div>
      )}
      <p className="note warn"><Icon name="warn" size={14} /><span>This key is shown once. Copy it now.</span></p>
    </div>
  );
}
