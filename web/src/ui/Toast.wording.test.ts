// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import ts from 'typescript';
import { describe, expect, it } from 'vitest';

// The rule in Toast.tsx's header: a toast is one full sentence, verb first, that ends in a period and names
// its object ("Saved the view failed-traces."). This reads every .tsx under src that is not a test and
// fails on a toast whose text does not end in a period. No file and no sentence is let through by a list
// here: a new toast follows the rule.
//
// What it reads of a toast(...): a text in quotes or a template, also as the message of an object; either
// side of a ? : choice; a name the file sets to one of those (const undid = `Undid ${n} changes.`); a call
// of a function of the file that returns one (doneText('Saved', name)); and a message drawn as JSX, where
// the text is an element's text prop (<ChangeLine text={...} />) or what the element holds, read to its
// last piece that is not empty. What it cannot read (a prop, a value from the server) it leaves alone.

interface Fs {
  readFileSync(path: string, encoding: 'utf8'): string;
  readdirSync(path: string, options: { recursive: true }): string[];
}

async function sources(): Promise<{ name: string; text: string }[]> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as Fs;
  const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
  return fs.readdirSync(src, { recursive: true })
    .map((f) => f.replaceAll('\\', '/'))
    .filter((f) => f.endsWith('.tsx') && !f.endsWith('.test.tsx'))
    .sort()
    .map((name) => ({ name, text: fs.readFileSync(`${src}/${name}`, 'utf8') }));
}

// A text a toast may say, or null for one this test cannot read.
type Said = string | null;

// How many names and calls deep a text is followed before it counts as unread.
const DEEP = 6;

// declared is what the file sets name to: the last "const name = ..." or "function name" before at, else
// the first after it (a component words its toast in a function it declares further down).
function declared(file: ts.SourceFile, name: string, at: number): ts.Node | undefined {
  let before: ts.Node | undefined;
  let after: ts.Node | undefined;
  const visit = (n: ts.Node) => {
    if ((ts.isVariableDeclaration(n) || ts.isFunctionDeclaration(n)) && n.name && ts.isIdentifier(n.name) && n.name.text === name) {
      if (n.pos < at) before = !before || n.pos > before.pos ? n : before;
      else after ??= n;
    }
    ts.forEachChild(n, visit);
  };
  visit(file);
  return before ?? after;
}

// returned is what a function answers: an arrow's own expression, or each "return x" of its body.
function returned(fn: ts.Node): ts.Expression[] {
  if (ts.isArrowFunction(fn) && !ts.isBlock(fn.body)) return [fn.body];
  const out: ts.Expression[] = [];
  const visit = (n: ts.Node) => {
    if (ts.isReturnStatement(n) && n.expression) out.push(n.expression);
    if (!ts.isFunctionLike(n)) ts.forEachChild(n, visit);
  };
  const body = (fn as ts.FunctionLikeDeclaration).body;
  if (body) ts.forEachChild(body, visit);
  return out;
}

// tail is how a run of pieces ends: the last piece that says something, for each way it can go.
function tail(pieces: Said[][]): Said[] {
  let open = true;
  const out: Said[] = [];
  for (const alts of [...pieces].reverse()) {
    if (!open) break;
    open = false;
    for (const a of alts) {
      if (a !== null && a.trim() === '') open = true;
      else out.push(a);
    }
  }
  return out;
}

// said is every text a node may come to. A template keeps its ${holes} as written.
function said(file: ts.SourceFile, node: ts.Node, depth = 0): Said[] {
  const go = (n: ts.Node) => said(file, n, depth);
  if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) return [node.text];
  if (ts.isTemplateExpression(node)) return [node.head.text + node.templateSpans.map((s) => `\${${s.expression.getText(file)}}${s.literal.text}`).join('')];
  if (ts.isParenthesizedExpression(node) || ts.isAsExpression(node) || ts.isNonNullExpression(node)) return go(node.expression);
  if (ts.isConditionalExpression(node)) return [...go(node.whenTrue), ...go(node.whenFalse)];
  if (ts.isBinaryExpression(node) && node.operatorToken.kind === ts.SyntaxKind.PlusToken) {
    return go(node.left).flatMap((l) => go(node.right).map((r) => (r === null ? null : l === null ? (r ? `…${r}` : null) : l + r)));
  }
  if (ts.isObjectLiteralExpression(node)) {
    const message = node.properties.find((p): p is ts.PropertyAssignment => ts.isPropertyAssignment(p) && p.name.getText(file) === 'message');
    return message ? go(message.initializer) : [null];
  }
  if (ts.isJsxExpression(node)) return node.expression ? go(node.expression) : [''];
  if (ts.isJsxText(node)) return [node.text.trim() === '' ? '' : node.text];
  if (ts.isJsxSelfClosingElement(node) || ts.isJsxElement(node) || ts.isJsxFragment(node)) {
    const open = ts.isJsxElement(node) ? node.openingElement : ts.isJsxSelfClosingElement(node) ? node : undefined;
    const text = open?.attributes.properties.find((a): a is ts.JsxAttribute => ts.isJsxAttribute(a) && a.name.getText(file) === 'text');
    if (text?.initializer) return go(text.initializer);
    return ts.isJsxSelfClosingElement(node) ? [null] : tail(node.children.map(go));
  }
  if (depth >= DEEP) return [null];
  if (ts.isIdentifier(node)) {
    const d = declared(file, node.text, node.pos);
    return d && ts.isVariableDeclaration(d) && d.initializer && !ts.isFunctionLike(d.initializer) ? said(file, d.initializer, depth + 1) : [null];
  }
  if (ts.isCallExpression(node) && ts.isIdentifier(node.expression)) {
    const d = declared(file, node.expression.text, node.pos);
    const fn = d && ts.isVariableDeclaration(d) ? d.initializer : d;
    return fn && ts.isFunctionLike(fn) ? returned(fn).flatMap((r) => said(file, r, depth + 1)) : [null];
  }
  return [null];
}

// toastsOf is every text a source's toast(...) calls may show, with null for one it cannot read.
function toastsOf(text: string): Said[] {
  const file = ts.createSourceFile('x.tsx', text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const out: Said[] = [];
  const visit = (n: ts.Node) => {
    if (ts.isCallExpression(n) && ts.isIdentifier(n.expression) && n.expression.text === 'toast' && n.arguments[0]) out.push(...said(file, n.arguments[0]));
    ts.forEachChild(n, visit);
  };
  visit(file);
  return out;
}
const read = (text: string) => toastsOf(text).filter((s): s is string => s !== null);
const ends = (sentence: string) => sentence.trimEnd().endsWith('.');
const wrong = (text: string) => read(text).filter((s) => !ends(s));

describe('how a toast is worded', () => {
  it('reads a toast given as a literal, in each quote and inside an object', () => {
    const text = "toast('Saved the view failed-traces.'); toast({ message: \"Copied the project name.\", tone: 'fail' }); toast(`Pressed step ${key}.`); toast(done); toast({ message: <b>{x}</b> });";
    expect(toastsOf(text)).toEqual(['Saved the view failed-traces.', 'Copied the project name.', 'Pressed step ${key}.', null, null]);
    expect(wrong("toast('View saved')")).toEqual(['View saved']);
    expect(ends('Undid 2 changes. One entry in history.')).toBe(true);
  });

  it('reads a template literal: on either side of a choice, through a name the file sets, and one that ends in a hole', () => {
    const undo = 'const undid = `Undid ${n} changes.`;\ntoast(res.change_set ? `${undid} One entry in history.` : undid);';
    expect(toastsOf(undo)).toEqual(['${undid} One entry in history.', 'Undid ${n} changes.']);
    expect(wrong(undo)).toEqual([]);
    expect(wrong('toast(`Saved the view ${name}`)')).toEqual(['Saved the view ${name}']);
    expect(wrong('const line = `View ${name} saved`; toast({ message: line, ms: 2000 });')).toEqual(['View ${name} saved']);
    expect(wrong("toast(ok ? 'Saved the view.' : 'View not saved')")).toEqual(['View not saved']);
    expect(wrong("toast('Saved ' + count + ' views')")).toEqual(['… views']);
    // The newer of two names wins, as the code reads it.
    expect(read("const a = 'Old'; function f() { const a = 'Saved the view.'; toast(a); }")).toEqual(['Saved the view.']);
  });

  it('reads a message drawn as JSX: an element\'s text, a function of the file that words it, and the last piece of a small fragment', () => {
    const editor = [
      'const doneText = (verb: string, of: string) => (kind === "settings" ? `${verb} the ${of} settings.` : `${verb} ${noun} \\`${of}\\`.`);',
      'toast({ message: <ChangeLine text={doneText("Saved", name)} /> });',
    ].join('\n');
    expect(toastsOf(editor)).toEqual(['${verb} the ${of} settings.', '${verb} ${noun} `${of}`.']);
    expect(wrong(editor.replace('settings.`', 'settings`'))).toEqual(['${verb} the ${of} settings']);
    // A line whose end is a choice of two pieces: the piece that says something ends it, else the one before.
    const applied = "toast({ message: <span className=\"set-done-t\"><ChangeLine text={message} />{set ? ' One entry in history.' : ''}</span> });";
    expect(toastsOf(applied)).toEqual([' One entry in history.', null]);
    expect(wrong("toast({ message: <>Saved <b>{name}</b></> })")).toEqual([]);
    expect(wrong("toast({ message: <>Saved the view <b>{name}</b> for everyone</> })")).toEqual([' for everyone']);
    expect(wrong("toast({ message: <span>Saved the view <b>failed-traces</b>.</span> })")).toEqual([]);
    expect(wrong("toast({ message: <ChangeLine text=\"View saved\" /> })")).toEqual(['View saved']);
    expect(wrong("function words() { if (a) return 'Saved the view.'; return 'Nothing'; }\ntoast(<p>{words()}</p>);")).toEqual(['Nothing']);
  });

  it('ends every toast in a period, in every file', async () => {
    const found = (await sources()).flatMap((f) => wrong(f.text).map((s) => `${f.name}: ${s}`));
    expect(found).toEqual([]);
  });

  it('finds the toasts it reads for: the kit page, the shell, the trace list and the editor\'s Saved', async () => {
    const all = await sources();
    const of = (name: string) => read(all.find((f) => f.name === name)?.text ?? '');
    expect(of('ui/feedback.kit.tsx').length).toBeGreaterThan(3);
    // The two files that were let through by name until they were reworded.
    expect(of('shell/Shell.tsx')).toContain('Copied the project name.');
    expect(of('screens/traces/TraceList.tsx')).toEqual(expect.arrayContaining(['Saved the view ${name}.', 'Deleted the view ${name}.']));
    // The editor's toast goes through JSX and a function of its own.
    expect(of('ui/ObjectEditor.tsx')).toEqual(expect.arrayContaining(['${verb} the ${of} settings.', '${verb} the ${what} `${of}`.']));
    // Every one names its object with the article: none says "Saved operation x."
    expect(of('ui/ObjectEditor.tsx').filter((s) => /^\$\{verb\} (?!the )/.test(s))).toEqual([]);
    expect(of('ui/SetApplied.tsx')).toEqual(expect.arrayContaining([' One entry in history.', '${undid} One entry in history.']));
  });
});
