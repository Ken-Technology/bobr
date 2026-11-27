---
test: none
---

# Prompts from a Langfuse SDK

bobr answers the two read routes of Langfuse's public prompt API in Langfuse's own JSON shape. An app that reads its prompts with a Langfuse SDK (Python or JS), or with its own Langfuse client, moves to bobr by changing the host and the key. The prompts themselves live in bobr, as described in [Prompts](prompts.md).

## The two routes

| Route | Query | Answer |
| -- | -- | -- |
| `GET /api/public/v2/prompts/{name}` | `label` or `version` (not both), `resolve` | one prompt version: `name`, `version`, `type`, `prompt`, `config`, `labels`, `tags`, `commitMessage` |
| `GET /api/public/v2/prompts` | `name`, `label`, `tag`, `page`, `limit` | one page: `data` and `meta` (`page`, `limit`, `totalItems`, `totalPages`) |

In the path, the `/` of a prompt name is written `%2F`, as both SDKs write it: `/api/public/v2/prompts/support%2Freply-system`.

For a text prompt, `prompt` is the template as a string. For a chat prompt, it is a list: each message is `{"type": "chatmessage", "role", "content"}` and each placeholder `{"type": "placeholder", "name"}`.

The single-prompt route sends an `ETag` header. A request with `If-None-Match` set to it answers 304 with no body while nothing in the answer has changed: the `ETag` covers the version, its labels, `config`, `tags` and `commitMessage` as well as the text.

Each entry of the list holds `name`, `type`, `versions` (every version number, oldest first), `labels`, `tags`, `lastUpdatedAt` (when the newest version was written) and `lastConfig` (the newest version's config). The list is sorted by name. `name` keeps prompts with that exact name, `label` the prompts that have that label, and `tag` the prompts whose newest version has that tag. `page` starts at 1, and `limit` is 1 to 100, 50 by default. Other query fields are ignored.

A fetch reads bobr's registry and nothing else: it makes no model call and writes no ledger row.

## Switch an app

Point the SDK at bobr:

- the host is your bobr URL;
- the public key can be anything: bobr ignores it;
- the secret key is a bobr API key with the `call` role (or higher);
- Tracing works too: the OpenTelemetry-based Langfuse SDKs send their traces, scores and media to bobr with the same host and keys (see `docs/traces.md`).

With the Python SDK:

```python
from langfuse import Langfuse

lf = Langfuse(
    host="https://bobr.example.com",
    public_key="anything",
    secret_key="bobr_...",  # a bobr key with the call role
    tracing_enabled=False,
)
p = lf.get_prompt("support/reply-system")  # the production version
print(p.version, p.compile(customer_name="Ana", product="Widget"))
```

The same settings as environment variables:

```sh
export LANGFUSE_HOST="https://bobr.example.com"
export LANGFUSE_PUBLIC_KEY=anything
export LANGFUSE_SECRET_KEY="bobr_..."
export LANGFUSE_TRACING_ENABLED=false
```

With the JS SDK:

```ts
import { LangfuseClient } from "@langfuse/client";

const lf = new LangfuseClient({ baseUrl: "https://bobr.example.com", publicKey: "anything", secretKey: "bobr_..." });
const p = await lf.prompt.get("support/reply-system", { label: "staging" });
```

With your own client, send the key as the Basic auth password:

```sh
curl -u "anything:$BOBR_CALL_KEY" "https://bobr.example.com/api/public/v2/prompts/support%2Freply-system?version=2"
```

An `Authorization: Bearer <key>` header works on these routes too.

## Labels and versions

With no `label` and no `version`, the route answers the version the `production` label names, as Langfuse does. `latest` always names the newest version: bobr never stores it, and it is in the `labels` of the newest version.

Version numbers are bobr's: 1, 2, 3 and so on, one per write of new content. A delete also uses a number, so the list can skip one. A prompt brought over from Langfuse by bobr's import starts again at v1 in bobr, so a number an app pinned in Langfuse can name other content in bobr. Pin by label, or check the numbers after the import.

`commitMessage` is the reason of the change that wrote the version (its `X-Bobr-Reason`).

## Includes and resolve=false

By default the answer is expanded: every include (`{{> name}}`, `{{> name@label}}`, `{{> name@vN}}`) is replaced by the prompt it names, as the gateway uses it.

With `resolve=false`, the template comes back as stored, and each include is written as Langfuse's dependency tag:

| Include | Tag |
| -- | -- |
| `{{> support/tone}}` | `@@@langfusePrompt:name=support/tone\|label=production@@@` |
| `{{> support/tone@staging}}` | `@@@langfusePrompt:name=support/tone\|label=staging@@@` |
| `{{> support/tone@v2}}` | `@@@langfusePrompt:name=support/tone\|version=2@@@` |

The two forms have different `ETag`s.

## config and tags

`config` is the version's `config`, served as it was stored, and `{}` when it has none. bobr's gateway never reads it: the operation picks the model and the vendor. `tags` are the version's tags, `[]` when none.

## Compile and render

The Python SDK's `compile` replaces each `{{ name }}` it has a value for. For a template of plain variables with every value given, it gives the same text as bobr's own render of that version with the same values.

The JS SDK compiles with Mustache, which reads more syntax (sections, triple braces) and may escape HTML in the values. Where that can matter, render with bobr: its SDK, or the CLI's prompt render command.

bobr's render also fills a missing optional variable with its default and refuses a missing required one, which the Langfuse SDKs do not check.

## What is not offered

- Writes: creating a prompt, a new version or a label move through Langfuse's API. Change prompts in bobr, where every change is audited and can be reverted.
- Tracing, ingestion, and Langfuse's project and health routes are not part of this prompt API.

A path under `/api/public/` that bobr does not serve answers a JSON 404.

## Auth and errors

Basic auth works only on the Langfuse-compatible routes. Every other bobr route takes `Authorization: Bearer <key>` and refuses a Basic header as a missing key.

Errors on these routes use Langfuse's shape, `{"message": "...", "error": "<name>"}`:

| Status | `error` |
| -- | -- |
| 400 | `InvalidRequestError` |
| 401 | `UnauthorizedError` |
| 403 | `ForbiddenError` |
| 404 | `LangfuseNotFoundError` |
| 409 | `LangfuseConflictError` |
| 503 | `ServiceUnavailableError` |
| any other 5xx | `InternalServerError` |

Prompt text is configuration, not a secret: any key with the `call` role or higher can read it through these routes, and any `read` key in the rest of bobr. Keep secrets out of prompts.
