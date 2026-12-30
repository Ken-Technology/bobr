// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Move a label: the kit's sheet that runs a label move's checks before the move and shows each result, in a
// word beside its mark. On a protected label, a failed check stops the move for anyone below admin; an admin can
// move anyway. A failed advisory check is a warning and never stops it. Why Move is held is a line in the sheet's
// foot, not a tooltip.
import { useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { can, useSession } from '../../session/session';
import { Combobox } from '../../ui/Combobox';
import { Section, Select } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Sheet } from '../../ui/Sheet';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { reasonProblem } from './shared/reason';
import { validLabel } from './shared/template';
import type { CheckRequest, CheckResult, LabelMove, LabelRequest, PromptCheck } from './shared/types';

const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.');
const BAD_LABEL = 'A label is 1 to 64 characters of a-z, 0-9, _ and -, and is not "latest" or "v" and a number.';
const ADMIN_ONLY = 'A check failed. Only an admin can move this label anyway.';

// CheckLine is one check of a label move: the kit's status mark with its word, the check's name and what it found.
// A check that passed or failed reads as the kit reads those words (statusOf); a failed advisory check is a state
// this screen works out from the check's two facts, so it names its own tone and word.
function CheckLine({ c }: { c: CheckResult }) {
  return (
    <li className="pr-check">
      {c.ok || !c.advisory
        ? <StatusMark className="pr-check-s" value={c.ok ? 'passed' : 'failed'} word size={14} />
        : <StatusMark className="pr-check-s" tone="warn" word="Warning" size={14} />}
      <span className="mono pr-check-n">{c.name}</span>
      <span className="muted pr-check-m">{c.message}</span>
    </li>
  );
}

export function Promote({ name, version: initialVersion, label: initialLabel, labels, newest, onClose, onMoved }: {
  name: string;
  version: number;
  label?: string; // absent: production when the prompt has it, else its first label
  labels: string[]; // the prompt's labels, to pick from
  newest: number;
  onClose(): void;
  onMoved(): void;
}) {
  const admin = can(useSession(), 'admin');
  const path = `/admin/v1/prompts/${encodeURIComponent(name)}`;
  const [label, setLabel] = useState(initialLabel ?? (labels.includes('production') || !labels.length ? 'production' : labels[0]));
  const [version, setVersion] = useState(initialVersion);
  const [reason, setReason] = useState('');
  const [problem, setProblem] = useState<string>();
  const [answer, setAnswer] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [check, setCheck] = useState<{ key: string; result?: PromptCheck; error?: string }>();
  const [round, setRound] = useState(0); // a new round runs the checks again
  const key = `${label}@${version}`;
  const goodLabel = validLabel(label);

  // The checks run on open and again whenever the label or the version changes. A move the server refused for a
  // failed check runs them again, so the list and Move match what the server says.
  useEffect(() => {
    if (!goodLabel) return;
    let live = true;
    const timer = setTimeout(() => {
      api.send<PromptCheck>('POST', `${path}/check`, { version, label } satisfies CheckRequest).then(
        (result) => live && setCheck({ key, result }),
        (e: unknown) => live && setCheck({ key, error: messageOf(e) }),
      );
    }, check ? 250 : 0);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [key, round]);

  const current = goodLabel && check?.key === key ? check : undefined;
  const result = current?.result;
  // Only a protected label's move runs the checks on the server: a failed check stops no other move.
  const blocked = result !== undefined && result.protected && !result.ok;
  const force = blocked && admin;
  const ready = result !== undefined && (!blocked || admin);

  async function move() {
    if (!ready || busy) return;
    const p = reasonProblem(reason);
    setProblem(p);
    setAnswer(undefined);
    if (p) return;
    setBusy(true);
    try {
      const res = await api.send<LabelMove>('PUT', `${path}/labels/${encodeURIComponent(label)}`, { version, force } satisfies LabelRequest, { reason: reason.trim() || undefined });
      if ('changed' in res && res.changed === false) setAnswer(`${label} already names v${version}.`);
      else {
        onMoved();
        toast(`Moved the label ${label} to v${version}.`);
      }
    } catch (e) {
      setAnswer(messageOf(e));
      if (e instanceof ApiError && e.code === 'check_failed') {
        setCheck(undefined);
        setRound((r) => r + 1);
      }
    } finally {
      setBusy(false);
    }
  }

  const waiting = goodLabel && !current?.result && !current?.error;
  const held = blocked && !admin;
  return (
    <Sheet title={`Move a label of ${name}`} onClose={onClose} className="pr-dialog" aria-busy={busy || undefined}
      primary={<Button variant="primary" disabled={!busy && !ready} aria-disabled={busy || undefined} onClick={() => void move()}>{force ? 'Move anyway' : 'Move'}</Button>}
      footer={(answer || held) && (
        <div className="pr-foot">
          {held && <p className="pr-warn">{ADMIN_ONLY}</p>}
          {answer && <p className="pr-err" role="alert">{answer}</p>}
        </div>
      )}>
      <Section title="Label and version" hint="The label that moves, and the version it will name. Calls that ask for the prompt by this label get that version.">
        <Field label="Label" hint="One of the prompt's labels, or a new one" error={goodLabel ? undefined : BAD_LABEL}>
          <Combobox className="mono" value={label} allowCustom placeholder="Pick or type a label" options={labels.map((l) => ({ value: l }))}
            onChange={(v) => setLabel((v ?? '').trim())} />
        </Field>
        <Field label="Version">
          <Select className="mono" value={String(version)} onChange={(v) => setVersion(Number(v))}
            options={Array.from({ length: newest }, (_, i) => newest - i).map((v) => ({ value: String(v), label: `v${v}` }))} />
        </Field>
      </Section>
      <Section title="Checks" hint="Run before the move. On a protected label a failed check stops it.">
        <div className="pr-checks" role="group" aria-label="Checks" aria-busy={waiting}>
          {current?.error && <p className="pr-err" role="alert">{current.error}</p>}
          {result && (
            <>
              <p className="pr-plain">
                {result.from_version ? `Moves ${result.label} from v${result.from_version} to v${result.version}.` : `Puts ${result.label} on v${result.version}.`}{' '}
                {result.protected ? `${result.label} is protected: a failed check stops the move, unless an admin moves it anyway.` : `${result.label} is not protected.`}
              </p>
              {result.checks.length ? <ul className="pr-checklist">{result.checks.map((c) => <CheckLine key={c.name} c={c} />)}</ul> : <p className="muted pr-plain">No checks run for this move.</p>}
            </>
          )}
          {waiting && <p className="muted pr-plain">Running the checks...</p>}
          {!goodLabel && <p className="muted pr-plain">The checks run once the label is one bobr takes.</p>}
        </div>
      </Section>
      <Section title="Note" hint="Kept with the change in the history.">
        <NoteField value={reason} onChange={setReason} error={problem} onEnter={() => void move()} />
      </Section>
    </Sheet>
  );
}
