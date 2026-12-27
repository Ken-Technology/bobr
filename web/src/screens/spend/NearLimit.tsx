// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// NearLimit is the card on Spend > Overview under the month's figures: the budgets that block, are spent or are past
// an alert mark, worst first, at most three. A row reads as a row of the Budgets list does: the state's mark first,
// the name, what the budget counts, when its window starts again and its bar with what it spent; then a link to
// that list. It reads GET /admin/v1/budgets once, the read the Budgets list makes, and shares it with the count on
// the Budgets tab (shell/counts.tsx). It draws nothing while that loads, when it fails, or when every budget is
// under its first alert mark.
import type { ReactElement } from 'react';
import { count } from '../../lib/format';
import { useSharedGet } from '../../lib/objects';
import { href } from '../../shell/route';
import { EntityLink } from '../../ui/EntityLink';
import { Card, CardHeader } from '../../ui/kit';
import { type BudgetList, type BudgetStatus, dayIn, shownState, type ShownState, sortBudgets, usedText, windowLine } from '../budgets/budgets';
import { BudgetMark, Meter, Scope } from '../budgets/Budgets';
import '../budgets/budgets.css';

const NEAR: ShownState[] = ['blocking', 'over', 'alert'];
const MOST = 3;

// resets is when a budget's window starts again, on the budget's own clock: "Resets Dec 1". A total has no reset
// and says its window instead: "Total since Nov 1".
const resets = (b: BudgetStatus) => (b.resets_at ? `Resets ${dayIn(b.resets_at, b.spec.timezone)}` : windowLine(b.spec));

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
        {near.map((b) => (
          <div key={b.name} className="sp-near-row">
            <BudgetMark spec={b.spec} state={b.state} />
            <EntityLink kind="budget" name={b.name} className="sp-near-name" />
            <Scope spec={b.spec} />
            <span className="sp-near-resets">{resets(b)}</span>
            <span className="sp-near-used">
              <Meter b={b} />
              <span className="bud-line"><span className="bud-amt">{usedText(b)}</span></span>
            </span>
          </div>
        ))}
      </div>
      <div className="sp-near-foot">
        <a className="qlink" href={href('budgets')}>{all.length === 1 ? 'Open Budgets' : `See all ${count(all.length)} budgets`}</a>
      </div>
    </Card>
  );
}
