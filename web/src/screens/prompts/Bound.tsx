// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What binds a prompt, as tags: in the list's Used by cell and in the header of the prompt's page.
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import type { PromptBinding } from './shared/types';

// bindingText names what binds a prompt: "support.reply", "support.reply (b)" for a variant.
export function bindingText(b: PromptBinding): string {
  return (b.kind === 'operation' ? b.name : `${b.kind} ${b.name}`) + (b.variant ? ` (${b.variant})` : '');
}

// TAGGED are the kinds that bind a prompt and have a page: the kit's tag links to it. Any other kind is named in a plain tag.
const TAGGED = ['operation', 'group', 'experiment'] as const;

// Bound names what binds a prompt as tags: the first few (shown, two in a list's cell), then how many more. The
// count is a link to the prompt's Used by tab, which lists them all: their names are in its tooltip too, but a
// phone and a keyboard have no hover.
export function Bound({ name, bindings, shown = 2 }: { name: string; bindings: PromptBinding[]; shown?: number }) {
  // One tag per name: a prompt one operation binds at two labels is named once.
  const own = [...new Map(bindings.map((b) => [bindingText(b), b])).values()];
  const rest = own.slice(shown).map(bindingText);
  return (
    <span className="pr-used">
      {own.slice(0, shown).map((b) => {
        const kind = TAGGED.find((k) => k === b.kind);
        return kind
          ? <EntityLink key={bindingText(b)} kind={kind} name={b.name} variant="tag">{b.variant ? `${b.name} (${b.variant})` : undefined}</EntityLink>
          : <Chip key={bindingText(b)} outline>{bindingText(b)}</Chip>;
      })}
      {rest.length > 0 && (
        <Chip outline href={`${href('prompts', name)}?tab=bindings`} title={rest.join(', ')} aria-label={`${rest.length} more: ${rest.join(', ')}. Open Used by`}>+{rest.length}</Chip>
      )}
    </span>
  );
}
