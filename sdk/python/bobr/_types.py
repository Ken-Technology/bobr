# Copyright 2026 The bobr Authors
# SPDX-License-Identifier: Apache-2.0

"""The wire types: bobr's JSON as TypedDicts (api/openapi.yaml), and what a call returns.

Every enum is a plain str, and every TypedDict is total=False, so a value or a key added to bobr
after this SDK was built never fails a read (R14).
"""

from __future__ import annotations

from collections.abc import Mapping
from dataclasses import dataclass
from typing import Any, TypedDict

from bobr._errors import Error


class Message(TypedDict, total=False):
    """One message of a call (R2): role system, user or assistant, and its text."""

    role: str
    content: str


class Usage(TypedDict, total=False):
    """Token counts of a call (R10): the six classes are disjoint."""

    input_tokens: int
    cache_read_tokens: int
    cache_write_tokens: int
    cache_write_long_tokens: int
    reasoning_tokens: int
    output_tokens: int
    units: float
    unit_kind: str
    vendor_cost_usd: float
    raw: dict[str, Any]
    audio_input_tokens: int
    image_input_tokens: int
    audio_output_tokens: int
    image_output_tokens: int
    units_counted: bool
    facts: dict[str, str]


class Price(TypedDict, total=False):
    """USD per million tokens, or per unit of unit_kind."""

    input: float
    cache_read: float
    cache_write: float
    cache_write_long: float
    reasoning: float
    output: float
    audio_input: float
    image_input: float
    audio_output: float
    image_output: float
    per_unit: float
    unit_kind: str
    unit_name: str
    unit_rules: list[dict[str, Any]]
    source_url: str
    as_of: str
    source: str
    included: bool


class VendorEndpoint(TypedDict, total=False):
    """Where a vendor's API is and how to call it. Never the key reference or the headers."""

    adapter: str
    base_url: str
    key_header: str
    max_tokens_field: str


class RouteVendor(TypedDict, total=False):
    """One vendor of a route step."""

    vendor: str
    vendor_model: str
    weight: int
    limits: dict[str, Any]
    on: dict[str, str]
    service_tier: str
    lane: str
    price: Price
    speed: str
    capabilities: dict[str, Any]
    timeout_ms: int
    dialect: dict[str, Any]
    via: str


class Tier(TypedDict, total=False):
    """One step of a model's route."""

    vendors: list[RouteVendor]


class ModelSpec(TypedDict, total=False):
    """One model identity across vendors, with its route."""

    family: str
    catalog: str
    aliases: list[str]
    types: list[str]
    capabilities: dict[str, Any]
    price: Price
    route: list[Tier]
    reserve_ms: int


class Settings(TypedDict, total=False):
    """What every level of the registry can set. An absent key means not set."""

    model: str
    vendors: list[str]
    thinking: str
    max_tokens: int
    temperature: float
    prompt: dict[str, Any]
    cache: dict[str, Any]
    capture: bool


class PromptMessage(TypedDict, total=False):
    """One message of a chat prompt, or a placeholder for the caller's messages, which has no role or content."""

    role: str
    content: str
    placeholder: str


class PromptVariable(TypedDict, total=False):
    """One variable a prompt declares. With no required key it is required."""

    name: str
    required: bool
    default: str
    description: str


class ResolvedPrompt(TypedDict, total=False):
    """One prompt version with its includes expanded, as GET /v1/prompts/{name} answers it."""

    name: str
    version: int
    label: str
    type: str
    text: str
    messages: list[PromptMessage]
    variables: list[PromptVariable] | None
    includes: list[dict[str, Any]]
    hash: str


class Resolved(TypedDict, total=False):
    """The one config a call runs with, as GET /admin/v1/resolve answers it."""

    operation: str
    group: str
    variant: str
    type: str
    sensitive: bool
    settings: Settings
    model_name: str
    model_version: int
    model: ModelSpec
    config_hash: str
    vendors: dict[str, VendorEndpoint]
    experiment: str
    no_direct_fallback: bool
    prompt: ResolvedPrompt  # the bound prompt, expanded: a direct call renders it (P8)


class CallRow(TypedDict, total=False):
    """One ledger row: one vendor attempt of a call."""

    id: str
    call_id: str
    attempt: int
    project: str
    started_at: str
    operation: str
    group: str
    variant: str
    type: str
    model: str
    model_version: int
    vendor: str
    vendor_model: str
    status: str
    error_kind: str
    error_message: str
    http_status: int
    finish_reason: str
    tier: int
    fell_back: bool
    stream: bool
    usage: Usage
    cost_usd: float
    cost_source: str
    latency_ms: int
    ttft_ms: int
    cache_status: str
    thinking_asked: str
    thinking_sent: str
    prompt_name: str
    prompt_version: int
    tenant: str
    entity: str
    unit_key: str
    config_hash: str
    trusted: bool
    source: str
    external_id: str
    sensitive: bool
    has_capture: bool
    cache_reason: str
    cache_hit_of: str
    saved_usd: float
    cache_plan_id: int
    budget_action: str
    budget_name: str
    lane: str
    job_id: str
    run: str
    variant_forced: bool
    experiment: str
    family: str
    catalog_model: str
    trace_id: str
    parent_span_id: str
    session_id: str
    caller: str
    payer: str
    tenant_key_id: str
    privacy: str
    privacy_met: bool
    picked: str
    dimensions: int
    schema_mode: str
    thinking_caller: str


class LedgerWriteResult(TypedDict, total=False):
    """What POST /v1/ledger/calls answers."""

    inserted: int
    skipped: int


@dataclass(frozen=True)
class CacheOptions:
    """A call's response cache options, sent to bobr as X-Bobr-Cache-Control (R2)."""

    no_cache: bool = False  # skip the stored answer, and store the fresh one
    no_store: bool = False  # neither read nor store an answer
    max_age_seconds: int | None = None  # accept a stored answer at most this old: a whole number from 0 to 31536000


@dataclass(frozen=True)
class CacheResult:
    """What bobr's response cache did for a call: X-Bobr-Cache, X-Bobr-Cache-Reason and X-Bobr-Cache-Age (R2)."""

    status: str = "off"  # off, hit, miss, partial, bypass, refresh; any other value kept as sent (R14)
    reason: str = ""  # why it bypassed or missed, for example tools, no_store or too_old
    age_seconds: int | None = None  # the stored answer's age on a hit; None when bobr sent none


@dataclass(frozen=True)
class BudgetMark:
    """How a budget acted on a call: X-Bobr-Budget, parsed (R17)."""

    name: str
    bucket: str  # "" when the header has none
    used: float  # share of the limit used
    remaining: float  # in the budget's metric
    resets: int | None  # Unix seconds; None for a total window
    action: str  # rerouted, over, blocked, switched; any other value kept as sent (R14)


class BudgetCheckBucket(TypedDict, total=False):
    """One budget and bucket a checked call would add to (BudgetCheckRow)."""

    budget: str
    bucket: str
    metric: str
    spent: float
    limit: float
    remaining: float
    hard: bool
    mode: str
    would_admit: bool
    resets_at: str


class BudgetCheck(TypedDict, total=False):
    """How the budgets would treat one call of an operation now, as GET /admin/v1/budget-check answers it."""

    operation: str
    tenant: str
    would_admit: bool
    switch_to: str  # the model the call would run on, when a switch applies
    budgets: list[BudgetCheckBucket]


@dataclass(frozen=True)
class Result:
    """What a call or a stream returns. Every field is set: "" and 0 for what is unknown."""

    text: str
    finish_reason: str
    usage: Usage
    call_id: str
    vendor: str
    model: str
    variant: str
    cost_usd: float | None  # None when bobr sent no cost (a stream)
    fell_back: bool
    via: str  # "gateway" or "direct"
    payer: str = ""  # operator, tenant, or "" when bobr did not say (a stream, a direct call)
    privacy: str = ""  # the requirement met, as X-Bobr-Privacy wrote it; "" for none
    cache: CacheResult = CacheResult()  # "off" on a direct call
    budget: BudgetMark | None = None  # None when no budget acted on the call, and on a direct call
    trace_id: str = ""  # X-Bobr-Trace-Id, or on a direct call the trace id of its row (R15)


@dataclass(frozen=True)
class PrivacyNeed:
    """What the vendor that serves a call must offer, sent as X-Bobr-Privacy. bobr refuses a call no vendor of the
    model meets (privacy_unmet): it is never sent anywhere else."""

    zdr: bool = False  # zero data retention
    no_training: bool = False  # the vendor never trains on the prompt
    regions: tuple[str, ...] = ()  # allowed regions; empty means any. A list given here is kept as a tuple

    def __post_init__(self) -> None:
        if isinstance(self.regions, str):  # pyright: ignore[reportUnnecessaryIsInstance]
            raise TypeError("regions is a list of region labels, not one string")
        object.__setattr__(self, "regions", tuple(self.regions))


class TenantKey(TypedDict, total=False):
    """A tenant's own key for a vendor, as bobr lists it. Never the key itself: hint is its last 4 characters."""

    id: str
    project: str
    tenant: str
    vendor: str
    hint: str
    privacy: dict[str, Any]  # the tenant's own claims for its account at the vendor (VendorPrivacy)
    verified: str  # ok or unverified
    mode: str  # fallback or exclusive
    created_at: str
    created_by: str
    revoked_at: str
    health: dict[str, Any]  # last_ok_at, last_error_at, last_error_kind, calls_30d


class Pick(TypedDict, total=False):
    """A stored pick: the model calls of one operation or group run for a tenant, an entity or both."""

    project: str
    operation: str
    group: str
    tenant: str
    entity: str
    model: str
    set_at: str
    set_by: str


@dataclass(frozen=True)
class ReportResult:
    """What report() returns."""

    inserted: int
    skipped: int


@dataclass(frozen=True)
class OutcomeResult:
    """What outcome() returns (R16): what bobr stored, or the error that kept the outcome from being stored."""

    inserted: int
    duplicates: int
    error: Error | None = None  # set, and both counts 0, when the outcome was not stored


class Score(TypedDict, total=False):
    """One score as bobr stored it, passed through as bobr sent it (R14)."""

    id: str
    call_id: str
    name: str
    value: float
    choice: str
    state: str  # scored, unscored, grader_error or a value added later
    source: str  # feedback for an app's score; code, judge, human, imported or a value added later
    comment: str  # absent when bobr dropped it: the call may be sensitive, or had no rows yet
    external_id: str
    created_at: str  # RFC 3339


@dataclass(frozen=True)
class ScoreResult:
    """What score() returns (R20): ok with the score as bobr stored it, or the error that kept it from being stored."""

    ok: bool
    score: Score | None = None  # None when the score was not stored
    error: Error | None = None  # set when the score was not stored


class BatchRow(TypedDict, total=False):
    """One row of a batch job, as bobr's BatchRowIn takes it, sent as given: custom_id (1 to 256 bytes, unique in
    the job), and request (a chat row, the native call's request) or embed (an embedding row)."""

    custom_id: str
    request: dict[str, Any]
    embed: dict[str, Any]
    tenant: str
    entity: str
    unit: str


class BatchJob(TypedDict, total=False):
    """A batch job, bobr's BatchJob JSON as sent. state is draft, running, canceling, completed, canceled, or a
    value added later, kept as a plain string (R14)."""

    id: str
    project: str
    operation: str
    state: str
    source: str
    spec: dict[str, Any]
    open: bool
    sensitive: bool
    created_by: str
    created_by_kind: str
    deadline_at: str
    counts: dict[str, Any]
    bytes: int
    by_lane: dict[str, Any]
    cost_usd: float
    sync_equivalent_usd: float
    savings_usd: float
    superseded_usd: float
    cancel_reason: str
    created_at: str
    started_at: str
    ended_at: str
    results_expire_at: str


class BatchRowResult(TypedDict, total=False):
    """One row's result, bobr's BatchRowResult JSON as sent. state is queued, running, succeeded, failed, canceled,
    or a value added later, kept as a plain string (R14), and so is lane."""

    custom_id: str
    state: str
    lane: str
    response: dict[str, Any]  # a chat row's answer, the native call's response
    embedding: dict[str, Any]  # an embedding row's answer: vectors and usage
    error: dict[str, Any]  # kind and message
    cost_usd: float
    text_deleted: bool  # a sensitive row's text, deleted by the first read of its result
    attempts: list[dict[str, Any]]  # every attempt of the row, in order


@dataclass(frozen=True)
class BatchAdded:
    """What adding rows to a batch job answered, summed over the pages."""

    added: int
    skipped: int  # rows whose custom_id was already in the job, or repeated in the rows: not an error


# Evaluation and OCR (R18). Each answer kind has its own typed fields, so no type here is a union of kinds. A kind,
# a choice or a level is a plain string, and a field bobr adds later is ignored (R14).


@dataclass(frozen=True)
class EvalAnswer:
    """One verdict on one question. boolean: boolean and probability (P(true)). choice: choice, probabilities over
    the options and confidence (P(chosen)). score: score (the expected level index, 0 is the first), level (the most
    likely) and probabilities over the levels. A field the answer does not carry is None."""

    question: str
    kind: str  # boolean, choice or score; any other value kept as sent
    boolean: bool | None = None
    probability: float | None = None
    choice: str | None = None
    probabilities: Mapping[str, float] | None = None
    confidence: float | None = None
    score: float | None = None
    level: str | None = None
    abstained: bool = False  # the model gave no answer; only when the call set allow_abstain
    reason: str = ""


@dataclass(frozen=True)
class EvalVerdict:
    """The answers on one item, one per question."""

    item: str
    answers: tuple[EvalAnswer, ...]


@dataclass(frozen=True)
class EvalResult:
    """What evaluate() returns: the verdicts, one per item in request order, and the call's fields (R2)."""

    id: str  # the call id
    verdicts: tuple[EvalVerdict, ...]
    usage: Usage  # as bobr sent it: units, unit_kind, units_counted
    call_id: str = ""
    vendor: str = ""
    model: str = ""
    variant: str = ""
    cost_usd: float | None = None  # None when bobr sent no cost
    fell_back: bool = False
    via: str = "gateway"  # always: an evaluation never falls back to a direct call


@dataclass(frozen=True)
class OcrPage:
    """One page read by ocr()."""

    index: int  # 0 is the document's first page
    markdown: str
    images: tuple[Mapping[str, Any], ...] = ()  # the vendor's image objects, as bobr sent them
    dimensions: Mapping[str, Any] | None = None  # the vendor's dimensions object; None when it sent none


@dataclass(frozen=True)
class OcrResult:
    """What ocr() returns: the pages in page order, and the call's fields (R2)."""

    pages: tuple[OcrPage, ...]
    usage_info: Mapping[str, Any]  # as bobr sent it: pages_processed, among others
    model: str = ""  # bobr's model, from X-Bobr-Model
    call_id: str = ""
    vendor: str = ""
    variant: str = ""
    cost_usd: float | None = None  # None when bobr sent no cost
    fell_back: bool = False
    pages_processed: int = 0  # usage_info.pages_processed; 0 when absent
    via: str = "gateway"  # always: an OCR call never falls back to a direct call
