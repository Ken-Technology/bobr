---
test: demo
fakevendor: ["-cache", "auto"]
---
# A page

Every command and header here exists. Run `bobr status`, `bobr op show <op> --json`, or `bobr <command> --help`.
Send `X-Bobr-Operation` and read [the other page](guide/other.md), [one not written yet](later.md),
[a section](#a-page), [a site](https://example.com/x.md) and [the skill](../skills/bobr-demo/SKILL.md).

```sh test
bobr whoami --json
bobr op set support.triage --model small-2 --thinking low \
  --reason "cheaper" --on-behalf-of QX-1 --dry-run --json
change=$(bobr op set support.triage --model small-2 --reason x --json | jq -r .change.id)
bobr audit revert "$change" --reason "back" --dry-run
BOBR_KEY=x bin/bobr calls list --op support.triage --limit=20 --json > /tmp/calls.json 2>&1
./bin/bobr price set small-2 --vendor fake-a --force
bobr init --project demo --force
bobr get group billing --json && bobr --help
```

```text output
<any>
```

```sh test exit=1 setup
bobr help vendor add
curl -H 'X-Bobr-Reason: why' -H "x-bobr-on-behalf-of: me" "$BOBR_URL/admin/v1/me"
```

```console
$ bobr status
bobr nope is output here, not a command
```

```python test
import bobr  # bobr nope is python, not shell
```

```yaml
bobr: not a command line
```

`X-Bobr-*` is no header name, and `[a link in code](nowhere.md)` is no link.
