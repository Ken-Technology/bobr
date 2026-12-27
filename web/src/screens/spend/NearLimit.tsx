// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// NearLimit is the card on Spend > Overview under the month's figures: the budgets that block, are spent or are past
// an alert mark, worst first, at most three, each with its state (the Budgets list's mark, with its words) and its bar
// as that list draws them, then a link to that list. It reads GET /admin/v1/budgets once, the read the Budgets list
// makes, and shares it with the count on the Budgets tab (shell/counts.tsx). It draws nothing while that loads, when
// it fails, or when every budget is under its first alert mark.
import type { ReactElement } from 'react';
import { count } from '../../lib/format';
import { useSharedGet } from '../../lib/objects';
import { href } from '../../shell/route';
import { Card, CardHeader } from '../../ui/kit';
import { type BudgetList, shownState, type ShownState, sortBudgets, usedText } from '../budgets/budgets';
import { BudgetMark, Meter } from '../budgets/Budgets';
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
        {near.map((b) => (
          <div key={b.name} className="sp-near-row">
            <a className="ent sp-near-name" href={href('budget', b.name)}>{b.name}</a>
            <BudgetMark spec={b.spec} state={b.state} word />
            <span className="sp-near-used">
              <Meter b={b} />
              <span className="bud-amt">{usedText(b)}</span>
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
