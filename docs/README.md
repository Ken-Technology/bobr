# Writing the docs

This note is for people who write or change the docs in `docs/`. It is not a page of the site: it has no front matter and no line in `docs/nav.yaml`.

Pages are Markdown. Some of their code blocks run in CI, so a page that drifts from what bobr does fails its check.

## Front matter

Every page starts with YAML between two `---` lines:

```yaml
---
test: demo
fakevendor: ["-cache", "auto"]
---
```

- `test` is required: `demo` (the page runs on a fresh demo stack in CI) or `none` (nothing runs). A recipe, a page under `recipes/`, is always `test: demo`.
- `fakevendor` is optional: a list of extra flags for the page's fake vendor.

No other key. The page's title is its first `# ` heading; its summary is its first paragraph.

## Blocks that run

Only on a `test: demo` page.

- A ` ```sh test ` block runs in bash.
- A ` ```python test ` block runs with the SDK (`scripts/uv.sh run --project sdk/python python -`).
- Blocks run in order, from the repo root, and share their environment: a variable one block exports is there in the next. The harness saves it in a `trap` on `EXIT`, so a block that sets its own `EXIT` trap, or runs `exec`, fails.
- A process a block starts in the background keeps running for the blocks after it, and the harness stops it when the page ends.
- A block must exit 0, unless its info string ends in `exit=N`: a ` ```sh test exit=1 ` block must exit 1.
- A ` ```sh test setup ` block is what a reader runs to bring the stack up. The harness skips it, because it booted the stack itself.

## Variables

The harness exports these to every block:

| Variable | What it holds |
| -- | -- |
| `BOBR_URL` | the demo server's URL |
| `BOBR_KEY` | the demo's admin key |
| `BOBR_FAKE_URL` | the fake vendor's root URL; its OpenAI base URL is `$BOBR_FAKE_URL/v1` |

A page names the fake vendor only as `$BOBR_FAKE_URL`.

## Expected output

A ` ```text output ` block must be the next fenced block after a runnable block, with only blank lines between them. It is that block's expected stdout, matched line by line:

- A line holding only `...` matches any number of lines.
- `<any>` inside a line matches any run of characters.

Never quote the text or the token counts of a default fake vendor answer: write `<any>` there.

## Blocks that never run

Plain `sh`, `bash`, `python`, `ts`, `cs`, `yaml`, `json`, `text` and every other info string without `test` or `output`.

## Commands a page names

The commands named on a page or in a skill are checked by `make docs-lint` against `bin/bobr schema`: positional words are bare, and flags must be flags that command takes.

## The map

Every page has one line in `docs/nav.yaml`, in the order of the site:

```yaml
pages:
  - {path: index.md, section: Start, title: What bobr is, owner: surfaces 10}
```

- `path` is relative to `docs/`.
- `section` is one of the `sections` listed at the top of the file.
- `title` is the page's title in the site's menu.
- `owner` is the task that writes the page, as `<workstream> <task>`, or the workstream alone; two owners separated by a comma.

`strict: false` lets a line name a page that does not exist yet. `make docs-lint` fails a Markdown file under `docs/` that has no line (this note excepted), and with `strict: true`, a line whose page does not exist. Another workstream adds its own page and one line in `nav.yaml`, in the section it belongs to.

## Generated pages

`docs/reference/`, `docs/llms.txt` and `docs/llms-full.txt` are written by `make docs` and ignored by git. Never edit or commit them.

## Commands

| Command | What it does |
| -- | -- |
| `make docs` | writes the generated pages |
| `make docs-lint` | lints every page and skill |
| `make docs-test PAGE=docs/<page>.md` | runs one page on a fresh demo stack; without `PAGE`, every `test: demo` page |
| `make docs-test COMPOSE=1 PAGE=docs/quickstart.md` | runs the quickstart against the compose stack, on two free ports of the machine in place of 8080 and 9901 (`BOBR_PORT` and `BOBR_FAKE_PORT`); `BOBR_URL` and `BOBR_FAKE_URL` point at them whatever the setup block exports |
