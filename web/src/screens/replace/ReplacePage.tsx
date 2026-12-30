// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Replace page, #/replace?from=<a>[,<b>][&to=<model>][&vendor=<v>&vendor_model=<id>]: moves every place that
// names the old models to a new one in one change set. Step 1 picks the new model and compares them, step 2 lists
// each place from the server's dry run with a checkbox, step 3 sums it up and applies. Until a model is picked, steps
// 2 and 3 wait, greyed: step 2 lists every place that names the old models, step 3 holds Apply, off. Nothing is
// written before Apply, and the old models stay in the project. The server plans every place; this page shows its
// answers.
//
// The page is built from the kit's parts: its steps are numbered Sections, the comparison and the places are
// DataTables (the places one table, a group row over each kind of place), a warning is the kit's note, what each
// object becomes is a Section that folds, and every button and link that looks like one is the kit's Button. The
// picked model is in the address (to=), so a reload and a shared link open on it.
import { Fragment, type ReactElement, type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ModelSpec, ThinkingLevel } from '../../api/types';
import { historyHref, howMany, undoable } from '../../lib/changeSets';
import { andList } from '../../lib/describeChange';
import { count } from '../../lib/format';
import { mismatchText } from '../../lib/mismatchText';
import { editRole, headerProblem, NAME } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { href, replaceHash } from '../../shell/route';
import { ReviewList } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import { Chip } from '../../ui/Chip';
import { Combobox } from '../../ui/Combobox';
import { type Column, DataTable, type RowGroup } from '../../ui/DataTable';
import { callsHref, type EntityKind, EntityLink } from '../../ui/EntityLink';
import { Section, Select } from '../../ui/form';
import { Button, Card, EmptyState, ErrorState, Field, Icon, PageHeader } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { asksBehalf, useBehalf } from '../../ui/ObjectEditor';
import { StatusIcon } from '../../ui/StatusIcon';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { dismissToast, toast } from '../../ui/Toast';
import { UndoSetDialog } from '../../ui/UndoSet';
import { useReferences } from '../../ui/WhereUsed';
import { renamedVendors } from '../registry/DuplicateModel';
import { byName, specOf, useRegistry } from '../registry/registry';
import { type Named, RANGE, useOpsUseOf } from '../registry/opsUse';
import {
  type FactRow, factRows, groupOf, noteText, type Place, type PlaceGroup, placeGroups, placesText, proposedName, type ReplaceAddress, replaceBody,
  replaceHref, replaceModel, type ReplaceRef, type ReplaceRequest, type ReplaceResult, startTicked, takesLevel, vendorsOf, whereText,
} from './replace';

const mono = (s: string) => `\`${s}\``;
const names = (xs: string[]) => andList(xs.map(mono));
const word = (l: string) => LEVEL_WORDS[l] ?? l;

// useDryRun sends body as a dry run whenever it (or round, or onBehalfOf) changes, and keeps the last answer while
// the next one is on its way, so the places do not blink. error and loading are about the body sent last.
// onBehalfOf is what a change key's dry run sends, so a field the server asked for runs the preview again.
function useDryRun(body: ReplaceRequest | undefined, round: number, onBehalfOf?: string) {
  const key = body ? JSON.stringify(body) + '\n' + (onBehalfOf ?? '') : '';
  const [s, setS] = useState<{ key: string; round: number; data?: ReplaceResult; error?: unknown }>({ key: '', round: -1 });
  useEffect(() => {
    if (!body) return;
    let live = true;
    replaceModel(body, { dryRun: true, onBehalfOf }).then(
      (data) => live && setS({ key, round, data }),
      (error: unknown) => live && setS((p) => ({ key, round, data: p.data, error })),
    );
    return () => {
      live = false;
    };
  }, [key, round]); // key stands for body and onBehalfOf
  const current = s.key === key && s.round === round;
  return { data: s.data, error: current ? s.error : undefined, loading: body !== undefined && !current };
}

// AGAIN is what a 409 at apply leads to: the page reads the places again.
const AGAIN = 'Something changed after this page read it, so the places were read again: check them, then apply again.';

// PICK_HINT is the line under the New model field until a model is picked.
const PICK_HINT = 'Pick the model that takes its place, or type a new name.';

// refusalText is a refused request in words. The server's "the places changed after the preview" says what AGAIN
// says, so a 409 with it reads AGAIN alone; another 409, such as a version conflict, names what changed first.
function refusalText(e: unknown, applying = false): string {
  if (!(e instanceof ApiError)) return 'The server did not answer. Try again.';
  if (applying && e.status === 409) return e.message.startsWith('the places changed after the preview') ? AGAIN : `${e.message}. ${AGAIN}`;
  if (e.code === 'forbidden') return `${e.message}. Untick that place to apply the rest.`;
  return e.message;
}

// Step is one numbered step of the page: the kit's Section, which draws its number. aside sits right of its title
// (how many places are ticked). later greys a step that waits for the pick.
function Step({ title, aside, later, children }: { title: string; aside?: ReactNode; later?: boolean; children: ReactNode }) {
  return <Section number title={title} aside={aside} className={later ? 'rp-later' : undefined}>{children}</Section>;
}

function Lede({ from }: { from: string[] }) {
  return (
    <p className="rp-lede">
      <ChangeLine text={`Move everything that names ${from.map(mono).join(' or ')} to another model in one step. Nothing changes until you apply.`} />
    </p>
  );
}

// backHref is where Cancel goes: the one model's page, else the list.
const backHref = (from: string[]) => (from.length === 1 ? href('models', from[0]) : href('models'));

export function ReplacePage({ address }: { address: ReplaceAddress }): ReactElement {
  const r = useRegistry();
  const session = useSession();
  const [to, setTo] = useState<string | null>(proposedName(address) ?? null);
  // The address is where the pick is kept. One that changes under the page (Back, a link to another new model)
  // moves the pick; the page's own write below is the pick already.
  const [seen, setSeen] = useState(address.to);
  if (seen !== address.to) {
    setSeen(address.to);
    if (address.to !== (to ?? undefined)) setTo(address.to ?? proposedName(address) ?? null);
  }
  const { from } = address;
  // pick takes the new model and writes it in the address, in place: Back leaves the page, not the pick.
  const pick = (next: string | null) => {
    setTo(next);
    setSeen(next ?? undefined);
    replaceHash(replaceHref({ ...address, to: next ?? undefined }));
  };
  const page = (body: ReactNode) => (
    <div className="rp-page">
      <PageHeader icon="model" crumbs={[{ label: 'Models', href: href('models') }]}
        title={from.length ? `Replace ${from.join(', ')}` : 'Replace a model'} />
      {body}
    </div>
  );
  // Each empty state's one action: the way to the list, where a model is opened or ticked.
  const toModels = <Button href={href('models')}>Open Models</Button>;
  if (!from.length) {
    return page(
      <EmptyState icon="model" title="Pick the model to replace" action={toModels}>
        Open a model and pick Replace everywhere, or tick models on the Models list and press Replace with...
      </EmptyState>,
    );
  }
  if (r.error) return page(<ErrorState error={r.error} onRetry={r.reload} />);
  if (r.loading) return page(null);
  const missing = from.filter((f) => !byName(r.models, f));
  if (missing.length) {
    return page(
      // A missing object is said one way: the model's own page has the same words and the same way out.
      <EmptyState gone icon="model" title={`No model named ${andList(missing)}`} action={<Button href={href('models')}>All models</Button>}>
        {missing.length === 1 ? 'It may have been renamed or deleted, or the address is mistyped.' : 'They may have been renamed or deleted, or the address is mistyped.'}
      </EmptyState>,
    );
  }
  if (!can(session, editRole('model'))) {
    return page(
      <EmptyState icon="lock" title="Replacing a model needs the change role" action={toModels}>
        <ChangeLine text={`A person with the change role can replace ${names(from)}.`} />
      </EmptyState>,
    );
  }

  const exists = to !== null && byName(r.models, to) !== undefined;
  // The vendors the copy asks for its new name, as the server's Duplicate does: each whose id for from[0] is that
  // name, less the vendor the address gives an id for.
  const source = byName(r.models, from[0]);
  const given = address.vendor && address.vendorModel ? address.vendor : undefined;
  const renamed = source ? renamedVendors(specOf<ModelSpec>(source), from[0]).filter((v) => v !== given) : [];
  const problem = to === null ? undefined
    : from.includes(to) ? 'Pick a model other than the one it replaces.'
    : !exists && !NAME.test(to) ? 'A model name is lowercase letters, digits, dots, dashes and underscores, and starts with a letter or digit.'
    : undefined;
  const picker = (
    <div className="rp-pick">
      <Field label="New model" error={problem} hint={to === null ? PICK_HINT : undefined}>
        <Combobox value={to} allowCustom placeholder="Pick a model or type a new name" onChange={pick}
          options={r.models.filter((o) => !from.includes(o.name)).map((o) => ({ value: o.name, hint: vendorsOf(specOf<ModelSpec>(o)).join(', ') }))} />
      </Field>
      {to !== null && !exists && !problem && (
        <p className="note">
          <Icon name="info" size={14} />
          <span>
            {/* The models and the vendors are names, in the text face. The id a vendor knows the model by is an id, in
                the code font: it is written apart from the names, so it stays one where it equals the new model's name. */}
            <ChangeLine links={false} names={new Map<string, EntityKind>([[to, 'model'], [from[0], 'model'], ...renamed.map((v): [string, EntityKind] => [v, 'vendor'])])}
              text={`${mono(to)} does not exist yet: bobr adds it with the route, limits and price settings of ${mono(from[0])}${
              renamed.length ? `, and asks ${names(renamed)} for ${mono(to)}, its new name` : ''}`} />
            {address.vendor && address.vendorModel && <>, and calls it <span className="mono">{address.vendorModel}</span> at <span className="nm">{address.vendor}</span></>}.
          </span>
        </p>
      )}
    </div>
  );
  return page(
    <div className="scroll">
      <div className="content rp fsec-steps">
        {to === null || problem ? (
          <>
            <Lede from={from} />
            <Step title="Replace with">
              <div className="rp-one">{picker}</div>
            </Step>
            {/* The later steps wait for the pick: each says what it will hold, and Apply stays off with why. */}
            <Step title="What changes" later>
              <p className="rp-wait">Pick the new model to see what each of these places becomes, and choose which ones move.</p>
              {from.map((f) => <PlacesNow key={f} name={f} titled={from.length > 1} />)}
            </Step>
            <Step title="Apply" later>
              <p className="rp-wait">Then this sums up what moves. Apply writes it as one change set, which you can undo.</p>
              <div className="rp-act">
                <Button variant="primary" disabled title="Pick a model first.">Apply</Button>
                <Button variant="ghost" href={backHref(from)}>Cancel</Button>
                <span className="rp-hold">Pick a model first.</span>
              </div>
            </Step>
          </>
        ) : (
          <ReplaceFlow key={to} from={from} to={to} exists={exists} vendor={address.vendor} vendorModel={address.vendorModel}
            operations={r.operations} picker={picker} onWritten={r.reload} />
        )}
      </div>
    </div>,
  );
}

// THEN is the arrow between what a place names now and what it names after: the kit's icon, said "then" by a screen
// reader. No arrow is a character of the text.
const THEN = <span className="rp-then" role="img" aria-label="then"><Icon name="arrow" size={12} /></span>;

const LINKED: ReadonlySet<string> = new Set(['operation', 'group', 'model', 'budget', 'judge', 'family']);

// PlaceName is a place's name, a link to its object where it has a page. said is read after it by a screen reader
// alone, for a name two rows of the table share (an operation and its variant): the row's checkbox then says which.
function PlaceName({ r, said }: { r: Place; said?: string }) {
  const name = r.kind === 'settings' ? <a className="ent" href={href('settings')}>{r.name}</a>
    : LINKED.has(r.kind) ? <EntityLink kind={r.kind as EntityKind} name={r.name} /> : <>{r.name}</>;
  return said ? <>{name}<span className="sr">, {said}</span></> : name;
}

// plain is a place's phrase with its backticks gone, for a name a screen reader says.
const plain = (text: string) => text.replace(/`/g, '');

// saidOf gives each place whose name another place of the list shares the phrase that tells them apart.
function saidOf<T extends Place>(refs: T[]): (r: T) => string | undefined {
  const times = new Map<string, number>();
  for (const x of refs) times.set(x.name, (times.get(x.name) ?? 0) + 1);
  return (x) => ((times.get(x.name) ?? 0) > 1 ? plain(whereText(x)) : undefined);
}

// bandOf is the group row over a kind of place: its name and how many places it holds.
function bandOf<T extends Place>(groups: PlaceGroup<T>[]): (r: T) => RowGroup {
  const by = new Map(groups.map((g) => [g.key, { key: g.key, label: g.label, count: g.refs.length }]));
  return (x) => by.get(groupOf(x))!;
}

// Follows names the operations that take their model from a default, as the Used by card does: three by name, then
// how many more.
function Follows({ ops }: { ops: string[] }) {
  const names = ops.map((o) => o.slice(o.indexOf('/') + 1));
  const shown = names.slice(0, 3);
  const more = names.length - shown.length;
  return (
    <p className="rp-fol">
      {shown.map((n, i) => (
        <Fragment key={n}>
          {i > 0 && (i === shown.length - 1 && more === 0 ? ' and ' : ', ')}
          <EntityLink kind="operation" name={n} preview={false} />
        </Fragment>
      ))}
      {more > 0 && ` and ${count(more)} more`}
      {names.length === 1 ? ' takes its model from here.' : ' take their model from here.'}
    </p>
  );
}

// PlacesNow is what names one old model before the new one is picked: the places Replace lists, in the table step 2
// draws them in after a pick, a group row over each kind, each place with what it is in Replace's words ("Default
// for its operations") and, under a default, the operations that follow it. After a pick, step 2's table lists the
// places the dry run plans, with what each becomes.
function PlacesNow({ name, titled }: { name: string; titled?: boolean }) {
  const refs = useReferences('model', name);
  // With two or more old models, each one's places go under its name.
  const head = titled && <h4 className="rp-mh">Used by {name}</h4>;
  let body: ReactNode = <p className="rp-wait">Reading where it is named...</p>;
  if (refs.error !== undefined) {
    body = (
      <p className="rp-wait rp-retry" role="alert">
        <ChangeLine text={`Could not read where ${mono(name)} is used.`} /> <Button size="xs" onClick={refs.reload}>Try again</Button>
      </p>
    );
  } else if (refs.data && !refs.data.length) {
    body = <p className="rp-wait"><ChangeLine text={`Nothing names ${mono(name)}: there is nothing to replace.`} /></p>;
  } else if (refs.data) {
    const groups = placeGroups(refs.data);
    const rows = groups.flatMap((g) => g.refs);
    const said = saidOf(rows);
    const columns: Column<typeof rows[number]>[] = [
      { key: 'name', header: 'Name', width: '36%', cell: (x) => <PlaceName r={x} said={said(x)} /> },
      { key: 'where', header: 'Where', phone: 'line', phoneLabel: false, cell: (x) => <ChangeLine text={whereText(x)} /> },
    ];
    body = (
      <Card>
        <DataTable label={titled ? `Places that name ${name}` : 'Places'} rows={rows} rowKey={(x) => x.id} columns={columns} groupBy={bandOf(groups)}
          subRows={(x) => (x.follows?.length ? <Follows ops={x.follows} /> : undefined)} />
      </Card>
    );
  }
  return <>{head}{body}</>;
}

// Compare is the old models and the new one fact by fact, in the kit's table: a column a model, and a chip after
// the new model's value where every model agrees. On a phone a row is the fact, then each model's value after its
// name.
function Compare({ c }: { c: ReplaceResult['compare'] }) {
  const models = [...c.from, c.to];
  const columns: Column<FactRow>[] = [
    { key: 'fact', header: <span className="sr">Fact</span>, label: 'Fact', width: '24%', cut: false, cell: (row) => row.label },
    ...models.map((m, i): Column<FactRow> => ({
      key: `m${i}`, header: m.name, label: m.name, phone: 'line', phoneLabel: true,
      cell: (row) => (
        <span className="rp-val">
          {/* A route's tiers come joined by an arrow (factRows): each is drawn after the kit's icon instead. */}
          {row.values[i].split(' → ').map((part, k) => <Fragment key={k}>{k > 0 && THEN}<ChangeLine text={part} /></Fragment>)}
          {row.same && i === models.length - 1 && <Chip size="sm" icon="check" className="rp-same">Same</Chip>}
        </span>
      ),
    })),
  ];
  return <Card><DataTable label="Old and new model" rows={factRows(c)} rowKey={(row) => row.label} columns={columns} /></Card>;
}

// FOLLOWS is the note Replace gives a family that follows the catalog's latest model: "family swift follows
// acme/swift: the catalog may move its current model again" (internal/modelops/replace.go).
const FOLLOWS = /^family (\S+) follows (\S+): /;

// noteNames says which parts of a follow note are names: the family is one, and what it follows is a catalog identity,
// an id, which stays in the code font. Every other note holds only names, so it needs no map.
const noteNames = (m: string): Map<string, EntityKind> | undefined => {
  const f = FOLLOWS.exec(m);
  return f ? new Map([[f[1], 'family']]) : undefined;
};

// placeNote is a note that starts with a place's id ("operation/agents.plan#/settings/model: ...") with the place
// named as its row names it: "`agents.plan`, its model: ...". A note on a block no row lists, such as one whose
// inherited thinking level moves ("operation/search.embed#/settings/thinking: ..."), names its object instead.
function placeNote(m: string, refs: ReplaceRef[]): string {
  const f = FOLLOWS.exec(m);
  if (f) return `Family ${mono(f[1])} follows ${mono(f[2])}: ${m.slice(f[0].length)}`;
  const r = refs.find((x) => m.startsWith(`${x.id}: `));
  if (r) return `${mono(r.name)}, ${whereText(r).replace(/^./, (c) => c.toLowerCase())}: ${m.slice(r.id.length + 2)}`;
  const o = /^([a-z_]+)\/([^#\s]+)#(\S*): /.exec(m);
  if (!o) return m;
  const what = `${o[1].replace(/_/g, ' ')} ${mono(o[2])}`;
  return `${o[3].startsWith('/variants/') ? `A variant of ${what}` : what.replace(/^./, (c) => c.toUpperCase())}: ${m.slice(o[0].length)}`;
}

// Warnings are the dry run's failed checks, each kind in the kit's warning note: a thinking level a model lacks
// under its own heading, the rest under "bobr warns", as the bulk drawer shows them.
function Warnings({ result }: { result?: ReplaceResult }) {
  const failed = (result?.warnings ?? []).filter((w) => !w.ok);
  return (
    <>
      {['Thinking levels the model lacks', 'bobr warns'].map((title, i) => {
        const list = failed.filter((w) => (w.name === 'thinking_level') === (i === 0));
        return list.length > 0 && (
          <section key={title} className="note warn rp-warns">
            <Icon name="warn" size={14} />
            <div>
              <h4>{title}</h4>
              <ul>{list.map((w, j) => <li key={j}><ChangeLine links={false} names={i === 0 ? undefined : noteNames(w.message ?? '')} text={!w.message ? w.name.replace(/_/g, ' ')
                : i === 0 ? mismatchText(w.message) : placeNote(w.message, result!.refs)} /></li>)}</ul>
            </div>
          </section>
        );
      })}
    </>
  );
}

function Done({ from, to, result, places, onUndo }: { from: string[]; to: string; result: ReplaceResult; places: string; onUndo(): void }) {
  const id = useId();
  const n = result.changes.length;
  const set = result.change_set && result.change_set.id > 0 ? result.change_set : undefined;
  const one = result.changes[0];
  return (
    <Card className="rp-done" role="status" aria-labelledby={id}>
      <h2 id={id} className="rp-done-h"><StatusIcon tone="ok" size={20} aria-hidden="true" />{howMany(n, 'change')} applied</h2>
      <p>
        <ChangeLine text={`${mono(to)} takes the place of ${names(from)} in ${places || 'no place'}. ${names(from)} ${
          from.length === 1 ? 'stays' : 'stay'} in the project, so you can switch back.`} />
      </p>
      <div className="rp-act">
        {set && undoable(result.changes) && <Button icon="undo" onClick={onUndo}>Undo all {count(set.size)}</Button>}
        {/* The link names its range, All time: the call list's own is the last 24 hours, and the model may have calls from before. */}
        <Button icon="calls" href={`${callsHref({ model: to })}&range=all`}>See calls on the new model</Button>
        <Button variant="ghost" href={href('models')}>Back to models</Button>
      </div>
      <p className="rp-hist">
        {set ? <a className="link" href={historyHref({ set: set.id })}>One entry in history</a>
          : one ? <ChangeLine text={`One change, in the history of ${one.kind.replace(/_/g, ' ')} ${mono(one.name)}.`} /> : null}
      </p>
    </Card>
  );
}

function ReplaceFlow({ from, to, exists, vendor, vendorModel, operations, picker, onWritten }: {
  from: string[]; to: string; exists: boolean; vendor?: string; vendorModel?: string; operations: Named[]; picker: ReactNode; onWritten(): void;
}) {
  const [ticked, setTicked] = useState<Set<string>>();
  const [levels, setLevels] = useState<Record<string, ThinkingLevel>>({});
  const [note, setNote] = useState('');
  const [round, setRound] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [done, setDone] = useState<{ result: ReplaceResult; places: string }>();
  const [undoing, setUndoing] = useState(false);
  const [undone, setUndone] = useState<string>();
  // said is the id of the toast the last apply showed. It goes when its set is undone, when the next apply starts,
  // and when this flow leaves: another Replace address is the same screen to the toast host, so the toast would stay
  // with an Undo that opens nothing.
  const said = useRef<string | undefined>(undefined);
  const unsay = () => {
    if (said.current) dismissToast(said.current);
    said.current = undefined;
  };
  // left says this flow is gone: an apply the server answers after that still says what it wrote, with no Undo,
  // since nothing is left to open the undo dialog.
  const left = useRef(false);
  useEffect(() => {
    left.current = false;
    return () => {
      left.current = true;
      unsay();
    };
  }, []);
  // A change key names on whose behalf it replaces. The previews send the app's word (they store nothing), so typing
  // the name does not ask them again; the apply sends the name.
  const behalf = useBehalf();
  const choice = { from, to, exists, vendor, vendorModel, levels };
  // First every place with none ticked, then the ticked ones; nothing runs while the done state shows.
  const listing = useDryRun(done ? undefined : replaceBody({ ...choice, ticked: undefined }), round, behalf.dry);
  // The first listing ticks the places to start with; one read again (after a refusal or an undo) keeps the
  // person's ticks on the places it still lists, so a place they unticked never comes back ticked.
  useEffect(() => {
    const refs = listing.data?.refs;
    if (refs) setTicked((t) => (t ? new Set(refs.map((x) => x.id).filter((id) => t.has(id))) : startTicked(refs)));
  }, [listing.data]);
  const preview = useDryRun(done || !ticked ? undefined : replaceBody({ ...choice, ticked }), round, behalf.dry);
  // A preview the server refused for want of On behalf of shows the field; the next preview sends the app's word.
  const asked = listing.error ?? preview.error;
  useEffect(() => {
    if (asked !== undefined) behalf.failed(asked);
    // behalf is a new object each render: the error is what this answers.
  }, [asked]);
  // An operation's calls of the last 24 hours, the range and the numbers of the Operations list, asked for the listed
  // operations by name: this is where a person picks which ones move, so one with few calls has its number too.
  const usage = useOpsUseOf(((preview.data ?? listing.data)?.refs ?? []).filter((x) => groupOf(x) === 'operations').map((x) => x.name), operations);

  if (done) {
    const set = done.result.change_set;
    return (
      <>
        <Done from={from} to={to} result={done.result} places={done.places} onUndo={() => setUndoing(true)} />
        {undoing && set && (
          <UndoSetDialog id={set.id} title={set.title} onClose={() => setUndoing(false)}
            onUndone={() => {
              unsay();
              setUndoing(false);
              setUndone(`Undone: ${howMany(done.result.changes.length, 'change')} reverted.`);
              setDone(undefined);
              setRound((k) => k + 1);
              onWritten();
            }} />
        )}
      </>
    );
  }

  const base = preview.data ?? listing.data;
  const refs = base?.refs ?? [];
  const groups = placeGroups(refs);
  const on = ticked ?? new Set<string>();
  const result = preview.loading || preview.error !== undefined ? undefined : preview.data;
  const n = result?.changes.length ?? 0;
  const toLevels = base?.compare.to.thinking_levels ?? [];
  // A follows row's problem from a preview that left it out is about being left out, so ticking it holds nothing:
  // the next preview says whether it can take the model.
  const blocked = refs.filter((x) => on.has(x.id) && x.problem && (x.role !== 'follows' || x.ticked));
  // A follows row left out has a problem about being left out, which ticking fixes: it is not a place the new
  // model cannot take.
  const cannot = refs.filter((x) => x.problem && (x.role !== 'follows' || x.ticked));
  const remapped = refs.filter((x) => on.has(x.id) && (x.thinking_note || x.dropped_vendors?.length));
  const noteProblem = note.trim() ? headerProblem(note.trim()) : undefined;
  const hold = !refs.length ? undefined
    : on.size === 0 ? 'Tick at least one place.'
    : blocked.length ? `Untick the places ${mono(to)} cannot take: ${names(blocked.map((x) => x.name))}.`
    : undefined;
  // refusal is what the apply would refuse with when no hold explains it: an operation left out that would break,
  // or the server's own check.
  const refusal = hold === undefined ? result?.refusal : undefined;
  const alert = error ?? (preview.error !== undefined && !asksBehalf(preview.error) ? refusalText(preview.error) : undefined);
  const tone = cannot.length ? 'bad' : remapped.length ? 'warn' : 'ok';
  const sum = cannot.length
    ? `${mono(to)} cannot take ${howMany(cannot.length, 'place')}: ${cannot.length === 1 ? 'it starts' : 'they start'} unticked below.`
    : remapped.length
      ? `${howMany(remapped.length, 'place')} ${remapped.length === 1 ? 'changes its' : 'change their'} thinking level or vendor order: see each below.`
      : 'Nothing to remap: every ticked place keeps its thinking level and vendors.';
  // A tick or a level the person changes asks a new preview, and a refused apply's note no longer holds.
  const tick = (next: Set<string>) => {
    setError(undefined);
    setTicked(next);
  };
  const pick = (id: string, l: ThinkingLevel) => {
    setError(undefined);
    setLevels((v) => ({ ...v, [id]: l }));
  };

  async function apply() {
    if (!ticked || !behalf.check()) return;
    setBusy(true);
    setError(undefined);
    try {
      unsay();
      // The preview's digest: the server writes only the plan the person saw, and answers 409 when it changed.
      const body = { ...replaceBody({ ...choice, ticked }), ...(result?.digest ? { expect: result.digest } : {}) };
      const res = await replaceModel(body, { dryRun: false, reason: note.trim() || undefined, onBehalfOf: behalf.value });
      setUndone(undefined);
      setDone({ result: res, places: placesText(groups, ticked) });
      onWritten();
      // The toast says it beside the result card, with Undo all when the changes are one set that can be undone:
      // the card's own condition for its Undo. Both open the one dialog.
      const set = !left.current && res.change_set && res.change_set.id > 0 && undoable(res.changes) ? res.change_set : undefined;
      const id = toast({
        message: <ChangeLine text={`Replaced ${names(from)} with ${mono(to)}.`} />,
        action: set ? { label: `Undo all ${count(set.size)}`, run: () => setUndoing(true) } : undefined,
      });
      // A flow that is gone takes no toast away any more, so it keeps none: that one goes by its own clock.
      if (!left.current) said.current = id;
    } catch (e) {
      if (!behalf.failed(e)) {
        setError(refusalText(e, true));
        if (e instanceof ApiError && e.status === 409) setRound((k) => k + 1);
      }
    } finally {
      setBusy(false);
    }
  }

  // A number on its way is the loading mark, as an entity's card says it: a blank would read as nothing to say.
  const calls = (x: ReplaceRef) => {
    if (groupOf(x) !== 'operations') return undefined;
    const u = usage.of(x.name);
    return u.calls !== undefined ? count(u.calls) : u.loading ? <span className="faint">Loading</span> : undefined;
  };
  // marked is a cell's sentence after the app's status mark: red for a place the model cannot take, amber for a
  // level that moves. The words stay in the text's color; the mark says which kind of line it is.
  const marked = (tone: 'fail' | 'warn', text: string, more?: ReactNode) => (
    <span className="rp-th"><StatusIcon tone={tone} size={14} className="rp-mark" aria-hidden="true" /><span>{text}</span>{more}</span>
  );
  const thinking = (x: ReplaceRef): ReactNode => {
    if (x.problem) return marked('fail', x.problem);
    if (!on.has(x.id) || !takesLevel(x)) return undefined;
    const picked = levels[x.id];
    const select = toLevels.length > 0 && (x.thinking_note || picked) ? (
      <Select<ThinkingLevel> aria-label={`Thinking for ${x.name} (${x.field})`} value={picked ?? x.new_thinking ?? ''}
        options={toLevels.map((l) => ({ value: l, label: word(l) }))} onChange={(l) => pick(x.id, l)} />
    ) : null;
    if (x.thinking_note) return marked('warn', noteText(x.thinking_note), select);
    if (select) return <span className="rp-th">{select}</span>;
    return x.new_thinking ? <span className="rp-th"><span className="muted">Kept:</span> {word(x.new_thinking)}</span> : undefined;
  };
  const apart = saidOf(refs);
  // One table for every place, a group row over each kind, so the header is drawn once and the columns line up.
  const rows = groups.flatMap((g) => g.refs);
  const columns: Column<ReplaceRef>[] = [
    { key: 'name', header: 'Name', width: '22%', cell: (x) => <PlaceName r={x} said={apart(x)} /> },
    { key: 'where', header: 'Where', width: '190px', phone: 'line', phoneLabel: true, cell: (x) => <ChangeLine text={whereText(x)} /> },
    {
      key: 'change', header: <span className="rp-nah">Now{THEN}after</span>, label: 'Now and after', width: '180px', phone: 'line', phoneLabel: false, cell: (x) => (
        <span className="rp-na">
          <span className="was">{x.model}</span>
          <span className="now">{THEN}{x.action === 'add' ? `${x.model}, ${to}` : to}</span>
          {x.dropped_vendors?.length ? <small><ChangeLine text={`Its vendor order leaves out ${names(x.dropped_vendors)}`} /></small> : null}
        </span>
      ),
    },
    { key: 'thinking', header: 'Thinking', phone: 'line', phoneLabel: true, cell: thinking },
    { key: 'calls', header: `Calls, ${RANGE}`, align: 'right', width: '124px', phone: 'line', phoneLabel: true, cell: calls },
  ];
  const sumTone = tone === 'bad' ? 'fail' : tone;

  return (
    <>
      {undone && <p className="note rp-undone" role="status"><Icon name="undo" size={14} /><span>{undone}</span></p>}
      <Lede from={from} />
      <Step title="Replace with">
        <div className="rp-one">
          {picker}
          <div className="rp-cmp">
            {base && <Compare c={base.compare} />}
            {base && <p className="rp-sum"><StatusIcon tone={sumTone} size={16} className="rp-mark" aria-hidden="true" /><span><ChangeLine text={sum} /></span></p>}
          </div>
        </div>
      </Step>
      <Step title="What changes" aside={refs.length ? <span className="rp-n">{`${count(on.size)} of ${howMany(refs.length, 'place')} ticked`}</span> : undefined}>
        {listing.error !== undefined && <p className="dlg-err" role="alert">{refusalText(listing.error)}</p>}
        {!base && listing.loading && <p className="rp-wait">Reading where it is named...</p>}
        {base && !refs.length && <p className="rp-wait"><ChangeLine text={`Nothing names ${names(from)}: there is nothing to replace.`} /></p>}
        {refs.some((x) => x.role === 'follows' && groupOf(x) === 'operations') && (
          <p className="note">
            <Icon name="info" size={14} />
            <span>An operation that takes its model from a default moves with that default. Tick it to give it the new model as its own.</span>
          </p>
        )}
        {rows.length > 0 && (
          <Card>
            <DataTable label="Places" rows={rows} rowKey={(x) => x.id} columns={columns} groupBy={bandOf(groups)} selected={on} onSelect={tick} />
          </Card>
        )}
      </Step>
      <Step title="Apply">
        <div className="rp-three">
          <div className="rp-sums">
            <ul className="rp-list">
              {!exists && <li><ChangeLine text={`Adds ${mono(to)} with ${mono(from[0])}'s route, limits and price settings`} /></li>}
              <li><ChangeLine text={on.size ? `Points ${howMany(on.size, 'place')} at it: ${placesText(groups, on)}` : 'Points no place at it yet'} /></li>
              <li><ChangeLine text={`Keeps ${names(from)} in the project, so you can switch back`} /></li>
            </ul>
            <Warnings result={result} />
            {result && n > 0 && (
              <Section fold defaultOpen={false} title="What each object becomes" foldNote={howMany(n, 'change')}>
                <ReviewList result={{ change_set: result.change_set, changes: result.changes }} />
              </Section>
            )}
          </div>
          <div className="rp-go">
            <NoteField value={note} onChange={setNote} error={noteProblem} />
            {behalf.field}
            {hold && <p className="rp-hold"><ChangeLine text={hold} /></p>}
            {refusal && !alert && <p className="dlg-err" role="alert"><ChangeLine text={`Cannot apply: ${refusal}`} /></p>}
            {alert && <p className="dlg-err" role="alert">{alert}</p>}
            <div className="rp-act">
              <Button variant="primary" disabled={busy || !result || n === 0 || hold !== undefined || refusal !== undefined || noteProblem !== undefined}
                onClick={() => void apply()}>
                {!result || refusal ? 'Apply' : n === 0 ? 'Nothing to apply' : n === 1 ? 'Apply 1 change' : `Apply ${count(n)} changes`}
              </Button>
              <Button variant="ghost" href={backHref(from)}>Cancel</Button>
            </div>
            {result && n > 0 && <p className="rp-foot">{n === 1 ? "One change, in that object's history." : `One entry in history. Undo restores all ${count(n)}.`}</p>}
          </div>
        </div>
      </Step>
    </>
  );
}
