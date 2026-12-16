---
test: none
---

# Prompts in git

bobr is where prompts live and change. Files are a way out and back in: `bobr prompt pull` writes prompts into a folder, and `bobr prompt push` writes a folder back in one transaction. A copy of the prompts in git is optional, and a project turns it on with one workflow in its own repository. [Prompts](prompts.md) covers what a prompt is and how a call uses it.

## Where prompts change

A prompt changes in bobr: in the app, with `bobr prompt set`, or through an agent's `prompt_set` tool on the MCP server. There is no pull request and no deploy: the next call uses the change, and every change writes an audit row that can be reverted.

Files are for what happens outside bobr:

- importing a set of default prompts that an app ships with;
- copying prompts to another project or another bobr;
- bringing back an edit someone made in a file;
- keeping a copy in git, as a record.

bobr never reads prompts back from git by itself. A file changes a prompt only when someone pushes it.

## The files

A prompt file is Markdown: YAML front matter between two `---` lines, then the body, the template itself.

```markdown
---
name: support/reply-system
version: 3
labels: [staging]
variables:
  - name: customer_name
  - name: plan
    required: false
    default: free
examples:
  - name: basic
    variables: {customer_name: Ana, plan: pro}
---
You answer for Acme. The customer is {{customer_name}} on the {{plan}} plan.
```

- `name` is the prompt's name. Without it, the name is the file's path under the folder, without `.prompt.md`: `support/reply-system.prompt.md` is `support/reply-system`.
- `version` is the bobr version the file was pulled at. A push uses it to see whether bobr has changed since.
- `labels` are labels a push moves to the version it leaves, such as `[staging]`.
- `variables`, `examples`, `description`, `tags` and `config` are the fields of the prompt's version. With no `variables`, bobr infers them from the template, each one required.
- A chat prompt has `type: chat`, and its body is sections, each opened by a line that is exactly `## system`, `## user`, `## assistant` or `## placeholder: <name>`.

A plain `.txt` file is a text prompt, named by its path without `.txt`. Its text is stored as written, except that `\r\n` line endings become `\n`. A folder of existing default prompts imports with no conversion.

A push reads every `.prompt.md` and `.txt` file under the folder, and skips files and folders whose name starts with a dot, such as `.git`. Two files that give one name, or a name that is not a prompt name, stop the push before anything is sent.

## Pulling

```sh
bobr prompt pull --dir prompts
```

writes the newest version of every prompt to `prompts/<name>.prompt.md`, with its name, its version and the labels that name that version in the front matter. `--label production` writes the version each prompt's `production` label names, and only prompts that have that label. `--prefix support/` writes only prompts whose name starts with `support/`.

Pull writes only inside its folder. A prompt name cannot hold `..`, an empty segment or a leading `/`, and pull refuses a name that would leave the folder, writing nothing. Files go through a handle on the folder that does not follow a link out of it.

## Pushing

```sh
bobr prompt push --dir prompts --note "Import the support prompts"
```

sends every file in one request, `POST /admin/v1/prompts/push` (role `change`, or a `call` key with the grant `prompts:<entry>` for the prompts that entry covers ([Locks](prompts-promotion.md#locks))), which writes them in one transaction: all of them or none. For each prompt:

| The file | What happens |
| -- | -- |
| the same content as bobr's newest version | `unchanged`; nothing is written |
| new content, and `version` is bobr's newest, or absent | a new version |
| new content, and bobr has a newer version than `version` | a conflict: nothing at all is written |
| a prompt bobr does not have | created, whatever `version` says: v1 for a name never used |

The labels in a file move to the version the push leaves. Each prompt and each label move is a change row, with the note, and the change webhook fires once for each: a push of 40 prompts sends 40 events. Push and pull make no model call.

- `--file F` instead of `--dir` pushes one file. Its name is the front matter's `name`, else the file name without its suffix.
- `--prefix app/` puts `app/` before every name the folder gives.
- `--prune`, with `--prefix`, also deletes each prompt under that prefix that has no file, and its labels. The prefix is the scope of the prune: nothing outside it is deleted. A prompt that an operation binds or another prompt includes is not deleted, and then nothing in the push is written. An empty or wrong folder deletes every prompt under the prefix, so run a prune with `--dry-run` first.
- `--dry-run` prints a unified diff for each prompt that would change and writes nothing. It runs every check a real push runs.
- `--force` writes over a conflict. It needs an admin key.
- `--note` is an optional note on each change, kept in its history: why it is made. `--reason` is its older name. Without either, the changes have no note. `--on-behalf-of` names who the change is for.

| Exit code | Meaning |
| -- | -- |
| 0 | done, `unchanged` included |
| 1 | a local problem: a file that cannot be read, two files with one name, a pull that cannot write a file |
| 2 | a usage error, such as `--prune` without `--prefix` |
| 3 | no usable key |
| 4 | bobr is not reachable |
| 5 | bobr refused the push: a conflict, a guard rule, a key without the role |
| 6 | a 429 or a 5xx: try again later |

## Bringing an edit back

1. Pull: `bobr prompt pull --dir prompts`.
2. Edit the body or the front matter of a file.
3. Look at the change: `bobr prompt push --dir prompts --dry-run --note "Shorter greeting"`.
4. Push it: `bobr prompt push --dir prompts --note "Shorter greeting"`.
5. Pull again before the next edit. The file still says the version it was pulled at, so pushing it again after another edit is a conflict with your own push.

When someone changed the prompt in bobr after your pull, the push is a conflict (exit 5) that names the version your file was pulled at and bobr's newer one, and nothing is written. Pull again, merge your edit into the new file, and push. `--force` writes over the newer version instead, and needs an admin key.

## Default prompts

An app that ships default prompts keeps them as files and pushes them once:

```sh
bobr prompt push --dir defaults --prefix app/ --note "Default prompts"
```

`.txt` files are taken as written, except that `\r\n` line endings become `\n`. A `.prompt.md` file's front matter can declare the variables each prompt allows, so a folder of defaults and their variables becomes versions in one step.

`examples/prompt-defaults/` in the bobr repository holds ten such `.txt` prompts for an invented tea shop, a `.vars` file of sample values beside each, and `check.sh`. After the push below, `check.sh` renders each prompt with its values and compares the result with the `.txt` file after the same substitution, byte for byte:

```sh
bobr prompt push --dir examples/prompt-defaults --prefix defaults/ --note "defaults"
examples/prompt-defaults/check.sh defaults/
```

## Copying prompts to another project or server

Copy through files: pull with the first project's key, then push with the other one's.

```sh
bobr prompt pull --dir copy --label production --prefix support/
BOBR_URL=https://bobr.example.com BOBR_KEY="$OTHER_ADMIN_KEY" bobr prompt push --dir copy --note "Copy the support prompts"
```

Each prompt starts again at v1 in the new place, with the labels its file names. An include pinned to a version, such as `@v3`, names that number in the new place too, where it may be another text or not exist; pin includes by label in prompts you copy.

## The optional git copy

bobr holds no setting and no git credentials for a git copy. A project that wants one adds the workflow below to its own repository. On a schedule, every 15 minutes, and when run by hand, it pulls every prompt with a `read` key and commits the folder to a branch of its own, `bobr-prompts`, made on the first run. The branch takes no review, so the copy runs unattended.

The copy is a record of what bobr holds, not the way a prompt changes. An edit made in a file goes back with `bobr prompt push`, and a file older than bobr's newest version is a conflict. A project that wants the copy reviewed or merged elsewhere does that in its own repository; bobr never reads the branch.

Set two repository secrets: `BOBR_URL`, the server's URL, and `BOBR_KEY`, a key with the `read` role. The workflow pushes with its own `GITHUB_TOKEN`. Pin every action by its commit, as `actions/checkout` is here, and set `BOBR_VERSION` to the release you run.

```yaml
# .github/workflows/bobr-prompts.yml
name: bobr prompts copy

on:
  schedule:
    - cron: "*/15 * * * *"
  workflow_dispatch:

permissions:
  contents: write

concurrency:
  group: bobr-prompts-copy
  cancel-in-progress: false

jobs:
  copy:
    runs-on: ubuntu-latest
    timeout-minutes: 10
    env:
      BOBR_VERSION: 0.1.0 # the bobr release to install
      BRANCH: bobr-prompts
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0

      - name: Switch to the copy branch
        run: |
          if git ls-remote --exit-code --heads origin "$BRANCH" >/dev/null; then
            git switch "$BRANCH"
          else
            git switch --orphan "$BRANCH"
          fi

      - name: Install bobr
        run: |
          archive="bobr_${BOBR_VERSION}_linux_amd64.tar.gz"
          base="https://github.com/Ken-Technology/bobr/releases/download/v${BOBR_VERSION}"
          work=$(mktemp -d)
          curl -fsSL -o "$work/$archive" "$base/$archive"
          curl -fsSL -o "$work/checksums.txt" "$base/checksums.txt"
          (cd "$work" && sha256sum -c checksums.txt --ignore-missing)
          tar -xzf "$work/$archive" -C "$work" bobr
          sudo install "$work/bobr" /usr/local/bin/bobr

      - name: Pull the prompts
        env:
          BOBR_URL: ${{ secrets.BOBR_URL }}
          BOBR_KEY: ${{ secrets.BOBR_KEY }}
        run: |
          rm -rf prompts
          bobr prompt pull --dir prompts

      - name: Commit and push a change
        run: |
          git add -A prompts
          if [ -z "$(git status --porcelain -- prompts)" ]; then
            echo "The prompts have not changed."
            exit 0
          fi
          git config user.name "github-actions[bot]"
          git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
          git commit -m "Prompts from bobr"
          git push origin "HEAD:$BRANCH"
```

The pull goes into a fresh folder, so a prompt deleted in bobr leaves the copy on the next run. The `concurrency` group keeps two runs from pushing at once.

## Security

- Prompt text is configuration, and every `read` key can read it, as the copy's key does. Never put a secret in a prompt: send it as a variable value, or keep it out of the model's input.
- bobr holds no git credentials and no git client. The copy runs in the project's own workflow, with that workflow's token.
- Pull writes only inside its folder, and push reads only inside its folder.
- Every push writes through the same checks as any other prompt write: a delete of a prompt in use, a locked prompt or a protected label is refused the same way. A key with the grant `prompts:<entry>` may push the locked prompts that entry covers, and nothing else ([Locks](prompts-promotion.md#locks)).
