---
test: demo
---

# Sensitive operations

Mark an operation sensitive when its texts must never be stored: bobr then keeps no copy of its requests and answers, whatever else is set. This page turns capture on for an operation, sees a call's text kept, then marks the operation sensitive and sees that nothing is kept.

## You need

The demo stack of the [quickstart](../quickstart.md), and curl and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://localhost:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://localhost:9901
```

## 1. Turn capture on

Capture keeps each call's request and answer text, 30 days by default, so a person can read a call later. It is on unless a level of the config turns it off; setting it on the operation makes it explicit, so a group or project default does not change it. Keep the change's id, to undo the page in one step at the end:

```sh test
first=$(bobr set operation support.triage --patch '{"settings": {"capture": true}}' --reason "keep triage texts for review" --json | jq -r .change.id)
bobr op show support.triage --json | jq -c .spec.settings
```

```text output
{"model":"small-1","thinking":"low","capture":true}
```

## 2. Make a call and read its row

The call's id comes back in the `X-Bobr-Call-Id` header (`%header{}` needs curl 7.84 or later). `bobr calls show` lists the call's rows, one per try, and `has_capture` says whether bobr holds the call's text. bobr writes the row and stores the text a moment after the answer, so this waits for both:

```sh test
call=$(curl -sS -o /dev/null -w '%header{x-bobr-call-id}' "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"model": "small-1", "messages": [{"role": "user", "content": "I was charged twice this month."}]}')
for i in $(seq 20); do
  row=$(bobr calls show "$call" --json 2>/dev/null) && echo "$row" | jq -e '.attempts[0].has_capture' >/dev/null && break
  sleep 0.5
done
echo "$row" | jq -r '.attempts[0] | "sensitive=\(.sensitive // false) has_capture=\(.has_capture // false)"'
```

```text output
sensitive=false has_capture=true
```

A field that is false is left out of the JSON, so `// false` fills it in. The text itself stays in bobr: this page never prints it.

## 3. Mark the operation sensitive

Say the tickets now hold card numbers, so their text must never be stored. One flag says so:

```sh test
bobr op set support.triage --sensitive --reason "triage tickets hold card numbers" --on-behalf-of OPS-4
```

```text output
operation support.triage is now version <any> (change <any>)
```

Sensitive wins over every other setting. For a sensitive operation bobr keeps no capture, stores no answer in its response cache, and puts no text in its logs or trace spans, even where capture is on, as it is here. The call still leaves its row, with its tokens and cost and no error text from the vendor.

## 4. Make a call and read its row

The same call as in step 2, after the switch. A capture would land a moment after the row, so once the row exists this waits one second more and reads the row again:

```sh test
call=$(curl -sS -o /dev/null -w '%header{x-bobr-call-id}' "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"model": "small-1", "messages": [{"role": "user", "content": "I was charged twice this month."}]}')
for i in $(seq 20); do
  bobr calls show "$call" --json >/dev/null 2>&1 && break
  sleep 0.5
done
sleep 1
bobr calls show "$call" --json | jq -r '.attempts[0] | "sensitive=\(.sensitive // false) has_capture=\(.has_capture // false)"'
```

```text output
sensitive=true has_capture=false
```

## 5. There is no text to read

Asking for the call's capture answers `not_found`, and the CLI exits 5, its code for a 4xx answer:

```sh test exit=5
bobr calls capture "$call" --json
```

```text output
{
  "error": {
    "code": "not_found",
    "message": "no capture for this call"
  }
}
```

## Who may do this

Only an `admin` key may mark an operation sensitive or not, or change a capture setting at any level. A `change` key that tries gets `forbidden`, so an agent or a script with a `change` key cannot turn capture back on for a sensitive operation.

There is one written exception to "never stored": a vendor batch job of a sensitive operation. bobr has to hold its rows until the vendor answers, so it stores them sealed, and deletes each row's text at the first read of its results.

## Undo

`bobr audit revert` writes an object back as it was before one change. Reverting the first change of this page puts the operation back as the demo had it, without capture and without `sensitive`:

```sh test
bobr audit revert "$first" --reason "done with the sensitive recipe"
bobr op show support.triage --json | jq -c .spec
```

```text output
operation support.triage is now version <any> (change <any>)
{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low"}}
```

`bobr op revert` undoes only the newest change, and run twice it undoes its own revert, so it does not undo both changes here.

## See also

- [Capture, sensitive and zero-retention calls](../concepts/capture-and-sensitive-calls.md): what bobr keeps, for how long, and who may read it.
- [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md): what each role may change.
- [Give an agent access](give-an-agent-access.md): a `change` key, and what it cannot touch.
