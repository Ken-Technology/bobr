---
test: demo
---

# The registry in git

Keep bobr's registry in a file in your repo, review changes to it in pull requests like code, and let CI apply it when it merges. `bobr export` writes the file and `bobr apply` writes it back, with a dry run that shows the diff first.

## You need

The demo stack of the [quickstart](../quickstart.md), and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Export the registry

`bobr export` prints the whole registry as YAML, one document per object, each with its `kind`, `name` and `spec`. The app's Settings > Export downloads the same file. Vendor keys are not in it: a vendor names its key by `key_ref`, so the file is safe to commit. In your repo you would write it to `registry.yaml`; here it goes to a temp folder, so the checkout stays clean:

```sh test
export REGISTRY="$(mktemp -d)/registry.yaml"
bobr export > "$REGISTRY"
grep -E '^(kind|name):' "$REGISTRY" | paste - -
```

```text output
kind: vendor	name: fake-a
kind: model	name: judge-1
kind: model	name: small-1
kind: model	name: small-2
kind: model	name: tiny-1
kind: group	name: support
kind: operation	name: support.triage
```

`bobr export` writes prompts too, as `prompt` and `prompt_labels` objects; the demo has none. Prompts are edited in the app and kept in bobr, so leave them out of the file you keep in git: delete the `kind: prompt` and `kind: prompt_labels` documents from `registry.yaml` before you commit it, and after each new export. Apply leaves alone the objects a file does not name, so the prompts in bobr stay as they are. A git copy of the prompt files is a separate, optional export a project can turn on, described in [Prompts](../prompts.md).

## 2. Apply it back: no change

Applying a file writes each object whose spec differs, one change per object, all in one transaction. When two or more objects change, their changes form one change set, so history shows the file as one entry ([Change sets](../concepts/roles-and-the-audit-trail.md#change-sets)). The file is what bobr has, so the dry run finds nothing to write:

```sh test
bobr apply "$REGISTRY" --dry-run --reason "check the export"
```

```text output
no changes
```

## 3. Change one object in a file

A file does not need to hold the whole registry. Apply leaves alone every object the file does not name, and deletes them only with `--prune`. `examples/demo/the-registry-in-git-high.yaml` holds one object, `support.triage` with thinking `high`:

```sh test
grep -v -e '^#' -e '^$' examples/demo/the-registry-in-git-high.yaml
```

```text output
kind: operation
name: support.triage
spec:
  group: support
  type: chat
  settings:
    model: small-1
    thinking: high
```

The dry run shows the diff, which is what a reviewer reads in the pull request:

```sh test
bobr apply examples/demo/the-registry-in-git-high.yaml --dry-run --reason "triage thinks harder"
```

```text output
would update operation support.triage to version <any>
  settings.thinking: "low" -> "high"
dry run: nothing was written
```

Then apply it for real:

```sh test
bobr apply examples/demo/the-registry-in-git-high.yaml --reason "triage thinks harder" --on-behalf-of OPS-5
```

```text output
updated operation support.triage to version <any> (change <any>)
  settings.thinking: "low" -> "high"
```

Once the registry lives in git, make changes there. An apply writes the file's version of each object it names, over a change made since in the app or the CLI, so run `bobr export` again to bring such a change into the file.

## 4. The same with the generic commands

Every kind of object has the same four commands. `get` reads one object:

```sh test
bobr get operation support.triage --json | jq -r .spec.settings.thinking
```

```text output
high
```

`list` lists the objects of one kind:

```sh test
bobr list operation
```

```text output
NAME<any>UPDATED_BY
support.triage<any>
```

`set` merges a JSON patch into an object. With `--dry-run` it shows what it would write and writes nothing:

```sh test
bobr set operation support.triage --patch '{"settings": {"max_tokens": 256}}' --reason "shorter answers" --dry-run
```

```text output
dry run: operation support.triage would be version <any>; nothing was written
```

`revert` undoes an object's newest change, here the apply of step 3:

```sh test
bobr revert operation support.triage --reason "back to thinking low"
bobr get operation support.triage --json | jq -r .spec.settings.thinking
```

```text output
operation support.triage is now version <any> (change <any>)
low
```

## 5. Apply from CI

This GitHub Actions workflow checks the file on every pull request that changes it, with a dry run that fails the check when the file would not apply, and applies it when it reaches `main`. A `change` key is enough while the file changes models, groups, operations and overrides; a change to a vendor, the project settings, `sensitive` or a capture setting needs an `admin` key.

The check and the apply use different keys. A dry run needs a `change` key too, so a pull request from a branch of your repo, which can edit the workflow, can use the check's key for real writes. The apply's key lives only in a GitHub environment, `registry` here, that you limit to `main` (Settings, Environments, Deployment branches), so a pull request never gets it. `BOBR_URL` and `BOBR_CHECK_KEY` are repository secrets, and the environment holds its own `BOBR_KEY`. Pin each action to a commit, as `actions/checkout` is here:

```yaml
name: registry
on:
  pull_request:
    paths: [registry.yaml]
  push:
    branches: [main]
    paths: [registry.yaml]
jobs:
  check:
    if: github.event_name == 'pull_request'
    runs-on: ubuntu-latest
    env:
      BOBR_URL: ${{ secrets.BOBR_URL }}
      BOBR_KEY: ${{ secrets.BOBR_CHECK_KEY }}
      GH_TOKEN: ${{ github.token }}
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
      - name: Install bobr
        run: |
          gh release download --repo Ken-Technology/bobr --pattern 'bobr_*_linux_amd64.tar.gz' --output bobr.tar.gz
          tar -xzf bobr.tar.gz bobr
          echo "$PWD" >> "$GITHUB_PATH"
      - name: Check
        run: bobr apply registry.yaml --dry-run --reason "CI: check $GITHUB_SHA"
  apply:
    if: github.event_name == 'push'
    runs-on: ubuntu-latest
    environment: registry
    env:
      BOBR_URL: ${{ secrets.BOBR_URL }}
      BOBR_KEY: ${{ secrets.BOBR_KEY }}
      GH_TOKEN: ${{ github.token }}
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
      - name: Install bobr
        run: |
          gh release download --repo Ken-Technology/bobr --pattern 'bobr_*_linux_amd64.tar.gz' --output bobr.tar.gz
          tar -xzf bobr.tar.gz bobr
          echo "$PWD" >> "$GITHUB_PATH"
      - name: Apply
        run: bobr apply registry.yaml --reason "deploy $GITHUB_SHA"
```

## Undo

Step 4 reverted the only change this page made. The operation is back on thinking `low`, and the exported file in the temp folder can go:

```sh test
rm -r "$(dirname "$REGISTRY")"
```

## See also

- [Switch a model safely](switch-a-model-safely.md): the same kind of change, made from the CLI.
- [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md): which key may apply what, and how each change is kept.
- [CLI reference](../reference/cli.md): every flag of `bobr export` and `bobr apply`.
