---
test: demo
---

# Models, vendors and routes

A vendor is an API bobr calls, and a model is one model identity that one or more vendors serve, with its price and its route: the vendors to try, in order. This page shows how bobr stores them and how the gateway walks a route when a vendor fails.

## Vendors

A vendor says how to reach one API:

- `adapter`: the wire format, `openai` for an OpenAI-compatible API or `anthropic` for Anthropic's;
- `base_url`: where to send requests;
- `key_header`: the header that carries the vendor key, when it is not the adapter's own (`Authorization: Bearer <key>` for `openai`, `x-api-key: <key>` for `anthropic`);
- `headers`: extra headers sent on every request. Any key with `read` can see them, so a vendor key never goes there;
- `key_ref`: the name of the secret that holds the vendor key.

```sh test
bobr get vendor fake-a
```

```text output
vendor fake-a, version <any>, updated by admin at <any>
{
  "adapter": "openai",
  "base_url": "<any>/v1",
  "key_ref": "fake-a"
}
```

The vendor names its key's secret, never the key. An admin stores the key, encrypted, from standard input so it stays out of shell history:

```sh
printf '%s' "$VENDOR_KEY" | bobr vendor key set fake-a --value - --note "new vendor key"
```

To replace a key, `bobr vendor key rotate` asks the vendor first: it lists the vendor's models with the new key, and when the vendor refuses it (401 or 403), nothing is stored. The key goes into the secret the vendor's `key_ref` names. The answer names any other vendor whose `key_ref` is the same secret, since it sends the new key too.

```sh
printf '%s' "$NEW_VENDOR_KEY" | bobr vendor key rotate fake-a --value - --note "rotate the vendor key"
```

`--no-check` stores the key without asking. bobr can only check a vendor it can list: an OpenAI or Anthropic API with the key in a header. Any other vendor's key is stored and answered `checked: false`.

bobr never shows a stored key again. Setting or rotating a key is a CLI command only: no MCP tool takes a key, so an agent cannot set or read one.

## Models

A model is one model identity across vendors. Its spec holds:

- `types`: the operation types it serves, such as `chat`;
- `capabilities`: what it can do, such as the thinking levels it accepts;
- `price`: USD per million tokens, for `input`, `output`, `cache_read` and `cache_write` (and a few more, in the [registry reference](../reference/registry.md));
- `route`: the vendors that serve it;
- `aliases`, optional: other names callers use for it ([below](#aliases)).

```sh test
bobr get model small-1
```

```text output
model small-1, version <any>, updated by admin at <any>
{
  "types": [
    "chat"
  ],
  "capabilities": {
    "thinking_levels": [
      "low",
      "high"
    ]
  },
  "price": {
    "input": 1,
    "output": 2
  },
  "route": [
    {
      "vendors": [
        {
          "vendor": "fake-a",
          "vendor_model": "small-1"
        }
      ]
    }
  ]
}
```

```sh test
bobr list model
```

```text output
NAME<any>
judge-1<any>
small-1<any>
small-2<any>
tiny-1<any>
```

### Aliases

Callers do not always name a model the way the registry does: one client sends `acme/Swift-3`, another `swift-3-0101`. A model's `aliases` list those other names (`bobr model add swift-3 --tier fake-a --alias acme/Swift-3 --alias swift-3-0101`), at most 64, each 1 to 248 bytes of printable ASCII with no space, `@` or comma, so an alias with any `@<level>` still fits the 256 bytes a request's `model` or `X-Bobr-Pick` takes. An alias matches in any case. It is never another model's or a family's name or another model's alias: a write that would make it one is refused 400 `invalid`.

A request's `model`, `X-Bobr-Pick`, the native body's `pick` and `bobr resolve` take a model's name or an alias, and the name may end in `@<level>`, one of `none`, `minimal`, `low`, `medium`, `high` or `max`, to set the call's thinking level: `"model": "ACME/swift-3@high"` runs `swift-3` thinking `high`. The suffix applies only when the request names no level of its own, and the registry's level still wins over both. Any other suffix after a name something holds is 400 `invalid`, as it is on any pick. In a request's `model`, an `@` after a name nothing holds, as in a dated id like `lab-model@20240620`, is part of the name: an operation that sets the model ignores it, and with no operation it is not registered. A model's or a family's name always means that object, and a name nothing holds is answered as before, `model <name> is not registered`. The ledger and the answer's `X-Bobr-Model` show the model, not the alias.

A stored pick (`PUT /admin/v1/picks`) takes an alias too and stores the model, with no `@<level>`. Registry objects name models, never aliases: a settings block's `model` and an operation's pick list are written with model names, so an exported registry reads the same whatever aliases say.

### Duplicate a model

`bobr model duplicate small-1 --to large-1` adds `large-1` with small-1's route, limits, prices, capabilities, types and family. Aliases are not copied, since an alias names one model. `--catalog acme/large-1` sets the new catalog identity. `--vendor-model fake-b=b-large-1` sets the new model's id at a vendor; an entry whose id was the old model's name gets the new name, with one warning that names those vendors (`fake-a is asked for large-1, the new name, in place of small-1: ...`), and any other keeps its id with a warning. The app's Duplicate dialog names those vendors before you press Duplicate. A duplicate never overwrites a model: an existing name is refused 409 `conflict`. The API route is `POST /admin/v1/models/{name}/duplicate`, and the MCP tool is `model_duplicate`.

### Replace a model everywhere

`bobr model replace small-1 --with large-1 --dry-run` lists every place small-1 is named: operation, variant, group and project default models, overrides, an operation's budget model, budget and rate limit lists, a budget's switch-to and exemptions, pick lists, families' current models and judges. It compares the two models and shows what changes at each place. The comparison reads each price the model's sync route bills (`prices`, with the lowest rates in `price_input` and `price_output`), the context window of the model's catalog identity when the model sets none, its thinking levels, and its sync route's vendors by tier (`tiers`). Without `--dry-run` it changes them all in one change set: written together or not at all, and each change names the set.

- A field that runs the model swaps to the new one. A budget, rate limit or pick list gains the new model and keeps the old one, so the calls it counted still count.
- Each setting that changes model gets the thinking level the new model maps its level to; `--thinking <place>=<level>` picks another. A vendor the new model is not routed to leaves that setting's vendor order. A setting where no vendor fits is a problem, and the replace is refused until you leave that place out. So is an operation left out that takes its model from a group or the project default this replace changes, when its own vendor order names a vendor the new model is not routed to: name it with `--only` too, so it keeps only the vendors that fit, or leave its default out. The dry run says why a replace would be refused instead of failing: its first line is the refusal, and the app's preview shows it above Apply.
- `--only <place>` changes only the places named, using the ids the dry run lists. An operation that takes its model from its group or the project default is listed too: name it with `--only` to give it the new model as its own.
- A family with `follow: latest` gets the new current model, but the catalog may move it again.
- When the new model does not exist, it is added as a copy of the first old one (see [Duplicate a model](#duplicate-a-model)), in the same change set. `--catalog` and `--vendor-model` set the copy's catalog identity and vendor ids.
- Below the admin role, a replace that changes a budget, a rate limit or the settings object is refused 403 `forbidden`, as apply refuses it: leave those places out with `--only`, or ask an admin.
- Each write expects the version the replace read, so a write made in between refuses the whole replace 409 `conflict`. Run it again to plan on the new version.
- A dry run answers a `digest` that names its writes. An apply that sends it back as `expect` writes only that plan: when a place was added, changed or removed since the preview, it is refused 409 `conflict` and writes nothing. The app sends it; an apply without `expect` writes the plan it makes then.

The API route is `POST /admin/v1/models/replace`, and the MCP tool is `model_replace`; a dry run is the preview.

## Routes

A route is a list of tiers, and each tier a list of vendors. Each route vendor names the `vendor` and its own id for the model, `vendor_model`, since two vendors rarely call one model by the same name. A route vendor can also carry its own `price` (which replaces the model's), `speed` ([fast mode](#fast-mode)), `limits` (concurrency, requests and tokens per minute), `timeout_ms` for one attempt, `first_token_ms` and `idle_ms`, which bound a streamed attempt ([below](#bound-a-slow-stream)), a `weight` that shares a tier's traffic, `on`, its own rule for each failure kind, `retry_ms`, how long its retries may wait in all ([below](#retry-a-vendor-through-a-short-outage)), and `no_temperature`, which drops the call's temperature at this entry (`true`) or keeps it (`false`) whatever the capabilities say. Unset, the entry's `capabilities.no_temperature` decides when the entry sets `capabilities`, else the model's. `max_tokens` and `reasoning` cap what a call asks for at the entry ([below](#cap-max-tokens-and-reasoning-per-entry)). `max_input_tokens` is the most input the entry's vendor takes: a call with more leaves the entry out ([below](#leave-out-a-vendor-that-cannot-take-the-input)). `rate_limit` names a [rate limit](../rate-limits.md) that counts each tenant's tries at the entry: a call whose minute there is full leaves the entry out ([below](#cap-a-tenants-requests-a-minute-at-one-entry)). `body` holds fields of the host's own that every request at the entry sends, such as a router's provider options ([below](#send-a-hosts-own-options-at-one-entry)).

A model on two vendors, with a second tier to fall back to, could look like this:

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  price: {input: 1, output: 2}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, weight: 3}
        - {vendor: fake-b, vendor_model: acme-small-1, weight: 1, timeout_ms: 20000}
    - vendors:
        - {vendor: fake-c, vendor_model: small-1-latest}
```

The gateway walks the route in order. Inside a tier it draws a vendor it has not tried yet, by weight. When an attempt fails, the failure kind decides what comes next, by the route vendor's `on` rule, else by bobr's defaults:

| Failure kind | Default |
| -- | -- |
| `rate_limit`, `server_error`, `timeout`, `empty_output`, `bad_output`, `billing`, `auth`, `context_length`, `unavailable`, `expired` (a vendor batch ended without answering), and the kinds bobr refuses before sending: `circuit_open`, `limited`, `budget`, `privacy` | try another vendor of the tier, then the next tier |
| `refused`, `bad_request`, `canceled` | stop: another vendor would answer the same |

An answer the vendor itself ends as failed is `bad_output` too, though it came with 200: Anthropic's stop reason `schema_enforcement_failed` (the answer broke the call's schema), or the finish reason `error` of an OpenAI-format gateway. None of its text or tool calls is served, and the attempt's row keeps the finish reason in its error message and the usage the vendor billed.

An `on` rule can also say `retry` (the same vendor again, honoring `Retry-After`, at most twice unless the entry sets `retry_ms`) or `next_tier`. Every attempt is its own row in the [ledger](the-ledger.md), and an answer that needed more than one carries `X-Bobr-Fell-Back: true`.

An operation can pick and order vendors of its model's route for itself: the `vendors` setting (`bobr op set support.triage --vendors fake-b,fake-a`) makes the route those vendors, in that order, one per tier, each with its route entry's own vendor model, price and rules. A name that is not in the model's route is refused when you write it.

### Cap max tokens and reasoning per entry

A route that tries a fast, cheap model first and stronger models after sends every entry the same request. The entries rarely want the same limits: the first may need a large `max_tokens` because it reasons at length, while the fallbacks cost more per token and should stop sooner, and one of them may do better at another thinking level. With one `max_tokens` for the whole call, a fallback inherits the first entry's large cap and can cost several times what you meant. A route entry's own `max_tokens` and `reasoning` fix that:

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  capabilities: {thinking_levels: [low, medium, high]}
  price: {input: 0.2, output: 0.8}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, max_tokens: 8000}
    - vendors:
        - {vendor: fake-b, vendor_model: large-1, max_tokens: 3000, reasoning: low, price: {input: 3, output: 15}}
    - vendors:
        - {vendor: fake-c, vendor_model: large-1, max_tokens: 2000, price: {input: 3, output: 15}}
```

A call that asks for `max_tokens: 6000` and `reasoning_effort: high` sends 6000 and `high` to `fake-a`; when that fails, 3000 and `low` to `fake-b`, then 2000 and `high` to `fake-c`. A call that sets no max tokens sends each entry's own: 8000, 3000, 2000.

- `max_tokens` is an upper bound for the entry, up to 1,000,000; 0 or absent means no bound. The entry sends the lower of the call's max tokens and its own, and its own when the call sets none. The call's max tokens are the operation's `max_tokens` setting when it has one, else the request's, as for any call. When the capabilities that apply at the entry (its own, else the model's) set a lower `max_output_tokens`, that is the entry's bound: a bound written for another model, which a catalog build or catch-up keeps, never asks the model for more than it writes.
- `reasoning` is the thinking level a call runs with at the entry, in place of the call's own, whether the request or the registry set it: `none`, `minimal`, `low`, `medium`, `high` or `max`. The entry's capabilities map it to a level the vendor takes, as they map any level. An entry without it keeps the call's level.
- A level whose thinking budget (the capabilities' `thinking_budgets`) is at or above the max tokens the entry sends steps down to the highest declared level whose budget fits, else to `none` when the capabilities declare it, else to no thinking control at all: a vendor that takes a budget, such as Claude, refuses one at or above max tokens, and that refusal would stop the route. This holds at every entry, whatever set the level and the max tokens.
- An eval candidate's, a playground column's or a climb's own `max_tokens` or thinking level wins over the entries' for that call: a person asked for it, so `model:small-1,thinking=high` runs `high` at every entry. A setting the candidate or column does not give keeps the entries'. The level still steps down when its budget does not fit, and the row's `thinking_sent` says so; a playground column's `request` shows the max tokens and level its last attempt sent.
- Each adapter writes both the way it writes the caller's own fields (`max_tokens` or the vendor's `max_tokens_field`, `reasoning_effort`, a thinking budget), so a vendor that takes no thinking control gets none, as before. Live calls, streams, native calls, flex calls, pools and vendor batch lines all follow these rules.
- Each attempt's row shows the level it ran with in `thinking_asked` and the level it sent, after the capabilities' map and any step down, in `thinking_sent`, and the call's capture holds the max tokens the answering entry was sent. A budget prices an attempt's worst case from the capped max tokens.
- A catalog upgrade or catch-up that builds a model from another keeps both on the new model's entries: they are your choices, not facts of the model. The new capabilities map the level, and their max output lowers the bound when it is smaller. A `reasoning` the new capabilities give a thinking budget at or above the entry's `max_tokens` is left out, as a write would refuse it.

Both shape chat requests only: chat calls, streams, native calls, flex, pools and vendor batch lines. A realtime session, an embedding, an evaluation through a chat vendor and the other types build their own requests and never read them, so a write that sets either on an entry of a model whose `types` include no `chat` is refused 400 `invalid`. On a model with `chat` and other types, they apply to its chat calls only.

A write with `max_tokens` outside 0 to 1,000,000 or an unknown `reasoning` level is refused 400 `invalid`, and so is an entry whose own `reasoning`, mapped by the capabilities that apply there, has a thinking budget at or above its own `max_tokens`: a call there could never send it.

### Leave out a vendor that cannot take the input

Some vendors refuse an input above a size far under the model's context window, often with a 413. bobr does not know that size, so every long call spends an attempt there and leaves a failed row before the next entry answers. A route entry's `max_input_tokens` says how much input its vendor takes, and a call whose input is over it leaves the entry out of its route:

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  price: {input: 0.2, output: 0.8}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, max_input_tokens: 2000}
    - vendors:
        - {vendor: fake-b, vendor_model: small-1}
```

A call whose input bobr estimates at 1,800 tokens goes to `fake-a` as before. One it estimates at 3,000 runs on the route without `fake-a`: `fake-b` answers it as the call's first attempt.

An evaluation model takes it too, on any entry: one that serves the type itself, through a [`wire`](../adapters/wire.md) or [`mapped`](../adapters/mapped.md) vendor, as well as a [`via: chat`](../adapters/types.md#bridges) one:

```yaml
kind: model
name: judge-1
spec:
  types: [evaluation]
  route:
    - vendors:
        - {vendor: judge-x, vendor_model: judge-1, max_input_tokens: 2400}
    - vendors:
        - {vendor: judge-w, vendor_model: judge-1}
```

- **The estimate.** bobr does not run the vendor's tokenizer. It counts the text the vendor reads by the kind of each character and the word it is in, weighing more what tokenizers split finely:
  - A word that holds a digit, such as an id, a hash or a date, is a whole token a character.
  - A word of ASCII letters is a quarter of a token a letter, half for each letter after its 10th, as in the long compound words of Dutch or German, half for a capital after its first letter, and two tokens for a capital right after a lower-case letter, as in a random id.
  - A word with an accented Latin letter is a whole token each accented letter and half each other letter. A Cyrillic word is half a token a letter, and a word in another alphabet (Greek, Arabic, Hebrew, an Indic script, Thai and the rest) 1.25 tokens a letter.
  - A Chinese, Japanese or Korean character is 1.25 tokens.
  - A run of punctuation is half a token a mark, and at least a whole token. Every word is at least a whole token, with the space before it.
  - White space is a quarter of a token, and the first line break of a run of white space a whole token. Any other character beyond ASCII, such as a symbol or an emoji, is half a token a byte.

  The count is rounded up. For a chat call that text is the system prompt, the text of every message part (tool results and thinking passed back included), each tool call's name and its arguments as written, each tool's name, description and schema, and the response format's schema. A block bobr does not model and passes on as it came counts as the JSON it is: on `/v1/messages` a `document` with a text source, a `search_result` or `redacted_thinking`. So does each request field bobr passes through to a vendor of the same format. JSON counts as the text it holds, whatever its layout: an escape such as `\u0026` as the one character it stands for, and the white space between values as nothing. Thinking text passed back from earlier turns counts too, though some vendors, such as Anthropic's API, drop it: a long agent conversation is over-counted, which only leaves an entry out sooner. It costs one pass over the text, with no tokenizer, and only when an entry of the route sets `max_input_tokens`.
- **Changed in this release.** The estimate was the text's bytes divided by 4. It now counts most inputs higher than that: English prose 1.1 to 1.3 times as much, JSON 1.2 to 1.8 times, text with accented letters, such as Polish, Turkish or Finnish, up to about 1.8 times, text in other scripts up to about 2.4 times, and ids, lists of short lines, runs of digits and base64 pasted as text 2.4 to 4 times. A limit set for the old estimate leaves an entry out sooner, and a route whose every entry sets one can now refuse with 400 `context_length` an input it used to send.
- **How close it is.** Measured against five tokenizers (OpenAI's cl100k and o200k, Llama 3, Qwen 2.5 and DeepSeek V3) on 66 generic samples, the estimate was at or above every one of their counts on every sample but Finnish text outside JSON. The figure is the estimate divided by the largest of the five counts:

  | Input | Estimate / largest count |
  |---|---|
  | English prose | 1.24 to 1.30, and 1.56 on company descriptions with long words |
  | JSON records, evaluation bodies, a schema, ids and UUIDs | 1.10 to 1.41 |
  | An evaluation body in Polish, Turkish, Vietnamese, Dutch, Romanian, German, French, Spanish, Greek, Russian, Chinese or Japanese | 1.13 to 1.36 |
  | An evaluation body or JSON records in Finnish | 1.02 and 1.04 |
  | Prose in Polish, Turkish, Vietnamese, Dutch, Romanian, German, French, Spanish, Russian, Chinese, Japanese, Korean, Greek, Hindi or Arabic | 1.04 to 1.50 |
  | An email with a signature, and CRM records as lines, in Dutch | 1.03 and 1.02 |
  | Finnish text: company prose, an email with a signature, CRM records as lines, a short email with names | 1.02, **0.98**, **0.92** and **0.85** |
  | Go source, a Markdown table, CSV | 1.10 to 1.27 |
  | ALL-CAPS prose, lists of short lines, random ids of letters, a list of URLs | 1.01 to 1.51 |

  Finnish stays under because its words of plain letters, short ones and names included, split into pieces of about three letters, and weighing every word that finely would over-count English prose by more than about 1.3 times. A letter after a word's 10th counts half a token, which brings the long compound words of Dutch and German over the count, but not Finnish's shorter words. English text full of long words, such as a contract or technical documentation, runs up to about twice the count. On text in other scripts the more modern tokenizers count far less than cl100k, so there the estimate runs up to 2 to 4 times theirs. A tokenizer with a small vocabulary, such as Mistral 7B v0.1's, counts up to about a tenth more than the estimate on JSON, up to about a fifth more on CSV and on prose in some languages, such as Vietnamese, and up to about a third more on short Finnish text.
- **Headroom.** Set `max_input_tokens` about a quarter below the largest input the vendor takes, in its own tokens, for chat and evaluations alike. That covers a vendor that counts a prompt template of its own, which bobr never sees, a tokenizer that counts more than the estimate, Finnish text, and inputs unlike the samples. Evaluation bodies need as much: a Finnish one measured just 1.02 times the largest count. bobr sends JSON without white space, and the estimate counts none between values; a vendor that lays the JSON out with indentation in its own prompt counts that too: about as much as the estimate on an English record or evaluation body, up to about a fifth more on records in other languages (0.88 of the count on the Finnish evaluation body), and about two fifths more on deeply nested JSON such as a schema. A quarter covers that on records and evaluation bodies; for a vendor that lays out large nested JSON again, such as long tool schemas, keep a third. An input the estimate still under-counts reaches the vendor, which refuses it as it did before, and the route moves on.
- **The last tier.** Leave the entries of the route's last tier without `max_input_tokens`. The estimate is above most vendors' count, so with a limit on every entry an input a vendor would take can find none left and be refused with 400 `context_length`; with an entry left open, it reaches that vendor, which serves it or refuses it as before.
- **Evaluations.** An evaluation is estimated at each entry by what that entry sends, since two entries can send different bodies: at a `via: chat` entry, the chat request the bridge builds (the `eval/v1` prompt with every item, question and the context, and the verdicts schema); at a `wire` entry, the whole request with the vendor model; at a `mapped` entry, the body its evaluation mapping builds, which may send only part of the request. A field only another vendor reads, such as an `extra` copy in that vendor's own shape, does not count against a mapped vendor whose mapping leaves it out. An image in an item counts nothing at a `via: chat` entry, as in a chat. At a `wire` or `mapped` entry the body holds the image as its URL: a base64 data URL counts its quotes alone, and an https URL counts as the text it is, such as 25 tokens for `"https://cdn.example.com/images/products/item-4821.jpg"`. Every row's note then gives each entry's own estimate; with a limit of 2400 on both entries above, for example: `left out for an input of about 2610 tokens: judge-x judge-1 (max_input_tokens 2400); about 2680 tokens: judge-w judge-1 (max_input_tokens 2400)`. Building a body sends nothing, and it happens only for an entry that sets the field, once a call for each vendor and vendor model. It runs before the rate limits and costs in proportion to the request: for one near the 32 MiB body limit, about half a second and a few hundred MB of memory to build a mapped vendor's body, and about a quarter of a second to count it when its text is in the alphabets most text uses (Latin, Greek, Cyrillic, kana, Chinese characters and Hangul), against about a millisecond or less for a request of a few KB. The slowest input to count is random bytes, about a second for 30 MB, and characters from the rest of Unicode take about 0.6 seconds. A chat request is counted once a call, at the same cost.
- **Media count nothing.** An image, a document bobr reads as a URL, an `input_audio`, `file`, `video_url`, `audio_url` or `input_video` part on `/v1/chat/completions`, a `document` with a base64 source on `/v1/messages`, and any other block or JSON string that holds a base64 data URL (`data:<media type>;base64,...`) add nothing, nor does the vendor's chat template. A vendor reads media as far fewer tokens than its base64 bytes: 10 seconds of 16 kHz WAV is about 107,000 tokens by its bytes, where a vendor counts it in the hundreds, and a 1 MiB PDF is about 350,000, where a vendor reads a page as a few thousand. Counted by their bytes, ordinary files would leave out every entry with a limit. So a call with large media can reach a vendor whose limit its media take it over, which refuses it as before. Base64 that is not a data URL, such as a file's bytes pasted into a message's text, is text and counts as text: about a token a character, a third over the tokenizers' count.
- **The route without it.** The call leaves the entry out before routing, as bobr leaves out a vendor that does not meet a privacy requirement: no attempt and no row. The rest of the route runs as it would without the entry, with its own rules, budgets, pools and errors, and a session pinned to the entry runs on the rest of the route and loses its pin: the entry that serves the call takes it, since a session's input only grows. A tier whose every entry was left out stays, empty, so the rows' tier numbers are the configured ones.
- **The record.** Every row of the call names the entries it left out, with the estimate and each limit, in `left_out`: `left out for an input of about 3000 tokens: fake-a small-1 (max_input_tokens 2000)`. Entries with different estimates, as an evaluation's can have, each come after their own. `bobr calls show` and the call panel in the web app show it. It is bobr's own text, so a [sensitive](capture-and-sensitive-calls.md#sensitive-operations) row keeps it. [`/metrics`](../observability.md#metrics) counts each left-out entry in `bobr_input_left_out_total`, by vendor and model.
- **No entry left.** When the input is over every entry's limit, the call answers 400 `context_length` with `x-should-retry: false` and sends nothing, as when a vendor refuses the input itself: a chat route in its own error format, an evaluation in bobr's admin format with kind `context_length`. It writes one refused row, with `left_out` and no cost, before the rate limits or any vendor. A response cache hit still answers a chat call: the lookup runs first.
- **Where it applies.** Live chat and evaluation calls. For chat: sync and streamed, native, flex, pools, and a batch job's rows on a live lane. A flex-first call whose input is over every flex entry goes on to sync, as when flex is busy. One whose input is over every sync entry answers the flex run's own error, with `X-Bobr-Lane: flex`, when flex was busy, since flex might take it later; when the flex lane refused the call before any vendor (a privacy requirement, a tenant key, a pick with no flex entry), it answers sync's 400 `context_length`. A batch row on a live lane is never sent to an entry its input is over, and goes back to the queue without that target when its call fails. A batch [warm call](../batch.md#prefix-order-and-warming) is checked by its prompt: when the prompt is over the chunk vendor's sync entries, it sends nothing and its `warmed` event says `context_length`. An evaluation is checked at every entry that sets the field, through whichever adapter serves it. An entry without `max_input_tokens` leaves out nothing.

A write takes 1 or more. It refuses 0 or a negative number with 400 `invalid`, so that 0 is never read as no limit: leave the field out for none. Only chat and evaluation calls read it, so a model whose `types` include neither, such as an embedding or OCR model, refuses it. Only live calls check it: a vendor batch line is never checked, and a vendor that refuses one sends the row back to the queue without that entry ([Batch jobs](../batch.md)), so a `lane: batch` entry refuses the field too. A catalog upgrade or catch-up keeps it on the new model's entries, with the entry's other choices: raise or remove it when the vendor takes more for the new model.

### Cap a tenant's requests a minute at one entry

A vendor account can come with a rate per customer: so many requests a minute for each of your tenants at that vendor, while the model's other entries have room. A [rate limit](../rate-limits.md) with `at: entry` counts the tries at the route entries that name it in their `rate_limit`, and a call whose bucket at an entry is full passes over that entry and goes on to the next entry at once:

```yaml
kind: rate_limit
name: per-tenant-at-a
spec: {split_by: [tenant], rpm: 600, at: entry, bucket_limits: {acme: 1200, staff: 0}}
---
kind: model
name: small-1
spec:
  types: [chat]
  price: {input: 0.2, output: 0.8}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, rate_limit: per-tenant-at-a}
    - vendors:
        - {vendor: fake-b, vendor_model: small-1}
```

Each tenant gets 600 tries a minute at `fake-a` (1,200 for `acme`, and every one for `staff`). A tenant whose bucket at `fake-a` is empty has its next call passed over `fake-a`: `fake-b` answers it as the call's first attempt, and the tenant's calls go back to `fake-a` as its bucket refills, a session pinned to `fake-a` included. Other tenants are not affected.

- **The limit.** `at: entry` keeps the rate limit's other fields: `split_by` picks the buckets (one per tenant, operation, group or model, or one for every call), `rpm` and `bucket_limits` set their rates, and `match`, `exclude` and `no_tenant` pick the calls it counts. Under `split_by: [tenant]`, a call with no tenant is not counted unless `no_tenant` is `count`, and a tenant whose `bucket_limits` value is `0` is not limited. A limit at entry never waits and always holds, so its `wait_ms` must be `0` and its `mode` `enforce`. It is never counted at the call-level step, before a vendor is picked, and a limit at `call` (the default) is never counted at an entry.
- **Shared buckets.** Every entry that names a limit counts in the same buckets, on every model: when two models have an entry at one vendor that names the limit, each tenant's minute there is shared by both. Give each entry a limit of its own for separate minutes.
- **Decided at the try.** The call takes one request from an entry's bucket only when it tries the entry, just before the request is sent: an entry the call never reaches, because an earlier one answered, keeps its minute. A try the vendor gets counts whatever the vendor answers, so a failed attempt counts, and so does each retry. A bucket with no request for the try refuses it: nothing is sent and nothing is taken, the call leaves the entry out there, with no attempt and no row, and the route goes on to the next entry at once, whatever the entry's own [`on`](#routes) rule for `limited` says: a full bucket is the call's, not the vendor's state, so it never stops the call, waits at the entry or skips the rest of its tier. So a bucket that was full when the call started still takes it if it has refilled by the time the route gets there, after a slow try at an earlier entry or a call-level wait. Two calls that see the last request of a bucket get one between them. A try bobr stops before sending, such as one the gate or a budget holds back, takes nothing. A try the bucket refuses is refused before a [budget](../budgets.md) admits it, so it holds no budget money, and it gives back the request the entry's `limits.rpm` took for it.
- **How tight it is.** Each bucket is a token bucket, as for every [rate limit](../rate-limits.md#what-a-call-sees): it holds up to `rpm` tries and refills at `rpm` a minute. A tenant that was quiet for a minute can send up to about twice `rpm` in the next one: at `rpm: 30` on one process, 30 at once and 29 more as the bucket refills, 59 in all. Each process keeps its buckets in memory and takes its share of each, as [rate limits do](../rate-limits.md#several-bobr-processes): with N live processes, each lets `rpm / N` tries a minute through and holds that many at once. The total holds when calls are spread evenly, but a tenant whose calls all reach one process, behind a sticky load balancer or from the batch executor, gets `rpm / N` there: 15 a minute at `rpm: 30` with two processes, 10 with three. So the limit keeps a tenant near its rate, not under a hard cap. Set it below a vendor's hard cap per customer, about half of it when a burst after a quiet spell must stay under: a vendor's own 429 with `Retry-After` opens that entry's circuit for every tenant.
- **Tenant keys.** An entry that runs on a tenant's own key ([Tenant keys](../tenancy.md#tenant-keys), in either key mode and whatever the operation's `tenant_keys` setting) is never counted: the limit keeps your account under a vendor's rate per customer, and the tenant's key has a rate of its own. With a `fallback` key, the operator's entries that serve the tenant after its key failed count as usual.
- **The route without it.** As for [`max_input_tokens`](#leave-out-a-vendor-that-cannot-take-the-input): no attempt and no row at the left-out entry, the rest of the route runs with its own rules, budgets, pools and errors, and a tier whose every entry was left out stays, empty. A [budget](../budgets.md) that held a later route back for the call runs it after a full bucket as after any failure that moves on. Unlike an entry `max_input_tokens` leaves out, a session pinned to the entry keeps its pin, since its bucket refills: the call is served elsewhere, the entry that serves it is not pinned, and the session's next call tries the pinned entry first again, which takes it once its bucket has room. A session whose first call passes over a full entry pins the entry that serves it, as any first call does. An entry `max_input_tokens` leaves out is never counted.
- **The record.** The rows the call writes after it left an entry out name it, with the limit, the bucket and its rate, in `left_out`: `left out for rate limit per-tenant-at-a, full for tenant=acme (rpm 1200): fake-a small-1`. Each row is written when its attempt ends, so a row written before the refusal does not name the entry: when fake-a failed and fake-b's bucket then refused the call's last try, fake-a's row, the call's only one, has no rate limit in `left_out`. The 429 row of a call that found every entry full names them all. Entries of another limit or bucket come after a semicolon; entries `max_input_tokens` left out come first, before one, and every row names them. It is bobr's own text, so a [sensitive](capture-and-sensitive-calls.md#sensitive-operations) row keeps it. [`/metrics`](../observability.md#metrics) counts every left-out entry, the ones no row names included, in `bobr_rate_limit_left_out_total`, by vendor, model and rate limit.
- **No entry left.** When every entry is full as the call starts, every entry `max_input_tokens` left in, or every try the call makes is refused by a full bucket with nothing sent, the call is refused as a full [rate limit](../rate-limits.md#what-a-call-sees) refuses one: 429 `rate_limited`, `Retry-After` until the first of the full buckets has room, `x-should-retry: true`, and `X-Bobr-Rate-Limit` with `action=refused` naming that bucket. A try a full bucket refused is never the answer over another attempt that failed or was refused: when the gate refused an earlier entry, for its `limits.rpm` say, the call answers that refusal, 503 `limited` with the gate's own `Retry-After`, as it would without the limit at entry. A chat route answers in its own error format, the Anthropic route with `error.type` `rate_limit_error`, and the native routes and evaluations with `kind` `limited`. The call writes one refused row, with `left_out` and no cost; at the start, it is refused before the call-level rate limits or any vendor. A response cache hit still answers a chat call: the lookup runs first.
- **Where it applies.** Live chat and evaluation calls, as for `max_input_tokens`: sync and streamed, `/v1/messages`, native, flex, and a batch job's rows on a live lane. A flex-first call whose every flex entry is full goes on to sync, and an answer sync serves carries no refused mark. When every sync entry is full too, it answers the sync run's 429, whose `X-Bobr-Rate-Limit` names the sync bucket; when the input is over every sync entry's `max_input_tokens`, it answers the flex run's 429, with its `Retry-After` and mark. A batch row on a live lane passes over a full entry like any call. When every entry is full, it goes back to the queue as after any refusal by bobr's own limits, with no target left out for it, since a full minute ends: its chunk's entry waits for the bucket that has room first, unless every full bucket was the row's tenant's. Then only that tenant's rows wait at the entry, with no call and so no refusal, and start one at a time as the bucket refills, while the chunk's other tenants' rows go on at once; the rows with no tenant under `no_tenant: count` share one bucket, and wait together. Like any row bobr's own limits refuse, a row fails after 100 such refusals ([Failover](../batch.md#failover)); a row that waits for its tenant's bucket spends none. A batch [warm call](../batch.md#prefix-order-and-warming) counts at the chunk vendor's sync entry like any call: when that bucket is full, the warm sends nothing and its `warmed` event says `limited`. An evaluation counts at every entry that names a limit, through whichever adapter serves it: `via: chat`, `wire` or `mapped`. Another type's call at the same entry, such as an embedding on a model that also serves chat, is not counted.
- **Not supported on pool tiers.** An entry of a [pool](../capacity.md) tier cannot name a rate limit at entry yet: a write or a registry file load refuses it with 400 `invalid`, `not supported on pool tiers`. A pool has its own queue and slot accounting for its members, and a full bucket at a member would leave the call waiting in that queue for a slot its try would refuse. The route's other tiers may name one, beside a pool tier.

A route entry's `rate_limit` must name a rate limit with `at: entry` that exists: a write that names a missing one, or one at `call`, answers 400 `invalid`, and so does a write that turns a limit an entry names back to `at: call`. Deleting a limit an entry names answers 409, still used. Only chat and evaluation calls count it, so a model whose `types` include neither refuses the field, and so does a `lane: batch` entry, since a vendor batch line is never counted. The rate limit's own checks hold: `rpm` and each `bucket_limits` value are whole numbers, `rpm` above 0 and each `bucket_limits` value 0 or more. A catalog build or catch-up keeps the field on the new model's entries. A model that names no limit at entry is stored and served exactly as before.

Per-tenant rates live in the rate limit's `bucket_limits`, not on the route entry, so an app sets them as it sets any rate limit's: with a key that holds the grant `rate-limits:<name>` and a merge patch of `bucket_limits` ([Setting limits from your app](../rate-limits.md#setting-limits-from-your-app)). Such a write changes the rate limit only, never the model, and every entry that names the limit picks it up.

### Send a host's own options at one entry

Some hosts take options of their own in the request body. A router that serves one model from many providers, for example, takes which providers to skip and the most to pay. A route entry's `body` holds such fields, and every request at the entry sends them as they are:

```yaml
kind: model
name: open-1
spec:
  types: [chat]
  route:
    - vendors:
        - vendor: router
          vendor_model: lab/open-1
          body:
            provider:
              ignore: [host-x, host-y]
              max_price: {prompt: 0.15, completion: 0.5}
```

- **A privacy claim.** When the call relies on a `request` [privacy claim](../tenancy.md#privacy-claims-on-vendors) of the entry or its vendor, the claim's body fields merge with the entry's: two objects key by key, recursively. A vendor `router` whose claim sends `provider: {data_collection: deny}` gets, on a call that needs it, `"provider": {"data_collection": "deny", "ignore": ["host-x", "host-y"], "max_price": {"completion": 0.5, "prompt": 0.15}}`, and on any other call the entry's `provider` alone. Any other value both set must be the same JSON, and an array is compared whole. A value they set differently refuses the attempt with kind `privacy` before anything is sent, and the route moves on: a claim never goes out changed.
- **Fields bobr writes.** A field the request already holds, such as `model`, `messages`, `max_tokens` or the thinking field, must have the same value in `body`; else the attempt is refused the same way, and its message names the field. A caller's own field of a name `body` sets, in an OpenAI-format request, is not sent.
- **Where it applies.** Every call type the entry serves, on a vendor of the `openai`, `anthropic` or `mapped` adapter, and on a tenant's own key at the entry too. A write that sets it on a vendor of another adapter, or on a `lane: batch` entry, whose vendor batch lines carry no such fields, answers 400 `invalid`. A model with no `body` sends exactly what it sent before.
- **Keeping a prompt on one provider.** `body` holds fixed values only. A session's prompt-cache key is bobr's to send: with the model's `capabilities.prompt_cache` on, a call with a session that is not sensitive sends it to an `openai` vendor as `prompt_cache_key`, which a router that keeps the calls of one key on one provider can read.

### Keep time for the last tier

`timeout_ms` bounds one attempt by a fixed time, but a caller with a fixed budget for the whole call (`X-Bobr-Deadline-Ms`) has a different amount of time left on every call. When the first vendor is cheap but sometimes slow, it can use the whole deadline, the call ends `timeout`, and the reliable vendor in the last tier never runs. A model's `reserve_ms` keeps part of each call's deadline for the route's last tier:

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  reserve_ms: 3000
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1}
    - vendors:
        - {vendor: fake-c, vendor_model: small-1-latest}
```

A call with `X-Bobr-Deadline-Ms: 10000` gives `fake-a` until 7 seconds after the call started. When it has not answered by then, the attempt ends as a `timeout`, the call moves on, and `fake-c` runs with the 3 seconds left. With a reserve:

- Every attempt on a tier before the last ends at the deadline less the reserve, or at its own `timeout_ms` when that comes first. The last tier runs with whatever time is left.
- An attempt that would start after the deadline less the reserve, such as a second vendor of the first tier, is skipped. Nothing goes to that vendor: its row has status `refused` and says so, and a `calls` budget does not count it.
- A cut or skipped attempt is a `timeout`, and the call moves on to the next vendor whatever the entry's `on` rule says. It never counts toward the vendor's circuit, since the caller's budget ended it, not the vendor. Its row's error message says the reserve cut it.
- A stream is cut only before its first content. Once a vendor has started streaming, the reserve no longer cuts it: only the call's own deadline does.
- A call with no deadline keeps no reserve, and neither does a batch job's row, whose deadline bobr sets itself. `X-Bobr-Reserve-Ms` sets the reserve for one call, over the model's `reserve_ms`, and `0` turns it off.

`reserve_ms` takes 0 to 600000 and needs a route of at least two tiers with `sync` entries, the only entries a live call walks: a model with one tier, or whose other tiers hold only `flex` or `batch` entries, refuses it when you write it. The reserve is for the last tier of the route the call walks, after the `vendors` setting and anything that drops entries from it. When a session's calls stick to an entry of the last tier, that entry goes first and the call keeps no reserve.

### Fast mode

Some vendors serve a model in a fast mode: the same model and the same answers, with more output tokens per second, at a higher rate. A route entry with `speed: fast` asks for it, and its own `price` is the fast rate that a call served fast there bills:

```yaml
kind: model
name: large-1
spec:
  types: [chat]
  price: {input: 4, output: 20}
  route:
    - vendors:
        - vendor: fake-b
          vendor_model: large-1
          speed: fast
          price: {input: 8, output: 40, cache_read: 0.4, cache_write: 10, source: manual,
                  source_url: https://example.com/fast-mode-pricing, as_of: 2026-12-01}
    - vendors:
        - {vendor: fake-c, vendor_model: large-1}
```

A call tries `fake-b` in fast mode at 8 and 40 per million tokens. When fast mode is out of capacity or fails, the route moves on to `fake-c` at the standard speed, billed at the model's 4 and 20.

- A call bills the fast rate only when the answer says it ran fast, streamed or not: Anthropic's `usage.speed`, or an AI-SDK gateway's `provider_metadata`, which the gateway puts inside the choice, in `choices[].message` or in `choices[].delta` of a stream's chunk. There bobr reads the gateway's `gateway.routing.speed` and the model maker's own `usage.speed`; when either says another speed, such as `standard`, the call bills standard. A host may serve a model with no fast tier at its standard speed and charge that, so an answer that does not say fast bills at the model's price, and its ledger row carries the fact `speed: standard`; one served fast carries `speed: fast`.
- A stream bills at the last speed it says, also one said after its usage. A fast stream that breaks before its usage chunk, where a gateway says the speed, is booked at the standard rate on bobr's estimate of its usage: it never said it ran fast.
- Only the route sets the speed, as only the route sets `service_tier`. A caller's own top-level `speed` is never sent, and of its `providerOptions` only the gateway's `caching`, `user` and `tags` are: a model maker's options (such as `anthropic.speed`) and the gateway's `speed`, `models` (a `-fast` slug runs fast mode), routing (`order`, `only`, `sort` and the rest) and `byok` never reach the host. A caller cannot run a call at a rate, on a model or on a provider the registry did not price.
- The entry needs its own `price`: the catalog and a listing give a model one standard price, so a fast entry without one would bill a fast call at the standard rate. Cache prices stack on the fast rate as on the standard one; give the vendor's fast-mode cache prices in the same `price`.
- A catalog build or catch-up copies a fast entry to the family's next model as a standard one, with no `speed` and no price of its own: whether the new model has a fast mode, and at what rate, the old entry does not say. Put the speed and its price back on the new model once you have checked them.
- A cost the vendor reports itself (a `cost_field` dialect) wins over either price, as on any entry, so the ledger then records what the vendor charged.
- A fast entry is on the `sync` lane: fast mode serves live calls, not a vendor's flex or batch APIs. A vendor is on a lane once in a model's route, so the standard fallback is another vendor, or another model by the operation's fallback.
- Only a vendor that can send it takes a fast entry. The `anthropic` adapter sends the Messages API's top-level `speed: "fast"`, with no beta header, and only to Anthropic's own API (`https://api.anthropic.com`); a model whose fast mode is still a preview needs the vendor's beta header in the vendor's `headers`. Vertex has no fast mode, and another host that speaks the Messages API, such as a gateway's, takes the speed in another form or not at all, so a fast entry on either is refused. The `openai` adapter sends fast mode only to a host whose [dialect](../adapters/dialects-and-presets.md#dialects) has a `speed`: an AI-SDK gateway takes `speed: provider_options`, on its Chat Completions API. A vendor that serves fast mode as its own model id, such as a `-fast` deployment, needs no `speed`: name that id in `vendor_model` and give the entry the fast price.
- bobr asks for fast or nothing: a host that would answer at the standard speed when its fast capacity runs out, while bobr bills the fast rate, is told not to (`allowFallbackFromFast: false` on a gateway). Anthropic's own API answers `rate_limit` rather than slow down. A vendor that answers a fast entry with a 4xx `bad_request`, as Anthropic does for a model with no fast mode, declines the speed: the attempt fails `unavailable` with the fact `declined: speed`, which never counts toward the vendor's circuit, and the route moves on. Either way the route's next tier is the fallback, at its own price. A declined speed is not the caller's error, so the call never answers it as theirs. When the call fails, it answers the standard tier's own error: `503` `circuit_open` or `limited`, with `Retry-After` and `x-should-retry: true`, when that tier could not be tried, and `400` only when the standard tier itself answered a `400`. A model with no other tier answers the fast vendor's 4xx as a vendor failure: `502` `server_error`, with `x-should-retry: false`.

A write that puts `speed` on an entry of a vendor that cannot send it is refused 400 `invalid`, and so is a vendor write that would leave such an entry behind:

```text
error: invalid: model large-1: vendor fake-a (adapter openai) cannot send speed fast; a host that has a fast mode says how it takes it in its dialect's speed
```

A `speed` other than `fast`, a fast entry with no `price` or off the `sync` lane, and a fast entry on a model whose `types` include no `chat` are refused 400 `invalid` too.

### Retry a vendor through a short outage

A `retry` rule tries the same vendor again at most twice, each wait at most 10 seconds: enough for a blip, not for a vendor that is down for a minute. When a route has no other vendor to move on to, or the others cost much more, an entry's `retry_ms` keeps retrying the same vendor until a time budget is used up:

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  route:
    - vendors:
        - vendor: fake-a
          vendor_model: small-1
          on: {server_error: retry, circuit_open: retry}
          retry_ms: 120000
```

- `retry_ms` is wall time from the entry's first try in the call: its tries and the waits between them count together, over the whole call. The first wait is 1 second and each next one doubles, up to 30 seconds, with a jitter of 20% either way so calls that failed together do not come back together.
- No retry starts with less than 5 seconds of the budget left: a try cut that short would often only be billed and cut off. The last wait is cut so that its try still has those 5 seconds, and when even a wait of nothing would leave less, the entry makes no more retries: the call moves on as `next_vendor` does, and when it fails, it answers its last error with `x-should-retry: false`, since the budget ran out. So a `retry_ms` of 5000 or less would make no retry, and a write refuses one.
- Each retry runs at most until the budget ends: its `timeout_ms` is cut to what is left, so a vendor that hangs cannot stretch the entry's retries past `retry_ms`. With `timeout_ms: 60000` and `retry_ms: 120000`, a vendor that never answers gets its first try for 60 seconds and a second one, after a wait of about 1 second, for the 59 or so seconds left: the call ends after 2 minutes. The entry's first try in the call is not cut, so an entry with a `timeout_ms` longer than `retry_ms` makes no retry after a try that ran it out.
- When bobr runs the route again in the same call, as a [pool](../capacity.md#pools) can, an entry tried before counts its next try as a retry: it is cut to what is left of the budget, and skipped, with the call moving on, when 5 seconds or less is left.
- 4 minutes also bound the retries of the whole call: no retry of any entry with `retry_ms` starts once 4 minutes have passed since the call's first try, and a retry's `timeout_ms` is cut to end by then. So a route of several entries with `retry_ms` retries for 4 minutes at most in all, which keeps a call with no `X-Bobr-Deadline-Ms` from retrying into the 300-second timeout that proxies in front of bobr commonly have: a proxy that answered 504 first would send no `x-should-retry: false`, and an SDK that retries a 504 would start every budget over. The bound covers retries, not the whole call: a later tier's first try still runs with its own `timeout_ms` after those 4 minutes, so give the entries of later tiers a `timeout_ms` that fits. Only `X-Bobr-Deadline-Ms` bounds the whole call.
- A `Retry-After` from the vendor, or from bobr's open circuit, wins when it is longer than the wait. One that would leave the retry's try less than 5 seconds of the budget makes no retry.
- Only the failure kinds the entry's `on` rules say `retry` for are retried. A vendor's 500, 502 or 503 and a refused connection are `server_error`; a 504 and a connection that timed out are `timeout`. After 5 failures in a row bobr opens the vendor's circuit for 30 seconds and refuses its calls before sending, so to wait out an outage, say `circuit_open: retry` too: each retry then waits until the circuit lets a try through. `bobr status` and `GET /admin/v1/status` (`breaker`) give these numbers as the server runs them. The app's route drawing says the same under each route. `bobr capacity list` and the model's Load now table say which circuits are open now, and for how long ([Capacity](../capacity.md#seeing-them)).
- A wait that would end at or after the call's deadline (`X-Bobr-Deadline-Ms`), or after the time `reserve_ms` keeps for the last tier, is not made. A stream that sent its first chunk is never retried. When no retry is left, the call moves on as `next_vendor` does. A call that fails after an entry's `retry_ms` ran out answers `x-should-retry: false`, whatever ended it, even `circuit_open` or `limited`: bobr already waited as long as the route allows, and a client that sent it again would wait the same. A budget runs out only when it stops a retry: an entry's first try refused at once, for a kind the entry does not retry, waited nothing, and the call's `circuit_open` or `limited` still says `true`.
- Every try is its own row in the [ledger](the-ledger.md).
- Live calls only: a vendor batch job's rows retry by their own rules. `retry_ms` takes 0, or 5001 to 240000 (4 minutes); 0 or absent keeps the two short retries. A write that sets another value on an entry, or sets it on an entry with no `retry` rule, is refused 400 `invalid`. A write that carries an entry's stored value unchanged is never refused for it, so a model stored with another value before these bounds still loads and takes every other write, the catalog's price updates included. A stored value above 240000 retries for 4 minutes at most, as above.

### Bound a slow stream

A streamed chat call shows the caller its first words as soon as a vendor sends them, so a vendor that is slow to start makes the caller wait, while one that starts on time is fine however long its answer runs. `timeout_ms` bounds a stream's wait up to its first content, but it also bounds every call that is not streamed, which gets nothing until the whole answer is done: a value short enough to catch a slow start would cut those calls off. Three route entry fields bound streamed attempts only: `first_token_ms` and `idle_ms` here, and `first_answer_ms` [further down](#wait-for-the-answer-not-the-reasoning):

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  price: {input: 1, output: 2}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, timeout_ms: 60000, first_token_ms: 3000, idle_ms: 15000}
    - vendors:
        - {vendor: fake-b, vendor_model: small-1}
```

A streamed call tries `fake-a` first. When `fake-a` sends no output within 3 seconds, no text and no reasoning, bobr cancels its request and runs `fake-b`, whose stream the caller gets as if it were the first: nothing of `fake-a` went out, so the caller only waited 3 seconds longer. Once `fake-a` sends output, a pause of more than 15 seconds between two chunks ends its attempt: before its first text, `fake-b` runs instead; after it, the stream ends with a `timeout` error event. A call that is not streamed runs `fake-a` with its 60-second `timeout_ms` alone.

- `first_token_ms` bounds the wait from the start of a streamed attempt, the request to the vendor included, to the vendor's first output: text, a tool call delta or reasoning. A model that streams its reasoning is working, so its first reasoning delta ends this wait as text would. A role chunk or a usage is not output. When the bound passes, bobr cancels the vendor's request, and the attempt fails with kind `timeout` and the message `bobr: no output within the route vendor's first_token_ms`. The entry's `on` rule for `timeout` decides what comes next, as for any timeout: by default the next vendor of the tier, then the next tier. With no vendor left, the call answers 504 `timeout`.
- A rule `on: {timeout: retry}` retries the same entry first: twice, or for as long as its `retry_ms` lasts. The time each cut try took counts toward `retry_ms`, as any try's time does, so with `first_token_ms: 3000` and `retry_ms: 10000` a vendor that never starts gets two tries, about 4 seconds apart, before the call moves on. A retry that `retry_ms` cuts to what is left of its budget can end before its `first_token_ms`: the cut `timeout_ms` is shorter.
- None of the three moves the point where the caller's stream begins: the vendor's first text or tool call delta, on every route, as without them. Reasoning ends the wait of `first_token_ms` but sends the caller nothing. Until then, an attempt that fails, ends with reasoning alone or runs out of time is an attempt like any other that failed before it answered, and the route's rules pick what runs next. After it, no other vendor runs.
- `idle_ms` bounds each gap between two chunks from the vendor's first output, reasoning included. A longer gap fails the attempt with kind `timeout`, and its row says `bobr: the stream sent nothing for 15s (the route vendor's idle_ms)`. Before the first text, nothing has gone to the caller, so that timeout goes through the entry's `on` rule for `timeout` as a `timeout_ms` cut does: by default the next vendor or tier runs, and a `retry` rule retries the entry. After the first text, the stream ends with a `timeout` error event. `idle_ms` never bounds the wait for the first output: that is `first_token_ms`. It can only lower the server's idle timeout, `BOBR_STREAM_IDLE_TIMEOUT`: a value above it changes nothing.
- Calls that are not streamed ignore all three: non-streamed calls, vendor batch lines and realtime sessions. Every streamed chat call follows them, in any inbound format.
- Until the first output, `first_token_ms` ends the attempt when it is the shortest bound. Until the first text, the shortest of `timeout_ms`, `first_answer_ms`, the caller's `X-Bobr-First-Token-Deadline-Ms` and the time `reserve_ms` keeps for the last tier ends it, reasoning or not, as on a route without these fields, so a model that thinks longer than `timeout_ms` before its first text is still cut. The row's message names the bound that ended the attempt. Each gap between two chunks is bounded by the shortest of the server's `BOBR_STREAM_IDLE_TIMEOUT` (60 seconds), the caller's `X-Bobr-Idle-Deadline-Ms` from the vendor's first chunk, and `idle_ms` from its first output.
- The cut attempt is a row like any failed attempt: status `error`, kind `timeout`, with its message, in the call's attempts, its trace and the `bobr_attempts_total` counts of `GET /metrics`. Reasoning satisfies `first_token_ms`, so a first-token cut only comes when the vendor sent no output before it: the row's usage is what the vendor reported, such as the input, with no estimate added. An attempt that fails after the vendor's first output counts what the vendor streamed, whether its text had begun or not: the vendor billed the reasoning it streamed, but an OpenAI-format vendor reports usage only in its last chunk. As for any broken stream, bobr then counts the request's text and what was streamed, reasoning included, 4 bytes to a token, and adds to the input only the part of the request the vendor's input and cache counts do not cover, so a cached prompt is not billed twice. The row's cost source is `estimate`, and the call's budgets are charged that cost. A `timeout_ms`, `idle_ms` or `first_answer_ms` cut after reasoning is such an attempt. One whose stream ended with reasoning alone keeps the usage the vendor sent in its last chunk.
- A first-token timeout where the vendor sent no output counts toward the vendor's circuit once the attempt ran for its `first_token_ms`, as any timeout that ran for its entry's `timeout_ms` does. A vendor that takes requests and never streams fails every streamed call that way, so after the run of failures that opens a circuit, later calls skip it and go straight to the next vendor until the circuit's cool-down ends. A first-answer timeout never counts at its own bound: a model may reason without streaming its reasoning, so a vendor that sends nothing within `first_answer_ms` may be up and thinking. One where the vendor sent no output counts as a plain timeout does, once the attempt ran for 5 seconds, or for the entry's `timeout_ms` when that is shorter. One where the vendor streamed reasoning never counts: that vendor is up and working, only slower to answer than the route allows. So a `first_answer_ms` under 5 seconds moves calls on without opening a circuit that would skip the vendor for every call, streamed or not. The other side of that: an entry with only `first_answer_ms` under 5 seconds never trips the circuit on a vendor that accepts requests and stays silent, for as long as its traffic is all streamed; each streamed call waits out the bound and moves on. And a `first_answer_ms` of 5 seconds or more, on a model that reasons without streaming its reasoning, counts each hard prompt it cuts, so a run of them can open the circuit, and calls that are not streamed then skip the vendor until the cool-down ends. No first-answer cut lowers a [pool's learned limit](../capacity.md#learned-limits-and-where-they-come-from). To skip a vendor that sends nothing at all, set a lower `first_token_ms` too, on a model that streams its reasoning: on one that reasons without streaming it, `first_token_ms` cuts every prompt it thinks about past that bound, and counts it. Any other timeout, an `idle_ms` cut included, counts as it does on a route without these fields.
- A write refuses a value above 3600000 (one hour), a `first_token_ms` or `first_answer_ms` at or above the entry's `timeout_ms` when both are set, since `timeout_ms` would end the wait first, and a `first_token_ms` at or above the entry's `first_answer_ms`, since the first text or tool call comes no sooner than the first output, so `first_answer_ms` would end the wait first. A negative value is invalid. The others are write checks only, so a model stored out of them still loads and serves, and the shorter bound ends the wait: one whose `timeout_ms` was later lowered under its `first_token_ms` waits for `timeout_ms`. A write that carries such a pair of an entry's stored values unchanged is never refused for it, so that model still takes every other write, the catalog's price updates included. All three are exported and applied like every other entry field, a catalog build or catch-up keeps them on the new model's entries, and the app's route view shows them next to the entry's timeout.

#### Wait for the answer, not the reasoning

`first_token_ms` ends its wait at the first reasoning delta, since a model that streams its reasoning is working. A caller that never shows its user the reasoning needs another bound: to that user, a model that thinks for 20 seconds before its first word is as slow as one that sends nothing. `first_answer_ms` bounds the wait for the answer itself, the first text or tool call delta, and reasoning does not end it. Here the first tier of `fast-1` runs `think-1` at `fake-a`, a reasoning model that must start its answer within 3 seconds, and the second tier `small-1` at `fake-b`, a cheaper model that does not reason. On the demo, `fake-b` is the fake vendor under a second name:

```sh test
bobr vendor add fake-b --adapter openai --base-url "$BOBR_FAKE_URL/v1" --note "docs: a second vendor"
printf '%s' sk-demo | bobr vendor key set fake-b --value - --note "docs: fake-b key"
```

```text output
vendor fake-b is now version <any> (change <any>)
key stored
```

```sh test
f=$(mktemp)
cat > "$f" <<'EOF'
kind: model
name: fast-1
spec:
  types: [chat]
  price: {input: 1, output: 2}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: think-1, first_answer_ms: 3000}
    - vendors:
        - {vendor: fake-b, vendor_model: small-1}
EOF
bobr apply "$f" --note "docs: start the answer within 3 seconds"
rm "$f"
bobr get model fast-1 --json | jq -c '.spec.route[].vendors[]'
```

```text output
created model fast-1 (change <any>)
  price.input: (none) -> 1
  price.output: (none) -> 2
  route[0].vendors[0].first_answer_ms: (none) -> 3000
  route[0].vendors[0].vendor: (none) -> "fake-a"
  route[0].vendors[0].vendor_model: (none) -> "think-1"
  route[1].vendors[0].vendor: (none) -> "fake-b"
  route[1].vendors[0].vendor_model: (none) -> "small-1"
  types[0]: (none) -> "chat"
{"vendor":"fake-a","vendor_model":"think-1","first_answer_ms":3000}
{"vendor":"fake-b","vendor_model":"small-1"}
```

A streamed call to `fast-1` tries `think-1` at `fake-a` first. When it has not started its answer within 3 seconds, thinking or silent, bobr cancels its request and runs `small-1` at `fake-b`, whose stream the caller gets as if it were the first. When it starts within 3 seconds, it keeps the call, however long the answer then runs. A call that is not streamed runs `think-1` as long as it takes.

- `first_answer_ms` bounds the wait from the start of a streamed attempt, the request to the vendor included, to its first text or tool call delta: the point where the caller's stream begins, after which no other vendor runs. Reasoning, a role chunk or a usage does not end it. When it passes, bobr cancels the vendor's request, and the attempt fails with kind `timeout` and the message `bobr: no answer within the route vendor's first_answer_ms`. From there it is like a `first_token_ms` cut: the entry's `on` rule for `timeout` decides what comes next, a `retry` rule retries the entry, the time each cut try took counts toward `retry_ms`, and with no vendor left the call answers 504 `timeout`.
- It works next to the other two: `first_token_ms`, set lower, still ends the attempt of a vendor that sends nothing at all sooner, and `idle_ms` one whose reasoning stalls. On a stream, `timeout_ms` bounds the same wait as `first_answer_ms`, but it bounds calls that are not streamed too; `first_answer_ms` leaves those alone.

## Prices

The gateway prices every call from the model's price, or the route vendor's when it has one, at the version of the model the call ran on. A route vendor's price replaces the model's whole, so a model can have no price of its own and still bill every call at its vendors' prices. The web app's model page shows the price each route vendor bills, and a model with no price of its own takes its first route vendor's price on its Price card and the range of its route's prices in the models list. The models list also shows the route's prices for a model whose every route vendor has a price of its own, since no call bills the model's. A price marked [`included`](../adapters/types.md#units-and-prices), which your plan or allowance pays, reads Included in the models list, on the Price card and on each route vendor's row; a route that mixes included and billed vendors lists the billed prices, with "Included at some vendors" under them in the models list. A price changes only through a registry write, so each change is audited and revertible like any other. `bobr price show` reads the current price and every route vendor's own:

```sh test
bobr price show small-1
```

```text output
model small-1, version <any>
price: input 1, output 2
```

`bobr price set small-1 --input 1.5 --note "new list price"` writes a new one, and `bobr price history small-1` lists the versions of the model whose price changed, newest first, with who changed it and why:

```sh test
bobr price set small-1 --input 1.5 --source-url https://example.com/prices --as-of 2026-11-01 --note "docs: a new list price"
bobr price history small-1
```

```text output
model small-1 is now version <any> (change <any>)
version <any>  admin  docs: a new list price
  price: input 1.5, output 2; as of 2026-11-01; source https://example.com/prices
version <any>  admin  demo setup
  price: input 1, output 2
```

## Next

- [How a call is resolved](how-a-call-is-resolved.md): how an operation's settings pick the model and its vendors.
- [Fall back across vendors](../recipes/fall-back-across-vendors.md): a route with a second vendor, step by step.
