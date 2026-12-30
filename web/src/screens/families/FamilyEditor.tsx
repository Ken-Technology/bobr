// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer that creates a family: the catalog family it follows, the model it runs now, and whether it follows each
// new release. The editor checks the change with a dry run, says it in words, and saves it with an optional note. A
// stored family changes on its own page (follow, move, revert), so this form only creates.
import type { ReactElement } from 'react';
import type { ApiObject } from '../../api/types';
import { patch } from '../../lib/objects';
import { Section, Select } from '../../ui/form';
import { Field } from '../../ui/kit';
import { ObjectEditor, type Problem } from '../../ui/ObjectEditor';
import { ModelPicker } from '../../ui/pickers';
import { followOf } from './families';
import type { FamilySpec, Follow } from './types';

const NAME_HINT = 'Like swift: lowercase letters, digits, dots, dashes and underscores. It cannot change later.';
const INITIAL: FamilySpec = { catalog_family: '', current: '', follow: 'latest' };
// FOLLOWS are the two ways a family follows, as the kit's select lists them.
const FOLLOWS: { value: Follow; label: string }[] = [
  { value: 'latest', label: 'Follow each new release' },
  { value: 'off', label: 'Stay on this model until someone moves it' },
];
// CATALOG_FAMILY is the server's check of a catalog family (core.ValidIdentity): a lab name, a slash, then letters,
// digits and ._-:+@, the first a letter or digit, at most 256 characters in all.
const CATALOG_FAMILY = /^[a-z0-9][a-z0-9._-]{0,127}\/[A-Za-z0-9][A-Za-z0-9._:+@-]{0,199}$/;
const validFamily = (s: string) => s.length <= 256 && CATALOG_FAMILY.test(s);

// familyProblems are the form's own checks, run before the dry run.
function familyProblems(d: FamilySpec): Problem[] | undefined {
  const out: Problem[] = [];
  if (!validFamily(d.catalog_family)) out.push({ field: 'catalog_family', message: 'Write the catalog family as lab/line, like acme/swift.' });
  if (!d.current) out.push({ field: 'current', message: 'Pick the model the family runs now.' });
  return out.length ? out : undefined;
}

// FamilyEditor creates a family named in the form. onSaved runs after the write, before the drawer closes.
export function FamilyEditor({ onClose, onSaved }: { onClose(): void; onSaved(saved: ApiObject): void }): ReactElement {
  return (
    <ObjectEditor<FamilySpec> kind="family" noun="family" nameHint={NAME_HINT} initial={INITIAL} problem={familyProblems}
      ready={(d) => d.catalog_family !== '' && d.current !== ''}
      onClose={onClose}
      onSaved={(saved) => {
        onSaved(saved);
        onClose();
      }}>
      {(draft, set, ctx) => (
        <Section title="What it follows" hint="A family runs one model of the project and can move it to each newer release of a catalog family.">
          <Field label="Catalog family" hint="The line of releases it follows, as lab/line." error={ctx.errorFor('catalog_family')} data-field="catalog_family">
            <input className="input mono" value={draft.catalog_family} placeholder="acme/swift" autoComplete="off" spellCheck={false}
              disabled={ctx.readOnly} onChange={(e) => set(patch(draft, { catalog_family: e.target.value.trim() }))} />
          </Field>
          <Field label="Model it runs" hint="A model of this project. The family's first move starts from it." error={ctx.errorFor('current')} data-field="current">
            <ModelPicker value={draft.current || null} disabled={ctx.readOnly} onChange={(v) => set(patch(draft, { current: v ?? '' }))} />
          </Field>
          <Field label="Follow" hint="Following, the family moves to each new release that passes the checks." data-field="follow">
            <Select<Follow> value={followOf(draft)} options={FOLLOWS} disabled={ctx.readOnly}
              onChange={(follow) => set(patch(draft, { follow }))} />
          </Field>
        </Section>
      )}
    </ObjectEditor>
  );
}
