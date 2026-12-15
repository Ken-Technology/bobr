// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a form inside the object editor (ui/ObjectEditor.tsx) gets and can say back: the problems it
// reports, the context it draws with, and useFormProblem, which holds the editor's review back on a
// problem the draft does not show. Forms import these from here; the object editor exports them too.
import { createContext, type ReactElement, type ReactNode, useContext, useEffect, useId } from 'react';

// A Problem is what is wrong with the draft: a message, or a message about one field. field is the
// value of the data-field attribute the form puts on that field's wrapper (<Field data-field="limit">),
// usually the spec's key: the editor marks it (ctx.errorFor), scrolls to it and focuses it.
export type Problem = string | { field: string; message: string };
// Problems is what problem returns: one Problem, or a list of them (a long form says every problem at
// once). The footer shows the first and how many more, a problem with no field in a list under it, and
// every field named is marked; the focus goes to the first.
export type Problems = Problem | Problem[];

// FormContext is what the form gets besides the draft.
export interface FormContext<S> {
  isNew: boolean;
  stored?: S; // the saved spec; absent for a new object
  name: string;
  readOnly: boolean; // the person cannot change this kind: the form is drawn disabled and set does nothing
  errorFor(field: string): string | undefined; // the message of the problem that names field, for Field's error
}

// Holds lets a part of the form hold the review back with a problem the draft does not show
// (useFormProblem). The object editor provides it around its form; ProblemScope gives a part its own.
export const Holds = createContext<((id: string, p: Problem | undefined) => void) | null>(null);

// useFormProblem holds the review back while problem is set: for state a form keeps that the draft does
// not hold yet, such as a number typed into an "Add" box but not added, or rows that no longer fit the
// spec. Review changes shows the problem (and marks its field) instead of checking. Outside an
// ObjectEditor it does nothing.
export function useFormProblem(problem: Problem | undefined): void {
  const id = useId();
  const hold = useContext(Holds);
  const text = problem === undefined ? '' : JSON.stringify(problem);
  useEffect(() => {
    if (!hold || !text) return;
    hold(id, JSON.parse(text) as Problem);
    return () => hold(id, undefined);
  }, [hold, id, text]);
}

// ProblemScope gives the parts drawn inside it a scope of their own for useFormProblem: each problem they
// set goes to hold (and undefined once it clears), not to the editor around them. It is for a small form
// inside the form that writes on its own button: its fields' problems hold back that button, not the
// editor's review. hold keeps its identity (useCallback).
export function ProblemScope({ hold, children }: { hold(id: string, problem: Problem | undefined): void; children: ReactNode }): ReactElement {
  return <Holds.Provider value={hold}>{children}</Holds.Provider>;
}
