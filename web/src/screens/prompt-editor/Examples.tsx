// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sample inputs of a draft, which the render check renders: one row per example, one input per
// variable. An empty value is left out of the example. With no example yet the card says what one is
// and offers the first; after that "Add example" sits under the table.
import { useEffect, useRef } from 'react';
import { lookup } from '../../lib/lookup';
import { Button, EmptyState, IconButton } from '../../ui/kit';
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
  // The first Add example and the last Remove leave with the press: the button under the focus is not drawn
  // again. The focus then goes to what took its place, the new example's name or the empty state's button.
  const root = useRef<HTMLDivElement>(null);
  const replaced = useRef(false);
  useEffect(() => {
    if (!replaced.current) return;
    replaced.current = false;
    root.current?.querySelector<HTMLElement>(examples.length ? 'input' : 'button')?.focus();
  }, [examples.length]);
  const remove = (i: number) => {
    const rest = examples.filter((_, j) => j !== i);
    replaced.current = !rest.length;
    onChange(rest.length ? rest : undefined);
  };
  const addOne = () => {
    replaced.current = !examples.length;
    onChange([...examples, { name: freeName(examples), variables: {} }]);
  };

  const add = (
    <Button size="sm" variant={examples.length ? 'ghost' : 'outline'} icon="plus" disabled={examples.length >= MAX_EXAMPLES} onClick={addOne}>Add example</Button>
  );
  return (
    <div className="pe-examples" ref={root}>
      {examples.length === 0 ? (
        <EmptyState className="sm" icon="table" title="No examples yet" action={add}>
          An example is a set of sample values the render check fills the template with.
        </EmptyState>
      ) : (
        <div className="pe-scroll-x">
          <table className="pe-table pe-etable" aria-label="Examples">
            <thead>
              <tr>
                <th>Name</th>
                {names.map((name) => <th key={name} className="mono">{name}</th>)}
                <th><span className="sr">Remove</span></th>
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
                          value={lookup(e.variables, name) ?? ''}
                          autoComplete="off"
                          spellCheck={false}
                          onChange={(ev) => setValue(i, name, ev.target.value)}
                        />
                      </td>
                    ))}
                    <td>
                      <IconButton icon="trash" label={`Remove example ${n}`} onClick={() => remove(i)} />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {examples.length > 0 && (
        <div className="pe-acts">
          {add}
          {examples.length >= MAX_EXAMPLES && <span className="field-hint">A prompt holds at most {MAX_EXAMPLES} examples.</span>}
        </div>
      )}
    </div>
  );
}
