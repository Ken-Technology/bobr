// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The channels page's body: each notification channel as a row of the kit's table with one menu of its actions
// (Edit, Send test, Delete), the sheet that adds and edits one, and where health notifications go. The page above
// it holds which form is open, in the address: its header has "New channel", and says the page's name, so the card
// repeats no title. With no channel the card is the empty state, whose New channel is then the page's filled
// button; the line that says where health notifications go stays under it, and says they go nowhere. A row also
// names what sends to its channel, the alerts and the budgets, each a link to its page: both lists are the reads
// every screen shares (useObjects), so the page asks for them once. The project settings send to channels as well:
// health notifications, and the Notify lists of Settings > General. A row names those too, after its records, so a
// channel only the settings name never reads "Not used".
import { type ReactNode, useId, useMemo, useState } from 'react';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { useObjects } from '../../lib/objects';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Select, Switch } from '../../ui/form';
import { Button, Card, EmptyState, Field } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { SecretField } from '../../ui/pickers';
import { StatusIcon } from '../../ui/StatusIcon';
import { useMedia } from '../registry/useMedia';
import { BAD_NAME, channelForm, type ChannelForm, type ChannelSpec, channelSpec, NAME, type Obs } from './observability';
import { DeletePanel, FormDialog, FormSheet, Held, type Open, TestLine, useSendTests } from './parts';

// TYPES are the kinds of channel, in the words the list and the form write.
const TYPES = [{ value: 'webhook', label: 'Webhook' }, { value: 'slack', label: 'Slack' }];
const TYPE_WORD: Record<string, string> = Object.fromEntries(TYPES.map((t) => [t.value, t.label]));

// The widths under which the list leaves a column out, so it is never wider than its card: the secret a channel signs
// with under 1110px, and its type under 953px. A row then says them in a line under itself.
const NO_SIGNED = '(max-width: 1109px)';
const NO_TYPE = '(max-width: 952px)';

interface Row { name: string; spec: ChannelSpec }

// senders are the names of the objects of one kind that send to each channel, by the channel's name: an alert
// names its channels in notify, and so does a budget. A map with no prototype, so a channel named "constructor"
// finds nothing there.
function senders(list: ApiObject[] | undefined): Record<string, string[]> {
  const by: Record<string, string[]> = Object.create(null);
  for (const o of list ?? []) {
    for (const ch of new Set((o.spec as { notify?: string[] }).notify ?? [])) (by[ch] ??= []).push(o.name);
  }
  for (const names of Object.values(by)) names.sort();
  return by;
}

// SETTINGS_LISTS are the lists of the project settings that name channels, in the order Settings > General has
// their sections, each with the words a row says for it and what the tag's tooltip says after "Project settings: ".
const SETTINGS_LISTS: { word: string; title: string; of(spec: SettingsSpec): string[] | undefined }[] = [
  { word: 'Experiment results', title: 'experiment results are sent here', of: (s) => s.ab?.notify },
  { word: 'Batch jobs', title: "a batch job's end is sent here", of: (s) => s.batch?.notify },
  { word: 'Catalog notices', title: 'catalog notices are sent here', of: (s) => s.catalog?.notify },
  { word: 'Cache alerts', title: 'cache alerts are sent here', of: (s) => s.cache_notify },
];

// off draws a row that is turned off in the kit's muted row.
const off = (r: Row) => (r.spec.disabled ? 'dtbl-dim' : undefined);

export function Channels({ o, edit, onEdit, editHref }: {
  o: Obs;
  edit: Open;
  onEdit(edit: Open): void;
  // editHref is the address of a row's edit sheet: with it the row's name is a link there.
  editHref?(name: string): string;
}) {
  const admin = can(useSession(), 'admin');
  const [remove, setRemove] = useState<string | null>(null);
  const [health, setHealth] = useState(false);
  const channels = o.obs.channels ?? {};
  const names = Object.keys(channels).sort();
  const rows: Row[] = names.map((name) => ({ name, spec: channels[name] }));
  const tests = useSendTests((n) => `/admin/v1/channels/${encodeURIComponent(n)}/test`, (n) => `Sent a test to the channel ${n}.`);
  // The health channel the settings name, when it is a channel: a name whose channel is gone names nothing.
  const stored = o.obs.health_channel;
  const hc = stored && Object.hasOwn(channels, stored) ? stored : undefined;
  // What sends to each channel. An alert that is off is named too: it sends there again once it is on.
  const alerts = useObjects('alert');
  const budgets = useObjects('budget');
  const byAlert = useMemo(() => senders(alerts.data), [alerts.data]);
  const byBudget = useMemo(() => senders(budgets.data), [budgets.data]);
  const unread = alerts.error !== undefined || budgets.error !== undefined;
  const reading = !unread && (alerts.data === undefined || budgets.data === undefined);
  // What the project settings send to each channel: the lists of Settings > General that name it.
  const lists = SETTINGS_LISTS.filter((l) => l.of(o.spec)?.length);
  // usedBy is a row's Used by cell: the alerts, then the budgets, each the kit's tag of its kind, whose icon says
  // which it is, then what the settings send there, as tags with the settings' icon: health notifications, which
  // the line under the list picks, and each Notify list, a link to the page that holds it. "Not used" is said only
  // once both lists are read: while one cannot be, the cell says that.
  const usedBy = (name: string): ReactNode => {
    const a = byAlert[name] ?? [];
    const b = byBudget[name] ?? [];
    const own = lists.filter((l) => l.of(o.spec)!.includes(name));
    const healthy = hc === name;
    if (a.length + b.length + own.length === 0 && !healthy) return reading ? null : <span className="muted">{unread ? 'Could not be read' : 'Not used'}</span>;
    return (
      <span className="chips">
        {a.map((n) => <EntityLink key={`alert ${n}`} kind="alert" name={n} variant="tag" title={`Alert ${n}`} />)}
        {b.map((n) => <EntityLink key={`budget ${n}`} kind="budget" name={n} variant="tag" title={`Budget ${n}`} />)}
        {healthy && <Chip outline icon="settings" title="Health notifications go to this channel">Health notifications</Chip>}
        {own.map((l) => <Chip key={l.word} outline icon="settings" href={href('settings')} title={`Project settings: ${l.title}`}>{l.word}</Chip>)}
      </span>
    );
  };

  // The window's room: a phone draws its own row from every column, so nothing is left out for it here.
  const phone = usePhone();
  const noSigned = useMedia(NO_SIGNED) && !phone;
  const noType = useMedia(NO_TYPE) && !phone;
  const columns: Column<Row>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader.
    { key: 'state', header: <span className="sr">State</span>, label: 'State', icon: true,
      cell: (r) => <StatusIcon tone={r.spec.disabled ? 'off' : 'ok'} label={r.spec.disabled ? 'Off' : 'On'} /> },
    // Off is written beside the name too: the mark alone would say it only to a pointer over it. A plain word, as
    // on an exporter's row: no chip repeats the mark.
    { key: 'name', header: 'Name', phone: 'title', cell: (r) => r.name,
      after: (r) => (r.spec.disabled ? <span className="obs-state" aria-hidden="true">Off</span> : null) },
    // A type is a plain word in the secondary tone, as a kind is in every list: it is no state and no record.
    { key: 'type', header: 'Type', phone: 'line', phoneLabel: false, cell: (r) => <span className="muted">{TYPE_WORD[r.spec.type] ?? r.spec.type}</span> },
    // A long address is cut to one line on a wide screen, all of it in its tooltip and in the row's sheet; a phone
    // wraps it.
    { key: 'to', header: 'Sends to', phone: 'line', phoneLabel: false, maxWidth: '300px',
      cell: (r) => (r.spec.url ? <span className="mono obs-url" title={r.spec.url}>{r.spec.url}</span> : <>URL in secret <span className="mono">{r.spec.url_ref}</span></>) },
    { key: 'signed', header: 'Signed with', phone: 'line', cell: (r) => (r.spec.secret_ref ? <>Secret <span className="mono">{r.spec.secret_ref}</span></> : '') },
    { key: 'used', header: 'Used by', phone: 'line', cell: (r) => usedBy(r.name) },
  ];
  if (admin) {
    // One menu a row, at the right, under an empty header. On a phone it ends the row's first line.
    columns.push({
      key: 'more', header: '', label: 'Actions', width: '56px', align: 'right', phone: 'end',
      cell: (r) => (
        <MoreMenu label={`More for channel ${r.name}`} items={[
          { key: 'edit', label: 'Edit', run: () => onEdit({ name: r.name }) },
          { key: 'test', label: 'Send test', disabled: tests.of(r.name).busy, reason: 'A test is on its way.', run: () => void tests.run(r.name) },
          { key: 'delete', label: 'Delete', danger: true, run: () => setRemove(r.name) },
        ]} />
      ),
    });
  }

  // A test that failed stays under its row, across the table, and after it what the left out columns would say, in
  // their words: a person who may not edit a channel has no sheet to read them in.
  const under = (r: Row) => {
    const test = tests.of(r.name);
    const rest = [
      noType && `Type: ${TYPE_WORD[r.spec.type] ?? r.spec.type}`, noSigned && r.spec.secret_ref && `Signed with secret ${r.spec.secret_ref}`,
    ].filter(Boolean).join(' \u00b7 ');
    if (!test.text && !rest) return undefined;
    return (
      <div className="obs-under">
        <TestLine ok={test.ok} text={test.text} />
        {rest && <p className="obs-quiet">{rest}</p>}
      </div>
    );
  };

  return (
    <>
      <div className="scroll">
        <div className="content obs-stack">
          <Card>
            {names.length ? (
              <>
                <p className="obs-note obs-lead">
                  <span>Alerts and health notifications go to these. An alert rule picks its channels in its Notify field, a budget in its Send alerts to field.</span>
                  {' '}
                  <a className="link" href={href('alerts')}>Open Alerts</a>
                </p>
                <DataTable label="Channels" rows={rows} columns={columns.filter((c) => !(c.key === 'signed' && noSigned) && !(c.key === 'type' && noType))} rowKey={(r) => r.name} subRows={under} rowClass={off}
                  rowHref={admin && editHref ? (r) => editHref(r.name) : undefined} />
              </>
            ) : (
              <EmptyState
                icon="bell" title="No channels yet"
                action={admin
                  ? <Button variant="primary" icon="plus" onClick={() => onEdit({})}>New channel</Button>
                  : <Button variant="outline" href={href('alerts')}>Open Alerts</Button>}
                link={admin ? { label: 'Open Alerts', href: href('alerts') } : undefined}
              >
                {admin ? 'Add a webhook or a Slack channel to get notifications.' : 'Alerts and health notifications go to a webhook or a Slack channel. An admin adds one here.'}
              </EmptyState>
            )}
            {/* Where health notifications go is said with no channel too: nowhere. There is then none to pick. */}
            <div className="obs-note obs-foot obs-health">
              <span>
                {hc ? `Health notifications go to ${hc}.`
                  : stored ? 'Health notifications are not sent anywhere: the channel picked for them is gone.'
                    : 'Health notifications are not sent anywhere yet.'}
              </span>
              {admin && names.length > 0 && <Button size="xs" variant="ghost" onClick={() => setHealth(true)}>{hc ? 'Change' : 'Pick a channel'}</Button>}
            </div>
          </Card>
        </div>
      </div>
      {edit && <ChannelPanel key={edit.name ?? ''} o={o} name={edit.name} onClose={() => onEdit(null)} />}
      {remove && <DeletePanel o={o} what="channel" name={remove} field="channels" onClose={() => setRemove(null)} />}
      {health && <HealthPanel o={o} names={names} onClose={() => setHealth(false)} />}
    </>
  );
}

function ChannelPanel({ o, name: editing, onClose }: { o: Obs; name?: string; onClose(): void }) {
  const old = editing === undefined ? undefined : o.obs.channels?.[editing];
  const [name, setName] = useState(editing ?? '');
  const [f, setF] = useState(() => channelForm(old));
  const [errors, setErrors] = useState<Partial<Record<keyof ChannelForm | 'name', string>>>({});
  const up = <K extends keyof ChannelForm>(k: K, v: ChannelForm[K]) => setF((p) => ({ ...p, [k]: v }));
  const webhook = f.type === 'webhook';
  // A Slack channel has no URL field to leave empty, so the sheet says under the secret what its button waits for.
  const heldId = useId();
  const held = editing === undefined && !webhook && f.url_ref === '' ? channelSpec(f, old).errors?.url_ref : undefined;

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
      heldBy={held ? heldId : undefined}
    >
      {editing === undefined && (
        <Field label="Name" error={errors.name}>
          <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
        </Field>
      )}
      <Field label="Type">
        <Select value={f.type} options={TYPES} onChange={(v) => up('type', v)} />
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
      <Held id={heldId} text={held} />
      {webhook && (
        <Field label="Signing secret" hint="The secret whose value signs each body, sent as X-Bobr-Signature.">
          <SecretField value={f.secret_ref || null} suggestedName={`${editing ?? (name || 'channel')}-signing`} onChange={(v) => up('secret_ref', v ?? '')} />
        </Field>
      )}
      <Switch label="On" hint="While off, nothing is sent to this channel." checked={!f.disabled} onChange={(v) => up('disabled', !v)} />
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
        <Select value={pick} options={[{ value: '', label: 'Nowhere' }, ...options.map((n) => ({ value: n, label: n }))]} onChange={setPick} />
      </Field>
    </FormDialog>
  );
}
