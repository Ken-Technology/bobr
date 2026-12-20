// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pickers a form names another thing with, all built on Combobox and MultiSelect: the objects of a
// registry kind (read once per page with useObjects), a named shortcut per kind with a hint for each
// object, tenants, notification channels, and the secret field. Inside Field, the label names the
// picker's input. Styled by styles/pickers.css.
import { type HTMLAttributes, type KeyboardEvent, type ReactElement, useMemo, useState } from 'react';
import '../styles/pickers.css';
import { api, ApiError } from '../api/client';
import type { components } from '../api/schema';
import type { ApiObject, ObjectKind, SpendReport } from '../api/types';
import { count, dateShort } from '../lib/format';
import { editRole, headerProblem, NAME, useObjects, useSharedGet } from '../lib/objects';
import { useApi } from '../lib/useApi';
import { can, useSession } from '../session/session';
import { Combobox, MultiSelect, type Option } from './Combobox';
import { ConfirmDialog, Dialog } from './form';
import { NoteField } from './NoteField';
import { Button, Field } from './kit';

type ChannelSpec = components['schemas']['ChannelSpec'];
type SecretList = components['schemas']['SecretList'];

// Rest is what a picker passes on to its Combobox: the id and aria props Field sets, and the root's.
type Rest = Omit<HTMLAttributes<HTMLDivElement>, 'onChange' | 'defaultValue' | 'placeholder'>;

export interface PickerProps { value: string | null; onChange(v: string | null): void; placeholder?: string; clearable?: boolean; disabled?: boolean }
export interface MultiPickerProps { value: string[]; onChange(v: string[]): void; placeholder?: string; max?: number; disabled?: boolean }

const DAY = 86_400_000;
const messageOf = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong');
const article = (word: string) => (/^[aeiou]/.test(word) ? `an ${word}` : `a ${word}`);
const kindWords = (kind: ObjectKind) => kind.replace(/_/g, ' ');

// listState is what a Combobox shows while a list loads or when it could not be read. A list that could
// not be read still takes a typed name, so a form is never stuck on it.
function listState(list: { data?: unknown; error?: unknown; loading: boolean }, empty?: string) {
  return {
    loading: list.loading && list.data === undefined,
    emptyText: list.error !== undefined ? `The list could not be read: ${messageOf(list.error)}. Type a name instead.` : empty,
    custom: list.error !== undefined,
  };
}

// filter and hint are read again whenever they change identity, and the options and their search index
// are built again with them: pass a function defined outside the component (or kept with useCallback),
// not one written inline, so a form with many pickers stays quick.
function useOptions(kind: ObjectKind, filter?: (o: ApiObject) => boolean, hint?: (o: ApiObject) => string | undefined) {
  const list = useObjects(kind);
  const options = useMemo<Option[]>(
    () => (list.data ?? []).filter((o) => !filter || filter(o)).map((o) => ({ value: o.name, hint: hint?.(o) })),
    [list.data, filter, hint],
  );
  return { list, options };
}

// ObjectPicker picks one object of kind by name. filter leaves objects out, hint adds a line under each
// name, and allowCustom takes a name that is not in the list. A value that is not in the list shows as it is.
// noneText is what the list says when there is no object to pick ("No rubrics yet"), in place of "No
// rubric matches.". Keep filter and hint the same function from render to render (see useOptions).
export function ObjectPicker({ kind, value, onChange, placeholder, clearable, allowCustom, filter, hint, noneText, disabled, ...rest }: {
  kind: ObjectKind;
  value: string | null;
  onChange(v: string | null): void;
  placeholder?: string;
  clearable?: boolean;
  allowCustom?: boolean;
  filter?(o: ApiObject): boolean;
  hint?(o: ApiObject): string | undefined;
  noneText?: string;
  disabled?: boolean;
} & Rest): ReactElement {
  const { list, options } = useOptions(kind, filter, hint);
  const none = noneText !== undefined && list.data !== undefined && !options.length;
  const s = listState(list, none ? noneText : `No ${kindWords(kind)} matches.`);
  return (
    <Combobox {...rest} value={value} options={options} onChange={onChange} placeholder={placeholder ?? `Pick ${article(kindWords(kind))}`}
      clearable={clearable} allowCustom={allowCustom || s.custom} loading={s.loading} emptyText={s.emptyText} disabled={disabled} />
  );
}

// ObjectsPicker picks many objects of kind by name, each a chip; max caps how many.
export function ObjectsPicker({ kind, value, onChange, placeholder, max, filter, hint, disabled, ...rest }: {
  kind: ObjectKind;
  value: string[];
  onChange(v: string[]): void;
  placeholder?: string;
  max?: number;
  filter?(o: ApiObject): boolean;
  hint?(o: ApiObject): string | undefined;
  disabled?: boolean;
} & Rest): ReactElement {
  const { list, options } = useOptions(kind, filter, hint);
  const s = listState(list, `No ${kindWords(kind)} matches.`);
  return (
    <MultiSelect {...rest} value={value} options={options} onChange={onChange} placeholder={placeholder ?? `Pick ${kindWords(kind)}s`} max={max}
      allowCustom={s.custom} loading={s.loading} emptyText={s.emptyText} disabled={disabled} />
  );
}

const specOf = <T,>(o: ApiObject) => o.spec as unknown as T;
const joined = (parts: (string | undefined | false)[]) => parts.filter(Boolean).join(', ') || undefined;

// The hints of the named pickers: a model's types, a vendor's adapter, a group's model, an operation's
// group and type, a prompt's type.
const modelHint = (o: ApiObject) => joined(specOf<{ types?: string[] }>(o).types ?? []);
const vendorHint = (o: ApiObject) => specOf<{ adapter?: string }>(o).adapter;
const groupHint = (o: ApiObject) => {
  const m = specOf<{ settings?: { model?: string } }>(o).settings?.model;
  return m ? `model ${m}` : undefined;
};
const operationHint = (o: ApiObject) => {
  const s = specOf<{ group?: string; type?: string }>(o);
  return joined([s.group && `group ${s.group}`, s.type]);
};
const promptHint = (o: ApiObject) => specOf<{ type?: string }>(o).type;

// ModelPicker and ModelsPicker take ObjectPicker's filter too, to leave models out (the settings' picks
// leave out the ones another row picked, a judge's the models that cannot grade). Keep it the same function
// from render to render. ModelPicker takes noneText too: what its list says when the filter leaves no model.
export function ModelPicker(p: PickerProps & { filter?(o: ApiObject): boolean; noneText?: string } & Rest): ReactElement {
  return <ObjectPicker {...p} kind="model" hint={modelHint} />;
}
export function ModelsPicker(p: MultiPickerProps & { filter?(o: ApiObject): boolean } & Rest): ReactElement {
  return <ObjectsPicker {...p} kind="model" hint={modelHint} />;
}
export function VendorPicker(p: PickerProps & Rest): ReactElement {
  return <ObjectPicker {...p} kind="vendor" hint={vendorHint} />;
}
export function VendorsPicker(p: MultiPickerProps & Rest): ReactElement {
  return <ObjectsPicker {...p} kind="vendor" hint={vendorHint} />;
}
export function GroupPicker(p: PickerProps & Rest): ReactElement {
  return <ObjectPicker {...p} kind="group" hint={groupHint} />;
}
export function GroupsPicker(p: MultiPickerProps & Rest): ReactElement {
  return <ObjectsPicker {...p} kind="group" hint={groupHint} />;
}
export function OperationPicker(p: PickerProps & Rest): ReactElement {
  return <ObjectPicker {...p} kind="operation" hint={operationHint} />;
}
export function OperationsPicker(p: MultiPickerProps & Rest): ReactElement {
  return <ObjectsPicker {...p} kind="operation" hint={operationHint} />;
}
export function PromptPicker(p: PickerProps & Rest): ReactElement {
  return <ObjectPicker {...p} kind="prompt" hint={promptHint} />;
}

// TENANT_DAYS is how far back TenantPicker looks for tenants.
const TENANT_DAYS = 90;

// useTenants lists the tenants that made calls in the last 90 days (GET /admin/v1/spend by tenant), most
// calls first, with how many calls each made. Every tenant picker on a page shares one request
// (useSharedGet): the 90 days start at 00:00 UTC, so the query is the same for all of them.
function useTenants() {
  const since = new Date(Math.floor((Date.now() - TENANT_DAYS * DAY) / DAY) * DAY).toISOString().replace(/\.\d+Z$/, 'Z');
  const spend = useSharedGet<SpendReport>('/admin/v1/spend', { by: 'tenant', since, limit: 1000 });
  const options = useMemo<Option[]>(() => {
    const rows = (spend.data?.rows ?? []).filter((r) => r.key !== '' && !r.others);
    const calls = new Map<string, number>();
    for (const r of rows) calls.set(r.key, (calls.get(r.key) ?? 0) + r.calls);
    return [...calls].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
      .map(([key, n]) => ({ value: key, hint: `${count(n)} ${n === 1 ? 'call' : 'calls'} in ${TENANT_DAYS} days` }));
  }, [spend.data]);
  return { options, s: listState(spend, `No tenant made a call in the last ${TENANT_DAYS} days. Type a name.`) };
}

// TenantPicker picks a tenant: the name a call gives in X-Bobr-Tenant. A tenant has no object of its
// own, so it lists the tenants that made calls in the last 90 days, most calls first, and takes any
// other name typed.
export function TenantPicker({ placeholder, ...rest }: PickerProps & Rest): ReactElement {
  const { options, s } = useTenants();
  return (
    <Combobox {...rest} options={options} placeholder={placeholder ?? 'Pick or type a tenant'} allowCustom loading={s.loading} emptyText={s.emptyText} />
  );
}

// TenantsPicker picks many tenants from the same list, each a chip. A typed name that is not in the
// list is taken too: a new tenant has made no call yet.
export function TenantsPicker({ placeholder, ...rest }: MultiPickerProps & Rest): ReactElement {
  const { options, s } = useTenants();
  return (
    <MultiSelect {...rest} options={options} placeholder={placeholder ?? 'Pick or type tenants'} allowCustom loading={s.loading} emptyText={s.emptyText} />
  );
}

// useChannels lists the notification channels of the settings' observability.channels, by name.
function useChannels() {
  const settings = useObjects('settings');
  const options = useMemo<Option[]>(() => {
    const project = settings.data?.find((o) => o.name === 'project');
    const channels = specOf<{ observability?: { channels?: Record<string, ChannelSpec> } }>(project ?? ({ spec: {} } as ApiObject)).observability?.channels ?? {};
    return Object.entries(channels).sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([name, c]) => ({ value: name, hint: joined([c.type, c.disabled && 'turned off']) }));
  }, [settings.data]);
  return { list: settings, options };
}

const NO_CHANNELS = 'The settings name no channel yet. Type a name.';

// AddChannel is onNew: the form opens a channel form over itself, and picks the channel once it is saved.
interface AddChannel { onNew?(): void }

// WithNew draws the picker with an "Add a channel" button beside it, for someone who may write the
// settings, when the form passes onNew. It lays out as SecretField does, picker and button in one row.
// Without onNew the picker is drawn alone, as before, and reads no session.
function WithNew({ onNew, disabled, children }: AddChannel & { disabled?: boolean; children: ReactElement }): ReactElement {
  return onNew ? <NewBeside onNew={onNew} disabled={disabled}>{children}</NewBeside> : children;
}

function NewBeside({ onNew, disabled, children }: { onNew(): void; disabled?: boolean; children: ReactElement }): ReactElement {
  if (!can(useSession(), editRole('settings'))) return children;
  return (
    <div className="secf">
      {children}
      {!disabled && <Button size="sm" variant="ghost" icon="plus" className="secf-add" onClick={onNew}>Add a channel</Button>}
    </div>
  );
}

// ChannelPicker picks a notification channel of the settings (observability.channels), by name. It
// takes a name that is not there yet: the channel can be added to the settings later. With onNew, an
// admin also gets Add a channel beside it.
export function ChannelPicker({ placeholder, onNew, ...rest }: PickerProps & Rest & AddChannel): ReactElement {
  const { list, options } = useChannels();
  const s = listState(list, NO_CHANNELS);
  return (
    <WithNew onNew={onNew} disabled={rest.disabled}>
      <Combobox {...rest} options={options} placeholder={placeholder ?? 'Pick a channel'} allowCustom loading={s.loading} emptyText={s.emptyText} />
    </WithNew>
  );
}

export function ChannelsPicker({ placeholder, onNew, ...rest }: MultiPickerProps & Rest & AddChannel): ReactElement {
  const { list, options } = useChannels();
  const s = listState(list, NO_CHANNELS);
  return (
    <WithNew onNew={onNew} disabled={rest.disabled}>
      <MultiSelect {...rest} options={options} placeholder={placeholder ?? 'Pick channels'} allowCustom loading={s.loading} emptyText={s.emptyText} />
    </WithNew>
  );
}

const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';

// SecretField names a secret: a vendor key, a webhook's signing secret, a Slack URL. It lists the stored
// secrets by name (GET /admin/v1/secrets, which only admin may read) and takes a typed name. An admin can
// also store a new one: a name and a masked value, saved with PUT /admin/v1/secrets/{name}. The value is
// never read back, shown again or kept once it is stored. Once the list is read, only a stored name is
// taken: anything else, a key pasted here by mistake too (one in lowercase looks like a name, and the
// server takes any name), is refused, never written, and not shown again, and the field offers Store a
// new one. While the list cannot be read, and for a role that may not read it, a typed name is taken.
export function SecretField({ value, onChange, suggestedName, disabled, ...rest }: {
  value: string | null;
  onChange(name: string | null): void;
  suggestedName?: string;
  disabled?: boolean;
} & Rest): ReactElement {
  const admin = can(useSession(), 'admin');
  const list = useApi<SecretList>(admin ? '/admin/v1/secrets' : null);
  const [adding, setAdding] = useState(false);
  const options = useMemo<Option[]>(
    () => (list.data?.secrets ?? []).map((s) => ({ value: s.name, hint: `stored ${dateShort(s.updated_at)}` })),
    [list.data],
  );
  const s = listState(list, admin ? 'No secret is stored yet.' : undefined);
  const [refused, setRefused] = useState(false);
  // listed: the stored secrets are known, so a name that is not among them names no secret.
  const listed = admin && list.data !== undefined;
  const pick = (v: string | null) => {
    const bad = v !== null && !options.some((o) => o.value === v) && (listed || !NAME.test(v));
    setRefused(bad);
    if (!bad) onChange(v);
  };
  return (
    <div className="secf">
      <Combobox {...rest} value={value} options={options} onChange={pick} clearable allowCustom disabled={disabled}
        aria-invalid={refused || rest['aria-invalid']}
        placeholder={admin ? 'Pick a stored secret' : "Type the secret's name"} loading={s.loading} emptyText={s.emptyText} />
      {admin && !disabled && (
        <Button size="sm" variant="ghost" icon="plus" className="secf-add" onClick={() => setAdding(true)}>Store a new one</Button>
      )}
      {refused && (
        <div className="field-err secf-err" role="alert">
          {listed
            ? 'That is not the name of a secret stored in bobr, so it was not used. Pick one from the list, or keep a new key or URL with Store a new one.'
            : 'That is not the name of a secret, so it was not used. A name is lowercase letters, digits, dots, dashes and underscores.'}
          {!listed && (admin ? ' To keep a new key or URL, use Store a new one.' : ' An admin stores new secrets.')}
        </div>
      )}
      {adding && (
        <StoreSecret suggestedName={suggestedName ?? value ?? ''} stored={options} onClose={() => setAdding(false)}
          onStored={(name) => {
            setAdding(false);
            list.reload();
            if (name !== value) onChange(name);
          }} />
      )}
    </div>
  );
}

// StoreSecret asks for a new secret's name, its value (masked) and an optional note, and stores it. A name
// already stored asks first, since storing replaces that secret for everything that names it.
function StoreSecret({ suggestedName, stored, onClose, onStored }: {
  suggestedName: string;
  stored: Option[];
  onClose(): void;
  onStored(name: string): void;
}) {
  const [name, setName] = useState(suggestedName);
  const [value, setValue] = useState('');
  const [note, setNote] = useState('');
  const [errors, setErrors] = useState<{ name?: string; value?: string; note?: string }>({});
  const [failed, setFailed] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [asking, setAsking] = useState(false);
  const replaces = stored.some((o) => o.value === name);

  async function store(replace = false) {
    if (busy) return;
    const e = {
      name: NAME.test(name) ? undefined : BAD_NAME,
      value: value === '' ? 'Paste the secret.' : undefined,
      note: note.trim() ? headerProblem(note) : undefined,
    };
    setErrors(e);
    if (e.name || e.value || e.note) return;
    if (replaces && !replace) {
      setAsking(true);
      return;
    }
    setAsking(false);
    setBusy(true);
    setFailed(undefined);
    try {
      await api.send('PUT', `/admin/v1/secrets/${encodeURIComponent(name)}`, { value }, { reason: note.trim() || undefined });
    } catch (err) {
      setBusy(false);
      setFailed(messageOf(err));
      return;
    }
    // The value is not kept once it is stored.
    setValue('');
    onStored(name);
  }
  const onEnter = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key !== 'Enter') return;
    e.preventDefault();
    void store();
  };

  return (
    <Dialog title="Store a new secret" onClose={() => !busy && onClose()} aria-busy={busy || undefined}
      actions={
        <>
          <Button onClick={onClose} held={busy}>Cancel</Button>
          <Button variant="primary" aria-disabled={busy || undefined} onClick={() => void store()}>{busy ? 'Storing' : 'Store secret'}</Button>
        </>
      }>
      <p className="dlg-text">bobr keeps the value encrypted and never shows it again. Forms name the secret by its name.</p>
      <Field label="Name" hint="Lowercase letters, digits, dots, dashes and underscores, such as fake-a-key." error={errors.name}>
        <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} onKeyDown={onEnter} />
      </Field>
      {replaces && <p className="secf-warn">A secret named {name} is stored already: storing replaces its value.</p>}
      <Field label="Value" error={errors.value}>
        <input className="input mono" type="password" value={value} autoComplete="new-password" spellCheck={false}
          onChange={(e) => setValue(e.target.value)} onKeyDown={onEnter} />
      </Field>
      <NoteField value={note} error={errors.note} onChange={setNote} onEnter={() => void store()} />
      {failed && <div className="dlg-err" role="alert">{failed}</div>}
      {asking && (
        <ConfirmDialog title={`Replace the secret ${name}?`} confirmLabel="Replace" danger onClose={() => setAsking(false)}
          onConfirm={() => void store(true)}>
          A secret named {name} is already stored. Storing this replaces it for everything that uses it.
        </ConfirmDialog>
      )}
    </Dialog>
  );
}
