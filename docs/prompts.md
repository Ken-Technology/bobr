---
test: none
---

# Prompts

Prompts live in bobr and change in bobr: in the app, with `bobr set prompt`, or through an agent on the MCP server. A change takes effect on the next call, with no pull request and no deploy. Every change writes an audit row and can be reverted. A git copy of the prompt files is an optional export, described in [Prompts in git](prompts-git.md); bobr never reads prompts back from it.

## What a prompt is

A prompt is two registry objects with the same name:

- A `prompt` object. Each write is a new version: 1, 2, 3 and so on. A version is never changed once written.
- A `prompt_labels` object, which says which version each label names: `{"labels": {"production": 3, "staging": 4}}`.

`production` is the label an empty label means. `latest` is not stored: it always names the newest version. A label is 1 to 64 characters of `a-z`, `0-9`, `_` and `-`, and is never `latest` or `v` followed by digits.

A prompt's name is one or more segments joined by `/`, such as `support/reply-system`, at most 256 bytes. Each segment starts with `a-z` or `0-9` and holds `a-z`, `0-9`, `.`, `_` and `-`. In a URL the `/` is written `%2F`:

```sh
curl -X PUT "$BOBR_URL/admin/v1/objects/prompt/support%2Freply-system" \
  -H "Authorization: Bearer $BOBR_KEY" -H "X-Bobr-Reason: first version" \
  -d '{"spec":{"type":"text","text":"You answer for {{product}}. The customer is {{customer_name}}.\n"}}'
```

A prompt is `text` (one template, sent as the system text) or `chat` (a list of messages).

A version may declare its variables:

```json
{"type": "text", "text": "Plan {{plan}} for {{customer_name}}.",
 "variables": [{"name": "customer_name"}, {"name": "plan", "required": false, "default": "free"}]}
```

With no list, every variable the template uses is required. A required variable takes no default.

## The template language

1. A template is read once, left to right. `{{ name }}` is a variable: one or more of `A-Z`, `a-z`, `0-9` and `_`, with optional spaces inside the braces.
2. Anything else is plain text, an unclosed `{{` included. There is no logic and no escape syntax.
3. A variable takes the caller's value, else its default. A missing required variable refuses the call, and the refusal names every missing one. A missing optional variable with no default is empty.
4. A value is inserted as it is and never read again. A customer named `{{product}}` stays `{{product}}` in the text the model sees.
5. Values are strings. A number or a boolean is written as JSON writes it: `3`, `1.5`, `true`, `1e+21`, `1e-7`, and `-0` as `0`. An object, an array or null is refused.
6. Templates are stored with `\n` line endings, and byte for byte otherwise. A `\r\n` in a write becomes `\n`.

So with `customer_name` set to `{{product}}` and `product` set to `Widget`:

```text
You answer for {{product}}. The customer is {{customer_name}}.
```

becomes:

```text
You answer for Widget. The customer is {{product}}.
```

## Binding a prompt to an operation

A settings block binds a prompt with `prompt`: by label, or pinned to one version.

```json
{"prompt": {"name": "support/reply-system", "label": "production"}}
{"prompt": {"name": "support/reply-system", "version": 3}}
```

A binding by label follows the label: move `production` to version 4 and the next call sends version 4. A pinned version stays put. A binding may sit at every level of the settings: the project defaults, a group, an operation, a variant or an override. The narrowest wins, as with every other setting.

```sh
curl -X PATCH "$BOBR_URL/admin/v1/objects/operation/support.reply" \
  -H "Authorization: Bearer $BOBR_KEY" -H "X-Bobr-Reason: use the reply prompt" \
  -d '{"patch":{"settings":{"prompt":{"name":"support/reply-system","label":"production"}}}}'
```

Only chat calls use a prompt. A call of another type, such as an embedding, ignores a binding it inherits.

`GET /admin/v1/resolve?operation=support.reply` (or `bobr resolve --op support.reply`) shows the exact prompt version a call would get, and its config hash changes when the version does.

## How the prompt goes into the call

The gateway fills the bound prompt into every call, before the response cache and before any vendor attempt. A text prompt becomes the first system part; the caller's own system text, if any, follows it. The caller's messages follow as they are.

## Chat prompts

A `chat` prompt is a list of messages. A message is a role, `system`, `user` or `assistant`, with its content, or a placeholder. A placeholder has a name and no role or content. Its name follows the variable name rule, and each name appears at most once. Variables in the content of every message are filled as in a text prompt.

```json
{"type": "chat", "messages": [
  {"role": "system", "content": "Sort the ticket for {{product}}."},
  {"placeholder": "messages"},
  {"role": "assistant", "content": "Category:"}
]}
```

The gateway builds a call from a chat prompt this way:

1. The prompt's system messages go first into the system text, in their order, before the caller's own system text. A system message goes there wherever it sits in the list.
2. The prompt's other messages keep their order. The placeholder `messages` takes the caller's messages, at its place.
3. With no `messages` placeholder, the caller's messages come after the prompt's.
4. Any other placeholder is removed: nothing fills it at the gateway.

So with `support.triage` bound to the prompt above, this call:

```json
{"operation": "support.triage",
 "variables": {"product": "Widget"},
 "request": {"messages": [
   {"role": "user", "content": [{"type": "text", "text": "Order 1 is late"}]},
   {"role": "user", "content": [{"type": "text", "text": "And order 2"}]}]}}
```

sends the vendor these messages, in this order:

```text
system:    Sort the ticket for Widget.
user:      Order 1 is late
user:      And order 2
assistant: Category:
```

A missing required variable in any message refuses the call, as with a text prompt. Like a text prompt, a chat prompt fills only chat calls: a call of another operation type, such as an embedding, ignores it.

### The chat prompt file

A chat prompt file is a `.prompt.md` file whose front matter has `type: chat`. Its body is sections, which read well on GitHub. Each section opens with a line that is exactly one of these:

- `## system`
- `## user`
- `## assistant`
- `## placeholder: <name>`

The lines after it, up to the next section line, are the message's content. A placeholder section is empty. Any other line is content, so `## tool` and `## System` are text. Text before the first section line must be blank.

```markdown
---
name: support/triage
type: chat
---
## system
Sort the ticket for {{product}}.

## placeholder: messages

## assistant
Category:
```

One blank line between sections is a separator, not content, and the file's last line end is not content either. A file with no blank line between sections reads the same. So a file bobr writes reads back as the prompt it was written from, and pushing it unchanged makes no new version. More blank lines are content: a second blank line before the next section, or a blank line after the last section's text, leaves a line end at the end of that message. Anthropic-format vendors refuse a last assistant message that ends in a line end. `bobr prompt set support/triage --file triage.prompt.md --reason "first version"` sets a prompt from the file.

A chat prompt file cannot hold three things, and bobr refuses to write a prompt that has one, naming the message by its position:

- a line in a message that reads as a section line, such as `## user` or `## placeholder: history`;
- a carriage return: a file's `\r\n` line ends read as `\n`;
- a message with a role other than `system`, `user` and `assistant`.

The file form follows the idea of Prompty's file format (MIT). No code is taken from it.

## Sending variables

Each call route takes the variables in its own place.

**The native route** (`POST /v1/calls`): the top-level `variables`, which takes strings, numbers and booleans.

```json
{"operation": "support.reply",
 "variables": {"customer_name": "Ana", "product": "Widget"},
 "request": {"messages": [{"role": "user", "content": [{"type": "text", "text": "Where is my order?"}]}]}}
```

`request.variables` works too, for strings only. Use the top-level field for numbers and booleans. Setting both is refused with 400.

**The OpenAI and Anthropic routes** (`POST /v1/chat/completions`, `POST /v1/messages`): a `bobr_variables` field in the body. With the OpenAI Python client, that is `extra_body`:

```python
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8080/v1", api_key="<your bobr key>")
reply = client.chat.completions.create(
    model="small-1",
    messages=[{"role": "user", "content": "Where is my order?"}],
    extra_headers={"X-Bobr-Operation": "support.reply"},
    extra_body={"bobr_variables": {"customer_name": "Ana", "product": "Widget"}},
)
```

bobr always takes `bobr_variables` out of the body, so a vendor never receives it, whether or not the operation binds a prompt.

## Every variable across prompts

`bobr prompt variables` lists every template variable of the project's prompts, with the prompts that use it, whether they require it and its default:

```sh
bobr prompt variables --prefix billing/
```

```text
VARIABLE    REQUIRED  DEFAULT  PROMPTS
invoice_id  yes       -        billing/note v1
tone        no        plain    billing/note v1
```

A prompt's variables are the ones a call to it checks, its includes' included. REQUIRED is `in 2 of 3` when only some of the prompts require the variable, and DEFAULT is `varies` when their defaults differ. `--label production` reads each prompt at its `production` version and leaves out prompts without that label; with no label, each prompt's newest version is read. `--tag` keeps the prompts whose newest version has the tag. A prompt whose variables do not merge, so that bobr refuses calls to it, is listed after the table. The same answer is `GET /admin/v1/prompt-variables` and the MCP tool `prompt_variables`.

The app shows the same under Operations > Prompts > Variables, with a CSV download (one line per variable and prompt); Settings > Export downloads that CSV too.

## Refusals

bobr never sends a prompt with a blank where a value should be. These calls are refused before any vendor attempt, in the route's own error format:

| What | Status and code | Message |
| -- | -- | -- |
| A required variable is missing | 400 `invalid` | `support/reply-system v3 needs variable plan`, or `needs variables a, b` for more |
| A value is an object, an array or null | 400 `invalid` | names the prompt, the version and the bad variables, never a value |
| Variables are sent twice | 400 `invalid` | `variables` and `request.variables` |
| The bound prompt cannot be served | 404 `not_found` | `operation support.reply binds prompt support/reply-system@production, which this server cannot serve: ...` |

A prompt cannot be served when it, its label or its version does not exist, or when it failed to load. Each refusal writes one ledger row with status `refused`. Once bobr knows the prompt, the row carries its name and version, so the refusals of each version can be counted. A missing variable and a bad value are refused only when the call has a prompt to fill: on an operation that binds none, bobr does not check the variables.

## Prompts an app renders itself

An app may fetch a prompt, render it itself and send the finished text. To get the same cost per version, it sends the version it used in `X-Bobr-Prompt`:

```text
X-Bobr-Prompt: support/reply-system@3
```

When the operation binds no prompt, bobr holds that prompt, and 3 is at most its newest version, every row of the call carries that name and version. Otherwise the header is ignored. It never refuses a call.

After a prompt is renamed, a fetch by its former name (`GET /v1/prompts/{name}`, or the Langfuse-compatible read) answers the prompt under its current name, by the same label and version rules, with `X-Bobr-Renamed: prompt support/reply-system is now support/answer-system`.

## Trial runs

The playground and the eval runner can run a call with a prompt the operation does not bind: a saved version, or a draft that is not saved yet. The draft is checked and expanded exactly as a saved version is, and its rows carry version 0.

## Security and privacy

- Prompt text is configuration. Every key with role `read` can read it, and an export writes it out. Never put a secret in a prompt. A variable is no place for one either: its value goes to the vendor in the rendered prompt and is kept in the call's capture, unless the operation is sensitive.
- Variable values are never logged, and are never an attribute of a span bobr exports. Logs and refusals name variables, never their values.
- Values are kept only where the call's text is kept: its capture, and an agent trace that holds the call, under the same privacy and retention rules.
- A sensitive call stores no variable values: it has no capture, and its rows carry only the prompt's name and version.
- bobr adds no prompt-cache markers when it fills a prompt.
