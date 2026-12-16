// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Connect an agent: a panel over Spend > Keys and agents with what a coding agent needs to drive bobr.
// The MCP URL with a setup block per client, the skills the server carries with the command that
// installs them, and for an admin, a change key made for the agent and shown once.
import { type FormEvent, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, Panel, Pill, Segmented } from '../../ui/kit';
import { headerProblem, NAME } from '../registry/registry';

type SkillList = components['schemas']['SkillList'];
type CreateKeyResponse = components['schemas']['CreateKeyResponse'];

interface Client {
  name: string;
  where: string; // where the block goes
  setup(url: string): string;
}

// One setup block per client: the URL filled in, the key read from BOBR_KEY where the agent runs and
// never written here. Each block is the HTTP form of the client's section in docs/mcp.md, whose
// documentation is named above it.
export const CLIENTS: Client[] = [
  // https://code.claude.com/docs/en/mcp. Not `claude mcp add --header`: that puts the key on the command
  // line and in ~/.claude.json in plain text (docs/mcp.md); Claude Code expands ${BOBR_KEY} itself.
  {
    name: 'Claude Code',
    where: '.mcp.json at the project root',
    setup: (url) => JSON.stringify({ mcpServers: { bobr: { type: 'http', url, headers: { Authorization: 'Bearer ${BOBR_KEY}' } } } }, null, 2),
  },
  // https://developers.openai.com/codex/mcp
  {
    name: 'Codex',
    where: '~/.codex/config.toml',
    setup: (url) => `[mcp_servers.bobr]\nurl = "${url}"\nbearer_token_env_var = "BOBR_KEY"`,
  },
  // https://cursor.com/docs/mcp
  {
    name: 'Cursor',
    where: '.cursor/mcp.json',
    setup: (url) => JSON.stringify({ mcpServers: { bobr: { url, headers: { Authorization: 'Bearer ${env:BOBR_KEY}' } } } }, null, 2),
  },
  // https://opencode.ai/docs/mcp-servers/
  {
    name: 'opencode',
    where: 'opencode.json',
    setup: (url) => JSON.stringify({
      $schema: 'https://opencode.ai/config.json',
      mcp: { servers: { bobr: { type: 'remote', url, oauth: false, headers: { Authorization: 'Bearer {env:BOBR_KEY}' } } } },
    }, null, 2),
  },
  {
    name: 'Any HTTP MCP client',
    where: 'Streamable HTTP, with the key as a static header',
    setup: (url) => `POST ${url}\nAuthorization: Bearer $BOBR_KEY`,
  },
];

// The presets of `bobr skills install --agent`, in their order: skillset.Agents in
// internal/skillset/skillset.go.
const PRESETS = ['claude', 'codex', 'cursor', 'opencode', 'gemini'] as const;
type Preset = (typeof PRESETS)[number];

// useCopy copies text when asked: "copied" for 2 seconds after it worked, "failed" when the browser has
// no clipboard or refused.
function useCopy(text: string): ['idle' | 'copied' | 'failed', () => void] {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  useEffect(() => {
    if (state !== 'copied') return;
    const t = setTimeout(() => setState('idle'), 2000);
    return () => clearTimeout(t);
  }, [state]);
  const copy = () => {
    const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
    if (!clipboard?.writeText) {
      setState('failed');
      return;
    }
    clipboard.writeText(text).then(() => setState('copied'), () => setState('failed'));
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

function McpCard() {
  const url = `${location.origin}/mcp`;
  return (
    <Card>
      <CardHeader title="Connect an agent" />
      <div className="ag-cb">
        <Copyable text={url} label="the MCP URL" />
        <p className="ag-plain">
          An agent connects with a <span className="mono">change</span> key, set as <span className="mono">BOBR_KEY</span> where
          the agent runs and sent as <span className="mono">Authorization: Bearer &lt;key&gt;</span>.
        </p>
        {CLIENTS.map((c) => (
          <section key={c.name} className="ag-client" aria-label={c.name}>
            <div className="ag-client-h">
              <h3>{c.name}</h3>
              <span className="muted">{c.where}</span>
            </div>
            <Copyable block text={c.setup(url)} label={`the ${c.name} setup`} />
          </section>
        ))}
      </div>
    </Card>
  );
}

function SkillsCard() {
  const { data, error, reload } = useApi<SkillList>('/admin/v1/skills');
  const [preset, setPreset] = useState<Preset>('claude');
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
              <Pill title="version">{s.version}</Pill>
            </div>
            <p className="muted">{s.description}</p>
          </li>
        ))}
      </ul>
    );
  }
  return (
    <Card>
      <CardHeader title="Skills" />
      <div className="ag-cb">
        {list}
        <div className="ag-install">
          <div className="ag-client-h">
            <h3>Install them</h3>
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
      </div>
    </Card>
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

interface Problems { name?: string; reason?: string; form?: string }

// KeyCard makes a change key. The key lives only in this component's state: it is shown once, and
// gone on Done or when the panel closes. onCreated runs once the key is made.
function KeyCard({ onCreated }: { onCreated(): void }) {
  const [name, setName] = useState('');
  const [reason, setReason] = useState('');
  const [problems, setProblems] = useState<Problems>({});
  const [busy, setBusy] = useState(false);
  const [key, setKey] = useState<string>();
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const n = name.trim();
    const why = reason.trim();
    const found: Problems = {};
    if (!NAME.test(n)) {
      found.name = 'Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.';
    }
    if (!why) found.reason = 'Say why you create this key.';
    else found.reason = headerProblem(why);
    setProblems(found);
    if (found.name || found.reason) return;
    setBusy(true);
    try {
      const made = await api.send<CreateKeyResponse>('POST', '/admin/v1/keys', { name: n, role: 'change' }, { reason: why });
      // The table lists the key even when the panel closed while it was made.
      onCreated();
      if (!live.current) return;
      setKey(made.key);
    } catch (err) {
      if (!live.current) return;
      if (err instanceof ApiError && err.code === 'conflict') setProblems({ name: `A key named ${n} already exists. Choose another name.` });
      else setProblems({ form: err instanceof ApiError ? err.message : 'bobr did not answer. Try again.' });
    } finally {
      if (live.current) setBusy(false);
    }
  };

  const done = () => {
    setKey(undefined);
    setName('');
    setReason('');
    setProblems({});
  };

  return (
    <Card>
      <CardHeader title="Create an agent key"><Pill tone="neutral">change</Pill></CardHeader>
      {key !== undefined ? (
        <div className="ag-cb">
          <ShownOnce value={key} />
          <div className="ag-acts">
            <Button variant="primary" onClick={done}>Done</Button>
          </div>
        </div>
      ) : (
        <form className="ag-cb ag-form" onSubmit={submit} noValidate>
          <Field label="Name" error={problems.name} hint="Like ci-agent or release-bot.">
            <input className="input mono" value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
          <Field label="Reason" error={problems.reason}>
            <input className="input" value={reason} onChange={(e) => setReason(e.target.value)} autoComplete="off" />
          </Field>
          {problems.form && <p className="ag-err" role="alert">{problems.form}</p>}
          <div className="ag-acts">
            <Button type="submit" variant="primary" disabled={busy}>{busy ? 'Creating...' : 'Create key'}</Button>
          </div>
          <p className="ag-hint">
            Revoke a key under <a className="link" href={href('keys')}>Keys and agents</a> when its agent is done.
          </p>
        </form>
      )}
    </Card>
  );
}

// ConnectPanel draws the setup over the keys table: onClose goes back to the table, and onCreated runs when
// the key card made a key, so the table under the panel lists it.
export function ConnectPanel({ onClose, onCreated }: { onClose(): void; onCreated(): void }) {
  const admin = can(useSession(), 'admin');
  return (
    <Panel title="Connect an agent" onClose={onClose} size="wide" className="ag">
      <div className="ag-stack">
        <McpCard />
        <SkillsCard />
        {admin ? (
          <KeyCard onCreated={onCreated} />
        ) : (
          <Card>
            <p className="ag-cb ag-top ag-plain">Ask an admin for a <span className="mono">change</span> key for your agent.</p>
          </Card>
        )}
      </div>
    </Panel>
  );
}
