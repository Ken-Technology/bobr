// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The channels page's body: each notification channel with Send test, the sheet that adds and edits one,
// and where health notifications go. The page above it holds which form is open: its header has "New channel",
// and says the page's name, so the card repeats no title. With no channel the card is the empty state alone, whose
// New channel is then the page's filled button.
import { useState } from 'react';
import { can, useSession } from '../../session/session';
import { Chip } from '../../ui/Chip';
import { Button, Card, EmptyState, Field } from '../../ui/kit';
import { SecretField } from '../../ui/pickers';
import { StatusIcon } from '../../ui/StatusIcon';
import { BAD_NAME, channelForm, type ChannelForm, type ChannelSpec, channelSpec, NAME, type Obs } from './observability';
import { DeletePanel, FormDialog, FormSheet, TestLine, useSendTest } from './parts';

export function Channels({ o, edit, onEdit }: { o: Obs; edit: { name?: string } | null; onEdit(edit: { name?: string } | null): void }) {
  const admin = can(useSession(), 'admin');
  const [remove, setRemove] = useState<string | null>(null);
  const [health, setHealth] = useState(false);
  const channels = o.obs.channels ?? {};
  const names = Object.keys(channels).sort();
  // The health channel the settings name, when it is a channel: a name whose channel is gone names nothing.
  const stored = o.obs.health_channel;
  const hc = stored && Object.hasOwn(channels, stored) ? stored : undefined;
  return (
    <>
      <div className="scroll">
        <div className="content obs-stack">
          {names.length ? (
            <Card>
              <p className="obs-note obs-lead">Alerts and health notifications go to these. An alert rule picks its channels in its Notify field, a budget in its Send alerts to field.</p>
              <div className="obs-rows">
                {names.map((n) => (
                  <ChannelRow key={n} name={n} spec={channels[n]} admin={admin} onEdit={() => onEdit({ name: n })} onDelete={() => setRemove(n)} />
                ))}
              </div>
              <div className="obs-note obs-foot obs-health">
                <span>
                  {hc ? <>Health notifications go to <span className="mono">{hc}</span>.</>
                    : stored ? 'Health notifications are not sent anywhere: the channel picked for them is gone.'
                      : 'Health notifications are not sent anywhere yet.'}
                </span>
                {admin && <Button size="xs" variant="ghost" onClick={() => setHealth(true)}>{hc ? 'Change' : 'Pick a channel'}</Button>}
              </div>
            </Card>
          ) : (
            <Card>
              <EmptyState icon="bell" title="No channels yet" action={admin && <Button variant="primary" onClick={() => onEdit({})}>New channel</Button>}>
                Add a webhook or a Slack channel to get notifications.
              </EmptyState>
            </Card>
          )}
        </div>
      </div>
      {edit && <ChannelPanel o={o} name={edit.name} onClose={() => onEdit(null)} />}
      {remove && <DeletePanel o={o} what="channel" name={remove} field="channels" onClose={() => setRemove(null)} />}
      {health && <HealthPanel o={o} names={names} onClose={() => setHealth(false)} />}
    </>
  );
}

function ChannelRow({ name, spec, admin, onEdit, onDelete }: { name: string; spec: ChannelSpec; admin: boolean; onEdit(): void; onDelete(): void }) {
  const test = useSendTest(`/admin/v1/channels/${encodeURIComponent(name)}/test`, `Sent a test to the channel ${name}.`);
  return (
    <article className="obs-row" aria-label={name}>
      <div className="obs-line">
        <StatusIcon tone={spec.disabled ? 'off' : 'ok'} label={spec.disabled ? 'Off' : 'On'} />
        <span className="obs-name">{name}</span>
        <Chip>{spec.type}</Chip>
        <span className="obs-url">
          {spec.url ? <span className="mono" title={spec.url}>{spec.url}</span> : <>URL in secret <span className="mono">{spec.url_ref}</span></>}
        </span>
        {spec.secret_ref && (
          <span className="obs-meta">
            <span>Signed with secret <span className="mono">{spec.secret_ref}</span></span>
          </span>
        )}
        {admin && (
          <span className="obs-acts">
            <Button size="xs" disabled={test.busy} onClick={() => void test.run()}>Send test</Button>
            <Button size="xs" variant="ghost" onClick={onEdit}>Edit</Button>
            <Button size="xs" variant="ghost" onClick={onDelete}>Delete</Button>
          </span>
        )}
      </div>
      <TestLine ok={test.ok} text={test.text} />
    </article>
  );
}

function ChannelPanel({ o, name: editing, onClose }: { o: Obs; name?: string; onClose(): void }) {
  const old = editing === undefined ? undefined : o.obs.channels?.[editing];
  const [name, setName] = useState(editing ?? '');
  const [f, setF] = useState(() => channelForm(old));
  const [errors, setErrors] = useState<Partial<Record<keyof ChannelForm | 'name', string>>>({});
  const up = <K extends keyof ChannelForm>(k: K, v: ChannelForm[K]) => setF((p) => ({ ...p, [k]: v }));
  const webhook = f.type === 'webhook';

  function submit() {
    const out = channelSpec(f, old);
    let nameError: string | undefined;
    if (editing === undefined) {
      if (!NAME.test(name)) nameError = BAD_NAME;
      else if (Object.hasOwn(o.obs.channels ?? {}, name)) nameError = `There is a channel named ${name} already.`;
    }
    setErrors({ ...out.errors, name: nameError });
    const spec = out.spec;
    if (!spec || nameError) return undefined;
    const key = editing ?? name;
    return (x: Obs['obs']) => ({ ...x, channels: { ...x.channels, [key]: spec } });
  }

  return (
    <FormSheet
      title={editing === undefined ? 'New channel' : `Edit channel ${editing}`}
      o={o}
      onClose={onClose}
      onSubmit={submit}
      section="Channel"
      hint="Where a notice is sent: a webhook or a Slack channel."
      save={editing === undefined ? 'Create channel' : 'Save channel'}
      done={editing === undefined ? `Created the channel ${name}.` : `Saved the channel ${editing}.`}
      // A new channel needs its name and where it posts: a webhook's URL, or the secret that holds one.
      ready={editing !== undefined || (name.trim() !== '' && ((webhook && f.url.trim() !== '') || f.url_ref !== ''))}
    >
      {editing === undefined && (
        <Field label="Name" error={errors.name}>
          <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
        </Field>
      )}
      <Field label="Type">
        <select className="input sel-in" value={f.type} onChange={(e) => up('type', e.target.value)}>
          <option value="webhook">webhook</option>
          <option value="slack">slack</option>
        </select>
      </Field>
      {webhook && (
        <Field label="URL" error={errors.url} hint="Where the webhook posts. Or leave it empty and name a URL secret.">
          <input
            className="input mono" value={f.url} placeholder="https://hooks.example.com/bobr" autoComplete="off" spellCheck={false}
            onChange={(e) => up('url', e.target.value)}
          />
        </Field>
      )}
      <Field
        label="URL secret"
        error={errors.url_ref}
        hint={`${webhook ? 'The secret that holds the URL, if you would rather not keep it in the settings' : "The secret that holds Slack's incoming-webhook URL"}. Pick a stored one, or store a new one.`}
      >
        <SecretField value={f.url_ref || null} suggestedName={`${editing ?? (name || 'channel')}-url`} onChange={(v) => up('url_ref', v ?? '')} />
      </Field>
      {webhook && (
        <Field label="Signing secret" hint="The secret whose value signs each body, sent as X-Bobr-Signature.">
          <SecretField value={f.secret_ref || null} suggestedName={`${editing ?? (name || 'channel')}-signing`} onChange={(v) => up('secret_ref', v ?? '')} />
        </Field>
      )}
      <label className="check">
        <input type="checkbox" checked={f.disabled} onChange={(e) => up('disabled', e.target.checked)} />
        Disabled
      </label>
    </FormSheet>
  );
}

// HealthPanel picks the channel health notifications go to, or none. A name the settings hold that is no longer a
// channel stays in the list, so the select shows what is stored.
function HealthPanel({ o, names, onClose }: { o: Obs; names: string[]; onClose(): void }) {
  const hc = o.obs.health_channel ?? '';
  const [pick, setPick] = useState(hc);
  const options = hc && !names.includes(hc) ? [...names, hc].sort() : names;
  return (
    <FormDialog title="Health notifications" o={o} onClose={onClose} done="Saved where health notifications go."
      onSubmit={() => (x) => {
        const { health_channel: _was, ...rest } = x;
        return pick ? { ...rest, health_channel: pick } : rest;
      }}>
      <Field label="Send them to" hint="A bobr process tells this channel when something is wrong with itself: ledger rows spilled or lost, an exporter or a channel that keeps failing, or ingest refusing spans over its limit. Each problem at most once an hour.">
        <select className="input sel-in" value={pick} onChange={(e) => setPick(e.target.value)}>
          <option value="">Nowhere</option>
          {options.map((n) => <option key={n} value={n}>{n}</option>)}
        </select>
      </Field>
    </FormDialog>
  );
}
