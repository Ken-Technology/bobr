// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// JudgeWhatCard says what a judge judges: each question of its rubric with its choices and their scores, the
// model, panel or runner that answers and its thinking level, whether it gives a reason first, the suites
// that use it, and its version and its rubric's. A model and a suite are their tags, the shape each has in a
// list's cell, and each is a link. Edit rubric, in its header, edits the rubric for a person who may.
import { Fragment, type ReactElement, type ReactNode } from 'react';
import { decimal } from '../../lib/format';
import { EntityLink } from '../../ui/EntityLink';
import { Card, CardHeader, Pill } from '../../ui/kit';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import type { JudgeOverview, JudgeWhat } from './judges';
import { EditRubricLink } from './RubricEditor';
import './judge-what.css';

// tags lays a few entity tags side by side.
function tags(items: ReactNode[]): ReactNode {
  return <span className="jw-tags">{items.map((item, i) => <Fragment key={i}>{item}</Fragment>)}</span>;
}

// RunsOn names what answers for the judge: its model, its panel's models or its runner, with its thinking level.
// A model is its tag, the shape the Judges list's "Runs on" column draws it in.
function RunsOn({ what }: { what: JudgeWhat }): ReactElement {
  const thinking = what.thinking ? `, thinking ${LEVEL_WORDS[what.thinking] ?? what.thinking}` : '';
  if (what.runner) {
    return <><span className="mono">{what.runner}</span><small>A runner, which bobr does not run</small></>;
  }
  if (what.panel?.length) {
    return (
      <>
        {tags(what.panel.map((m) => <EntityLink key={m} kind="model" name={m} variant="tag" />))}{thinking}
        <small>{`A panel of ${what.panel.length} models`}</small>
      </>
    );
  }
  if (what.model) return <><EntityLink kind="model" name={what.model} variant="tag" />{thinking}</>;
  return <span className="muted">Not set</span>;
}

export function JudgeWhatCard({ overview, onChanged }: { overview: JudgeOverview; onChanged?(): void }): ReactElement {
  const { what, used_by: usedBy } = overview;
  const asks = what.kind === 'pairwise' ? 'The question it answers for each pair of answers' : 'The question it answers for each answer';
  return (
    <Card className="jw">
      <CardHeader title="What it judges"><EditRubricLink name={what.rubric} onSaved={onChanged} /></CardHeader>
      <div className="jw-body">
        <div className="jw-qs">
          {what.criteria.map((c) => (
            <div key={c.name} className="jw-q">
              <span className="jw-qk">{asks}{what.criteria.length > 1 && <>: <span className="mono">{c.name}</span></>}</span>
              <p className="jw-qt">{c.question}</p>
              <ul className="jw-ch" aria-label={`Choices for ${c.name}`}>
                {c.choices.map((ch) => (
                  <li key={ch.key}><Pill>{ch.key}</Pill><span className="muted">{`scores ${decimal(ch.score)}`}</span></li>
                ))}
              </ul>
            </div>
          ))}
          {!what.criteria.length && <p className="muted">Its rubric has no questions yet.</p>}
        </div>
        <dl className="jw-kv">
          <dt>Runs on</dt>
          <dd><RunsOn what={what} /></dd>
          {what.reasoning && (
            <>
              <dt>Reasons</dt>
              <dd>It gives a short reason before each choice.</dd>
            </>
          )}
          <dt>Used by</dt>
          <dd>
            {usedBy.length
              ? tags(usedBy.map((s) => <EntityLink key={s} kind="suite" name={s} variant="tag" />))
              : <span className="muted">No suite uses it yet</span>}
          </dd>
          <dt>Version</dt>
          <dd>{`v${overview.version}`}<small>Rubric <EntityLink kind="label" name={what.rubric} preview={false} />{` v${what.rubric_version}`}</small></dd>
        </dl>
      </div>
    </Card>
  );
}
