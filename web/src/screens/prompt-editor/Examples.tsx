// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sample inputs of a draft, which the render check renders: one row per example, one input per
// variable. An empty value is left out of the example.
import { Button } from '../../ui/kit';
import { declaredOrInferred } from '../prompts/shared/template';
import type { PromptExample, PromptSpec } from '../prompts/shared/types';

const MAX_EXAMPLES = 20;

// columns are the variables an example takes a value for: the draft's, each once, with no empty
// name. A name typed twice or cleared while the variables are edited gives no second column.
const columns = (spec: PromptSpec) => [...new Set(declaredOrInferred(spec).map((v) => v.name).filter(Boolean))];

// shownExamples is spec with each example's values cut to the columns the table shows, so the
// values of a renamed or removed variable, which nobody sees any more, are not saved.
export function shownExamples(spec: PromptSpec): PromptSpec {
  if (!spec.examples) return spec;
  const names = new Set(columns(spec));
  const examples = spec.examples.map((e) => ({ ...e, variables: Object.fromEntries(Object.entries(e.variables).filter(([k]) => names.has(k))) }));
  return { ...spec, examples };
}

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
  const names = columns(spec);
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
          <table className="pe-table pe-etable" aria-label="Examples">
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
                      <td key={name} data-name={name}>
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
