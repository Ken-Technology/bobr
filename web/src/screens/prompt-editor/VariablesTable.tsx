// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The variables of a draft. With no variables list, every variable the template uses is inferred
// and required; with one, each declared variable is a row of fields to edit under Name, Required, Default and
// Description, the columns of the prompt's page in its order, and each variable the template uses but the list
// lacks is a row with a Declare button. Every row is one line: the table runs the page's width, the description
// takes what the other columns leave, and it is an input, which never wraps.
import { useEffect, useRef } from 'react';
import { type Column, DataTable } from '../../ui/DataTable';
import { Switch } from '../../ui/form';
import { Button, Field, IconButton } from '../../ui/kit';
import { needWord, usedVariables } from '../prompts/shared/template';
import type { PromptSpec, PromptVariable } from '../prompts/shared/types';

const NAME = /^[A-Za-z0-9_]{1,64}$/;
const BAD_NAME = 'Variable names use A-Z, a-z, 0-9 and _';
const REQUIRED_DEFAULT = 'A required variable takes no default: turn Required off or clear it';

// without returns v without the empty optional fields, so an untouched field adds nothing to the spec.
function without(v: PromptVariable): PromptVariable {
  const out: PromptVariable = { name: v.name };
  if (v.required === false) out.required = false;
  if (v.default) out.default = v.default;
  if (v.description) out.description = v.description;
  return out;
}

// An inferred variable is required: the word, under the header a declared one's switch has, and on a phone at
// the right of the name, as the prompt's page has it.
const INFERRED: Column<string>[] = [
  { key: 'name', header: 'Name', mono: true, cell: (name) => name },
  { key: 'required', header: 'Required', phone: 'end', phoneLabel: false, cell: () => needWord({}) },
];

export function VariablesTable({ spec, onChange }: {
  spec: PromptSpec;
  onChange: (variables: PromptVariable[] | undefined) => void; // undefined: no list, every variable inferred
}) {
  const used = usedVariables(spec);
  const declared = spec.variables?.length ? spec.variables : undefined;
  const set = (i: number, patch: Partial<PromptVariable>) => onChange(declared!.map((v, j) => (j === i ? without({ ...v, ...patch }) : v)));
  // A press that takes its own button away (Declare, a Remove) leaves the focus on what stands in its place:
  // the new variable's name, the Remove that moved up, or Declare variables once the list is empty.
  const root = useRef<HTMLDivElement>(null);
  const focusNext = useRef<string | null>(null);
  useEffect(() => {
    const to = focusNext.current;
    focusNext.current = null;
    if (to) root.current?.querySelector<HTMLElement>(to)?.focus();
  });
  const remove = (i: number) => {
    const rest = declared!.filter((_, j) => j !== i);
    focusNext.current = rest.length ? `[data-var="${Math.min(i, rest.length - 1)}"] .pe-var-x` : '.pe-declare';
    onChange(rest.length ? rest : undefined);
  };
  const declare = (names: string[]) => {
    const next = [...(declared ?? []), ...names.map((name) => ({ name }))];
    focusNext.current = `[data-var="${(declared ?? []).length}"] input`;
    onChange(next);
  };

  if (!declared) {
    return (
      <div className="pe-vars" ref={root}>
        {used.length === 0 && <p className="pe-note">The template uses no variables yet. Write one as {'{{name}}'}.</p>}
        {used.length > 0 && <DataTable label="Variables" rows={used} columns={INFERRED} rowKey={(name) => name} />}
        <div className="pe-acts">
          <Button size="sm" className="pe-declare" disabled={used.length === 0} onClick={() => declare(used)}>Declare variables</Button>
          {used.length > 0 && <span className="field-hint">Inferred from the template. Declare them to make one optional, give it a default or describe it.</span>}
        </div>
      </div>
    );
  }

  const names = new Set(declared.map((v) => v.name));
  const undeclared = used.filter((name) => !names.has(name));
  return (
    <div className="pe-vars" ref={root}>
      <table className="pe-table pe-vtable" aria-label="Variables">
        <thead>
          <tr>
            <th>Name</th>
            <th>Required</th>
            <th>Default</th>
            <th>Description</th>
            <th><span className="sr">Remove</span></th>
          </tr>
        </thead>
        <tbody>
          {declared.map((v, i) => {
            const n = i + 1;
            const bad = !NAME.test(v.name);
            const clash = v.required !== false && !!v.default; // the server refuses a default on a required variable
            return (
              <tr key={i} data-var={i}>
                <td>
                  <Field label="Name" error={bad ? BAD_NAME : undefined}>
                    <input className="input mono" aria-label={`Variable ${n} name`} value={v.name} autoComplete="off" spellCheck={false}
                      onChange={(e) => set(i, { name: e.target.value })} />
                  </Field>
                </td>
                <td>
                  {/* The switch keeps one name; the word beside it is the one the prompt's page says for the variable. */}
                  <Switch label={needWord(v)} aria-label={`Variable ${n} required`} checked={v.required !== false}
                    onChange={(on) => set(i, { required: on ? undefined : false })} />
                </td>
                <td>
                  <Field label="Default" error={clash ? REQUIRED_DEFAULT : undefined}>
                    <input className="input" aria-label={`Variable ${n} default`} value={v.default ?? ''} autoComplete="off"
                      onChange={(e) => set(i, { default: e.target.value })} />
                  </Field>
                </td>
                <td>
                  {/* One line, as wide as the row leaves: a text longer than that scrolls in the box, and its tooltip holds all of it. */}
                  <Field label="Description">
                    <input className="input" type="text" aria-label={`Variable ${n} description`} value={v.description ?? ''} autoComplete="off"
                      title={v.description || undefined} onChange={(e) => set(i, { description: e.target.value })} />
                  </Field>
                </td>
                <td>
                  <IconButton icon="trash" className="pe-var-x" label={`Remove variable ${v.name || n}`} onClick={() => remove(i)} />
                </td>
              </tr>
            );
          })}
          {undeclared.map((name) => (
            <tr key={`used:${name}`} className="pe-undeclared">
              <td className="mono">{name}</td>
              <td colSpan={2} className="pe-muted">
                Used, not declared
                {!NAME.test(name) && <div className="field-err">{BAD_NAME}</div>}
              </td>
              <td colSpan={2}><Button size="xs" aria-label={`Declare ${name}`} onClick={() => declare([name])}>Declare</Button></td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
