---
test: none
---
# The catalog file format

A `file` catalog source reads one YAML file of models and the offers of each, in the format below. bobr's own test catalogs, `testdata/catalog/demo-v1.yaml` to `demo-v6.yaml`, are written in it, and an admin can keep a private catalog in it: models a public catalog does not list, or prices of one's own.

A `catalog_source` object of kind `file` names the file by `location`, a path relative to `BOBR_CATALOG_DIR`:

```sh
bobr set catalog_source demo --spec '{"kind":"file","location":"demo.yaml"}' --reason "our own catalog"
```

## Where it may read

- A file source reads only inside `BOBR_CATALOG_DIR`. With that variable unset, no file source runs.
- `location` is a relative path with no `..` element and no `\`. A path that leaves the folder is refused.
- The file is untrusted, like every source: it is decoded strictly (an unknown field is an error), every text is length-capped, nothing in it is ever rendered as HTML, and a file larger than 32 MB is refused.

## The format

```yaml
# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0
version: 1                                  # required, 1
source_url: https://example.com/acme/catalog # optional: written as each price's source_url
as_of: "2026-11-20"                          # optional: each price's as_of; default the run's UTC date
models:
  - id: acme/swift-2                         # the identity, <lab>/<model>
    family: acme/swift                       # optional, <lab>/<line>
    release_date: "2026-06-01"               # YYYY-MM-DD
    status: ga                               # ga (default), preview, deprecated or retired
    knowledge_cutoff: "2025-12"              # optional
    open_weights: false
    input_modalities: [text]
    output_modalities: [text]
    context_window: 128000
    max_output: 8192
    offers:
      - provider: demo-a                     # the catalog provider
        id: swift-2                          # that provider's exact id
        price: {input: 2, output: 8}         # USD per million tokens: input, output, cache_read, cache_write, cache_write_long, reasoning
        capabilities: {thinking_levels: [low, medium, high], tools: true, json_schema: true, streaming: true}
        context_window: 128000
        max_output: 8192
        status: ga
        deprecated_at: "2026-12-01"          # optional
        retires_at: "+20d"                   # optional: YYYY-MM-DD, or +<n>d for n days after the run's UTC date (for test catalogs)
        successor: acme/swift-3              # optional, an identity
```

Quote every date, as `"2026-06-01"`.

## What a file does

- A file creates identities: each model it lists becomes a catalog model, with `source: file`.
- Every offer of a file is linked to the model it is listed under, with `linked_by: file`.
- An offer's capabilities and limits fall back to its model's where the offer gives none: `context_window` and `max_output` from the model's.
- A model a later version of the file leaves out is kept, never deleted; the run lists it as missing.

## The demo catalogs

Each demo file adds one thing to the one before, so a test can step a catalog through a release, a price change and a retirement. Every model is in family `acme/swift` and `ga`, with modalities `[text]`; every offer has `context_window: 128000`, `max_output: 8192` and capabilities `{thinking_levels: [low, medium, high], tools: true, json_schema: true, streaming: true}` unless the table says otherwise.

| File | Content |
| -- | -- |
| `demo-v1.yaml` | `acme/swift-1` (released 2026-01-15) on `demo-a/swift-1` and `demo-b/swift-1` at input 1, output 4; `acme/swift-2` (released 2026-06-01) on `demo-a/swift-2` and `demo-b/swift-2` at input 2, output 8. 2 models, 4 offers |
| `demo-v2.yaml` | v1 plus `acme/swift-3` (released 2026-11-20) on `demo-a/swift-3` and `demo-b/swift-3` at input 3, output 12. 3 models, 6 offers |
| `demo-v3.yaml` | v2 plus `acme/swift-4` (released 2026-11-22) on `demo-a/swift-4` and `demo-b/swift-4` at input 3, output 12, with `tools: false`. 4 models, 8 offers |
| `demo-v4.yaml` | v3 with `demo-a/swift-3` at input 2.4 (`demo-b/swift-3` stays 3) |
| `demo-v5.yaml` | only `acme/swift-2` and `acme/swift-3` as in v4, except `demo-a/swift-3` at input 2400. 2 models, 4 offers |
| `demo-v6.yaml` | v4 plus, on both `swift-2` offers, `retires_at: "+20d"` and `successor: acme/swift-3` |
