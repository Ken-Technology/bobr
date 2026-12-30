// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The templates New operation starts from; OperationForm.tsx offers them as cards. A template is a filled form: it
// sets the type and the settings that make the shape. Its card says one sentence, so the cards are even in height,
// and has an icon of its own. It names no model (the group, the project defaults or the
// person does) and no group (the editor sets it: the group it was opened for, else unsorted, where an operation
// needs no group object). name is the name the form suggests, which stays editable; no name is one the demo uses.
import type { OperationSpec } from '../../api/types';
import type { IconName } from '../../ui/kit';

export interface OperationTemplate {
  key: string;
  title: string;
  hint: string;
  icon: IconName;
  name: string;
  // note is one sentence the form opened from the template says over its fields: what the card had no room for.
  note?: string;
  initial: Omit<OperationSpec, 'group'>;
  // needs: the card can be picked only on a project that has a model of this type. Without one the operation's
  // calls have nothing to run on, so the card is drawn off and says what it needs.
  needs?: OperationSpec['type'];
}

// OfferedTemplate is a template as a project is offered it: disabled with its reason while the project has no model
// of the type it needs.
export type OfferedTemplate = OperationTemplate & { disabled?: boolean; reason?: string };

export const OPERATION_TEMPLATES: OperationTemplate[] = [
  {
    key: 'chat', title: 'Chat reply', hint: 'A model answers a message, with fallbacks.', icon: 'prompt', name: 'support.answer',
    initial: { type: 'chat', settings: { max_tokens: 1024, temperature: 0.7 } },
  },
  {
    key: 'classifier', title: 'Classifier', hint: 'A small model picks one of your labels.', icon: 'label', name: 'tickets.classify',
    initial: { type: 'chat', settings: { thinking: 'none', max_tokens: 16, temperature: 0, cache: { response: true } } },
  },
  {
    // It has no schema of its own: the Structured output suite template checks the shape, which its form says.
    key: 'extraction', title: 'Extraction', hint: 'Fields out of a text, as JSON.', icon: 'braces', name: 'docs.extract',
    note: 'An operation holds no schema: the Structured output suite template checks the shape of the fields.',
    initial: { type: 'chat', settings: { thinking: 'low', max_tokens: 2048, temperature: 0, cache: { response: true } } },
  },
  {
    key: 'embedding', title: 'Embedding', hint: 'Text in, a vector out, for search.', icon: 'hash', name: 'docs.embed',
    initial: { type: 'embedding', settings: { cache: { response: true } } },
  },
  {
    // The kit's list icon is named tree.
    key: 'rerank', title: 'Rerank', hint: 'Orders results by how well they answer.', icon: 'tree', name: 'docs.rerank',
    initial: { type: 'rerank' },
  },
  {
    key: 'agent-step', title: 'Agent step with thinking', hint: 'A large model plans a step, thinking High.', icon: 'graph', name: 'agent.step',
    initial: { type: 'chat', settings: { thinking: 'high', max_tokens: 8192 } },
  },
  {
    key: 'judge', title: 'Judge', hint: 'Grades an answer for an eval.', icon: 'scale', name: 'evals.grade',
    initial: { type: 'evaluation', settings: { thinking: 'low', max_tokens: 512, temperature: 0 } },
    needs: 'evaluation',
  },
];

// offeredTemplates is the templates as a project is offered them, in the grid's order: modelTypes is every type a
// model of the project lists, and a template that needs a type is disabled, with the reason, until one lists it.
export function offeredTemplates(modelTypes: ReadonlySet<string>): OfferedTemplate[] {
  return OPERATION_TEMPLATES.map((t) => (!t.needs || modelTypes.has(t.needs) ? t
    : { ...t, disabled: true, reason: `Needs a model of type ${t.needs}.` }));
}
