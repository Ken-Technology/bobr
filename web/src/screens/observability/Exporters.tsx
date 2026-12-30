// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Exporters tab: each exporter as a row of the kit's table, with its health merged across processes and one
// menu of its actions (Edit, Send test, Delete), the sheet that adds and edits one, and the trace link. The page
// above it holds which form is open, in the address: its header has "New exporter", and its tab says Exporters, so
// the card repeats no title. With no exporter the card is the empty state, whose New exporter is then the page's
// filled button.
import { type FormEvent, type ReactNode, type RefObject, useEffect, useMemo, useRef, useState } from 'react';
import { ago, count, percent } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { ConfirmDialog, NOT_SET, Select, Switch } from '../../ui/form';
import { Button, Card, EmptyState, Field, Icon } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { SecretField } from '../../ui/pickers';
import { RadioCards } from '../../ui/RadioCards';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { useMedia } from '../registry/useMedia';
import {
  BAD_NAME, exporterForm, type ExporterForm, type ExporterSpec, exporterSpec, healthTone, type MergedHealth, mergeHealth, messageOf, NAME, type Obs,
  reasonProblem, TONE_LABEL, traceUrlProblem,
} from './observability';
import { DeletePanel, FormSheet, type Open, TestLine, useSendTests, useWrite } from './parts';

// CONTENT is what text an exporter's spans carry: the stored value, its words in the list and on its card, and the
// card's one sentence.
const CONTENT: { value: string; title: string; hint: string }[] = [
  { value: 'ref', title: 'Link', hint: 'Spans carry a link to the text bobr stored, not the text.' },
  { value: 'none', title: 'No text', hint: 'Spans carry no text and no link.' },
  { value: 'full', title: 'Full text', hint: 'Spans carry the prompt and the answer.' },
];
const CONTENT_WORD: Record<string, string> = Object.fromEntries(CONTENT.map((c) => [c.value, c.title]));
const PROTOCOLS = [{ value: 'http/protobuf', label: 'http/protobuf' }, { value: 'http/json', label: 'http/json' }];

// Row is one exporter as the table draws it: its settings, and its health when a process reported one today.
interface Row { name: string; spec: ExporterSpec; health?: MergedHealth }

// off draws a row that is turned off in the kit's muted row.
const off = (r: Row) => (r.spec.disabled ? 'dtbl-dim' : undefined);

// stateOf is a row's state as its mark and the word beside its name say it: Off for one turned off, else its health.
function stateOf(r: Row): { tone: 'ok' | 'fail' | 'warn' | 'none' | 'off'; word: string } {
  if (r.spec.disabled) return { tone: 'off', word: 'Off' };
  const tone = healthTone(r.health);
  return { tone, word: TONE_LABEL[tone] };
}

// stateWord writes the state beside the name when it is not healthy, so the row says why its mark is not green
// without a pointer over it. A plain word, in no color and no chip: the mark is the one place that says the state in
// its color. It is for the eye: the mark in the first cell already names the state.
function stateWord(r: Row) {
  const s = stateOf(r);
  return s.tone === 'ok' ? null : <span className="obs-state" aria-hidden="true">{s.word}</span>;
}

// The widths under which the list leaves a column out, so it is never wider than its card: the protocol and the
// content under 1280px, the sample under 1120px and the last success under 900px. A row then says them in a line under
// itself.
const NO_SETUP = '(max-width: 1279px)';
const NO_SAMPLE = '(max-width: 1119px)';
const NO_SUCCESS = '(max-width: 899px)';

const protocolOf = (r: Row) => r.spec.protocol ?? 'http/protobuf';
const contentOf = (r: Row) => CONTENT_WORD[r.spec.content ?? 'ref'] ?? r.spec.content;
const sampleOf = (r: Row) => percent(r.spec.sample || 1);
const successOf = (r: Row) => (r.health ? (r.health.last_success_at ? ago(r.health.last_success_at) : 'Never') : '');

// A count of today is drawn only for an exporter a process reported: an empty cell is the table's dash.
const today = (n: (h: MergedHealth) => number) => (r: Row) => (r.health ? count(n(r.health)) : '');

export function Exporters({ o, edit, onEdit, editHref, link }: {
  o: Obs;
  edit: Open;
  onEdit(edit: Open): void;
  // editHref is the address of a row's edit sheet: with it the row's name is a link there.
  editHref?(name: string): string;
  // link is the page's draft of the trace link (useTraceLink): with it the trace link is a field, which the page's
  // header saves. Without it the link is read only.
  link?: TraceLinkDraft;
}) {
  const admin = can(useSession(), 'admin');
  const [remove, setRemove] = useState<string | null>(null);
  // A phone draws its own row from every column, so nothing is left out for it here.
  const phone = usePhone();
  const noSetup = useMedia(NO_SETUP) && !phone;
  const noSample = useMedia(NO_SAMPLE) && !phone;
  const noSuccess = useMedia(NO_SUCCESS) && !phone;
  const health = useMemo(() => mergeHealth(o.status?.exporters ?? []), [o.status]);
  const exporters = o.obs.exporters ?? {};
  const names = Object.keys(exporters).sort();
  const rows: Row[] = names.map((name) => ({ name, spec: exporters[name], health: health[name] }));
  const tests = useSendTests((n) => `/admin/v1/otel/exporters/${encodeURIComponent(n)}/test`, (n) => `Sent a test to the exporter ${n}.`);

  const columns: Column<Row>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader.
    { key: 'state', header: <span className="sr">State</span>, label: 'State', icon: true,
      cell: (r) => {
        const s = stateOf(r);
        return <StatusIcon tone={s.tone} label={s.word} />;
      } },
    { key: 'name', header: 'Name', phone: 'title', cell: (r) => r.name, after: stateWord },
    { key: 'endpoint', header: 'Endpoint', mono: true, cut: true, maxWidth: '300px', phone: 'line', phoneLabel: false, cell: (r) => r.spec.endpoint },
    { key: 'protocol', header: 'Protocol', phone: 'line', cell: protocolOf },
    { key: 'content', header: 'Content', phone: 'line', cell: contentOf },
    { key: 'sample', header: 'Sample', help: 'The share of clean calls kept.', align: 'right', phone: 'line', cell: sampleOf },
    { key: 'sent', header: 'Sent', group: 'Today, UTC', align: 'right', phone: 'line', cell: today((h) => h.sent) },
    { key: 'dropped', header: 'Dropped', group: 'Today, UTC', align: 'right', phone: 'line', cell: today((h) => h.dropped) },
    // While an exporter is failing its count is the kit's red chip, as a failing figure is on every list.
    { key: 'failed', header: 'Failed', group: 'Today, UTC', align: 'right', phone: 'line',
      cell: (r) => (r.health && r.health.failed > 0 && stateOf(r).tone === 'fail' ? <Chip tone="fail">{count(r.health.failed)}</Chip> : today((h) => h.failed)(r)) },
    { key: 'success', header: 'Last success', phone: 'line', cell: successOf },
  ];
  const out = [noSetup && 'protocol', noSetup && 'content', noSample && 'sample', noSuccess && 'success'];
  if (admin) {
    // One menu a row, at the right, under an empty header. On a phone it ends the row's first line.
    columns.push({
      key: 'more', header: '', label: 'Actions', width: '56px', align: 'right', phone: 'end',
      cell: (r) => (
        <MoreMenu label={`More for exporter ${r.name}`} items={[
          { key: 'edit', label: 'Edit', run: () => onEdit({ name: r.name }) },
          { key: 'test', label: 'Send test', disabled: tests.of(r.name).busy, reason: 'A test is on its way.', run: () => void tests.run(r.name) },
          { key: 'delete', label: 'Delete', danger: true, run: () => setRemove(r.name) },
        ]} />
      ),
    });
  }

  // leftOut is what the columns the window has no room for would say, in the columns' words. A person who may not edit
  // an exporter has no sheet to read them in.
  const leftOut = (r: Row) => [
    noSetup && `Protocol: ${protocolOf(r)}`, noSetup && `Content: ${contentOf(r)}`, noSample && `Sample: ${sampleOf(r)}`,
    noSuccess && successOf(r) && `Last success: ${successOf(r)}`,
  ].filter(Boolean).join(' \u00b7 ');

  // under is what a row says under itself, across the table: that no process reported it, its last error with when
  // it was (in the text color while it is failing, quiet once it is not: the mark alone is red), and a test that
  // failed, and last what the left out columns would say. That no process reported it is said only once the health
  // was read: before, and when it did not load, the page does not know.
  const under = (r: Row) => {
    const test = tests.of(r.name);
    const failing = stateOf(r).tone === 'fail';
    const h = r.health;
    const silent = !h && o.status !== undefined;
    const last = h?.last_error_at ? `Last error ${ago(h.last_error_at)}${h.last_error ? `: ${h.last_error}` : ''}` : h?.last_error ? `Last error: ${h.last_error}` : undefined;
    const rest = leftOut(r);
    if (!silent && !last && !test.text && !rest) return undefined;
    return (
      <div className="obs-under">
        {silent && <p className="obs-quiet">No process reported this exporter today.</p>}
        {last && <p className={failing ? 'obs-last now' : 'obs-last'}>{last}</p>}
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
            {names.length > 0 && <p className="obs-note obs-lead">Each call goes out as OpenTelemetry spans to every exporter. Counts are for today, in UTC.</p>}
            {names.length > 0 && o.statusError !== undefined && (
              <div className="obs-in">
                <p className="note warn"><Icon name="warn" size={14} /><span>Health did not load: {messageOf(o.statusError)}</span></p>
              </div>
            )}
            {names.length ? (
              <DataTable label="Exporters" rows={rows} columns={columns.filter((c) => !out.includes(c.key))} rowKey={(r) => r.name} subRows={under} rowClass={off}
                rowHref={admin && editHref ? (r) => editHref(r.name) : undefined} />
            ) : (
              <EmptyState icon="ext" title="No exporters yet" action={admin && <Button variant="primary" icon="plus" onClick={() => onEdit({})}>New exporter</Button>}>
                {admin ? 'Add one to send each call as spans to your trace tool.' : 'An exporter sends each call as spans to a trace tool. An admin adds one here.'}
              </EmptyState>
            )}
          </Card>
          <TraceLink o={o} link={admin ? link : undefined} />
        </div>
      </div>
      {edit && <ExporterPanel key={edit.name ?? ''} o={o} name={edit.name} onClose={() => onEdit(null)} />}
      {remove && <DeletePanel o={o} what="exporter" name={remove} field="exporters" onClose={() => setRemove(null)} />}
    </>
  );
}

function ExporterPanel({ o, name: editing, onClose }: { o: Obs; name?: string; onClose(): void }) {
  const old = editing === undefined ? undefined : o.obs.exporters?.[editing];
  const [name, setName] = useState(editing ?? '');
  const [f, setF] = useState(() => exporterForm(old));
  const [errors, setErrors] = useState<Partial<Record<keyof ExporterForm | 'name', string>>>({});
  const up = <K extends keyof ExporterForm>(k: K, v: ExporterForm[K]) => setF((p) => ({ ...p, [k]: v }));

  function submit() {
    const out = exporterSpec(f, old);
    const e = { ...out.errors };
    let nameError: string | undefined;
    if (editing === undefined) {
      if (!NAME.test(name)) nameError = BAD_NAME;
      else if (Object.hasOwn(o.obs.exporters ?? {}, name)) nameError = `There is an exporter named ${name} already.`;
    }
    setErrors({ ...e, name: nameError });
    const spec = out.spec;
    if (!spec || nameError) return undefined;
    const key = editing ?? name;
    return (x: Obs['obs']) => ({ ...x, exporters: { ...x.exporters, [key]: spec } });
  }

  return (
    <FormSheet
      title={editing === undefined ? 'New exporter' : `Edit exporter ${editing}`}
      o={o}
      onClose={onClose}
      onSubmit={submit}
      section="Exporter"
      hint="Where each call goes as OpenTelemetry spans."
      save={editing === undefined ? 'Create exporter' : 'Save exporter'}
      done={editing === undefined ? `Created the exporter ${name}.` : `Saved the exporter ${editing}.`}
      // A new exporter needs its name and its endpoint.
      ready={editing !== undefined || (name.trim() !== '' && f.endpoint.trim() !== '')}
    >
      {editing === undefined && (
        <Field label="Name" error={errors.name}>
          <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
        </Field>
      )}
      <Field label="Endpoint" error={errors.endpoint} hint="The traces URL">
        <input
          className="input mono" value={f.endpoint} placeholder="https://otel.example.com/v1/traces" autoComplete="off" spellCheck={false}
          onChange={(e) => up('endpoint', e.target.value)}
        />
      </Field>
      <Field label="Protocol">
        <Select value={f.protocol} options={PROTOCOLS} onChange={(v) => up('protocol', v)} />
      </Field>
      <div className="field">
        <span className="obs-label" aria-hidden="true">Content</span>
        <RadioCards label="Content" value={f.content} onChange={(v) => up('content', v)} options={CONTENT.map((c) => ({
          ...c,
          body: c.value === 'full' ? (
            <p className="note warn">
              <Icon name="warn" size={14} />
              <span>With full text, call text leaves bobr: each span carries the prompt and the answer. A sensitive operation's text is never sent.</span>
            </p>
          ) : undefined,
        }))} />
      </div>
      <Field label="Sample" error={errors.sample} hint="The share of clean calls kept, more than 0 and at most 1. Empty keeps every call.">
        <input className="input mono" value={f.sample} inputMode="decimal" placeholder="1" autoComplete="off" onChange={(e) => up('sample', e.target.value)} />
      </Field>
      <Field label="Groups" hint="Only these groups, comma separated. Empty means all.">
        <input className="input mono" value={f.groups} autoComplete="off" spellCheck={false} onChange={(e) => up('groups', e.target.value)} />
      </Field>
      <Field label="Operations" hint="Only these operations, comma separated. Empty means all.">
        <input className="input mono" value={f.operations} autoComplete="off" spellCheck={false} onChange={(e) => up('operations', e.target.value)} />
      </Field>
      <Field label="Headers secret" hint="The secret that holds the headers, as k=v,k=v. Pick a stored one, or store a new one.">
        <SecretField value={f.headers_ref || null} suggestedName={`${editing ?? (name || 'exporter')}-headers`} onChange={(v) => up('headers_ref', v ?? '')} />
      </Field>
      <Field label="Service name">
        <input className="input mono" value={f.service_name} placeholder="bobr" autoComplete="off" spellCheck={false} onChange={(e) => up('service_name', e.target.value)} />
      </Field>
      <Switch label="Legacy attributes" hint="Also write gen_ai.system and the older usage names." checked={f.legacy} onChange={(v) => up('legacy', v)} />
      <Switch label="On" hint="While off, nothing is sent to this exporter." checked={!f.disabled} onChange={(v) => up('disabled', !v)} />
    </FormSheet>
  );
}

// TraceLinkDraft is the trace link as an admin is editing it. The page holds it (useTraceLink), since the page's
// header saves it: the row here draws its field, and save and discard are the header's two buttons.
export interface TraceLinkDraft {
  url: string;
  error?: string; // why the link as typed cannot be saved, under the field
  dirty: boolean; // the field differs from the stored link
  set(url: string): void;
  save(): void; // checks the link, then asks for a note in a small dialog
  discard(): void;
  dialog: ReactNode; // that dialog, while it is open
  field?: RefObject<HTMLInputElement | null>; // the field's input, which takes the focus when the header's two buttons go
}

// useTraceLink holds the draft. Save checks the link and opens a small dialog that takes a note, as the save of
// Settings > General does; the dialog writes it.
export function useTraceLink(o: Obs): TraceLinkDraft {
  const current = o.obs.trace_url ?? '';
  const [url, setUrl] = useState(current);
  const [error, setError] = useState<string>();
  // asking is the link the open dialog asks about: the one it was opened with, whatever the settings do under it.
  const [asking, setAsking] = useState<string>();
  // settled says a press of the person's own ended the edit: Discard, or a save that went through. It holds until
  // the header's two buttons are gone, or the field is changed again.
  const settled = useRef(false);
  // The field takes the stored link when the settings load, and again when a save (here or someone else's) changes
  // it, unless the person changed the field and has not settled it: a reload after a conflict leaves what they
  // typed, and the header's Discard is the way to the stored link. seen is the stored link the field was last
  // compared with.
  const [seen, setSeen] = useState(current);
  if (seen !== current) {
    setSeen(current);
    if (settled.current || url.trim() === seen || url.trim() === current) setUrl(current);
  }
  const value = url.trim();
  const dirty = value !== current;
  // The header draws Discard and Save changes only while the link is changed. A press on either ends that, and the
  // button that held the focus leaves the page: the focus then goes to the field the two were about, and is never
  // left on the page's body. A focus that is somewhere by then (Enter in the field gets it back from the dialog)
  // stays where it is.
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (dirty || asking !== undefined || !settled.current) return;
    settled.current = false;
    const at = document.activeElement;
    if (!at || at === document.body) field.current?.focus();
  }, [dirty, asking]);
  return {
    url,
    error,
    dirty,
    field,
    set: (next) => {
      settled.current = false;
      setUrl(next);
      setError(undefined);
    },
    save: () => {
      const problem = traceUrlProblem(value);
      setError(problem);
      if (!problem) setAsking(value);
    },
    discard: () => {
      settled.current = true;
      setUrl(current);
      setError(undefined);
    },
    dialog: asking !== undefined && (
      <SaveTraceLink o={o} url={asking} onClose={() => setAsking(undefined)} onSaved={() => {
        settled.current = true;
      }} />
    ),
  };
}

// SaveTraceLink asks before the trace link is saved, and takes the note. It lives only while it is open, so each
// ask starts with no refusal of the last one.
function SaveTraceLink({ o, url, onClose, onSaved }: { o: Obs; url: string; onClose(): void; onSaved(): void }) {
  const [noteError, setNoteError] = useState<string>();
  const w = useWrite(o, () => {
    onSaved();
    onClose();
    toast('Saved the trace link.');
  });
  return (
    <ConfirmDialog title="Save the trace link?" confirmLabel="Save trace link" note busy={w.busy} error={noteError ?? w.error} onClose={onClose}
      onConfirm={(note) => {
        const problem = reasonProblem(note);
        setNoteError(problem);
        if (!problem) void w.run((x) => ({ ...x, trace_url: url }), note);
      }}>
      <p className="obs-ask">{url ? <>Sets the trace link to <span className="mono">{url}</span>.</> : 'Clears the trace link.'}</p>
    </ConfirmDialog>
  );
}

// TraceLink is the call detail's Open trace link: for an admin a row as Settings > General draws one, the label and
// its line of help at the left and the field at the right, saved by the page's header (link is the page's draft);
// the value for everyone else. Enter in the field asks to save it, as the header's Save changes does.
function TraceLink({ o, link }: { o: Obs; link?: TraceLinkDraft }) {
  const current = o.obs.trace_url ?? '';
  const hint = "Used by the call detail's Open trace, e.g. http://localhost:16686/trace/{trace_id}";

  function submit(e: FormEvent) {
    e.preventDefault();
    if (link?.dirty) link.save();
  }

  return (
    <Card>
      {link ? (
        <form className="obs-cb obs-top" onSubmit={submit} noValidate>
          <Field layout="left" label="Trace link" hint={hint} error={link.error}>
            <input ref={link.field} className="input mono" value={link.url} autoComplete="off" spellCheck={false} onChange={(e) => link.set(e.target.value)} />
          </Field>
        </form>
      ) : (
        <div className="obs-cb obs-top">
          <dl className="kv plain">
            <dt>Trace link</dt>
            <dd className={current ? 'mono' : 'muted'}>{current || NOT_SET}</dd>
          </dl>
          <p className="obs-hint">{hint}</p>
        </div>
      )}
    </Card>
  );
}
