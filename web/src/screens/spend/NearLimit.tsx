// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// NearLimit is the card on Spend > Overview under the month's figures: the budgets that block, are spent or are past
// an alert mark, worst first, at most three. A row reads as a row of the Budgets list does: the state's mark first,
// the name, what the budget counts, its window with when it starts again, its bar with the percent beside it and,
// under it, what it spent and why that matters now ("Blocks ana@example.com"), and the budget's type in words: the
// list's own cells, under a line of headers as that list has: Budget, Scope, Window, Used with the key to a bar's
// marks, and Type. A phone's row says each part itself and has no headers. Then a link to that list. It reads
// GET /admin/v1/budgets once, the read the Budgets list makes, and shares it with the count on the Budgets tab
// (shell/counts.tsx). It draws nothing while that loads, when it fails, or when every budget is under its first
// alert mark.
import type { ReactElement } from 'react';
import { count } from '../../lib/format';
import { useSharedGet } from '../../lib/objects';
import { href } from '../../shell/route';
import { nameBreaks } from '../../ui/ChangeLine';
import { EntityLink } from '../../ui/EntityLink';
import { Card, CardHeader } from '../../ui/kit';
import { MeterKey } from '../../ui/Meter';
import { badge, type BudgetList, shownState, type ShownState, sortBudgets } from '../budgets/budgets';
import { BudgetMark, Scope, TYPE_WORD, Used, Window } from '../budgets/Budgets';
import '../budgets/budgets.css';

const NEAR: ShownState[] = ['blocking', 'over', 'alert'];
const MOST = 3;

export function NearLimit(): ReactElement | null {
  const list = useSharedGet<BudgetList>('/admin/v1/budgets');
  const all = list.data?.budgets ?? [];
  const near = sortBudgets(all).filter((b) => NEAR.includes(shownState(b.spec, b.state))).slice(0, MOST);
  if (!near.length) return null;
  return (
    <Card className="sp-near">
      <CardHeader title="Near a limit" />
      {/* The rows sit in .bud, so the bar and its figures look as on the Budgets list. */}
      <div className="bud sp-near-list">
        {/* The headers of the Budgets list over the same cells. The mark's column has none to read. */}
        <div className="sp-near-head">
          <span />
          <span>Budget</span>
          <span>Scope</span>
          <span>Window</span>
          <span>Used<MeterKey /></span>
          <span>Type</span>
        </div>
        {near.map((b) => (
          <div key={b.name} className="sp-near-row">
            <BudgetMark spec={b.spec} state={b.state} />
            <EntityLink kind="budget" name={b.name} className="sp-near-name">{nameBreaks(b.name)}</EntityLink>
            <Scope spec={b.spec} />
            <Window b={b} />
            <Used b={b} />
            <span className="bud-type">{TYPE_WORD[badge(b.spec)]}</span>
          </div>
        ))}
      </div>
      <div className="sp-near-foot">
        <a className="qlink" href={href('budgets')}>{all.length === 1 ? 'Open Budgets' : `See all ${count(all.length)} budgets`}</a>
      </div>
    </Card>
  );
}
