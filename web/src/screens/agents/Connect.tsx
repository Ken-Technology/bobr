// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Connect an agent: #/agents?connect= is a grid of clients, and #/agents?connect=<client> that client's sheet
// over it: a key made in place under a name and an optional note, its role, the client's config with the address
// and the key filled in, a wait until the agent is seen, and the skills. The name comes before the role, as in
// New key. The key is on the sheet once: in the config's command where the client has one, else in the key's
// own field.
import { type ReactElement, useEffect, useId, useState } from 'react';
import { api } from '../../api/client';
import type { APIKey, Role4Key } from '../../api/types';
import { can, useSession } from '../../session/session';
import { closeSheet, href, navigate } from '../../shell/route';
import { Section } from '../../ui/form';
import { Button, Icon, PageHeader } from '../../ui/kit';
import { Sheet } from '../../ui/Sheet';
import { Snippet } from '../../ui/Snippet';
import { StatusMark } from '../../ui/StatusIcon';
import { TemplateGrid } from '../../ui/TemplateGrid';
import { connectHref, keyMade } from '../keys/Keys';
import { RolePicker } from '../keys/NewKey';
import { FirstCall } from '../quickstart/FirstCall';
import { CreateKeyButton, KeyStep, type KeyStepState, type MadeKey, toastKeyCreated } from '../quickstart/KeyStep';
import { POLL_MS, useFirstCall } from '../quickstart/useFirstCall';
import { KeyShownInConfig, Skills } from './Agents';
import { clientOf, CLIENTS, type ConnectClient, ENV_TAB, firstTab, JUST_A_KEY, suggestName } from './clients';
import './agents.css';

const CRUMBS = [{ label: 'Agents', href: href('agents') }];

// useKeyUsed says when the key of that name was first used: it reads the key list at once and then every
// POLL_MS until the key has a last use. An MCP client connects without making an AI call, so this is the
// sheet's sign that the agent reached bobr; the wait for a call stands beside it.
function useKeyUsed(name: string | undefined): string | undefined {
  const [usedAt, setUsedAt] = useState<string>();
  useEffect(() => {
    if (!name || usedAt !== undefined) return;
    let live = true;
    const ask = () => api.get<APIKey[]>('/admin/v1/keys').then(
      (keys) => {
        const at = keys.find((k) => k.name === name && !k.revoked_at)?.last_used_at;
        if (live && at) setUsedAt(at);
      },
      () => undefined, // a read that failed is asked again
    );
    void ask();
    const t = setInterval(() => void ask(), POLL_MS);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [name, usedAt]);
  return usedAt;
}

// OWN_KEY is the line for someone who has a key already: the sheet's Config section reads it, where the quickstart
// says its snippet does.
const OWN_KEY = 'A key you already have works too: the config reads it from $BOBR_KEY.';

// Made is the key this sheet made, with the role it was made with: the server's answer, else the role the request
// was sent with. The role cards are gone once it exists.
interface Made extends MadeKey { role: Role4Key }

// The sheet leaves for the list as the router's closeSheet does: opened from the grid, the list's address takes its
// own place, so Back from the list goes to the grid, never into the sheet again; opened from that list itself (a
// link to one client), it goes back to it.
function ConnectSheet({ client: c }: { client: ConnectClient }) {
  const session = useSession();
  const admin = can(session, 'admin');
  const form = useId();
  const [role, setRole] = useState<Role4Key>(c.role);
  // The key lives only in this state: it is shown once, and gone when the sheet closes.
  const [made, setMade] = useState<Made>();
  const [step, setStep] = useState<KeyStepState>({ busy: false, named: true });
  const [tab, setTab] = useState<string>(ENV_TAB.value);
  const wait = useFirstCall({ caller: made?.name, off: !made });
  const usedAt = useKeyUsed(made?.name);
  const client = c === JUST_A_KEY ? undefined : c.slug;
  // "Just a key" is a key for whatever its owner likes: its sentences speak of a key, not of an agent.
  const agent = c !== JUST_A_KEY;
  // Done, Close, Cancel and Escape all leave the same way. With a key made, the list is the one that holds it (a
  // key made for a client, or one that may do more than call, is an agent's), and a toast says the key exists.
  const close = () => {
    closeSheet(href(!made || client || made.role !== 'call' ? 'agents' : 'keys'));
    if (made) toastKeyCreated(made.name);
  };
  const values = { mcp: `${location.origin}/mcp`, base: location.origin, key: made?.secret ?? '<your key>' };
  return (
    // Nothing is made yet, so the outline button cancels; once the key exists there is nothing to cancel, and it
    // closes. The one filled button is the step that matters: Create a key until the key exists, then Done.
    <Sheet title={c.sheet} onClose={close} cancelLabel={made ? 'Close' : 'Cancel'} className="ag cn"
      primary={admin && (made ? <Button variant="primary" onClick={close}>Done</Button> : <CreateKeyButton form={form} state={step} />)}>
      {/* Each section is a numbered step. The kit counts them, so one a client has not leaves no gap. */}
      <Section number title="Name and key" hint={agent ? 'Made here, for this agent. bobr keeps only its hash.' : 'Made here. bobr keeps only its hash.'}>
        {/* The line for a key the person has names the section that reads it, and a sheet with no Config has none.
            A key whose create outlives the sheet is in the list at once: the list reads again (keyMade). The note
            typed under the name is the reason the key's history keeps. With a Config the made key is in its
            command, shown once there, so the step draws no field of the key: its card copies it. */}
        <KeyShownInConfig.Provider value={!!c.where}>
          <KeyStep form={form} onState={setStep} made={made} defaultName={suggestName(c.slug, session.principal?.name ?? '')} role={role} client={client} note
            ownKeyLine={c.where ? OWN_KEY : null} onCreated={keyMade} onMade={(key) => setMade({ ...key, role: key.role ?? role })} />
        </KeyShownInConfig.Provider>
      </Section>
      {admin && (
        <Section number title="Role" hint={agent ? "What the agent's key may do." : 'What the key may do.'}>
          {/* Off while the create runs: the picked card stays the role that was sent. Once the key exists the
              role is a fact of it, said in a card and not picked again. */}
          <RolePicker value={role} onChange={setRole} made={made?.role} off={step.busy} />
        </Section>
      )}
      {c.where && (
        <Section number title="Config" hint={c.where}>
          {/* The key is in the first tab alone (Shell, or the client's one command after the line that sets the
              key), so only that tab says "Shown once". */}
          <Snippet label="Config" tabs={[firstTab(c), ...c.tabs]} value={tab} onChange={setTab} values={values} once={made && tab === ENV_TAB.value ? 'key' : undefined} />
        </Section>
      )}
      {admin && (
        <Section number title="First call" hint={c.start}>
          {/* Until the key is made the step is its number, its name and what to do there, and nothing else: there
              is no key to wait for yet, and no sentence says so. */}
          {made && (
            <div>
              {/* A live line, on the page before its words: a screen reader hears "Connected" when it arrives. */}
              <p className="cn-live" role="status">
                {usedAt !== undefined && <StatusMark value="ok" word label="Connected. The key was used." size={14} />}
              </p>
              <FirstCall wait={wait} hint={`Checks every 3 seconds for a call from ${made.name}.`} />
            </div>
          )}
        </Section>
      )}
      {/* After the wait, which is the step that follows the config: the skills are more to read, and above it they
          put the wait below the fold. */}
      {c.skills && (
        <Section number title="Skills" hint="What the server teaches an agent, and the command that installs it.">
          <Skills preset={c.skills} />
        </Section>
      )}
    </Sheet>
  );
}

export function ConnectPage({ client }: { client: string }): ReactElement {
  const picked = clientOf(client);
  return (
    <>
      <PageHeader icon="bot" title="Connect an agent" crumbs={CRUMBS} actions={<Button size="sm" href={href('agents')}>Cancel</Button>} />
      <div className="scroll">
        <div className="content cn">
          <div className="cn-intro">
            <span className="cn-kind" aria-hidden="true"><Icon name="plug" size={18} /></span>
            <div>
              <h2>What is connecting?</h2>
              <p>Pick the client. bobr makes its key, fills in its config and waits for its first call.</p>
            </div>
          </div>
          {/* The card whose sheet is open is ringed under it. */}
          <TemplateGrid label="Start from a client"
            templates={CLIENTS.map((c) => ({ key: c.slug, title: c.title, hint: c.hint, icon: c.icon, on: picked?.slug === c.slug }))}
            onPick={(slug) => navigate(connectHref(slug))}
            scratch={{
              label: JUST_A_KEY.title, hint: JUST_A_KEY.hint, icon: JUST_A_KEY.icon, on: picked?.slug === JUST_A_KEY.slug,
              onPick: () => navigate(connectHref(JUST_A_KEY.slug)),
            }} />
        </div>
      </div>
      {/* A sheet per client: another client's sheet starts with its own name and role, and never shows this one's key. */}
      {picked && <ConnectSheet key={picked.slug} client={picked} />}
    </>
  );
}
