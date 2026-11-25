// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sample inputs of a draft, which the render check renders: one row per example, one input per
// variable. An empty value is left out of the example.
import { Button } from '../../ui/kit';
import { declaredOrInferred } from '../prompts/shared/template';
import type { PromptExample, PromptSpec } from '../prompts/shared/types';

const MAX_EXAMPLES = 20;

// freeName is the first "example <n>" no example has.
function freeName(examples: PromptExample[]): string {
  const taken = new Set(examples.map((e) => e.name));
  let n = examples.length + 1;
  while (taken.has(`example ${n}`)) n++;
  return `example ${n}`;
}

export function Examples({ spec, onChange }: {
  spec: PromptSpec;
  onChange: (examples: PromptExample[] | undefined) => void; // undefined: no examples
}) {
  const examples = spec.examples ?? [];
  const names = declaredOrInferred(spec).map((v) => v.name);
  const set = (i: number, e: PromptExample) => onChange(examples.map((x, j) => (j === i ? e : x)));
  const setValue = (i: number, name: string, value: string) => {
    const variables = { ...examples[i].variables };
    if (value === '') delete variables[name];
    else variables[name] = value;
    set(i, { ...examples[i], variables });
  };
  const remove = (i: number) => {
    const rest = examples.filter((_, j) => j !== i);
    onChange(rest.length ? rest : undefined);
  };

  return (
    <div className="pe-examples">
      {examples.length === 0 ? (
        <p className="pe-note">No examples yet. An example is a set of sample values the render check fills the template with.</p>
      ) : (
        <div className="pe-scroll-x">
          <table className="pe-table" aria-label="Examples">
            <thead>
              <tr>
                <th>Name</th>
                {names.map((name) => <th key={name} className="mono">{name}</th>)}
                <th />
              </tr>
            </thead>
            <tbody>
              {examples.map((e, i) => {
                const n = i + 1;
                return (
                  <tr key={i}>
                    <td>
                      <input className="input" aria-label={`Example ${n} name`} value={e.name} autoComplete="off" onChange={(ev) => set(i, { ...e, name: ev.target.value })} />
                    </td>
                    {names.map((name) => (
                      <td key={name}>
                        <input
                          className="input mono"
                          aria-label={`Example ${n} ${name}`}
                          value={e.variables[name] ?? ''}
                          autoComplete="off"
                          spellCheck={false}
                          onChange={(ev) => setValue(i, name, ev.target.value)}
                        />
                      </td>
                    ))}
                    <td>
                      <Button size="xs" aria-label={`Remove example ${n}`} onClick={() => remove(i)}>Remove</Button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <div className="pe-acts">
        <Button size="sm" disabled={examples.length >= MAX_EXAMPLES} onClick={() => onChange([...examples, { name: freeName(examples), variables: {} }])}>
          Add example
        </Button>
      </div>
    </div>
  );
}
