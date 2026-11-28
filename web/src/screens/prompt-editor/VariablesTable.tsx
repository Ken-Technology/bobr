// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The variables of a draft. With no variables list, every variable the template uses is inferred
// and required; with one, each declared variable is a row to edit, and each variable the template
// uses but the list lacks gets a Declare button.
import { Button } from '../../ui/kit';
import { usedVariables } from '../prompts/shared/template';
import type { PromptSpec, PromptVariable } from '../prompts/shared/types';

const NAME = /^[A-Za-z0-9_]{1,64}$/;
const BAD_NAME = 'Variable names use A-Z, a-z, 0-9 and _';
const REQUIRED_DEFAULT = 'A required variable takes no default: untick Required or clear it';

// without returns v without the empty optional fields, so an untouched field adds nothing to the spec.
function without(v: PromptVariable): PromptVariable {
  const out: PromptVariable = { name: v.name };
  if (v.required === false) out.required = false;
  if (v.default) out.default = v.default;
  if (v.description) out.description = v.description;
  return out;
}

export function VariablesTable({ spec, onChange }: {
  spec: PromptSpec;
  onChange: (variables: PromptVariable[] | undefined) => void; // undefined: no list, every variable inferred
}) {
  const used = usedVariables(spec);
  const declared = spec.variables?.length ? spec.variables : undefined;
  const set = (i: number, patch: Partial<PromptVariable>) => onChange(declared!.map((v, j) => (j === i ? without({ ...v, ...patch }) : v)));
  const remove = (i: number) => {
    const rest = declared!.filter((_, j) => j !== i);
    onChange(rest.length ? rest : undefined);
  };

  if (!declared) {
    return (
      <div className="pe-vars">
        {used.length === 0 && <p className="pe-note">The template uses no variables yet.</p>}
        {used.length > 0 && (
          <table className="pe-table" aria-label="Variables">
            <thead><tr><th>Name</th><th>Declared as</th></tr></thead>
            <tbody>
              {used.map((name) => (
                <tr key={name}>
                  <td className="mono">{name}</td>
                  <td className="pe-muted">inferred, required</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <div className="pe-acts">
          <Button size="sm" disabled={used.length === 0} onClick={() => onChange(used.map((name) => ({ name })))}>Declare variables</Button>
        </div>
      </div>
    );
  }

  const names = new Set(declared.map((v) => v.name));
  const undeclared = used.filter((name) => !names.has(name));
  return (
    <div className="pe-vars">
      <table className="pe-table pe-vtable" aria-label="Variables">
        <thead><tr><th>Name</th><th>Required</th><th>Default</th><th>Description</th><th /></tr></thead>
        <tbody>
          {declared.map((v, i) => {
            const n = i + 1;
            const bad = !NAME.test(v.name);
            const clash = v.required !== false && !!v.default; // the server refuses a default on a required variable
            return (
              <tr key={i}>
                <td>
                  <input
                    className="input mono"
                    aria-label={`Variable ${n} name`}
                    aria-invalid={bad || undefined}
                    value={v.name}
                    autoComplete="off"
                    spellCheck={false}
                    onChange={(e) => set(i, { name: e.target.value })}
                  />
                  {bad && <div className="pe-err">{BAD_NAME}</div>}
                </td>
                <td>
                  <input type="checkbox" aria-label={`Variable ${n} required`} checked={v.required !== false} onChange={(e) => set(i, { required: e.target.checked ? undefined : false })} />
                </td>
                <td data-label="Default">
                  <input
                    className="input"
                    aria-label={`Variable ${n} default`}
                    aria-invalid={clash || undefined}
                    placeholder="Default"
                    value={v.default ?? ''}
                    autoComplete="off"
                    onChange={(e) => set(i, { default: e.target.value })}
                  />
                  {clash && <div className="pe-err">{REQUIRED_DEFAULT}</div>}
                </td>
                <td data-label="Description">
                  <input className="input" aria-label={`Variable ${n} description`} placeholder="Description" value={v.description ?? ''} autoComplete="off" onChange={(e) => set(i, { description: e.target.value })} />
                </td>
                <td>
                  <Button size="xs" aria-label={`Remove variable ${v.name}`} onClick={() => remove(i)}>Remove</Button>
                </td>
              </tr>
            );
          })}
          {undeclared.map((name) => (
            <tr key={`used:${name}`} className="pe-undeclared">
              <td className="mono">
                {name}
                {!NAME.test(name) && <div className="pe-err">{BAD_NAME}</div>}
              </td>
              <td colSpan={3} className="pe-muted">used, not declared</td>
              <td>
                <Button size="xs" aria-label={`Declare ${name}`} onClick={() => onChange([...declared, { name }])}>Declare</Button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
