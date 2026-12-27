---
test: none
---

# Thinking levels

A call can ask a model to reason before it answers. bobr names how much with one of six levels, sets it in the registry or takes it from the request, and turns it into the field each vendor expects.

## The six levels

From lowest to highest: `none`, `minimal`, `low`, `medium`, `high`, `max`. A setting's `thinking` (project defaults, a group, an operation, a variant, an override) or a request's own level picks one; the narrowest setting wins, and a registry level wins over the request's ([How a call is resolved](how-a-call-is-resolved.md)).

## The levels a model has

A model declares the levels it takes in `capabilities.thinking_levels`; a route entry's own `capabilities` replace the model's for that vendor. The levels a model has are those at least one entry of its route takes as they are. A model that declares none has no thinking control: no level is sent to it. Asking `none` of such a model is met as it is.

## What each vendor is sent

Each route entry is sent the level in the form its adapter writes. A route entry's own `reasoning` replaces the level asked at that entry ([Cap max tokens and reasoning per entry](models-vendors-and-routes.md#cap-max-tokens-and-reasoning-per-entry)). "With budgets" means the capabilities the entry runs by declare `thinking_budgets`.

| Adapter | How the level is sent | Word |
| -- | -- | -- |
| `openai`, dialect `thinking: reasoning_effort` (the default) | `reasoning_effort: <level>`, with `max` as `xhigh` | the effort: `Xhigh` for `max`, `None` for `none` |
| `openai`, dialect `thinking: reasoning` | `reasoning: {effort: <level>}`, the level written as for `reasoning_effort` | the effort, as for `reasoning_effort` |
| `openai`, dialect `thinking: thinking_type` | `thinking: {type: enabled}`, or `disabled` for `none` | `Off` for `none`, `On` for any other level |
| `openai`, dialect `thinking: enable_thinking` | `enable_thinking: true`, or `false` for `none` | `Off` for `none`, `On` for any other level |
| `openai`, dialect `thinking: chat_template_kwargs` | `chat_template_kwargs: {enable_thinking: true}`, or `false` for `none` | `Off` for `none`, `On` for any other level |
| `openai`, dialect `thinking: none` | no thinking field | none |
| `anthropic` | `none` is `thinking: {type: disabled}`; `minimal` and `low` are `thinking: {type: adaptive}` with `output_config: {effort: low}`; `medium`, `high` and `max` are that effort | `Off` for `none`, `Low` for `minimal` and `low`, then `Medium`, `High` and `Max` |
| `gemini`, without budgets | `thinkingConfig: {thinkingLevel: <level>}`, with `max` as `high`; `none` is `thinkingBudget: 0` | `Off` for `none`, `High` for `max`, else the level |
| `gemini`, with budgets | `thinkingConfig: {thinkingBudget: <the level's budget>}`; `none` with no budget of its own is 0 | the budget, like `1024 tokens`; `Off` for a budget of 0 |
| `bedrock`, without budgets | `reasoning_effort` in `additionalModelRequestFields`: `low` for `minimal` and `low`, `medium` for `medium`, `high` for `high` and `max`; nothing for `none` | `Low`, `Medium` or `High`, as sent; none for `none` |
| `bedrock`, with budgets | `thinking: {type: enabled, budget_tokens: <the level's budget>}`; `none` is `thinking: {type: disabled}` | the budget, like `1024 tokens`; `Off` for `none` |
| `wire` | `thinking: <level>` in bobr's own request, as it is | the level: `Max` for `max` |
| `mapped` | what the vendor's mapping writes | the level |

The word is the vendor's name for the level an entry is sent, after rounding to the levels it takes, so the top level reads `Xhigh` on an OpenAI-compatible vendor and `Max` on an Anthropic one. It is a word only: bobr still has the six levels, and each vendor is sent the same fields as before. A level that sends nothing has no word.

`bobr thinking levels` shows, for each chat model and family, the levels its model has and the word each entry of its route is sent for each level asked. Here `large-1` has every level but `minimal` (which rounds up to `low`) on `fake-a`, an OpenAI-compatible vendor, and then `fake-b`, an Anthropic one:

```text
model large-1: none, low, medium, high and max
  fake-a, tier 0: none -> None, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> Xhigh
  fake-b, tier 1: none -> Off, minimal -> Low, low -> Low, medium -> Medium, high -> High, max -> Max
```

The same answer is `GET /admin/v1/thinking/levels` (`?model=` for one model or family), which also gives the request fields of each level as `path: value` pairs, like `reasoning_effort: xhigh`, and the MCP tool `thinking_levels`. What is sent is worked out with no max tokens of a call's own: an entry's own `max_tokens` steps down a level whose thinking budget is at or above it, and the answer shows that, as every call there is sent it. A call whose own max tokens is at or below its level's budget steps down too, and its attempt's `thinking_sent` shows the level it was sent.

The dialects of the `openai` adapter, and the rule that keeps a toggle to two levels, are in [Dialects, auth modes and presets](../adapters/dialects-and-presets.md).

## A level the model does not have

Where a setting names its model, a level that model does not have is refused when it is written, with a message that names the levels it has:

- an operation's own level, on the operation or on a variant;
- a variant's own level with its own model;
- an override that sets both its model and its level.

```text
error: invalid: operation support.triage asks for thinking max, but model small-1 has only low and high
```

When the variants of an operation take the level from the operation, the message names the operation once, and names the variants only when some of them do not take it: `operation support.reply (variants b and default) asks for thinking max, but model small-1 has only low and high`.

A model with no thinking control takes no level, and a model whose only level is `none` takes only `none`: switching an operation to one clears its level in the same write (`bobr op set <operation> --model <model> --thinking ''`). Change model on the Operations list and `bobr model replace` do this for you, with one difference: an operation that would then take a level other than `none` from its group or the project gets `none`, so it is not left asking for a level the model lacks. On a model with no thinking control that is what its calls get anyway; on one whose only level is `none`, its calls are then sent `none` where they were sent no level. A variant with a model of its own, other than the new one, keeps the level it ran. Set thinking does the same for an operation whose model has no thinking control or only `none`. Replace leaves a group's and the project defaults' level out, as those reach other models.

In the web app, the operation and override forms apply the same rule before they send anything: **Review changes** waits, with a line under the field that names the levels the model has, until the level is one of them or cleared. A level the setting already had on that model is not held.

Every place the app shows a level says what is sent. A form's select, and a playground column's, offer the levels of the model the setting runs on, each in its first vendor's word when that vendor sends the level as it is, else in bobr's word, so two choices never read the same. The Operations list's Thinking column, which its columns menu turns on, and a run's What was tested, add `not sent` after a level the model in force takes none of, and `sent as High` after one it rounds.

Where a setting reaches several models, nothing is refused: the project defaults, a group, an override that sets no model of its own, an override or a variant that names only its model and takes the operation's level, and a change to a model or a family. The write's answer lists each setting it leaves asking for a level its model lacks under `warnings`, each named `thinking_level`, with what is sent instead. A dry run shows the same list before anything is written.

A level already stored is never refused, so an unrelated change to its setting still saves, and so does a [rename](renames.md) of the setting or of its model; nor is a revert, or a write bobr makes itself. At call time a level the model lacks is still rounded: up to the nearest level it has, or down to its highest when none is above; `none` is sent only when asked and declared, so rounding never turns thinking off. A level whose thinking budget does not fit the max tokens sent steps down. Each attempt's row shows the level it ran with in `thinking_asked` and the level it sent in `thinking_sent`.

## Settings whose model lacks their level

`bobr thinking mismatches` lists each operation, variant and override that asks for a level its model does not have, one sentence each, with what is sent:

```text
operation support.plain asks for thinking max, but model small-1 has only low, medium and high: it is sent high
```

A setting that takes its level from its group or the project defaults says so: `operation support.classify takes thinking low from group support, but model mid-1 has no thinking control: no level is sent`. Change the level where it is set, or give the setting a level of its own.

`GET /admin/v1/thinking/mismatches` (and the MCP tool `thinking_mismatches`) answers the same list with each row's parts: where the level and the model are set (`level_from`, `model_from`), whether the object sets them itself (`own_level`, `own_model`), the model's `levels`, the `nearest` level a form proposes, and what each route entry is `sent`. Each call row's `thinking_asked` and `thinking_sent` show the same rounding on a real call.

The [inbox](../inbox.md) shows the same list as `thinking_level` items under `config`: one per operation or override, model and level, so the variants of one operation that ask for the same level fold into one item. An item about a level the setting only inherits says where it comes from, as in `support.classify takes thinking level low from the project defaults, which small-1 does not take.` A level the setting only inherits raises no item on a model with no thinking control, such as an embedding operation under project defaults that set a level: no level reaches that model whatever is asked, and the setting asks for nothing itself. A dismissed item stays hidden until the setting asks for another level or runs another model.

In the web app's inbox, **Fix levels** on a `thinking_level` item lists the rows of its setting, such as `agents.plan: thinking max -> high`, and writes each row's `nearest` where the level goes: the operation's `settings.thinking`, a variant's, or the override's, one write per object, with an optional note. A row whose model has no thinking control, or only `none`, gets `none`, so the setting stops asking for a level the model cannot take; on a model with no thinking control that is what its calls get anyway. Once written, the item leaves the inbox by itself.
