// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project settings form: the sections of settings/project, each a title, a hint and its fields. Settings >
// General (../settings/General.tsx) draws most of them as a form on its page. The two it does not draw, the
// members and what only admins may change, are a sheet: ProjectEditor, one ObjectEditor over settings/project,
// which Members and roles opens with its Edit. Every section writes through patch, so the other sections' fields
// and observability, which the Integrations and Notifications pages edit, are written back as they were. This
// file draws members, access, retention and the webhook; ProjectBlocks.tsx draws the defaults and the A/B, tests,
// batch, catalog, prompt and cache blocks. Styled by project-form.css.
import './project-form.css';
import { type ReactElement, type ReactNode, useId, useMemo, useState } from 'react';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { count } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { NAME, patch, specKey, unlessDefault, useObjects } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { MultiSelect, type Option } from '../../ui/Combobox';
import { NumberField, RowList, Section, Select } from '../../ui/form';
import { type FormContext, type Problem, type Problems, useFormProblem } from '../../ui/formContext';
import { Field } from '../../ui/kit';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { SecretField } from '../../ui/pickers';
import { BLOCK_SECTIONS } from './ProjectBlocks';
import { FormRow } from './SettingLine';

export type ProjectSection = 'defaults' | 'members' | 'access' | 'retention' | 'webhook' | 'ab' | 'tests' | 'batch' | 'catalog' | 'prompts' | 'cache';

// ProjectContext is what a section draws with: the editor's context (stored, readOnly, errorFor), whether
// the person is an admin, and who they are (the signed-in person's email; absent for a key).
export type ProjectContext = FormContext<SettingsSpec> & { admin: boolean; me?: string };

// One block of the project settings form: its title, one line of hint, and the fields, drawn on the draft.
export interface ProjectSectionDef {
  title: string;
  hint: string;
  // draw returns elements, not hooks: a part that needs state is a component of its own.
  draw(draft: SettingsSpec, set: (next: SettingsSpec) => void, ctx: ProjectContext): ReactNode;
  // keys are the keys of the section's block that it draws a field for, when the block holds others too: a page
  // that counts what the section sets counts these alone. Absent means every key of the block.
  keys?: readonly string[];
  // problem is the section's check before the dry run: one problem or a list, each a message or
  // { field, message } naming a data-field the section draws. stored is the saved spec the draft is based
  // on, for a rule that lets through what the server already took.
  problem?(draft: SettingsSpec, stored?: SettingsSpec): Problems | undefined;
}

type Role = NonNullable<SettingsSpec['members']>[string];
const ROLES: { value: Role; label: string; hint: string }[] = [
  { value: 'read', label: 'Read', hint: 'Sees everything, changes nothing.' },
  { value: 'change', label: 'Change', hint: 'Changes operations, models, prompts, experiments, evals and alerts.' },
  { value: 'admin', label: 'Admin', hint: 'Everything the Change role can do, plus vendors, settings, budgets, members and keys.' },
];
// ROLE_LABEL names a member's role in words.
export const ROLE_LABEL: Record<string, string> = Object.fromEntries(ROLES.map((r) => [r.value, r.label]));
const ROLE_HINT: Record<string, string> = Object.fromEntries(ROLES.map((r) => [r.value, r.hint]));

const WHO_HINT = "An email, like ana@example.com, or @ and a domain, like @example.com, for everyone there. An email's own entry wins over its domain's.";
const SELF_DEMOTE = 'You remove your own admin role: after saving, you can no longer change these settings.';
const NO_MEMBERS = 'You remove every member: after saving, no one can sign in with single sign-on. API keys keep working.';
const BAD_URL = 'Enter an http or https address with no login and no # part, like https://hooks.example.com/bobr.';
const MAX_ADMIN_ONLY = 200;
// MEMBER is the server's rule for a members key (validMember in internal/core/registry.go, the members
// pattern in api/openapi.yaml): printable ASCII with no uppercase and no @, then @ and a lowercase domain
// of two labels or more.
const MEMBER = /^[\x21-\x3f\x5b-\x7e]*@[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$/;
const validMember = (k: string) => MEMBER.test(k) && k.length - k.indexOf('@') <= 254;
const badMember = (k: string) => `${k} must be a lowercase email, or @ and a domain.`;

// roleOf is the role members give email: its own entry, else its domain's.
function roleOf(members: SettingsSpec['members'], email: string): string | undefined {
  return lookup(members, email) ?? lookup(members, email.slice(email.indexOf('@')));
}

interface MemberRow { who: string; role: Role }
const rowsOf = (m: Record<string, Role>): MemberRow[] => Object.entries(m).map(([who, role]) => ({ who, role }));
// recordOf is the rows as members: each key once, from its first row; a row with no key does not count.
function recordOf(rows: MemberRow[]): Record<string, Role> {
  const out = new Map<string, Role>();
  for (const r of rows) if (r.who !== '' && !out.has(r.who)) out.set(r.who, r.role);
  return Object.fromEntries(out);
}

// lowered is the input's text in lowercase, changed in place so the caret stays where it was.
function lowered(el: HTMLInputElement): string {
  const v = el.value.toLowerCase();
  if (v !== el.value) {
    const [from, to] = [el.selectionStart, el.selectionEnd];
    el.value = v;
    el.setSelectionRange(from, to);
  }
  return v;
}

// memberField is a member row's data-field: members.<key>, the key's full dot path, for the first row of a
// key, so the section's problem can name it from the draft alone. A row with no key, or a key already
// listed above, is no key of the spec and gets a name of its own, member-<row number>.
const memberField = (rows: MemberRow[], i: number) =>
  rows[i].who !== '' && rows.findIndex((r) => r.who === rows[i].who) === i ? `members.${rows[i].who}` : `member-${i + 1}`;

// Members edits who may sign in: one row per email or domain, with its role. A row with no key does not
// count. A key listed twice is not in the draft, which holds each key once, so its row holds the review
// itself (useFormProblem); a key the server would refuse is the section's problem.
function Members({ draft, set, ctx }: { draft: SettingsSpec; set(next: SettingsSpec): void; ctx: ProjectContext }) {
  const id = useId();
  const members = draft.members ?? {};
  if (typeof members !== 'object' || Array.isArray(members)) throw new Error('members is not a map of emails to roles');
  const [kept, setRows] = useState(() => rowsOf(members));
  let rows = kept;
  // The draft changed under the rows (Load the latest version): follow it.
  const want = specKey(recordOf(rowsOf(members)));
  if (specKey(recordOf(rows)) !== want) {
    rows = rowsOf(members);
    setRows(rows);
  }
  const update = (next: MemberRow[]) => {
    setRows(next);
    const rec = recordOf(next);
    if (specKey(rec) !== want) set(patch(draft, { members: unlessDefault(ctx.stored, 'members', rec, {}) }));
  };
  const twice = rows.findIndex((r, i) => r.who !== '' && rows.findIndex((x) => x.who === r.who) < i);
  const firstAt = twice < 0 ? -1 : rows.findIndex((x) => x.who === rows[twice].who);
  useFormProblem(twice < 0 ? undefined : {
    field: `member-${twice + 1}`,
    message: `${rows[twice].who} is in row ${firstAt + 1} already. Remove this row, or change it.`,
  });

  return (
    <div className="field pf-members" data-field="members">
      {rows.length > 0 ? (
        <div className="pf-cols" aria-hidden="true"><span>Email or domain</span><span>Role</span></div>
      ) : (
        <p className="pf-none">No one can sign in to this project yet.</p>
      )}
      <RowList<MemberRow> rows={rows} onChange={update} label="Members" addLabel="Add a member" blank={() => ({ who: '', role: 'read' })}
        render={(r, setRow, i) => {
          const err = ctx.errorFor(memberField(rows, i));
          return (
            <div className="pf-member" data-field={memberField(rows, i)}>
              <input className="input" value={r.who} aria-label={`Email or domain ${i + 1}`} aria-invalid={err ? true : undefined}
                aria-describedby={err ? `${id}-e${i} ${id}-who` : `${id}-who`} placeholder="ana@example.com" autoComplete="off"
                autoCapitalize="none" spellCheck={false} inputMode="email" onChange={(e) => setRow({ ...r, who: lowered(e.target) })} />
              <Select<Role> className="pf-role" aria-label={`Role ${i + 1}`} aria-describedby={`${id}-r${i}`} value={r.role} options={ROLES}
                onChange={(role) => setRow({ ...r, role })} />
              {err && <div className="field-err" id={`${id}-e${i}`}>{err}</div>}
              {/* A row with a problem shows the problem alone, so the field at fault is not crowded. */}
              <div className="pf-rh" id={`${id}-r${i}`} hidden={!!err}>
                {ctx.me !== undefined && r.who === ctx.me && <span className="pf-you">You</span>}
                {ROLE_HINT[r.role] ?? ''}
              </div>
            </div>
          );
        }} />
      <div className="field-hint" id={`${id}-who`}>{WHO_HINT}</div>
    </div>
  );
}

const byName = (a: Option, b: Option) => (a.value < b.value ? -1 : a.value > b.value ? 1 : 0);

// Access picks the operations and groups only an admin may change, from the project's, or a new name.
function Access({ draft, set, ctx }: { draft: SettingsSpec; set(next: SettingsSpec): void; ctx: ProjectContext }) {
  const ops = useObjects('operation');
  const groups = useObjects('group');
  const options = useMemo<Option[]>(() => [
    ...(ops.data ?? []).map((o) => ({ value: o.name, group: 'Operations' })).sort(byName),
    ...(groups.data ?? []).map((o) => ({ value: o.name, group: 'Groups' })).sort(byName),
  ], [ops.data, groups.data]);
  const value = draft.admin_only ?? [];
  if (!Array.isArray(value)) throw new Error('admin_only is not a list of names');
  return (
    <Field label="Names" hint="Up to 200. Type a name and press Enter to lock one that does not exist yet." data-field="admin_only"
      error={ctx.errorFor('admin_only')}>
      <MultiSelect value={value} options={options} allowCustom max={MAX_ADMIN_ONLY} loading={!ops.data && !groups.data && ops.loading}
        placeholder="Pick or type an operation or group"
        onChange={(v) => set(patch(draft, { admin_only: unlessDefault(ctx.stored, 'admin_only', v, []) }))} />
    </Field>
  );
}

export const PROJECT_SECTIONS: Record<ProjectSection, ProjectSectionDef> = {
  ...BLOCK_SECTIONS,
  members: {
    title: 'Members',
    hint: 'Who can sign in to this app with single sign-on, and with what role. Anyone not listed here cannot sign in.',
    draw: (draft, set, ctx) => <Members draft={draft} set={set} ctx={ctx} />,
    problem: (d) => Object.entries(d.members ?? {}).flatMap(([k, role]): Problem[] => {
      if (!validMember(k)) return [{ field: `members.${k}`, message: badMember(k) }];
      if (!ROLE_LABEL[role]) return [{ field: `members.${k}`, message: `Pick Read, Change or Admin as the role of ${k}.` }];
      return [];
    }),
  },
  access: {
    title: 'Only admins may change',
    hint: 'Operations and groups that only an admin may change, with the overrides that reach them. '
      + 'A name that matches nothing yet is allowed, so you can lock an operation before it exists.',
    draw: (draft, set, ctx) => <Access draft={draft} set={set} ctx={ctx} />,
    problem(d) {
      const names = d.admin_only ?? [];
      if (names.length > MAX_ADMIN_ONLY) return { field: 'admin_only', message: `List at most 200 names: this lists ${count(names.length)}.` };
      const bad = names.find((n) => !NAME.test(n));
      return bad === undefined ? undefined
        : { field: 'admin_only', message: `${bad} is not an operation or group name: use lowercase letters, digits, dots, dashes and underscores.` };
    },
  },
  retention: {
    title: 'Capture and retention',
    hint: 'How long bobr keeps what it stores. Whether calls are captured at all is the Capture setting under Defaults, or on an operation.',
    draw: (draft, set, ctx) => (
      <>
        <FormRow label="Keep captured text for" hint="0 or empty means 30 days." data-field="capture_days" error={ctx.errorFor('capture_days')}>
          <NumberField value={draft.capture_days ?? null} integer min={0} unit="days" placeholder="30 (default)"
            onChange={(v) => set(patch(draft, { capture_days: v ?? undefined }))} />
        </FormRow>
        <FormRow label="Keep verdicts for" hint="0 or empty means 30 days." more="A verdict is a judge's or a check's answer on a call." data-field="verdict_days"
          error={ctx.errorFor('verdict_days')}>
          <NumberField value={draft.verdict_days ?? null} integer min={0} max={3650} unit="days" placeholder="30 (default)"
            onChange={(v) => set(patch(draft, { verdict_days: v ?? undefined }))} />
        </FormRow>
      </>
    ),
    problem(d) {
      const whole = (v: number | undefined, max = Infinity) => v === undefined || (Number.isInteger(v) && v >= 0 && v <= max);
      if (!whole(d.capture_days)) return { field: 'capture_days', message: 'Keep captured text for a whole number of days, 0 or more.' };
      if (!whole(d.verdict_days, 3650)) return { field: 'verdict_days', message: 'Keep verdicts for 0 to 3,650 days.' };
      return undefined;
    },
  },
  webhook: {
    title: 'Config change webhook',
    hint: 'bobr posts every config change to this address.',
    draw: (draft, set, ctx) => (
      <>
        <FormRow label="URL" hint="Put no token in the address: every read key can read it." more="To let the receiver check who sent a post, use the signing secret."
          data-field="change_webhook_url" error={ctx.errorFor('change_webhook_url')}>
          <input className="input mono" value={draft.change_webhook_url ?? ''} placeholder="https://hooks.example.com/bobr" inputMode="url" autoComplete="off"
            autoCapitalize="none" spellCheck={false} onChange={(e) => set(patch(draft, { change_webhook_url: e.target.value.trim() || undefined }))} />
        </FormRow>
        <FormRow label="Signing secret" hint="Signs each post, so the receiver can check it came from bobr." more="The signature is in the post's X-Bobr-Signature header."
          data-field="webhook_secret_ref" error={ctx.errorFor('webhook_secret_ref')}>
          <SecretField value={draft.webhook_secret_ref ?? null} suggestedName="change-webhook"
            onChange={(n) => set(patch(draft, { webhook_secret_ref: n ?? undefined }))} />
        </FormRow>
      </>
    ),
    problem(d) {
      const v = d.change_webhook_url;
      if (v) {
        let u: URL | undefined;
        try {
          u = new URL(v);
        } catch {
          // Not a URL: the message below says what one looks like.
        }
        // The server reads the address as Go's url.Parse does, so http:host, which a browser reads as
        // http://host, has no host there: ask for the two slashes.
        if (!u || !/^https?:\/\/[^/]/i.test(v) || u.username || u.password || v.includes('#')) {
          return { field: 'change_webhook_url', message: BAD_URL };
        }
      }
      if (d.webhook_secret_ref && !NAME.test(d.webhook_secret_ref)) {
        return { field: 'webhook_secret_ref', message: 'Pick a stored secret, or store a new one.' };
      }
      return undefined;
    },
  },
};

// SHEET_SECTIONS are the sections the sheet draws when it is given none: the two with no form on a page, the
// members and what only admins may change. Every other section is on Settings > General.
export const SHEET_SECTIONS: ProjectSection[] = ['members', 'access'];

// An ObjectEditor of kind settings, name "project" (always that name: the server reads settings/project as
// existing, version 0 and {}, before its first write), noun "project settings", drawing the sections given, or
// the sheet's own two. Its title is "Project settings", in sentence case, not the noun and the name. The
// settings are never deleted, so onDeleted is never called and the More menu offers no Delete.
export function ProjectEditor(p: {
  object?: ApiObject;
  name?: string;
  sections?: ProjectSection[];
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const session = useSession();
  const admin = can(session, 'admin');
  const me = session.principal?.kind === 'user' ? session.principal.name : undefined;
  const sections = p.sections ?? SHEET_SECTIONS;
  return (
    <ObjectEditor<SettingsSpec> kind="settings" noun="project settings" name={p.name ?? 'project'} object={p.object} initial={{}}
      title="Project settings"
      problem={(draft, _name, stored) => sections.flatMap((s) => PROJECT_SECTIONS[s].problem?.(draft, stored) ?? [])}
      notice={(before, after) => {
        const self = me && roleOf(before?.members, me) === 'admin' && roleOf(after.members, me) !== 'admin';
        const none = Object.keys(before?.members ?? {}).length > 0 && !Object.keys(after.members ?? {}).length;
        // With no member left, no one signs in at all: that says the self-demote too.
        return none ? <p><b>{NO_MEMBERS}</b></p> : self ? <p><b>{SELF_DEMOTE}</b></p> : undefined;
      }}
      onClose={p.onClose}
      onSaved={(saved) => {
        p.onSaved(saved);
        p.onClose();
      }}>
      {(draft, set, ctx) => (
        <div className="pf">
          {sections.map((s) => (
            <Section key={s} title={PROJECT_SECTIONS[s].title} hint={PROJECT_SECTIONS[s].hint}>
              {PROJECT_SECTIONS[s].draw(draft, set, { ...ctx, admin, me })}
            </Section>
          ))}
        </div>
      )}
    </ObjectEditor>
  );
}
